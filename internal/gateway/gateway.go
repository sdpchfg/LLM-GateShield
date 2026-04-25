package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/llm-gateshield/llm-gateshield/internal/audit"
	"github.com/llm-gateshield/llm-gateshield/internal/config"
	"github.com/llm-gateshield/llm-gateshield/internal/metrics"
	"github.com/llm-gateshield/llm-gateshield/internal/policy"
	"github.com/llm-gateshield/llm-gateshield/internal/security"
)

type Gateway struct {
	mu         sync.RWMutex
	state      *runtimeState
	previous   *runtimeState
	breakers   map[string]*circuitState
	httpClient *http.Client
	metrics    *metrics.Registry
	auditSink  audit.Sink
}

type runtimeState struct {
	version       string
	cfg           *config.Config
	authenticator *security.Authenticator
	limiter       *security.Limiter
	policies      *policy.Engine
	redactor      *security.Redactor
	routes        map[string]config.RouteConfig
}

func New(cfg *config.Config, m *metrics.Registry, sink audit.Sink) (*Gateway, error) {
	state, err := buildRuntimeState(cfg)
	if err != nil {
		return nil, err
	}

	return &Gateway{
		state:      state,
		httpClient: &http.Client{},
		breakers:   make(map[string]*circuitState),
		metrics:    m,
		auditSink:  sink,
	}, nil
}

func (g *Gateway) Reload(cfg *config.Config) error {
	state, err := buildRuntimeState(cfg)
	if err != nil {
		return err
	}

	g.mu.Lock()
	previousVersion := versionOf(g.state)
	g.previous = g.state
	g.state = state
	g.mu.Unlock()
	g.writeConfigAudit("config_reload", state.version, previousVersion)
	return nil
}

func (g *Gateway) Rollback() bool {
	g.mu.Lock()
	if g.previous == nil {
		g.mu.Unlock()
		return false
	}
	g.state, g.previous = g.previous, g.state
	currentVersion := versionOf(g.state)
	previousVersion := versionOf(g.previous)
	g.mu.Unlock()
	g.writeConfigAudit("config_rollback", currentVersion, previousVersion)
	return true
}

func (g *Gateway) HandleChatCompletions(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	requestID := requestIDFromHeader(r)
	w.Header().Set("X-Request-ID", requestID)
	state := g.snapshot()

	authHeader := r.Header.Get("Authorization")
	client, ok := state.authenticator.Authenticate(authHeader)
	if !ok {
		g.metrics.AuthFailures.WithLabelValues("invalid_api_key").Inc()
		writeJSONError(w, http.StatusUnauthorized, "invalid_api_key", "authentication failed")
		return
	}

	route := state.routes[state.cfg.Providers.DefaultRoute]
	if !g.allowRequest(client.ID, route.Name, state.limiter) {
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, state.cfg.Server.MaxBodyBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "failed to read request body")
		return
	}
	if int64(len(body)) > state.cfg.Server.MaxBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body exceeds max_body_bytes")
		return
	}

	var req ChatCompletionRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "invalid json payload")
		return
	}
	if req.Model == "" {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "model is required")
		return
	}
	requestedModel := req.Model
	if !client.CanAccessModel(requestedModel) {
		writeJSONError(w, http.StatusForbidden, "model_not_allowed", "client is not allowed to access the requested model")
		return
	}

	upstreamModel := route.ModelMap[requestedModel]
	if upstreamModel == "" {
		writeJSONError(w, http.StatusBadGateway, "route_error", "no upstream model mapping configured")
		return
	}

	streamLabel := boolLabel(req.Stream)
	inflightLabels := []string{client.ID, route.Provider, requestedModel, route.Name}
	g.metrics.Inflight.WithLabelValues(inflightLabels...).Inc()
	defer g.metrics.Inflight.WithLabelValues(inflightLabels...).Dec()

	policyCtx := policy.Context{
		ClientID: client.ID,
		Model:    requestedModel,
	}
	baseEvent := audit.Event{
		RequestID:     requestID,
		ClientID:      client.ID,
		Provider:      route.Provider,
		Model:         requestedModel,
		Route:         route.Name,
		RequestMethod: r.Method,
		RequestPath:   r.URL.Path,
		SourceIP:      clientIP(r, state.cfg.Security.TrustedProxyHeaders),
		Stream:        req.Stream,
	}

	inputText := joinMessages(req.Messages)
	policyStart := time.Now()
	inputMatches := state.policies.Evaluate(policy.StageInput, policyCtx, inputText)
	g.metrics.PolicyEvaluationTime.WithLabelValues("input", summarizeAction(inputMatches)).Observe(time.Since(policyStart).Seconds())
	for _, match := range inputMatches {
		g.metrics.PolicyHits.WithLabelValues("input", match.PolicyName, match.Action).Inc()
		if match.Action == "block" {
			g.metrics.RequestsBlocked.WithLabelValues("input", match.PolicyName).Inc()
			writeJSONError(w, http.StatusForbidden, "blocked_by_policy", match.Message)
			event := baseEvent
			event.Decision = "blocked_input"
			event.StatusCode = http.StatusForbidden
			event.MatchedPolicies = flattenMatches(inputMatches)
			g.writeAudit(r.Context(), event)
			return
		}
	}

	redactionStart := time.Now()
	inputRedactions := applyInputRedactions(state.redactor, &req)
	g.metrics.RedactionTime.WithLabelValues("input").Observe(time.Since(redactionStart).Seconds())
	for _, name := range inputRedactions {
		g.metrics.RedactionsTotal.WithLabelValues("input", name).Inc()
	}

	req.Model = upstreamModel
	payload, err := json.Marshal(req)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to build upstream payload")
		return
	}

	ctx := r.Context()
	if route.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, route.Timeout)
		defer cancel()
	}

	upstreamStart := time.Now()
	upstreamResp, err := g.doUpstreamWithResilience(ctx, route, requestedModel, payload, requestID)
	if err != nil {
		if err == errCircuitOpen {
			g.metrics.CircuitOpenRejects.WithLabelValues(route.Provider, requestedModel, route.Name).Inc()
			writeJSONError(w, http.StatusServiceUnavailable, "circuit_open", "upstream circuit breaker is open")
		} else {
			g.metrics.UpstreamErrors.WithLabelValues(route.Provider, requestedModel, "request_failed", "0").Inc()
			writeJSONError(w, http.StatusBadGateway, "upstream_error", "failed to reach upstream model provider")
		}
		event := baseEvent
		event.Decision = "upstream_error"
		if err == errCircuitOpen {
			event.StatusCode = http.StatusServiceUnavailable
			event.ErrorType = "circuit_open"
		} else {
			event.StatusCode = http.StatusBadGateway
			event.ErrorType = "request_failed"
		}
		g.writeAudit(r.Context(), event)
		return
	}
	defer upstreamResp.Body.Close()
	upstreamLatency := time.Since(upstreamStart)

	if req.Stream {
		g.handleStream(w, r, state, baseEvent, requestID, route, requestedModel, upstreamResp, start, upstreamLatency, inputMatches, inputRedactions, streamLabel)
		return
	}

	respBody, err := io.ReadAll(upstreamResp.Body)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream_error", "failed to read upstream response")
		event := baseEvent
		event.Decision = "upstream_error"
		event.StatusCode = http.StatusBadGateway
		event.UpstreamStatus = upstreamResp.StatusCode
		event.Latency = time.Since(start)
		event.UpstreamLatency = upstreamLatency
		event.ErrorType = "read_failed"
		g.writeAudit(r.Context(), event)
		return
	}

	if upstreamResp.StatusCode >= 400 {
		g.metrics.UpstreamErrors.WithLabelValues(route.Provider, requestedModel, "upstream_status", fmt.Sprintf("%d", upstreamResp.StatusCode)).Inc()
		writeSanitizedUpstreamError(w, upstreamResp.StatusCode, respBody)
		event := baseEvent
		event.Decision = "upstream_error"
		event.StatusCode = upstreamResp.StatusCode
		event.UpstreamStatus = upstreamResp.StatusCode
		event.Latency = time.Since(start)
		event.UpstreamLatency = upstreamLatency
		event.ErrorType = "upstream_status"
		g.writeAudit(r.Context(), event)
		return
	}

	var resp ChatCompletionResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream_error", "invalid upstream response")
		event := baseEvent
		event.Decision = "upstream_error"
		event.StatusCode = http.StatusBadGateway
		event.UpstreamStatus = upstreamResp.StatusCode
		event.Latency = time.Since(start)
		event.UpstreamLatency = upstreamLatency
		event.ErrorType = "invalid_upstream_payload"
		g.writeAudit(r.Context(), event)
		return
	}

	outputText := collectResponseText(resp)
	outputPolicyStart := time.Now()
	outputMatches := state.policies.Evaluate(policy.StageOutput, policyCtx, outputText)
	g.metrics.PolicyEvaluationTime.WithLabelValues("output", summarizeAction(outputMatches)).Observe(time.Since(outputPolicyStart).Seconds())
	for _, match := range outputMatches {
		g.metrics.PolicyHits.WithLabelValues("output", match.PolicyName, match.Action).Inc()
		if match.Action == "block" {
			g.metrics.RequestsBlocked.WithLabelValues("output", match.PolicyName).Inc()
			writeJSONError(w, http.StatusForbidden, "blocked_by_policy", match.Message)
			event := baseEvent
			event.Decision = "blocked_output"
			event.StatusCode = http.StatusForbidden
			event.UpstreamStatus = upstreamResp.StatusCode
			event.Latency = time.Since(start)
			event.UpstreamLatency = upstreamLatency
			event.InputTokens = resp.Usage.PromptTokens
			event.OutputTokens = resp.Usage.CompletionTokens
			event.TotalTokens = resp.Usage.TotalTokens
			event.MatchedPolicies = append(flattenMatches(inputMatches), flattenMatches(outputMatches)...)
			g.writeAudit(r.Context(), event)
			return
		}
	}

	redactionOutStart := time.Now()
	outputRedactions := applyOutputRedactions(state.redactor, &resp)
	g.metrics.RedactionTime.WithLabelValues("output").Observe(time.Since(redactionOutStart).Seconds())
	for _, name := range outputRedactions {
		g.metrics.RedactionsTotal.WithLabelValues("output", name).Inc()
	}
	if len(outputRedactions) > 0 {
		respBody, err = json.Marshal(resp)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to build response")
			return
		}
	}

	totalLatency := time.Since(start)
	statusLabel := fmt.Sprintf("%d", upstreamResp.StatusCode)
	g.metrics.RequestsTotal.WithLabelValues(client.ID, route.Provider, requestedModel, route.Name, streamLabel, statusLabel).Inc()
	g.metrics.RequestLatency.WithLabelValues(client.ID, route.Provider, requestedModel, route.Name, streamLabel, statusLabel).Observe(totalLatency.Seconds())
	g.metrics.UpstreamLatency.WithLabelValues(route.Provider, requestedModel, route.Name, streamLabel, statusLabel).Observe(upstreamLatency.Seconds())
	g.metrics.InputTokensTotal.WithLabelValues(client.ID, route.Provider, requestedModel, route.Name).Add(float64(resp.Usage.PromptTokens))
	g.metrics.OutputTokensTotal.WithLabelValues(client.ID, route.Provider, requestedModel, route.Name).Add(float64(resp.Usage.CompletionTokens))
	g.metrics.TotalTokensTotal.WithLabelValues(client.ID, route.Provider, requestedModel, route.Name).Add(float64(resp.Usage.TotalTokens))

	if totalLatency > 0 && resp.Usage.CompletionTokens > 0 {
		g.metrics.TPOT.WithLabelValues(route.Provider, requestedModel, route.Name).Observe(totalLatency.Seconds() / float64(resp.Usage.CompletionTokens))
		g.metrics.OutputTokensPerSec.WithLabelValues(route.Provider, requestedModel, route.Name).Observe(float64(resp.Usage.CompletionTokens) / totalLatency.Seconds())
	}
	if totalLatency > 0 && resp.Usage.TotalTokens > 0 {
		g.metrics.TotalTokensPerSec.WithLabelValues(route.Provider, requestedModel, route.Name).Observe(float64(resp.Usage.TotalTokens) / totalLatency.Seconds())
	}

	event := baseEvent
	event.Decision = "allowed"
	event.StatusCode = upstreamResp.StatusCode
	event.UpstreamStatus = upstreamResp.StatusCode
	event.Latency = totalLatency
	event.UpstreamLatency = upstreamLatency
	event.TPOT = durationPerToken(totalLatency, resp.Usage.CompletionTokens)
	event.InputTokens = resp.Usage.PromptTokens
	event.OutputTokens = resp.Usage.CompletionTokens
	event.TotalTokens = resp.Usage.TotalTokens
	event.MatchedPolicies = append(flattenMatches(inputMatches), flattenMatches(outputMatches)...)
	event.AppliedRedaction = append(inputRedactions, outputRedactions...)
	g.writeAudit(r.Context(), event)

	copyHeaders(w.Header(), upstreamResp.Header)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(upstreamResp.StatusCode)
	_, _ = w.Write(respBody)
}

func buildRuntimeState(cfg *config.Config) (*runtimeState, error) {
	policyEngine, err := policy.New(cfg.Policies)
	if err != nil {
		return nil, fmt.Errorf("init policy engine: %w", err)
	}

	redactor, err := security.NewRedactor(cfg.Redaction)
	if err != nil {
		return nil, fmt.Errorf("init redactor: %w", err)
	}

	routes := make(map[string]config.RouteConfig, len(cfg.Providers.Routes))
	for _, route := range cfg.Providers.Routes {
		routes[route.Name] = route
	}

	return &runtimeState{
		version:       cfg.Version,
		cfg:           cfg,
		authenticator: security.NewAuthenticator(cfg.Security.Clients),
		limiter:       security.NewLimiter(cfg.Security.Clients),
		policies:      policyEngine,
		redactor:      redactor,
		routes:        routes,
	}, nil
}

func (g *Gateway) snapshot() *runtimeState {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.state
}

func (g *Gateway) versions() (current string, previous string) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.state != nil {
		current = g.state.version
	}
	if g.previous != nil {
		previous = g.previous.version
	}
	return
}

func (g *Gateway) allowRequest(clientID, routeName string, limiter *security.Limiter) bool {
	if limiter.Allow(clientID, time.Now()) {
		return true
	}
	g.metrics.RateLimitRejections.WithLabelValues(clientID, routeName).Inc()
	return false
}

func (g *Gateway) writeAudit(ctx context.Context, event audit.Event) {
	_ = g.auditSink.Write(ctx, event)
}

func summarizeAction(matches []policy.Match) string {
	if len(matches) == 0 {
		return "none"
	}
	return matches[0].Action
}

func flattenMatches(matches []policy.Match) []string {
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		out = append(out, match.PolicyName)
	}
	return out
}

func joinMessages(messages []ChatMessage) string {
	var parts []string
	for _, msg := range messages {
		parts = append(parts, msg.Content)
	}
	return strings.Join(parts, "\n")
}

func collectResponseText(resp ChatCompletionResponse) string {
	var parts []string
	for _, choice := range resp.Choices {
		parts = append(parts, choice.Message.Content)
	}
	return strings.Join(parts, "\n")
}

func applyInputRedactions(redactor *security.Redactor, req *ChatCompletionRequest) []string {
	var applied []string
	for i := range req.Messages {
		redacted, names := redactor.ApplyInput(req.Messages[i].Content)
		req.Messages[i].Content = redacted
		applied = append(applied, names...)
	}
	return applied
}

func applyOutputRedactions(redactor *security.Redactor, resp *ChatCompletionResponse) []string {
	var applied []string
	for i := range resp.Choices {
		redacted, names := redactor.ApplyOutput(resp.Choices[i].Message.Content)
		resp.Choices[i].Message.Content = redacted
		applied = append(applied, names...)
	}
	return applied
}

func durationPerToken(total time.Duration, tokens int) time.Duration {
	if tokens <= 0 {
		return 0
	}
	return time.Duration(float64(total) / float64(tokens))
}

func boolLabel(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func requestIDFromHeader(r *http.Request) string {
	requestID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if requestID != "" && len(requestID) <= 128 {
		return requestID
	}
	return uuid.NewString()
}

func clientIP(r *http.Request, trustedHeaders []string) string {
	for _, header := range trustedHeaders {
		value := strings.TrimSpace(r.Header.Get(header))
		if value == "" {
			continue
		}
		parts := strings.Split(value, ",")
		if len(parts) > 0 && strings.TrimSpace(parts[0]) != "" {
			return strings.TrimSpace(parts[0])
		}
	}

	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}
