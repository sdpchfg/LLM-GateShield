package gateway

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/llm-gateshield/llm-gateshield/internal/audit"
	"github.com/llm-gateshield/llm-gateshield/internal/config"
)

var errCircuitOpen = errors.New("circuit breaker open")

type circuitState struct {
	mu               sync.Mutex
	consecutiveFails int
	openUntil        time.Time
	halfOpenInFlight int
}

func (g *Gateway) doUpstreamWithResilience(ctx context.Context, route config.RouteConfig, model string, payload []byte, requestID string) (*http.Response, error) {
	breaker := g.breakerFor(route.Name)
	if !breaker.allow(route.CircuitBreaker, time.Now()) {
		return nil, errCircuitOpen
	}

	attempts := route.Retry.MaxAttempts
	if attempts <= 0 {
		attempts = 1
	}

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		resp, err := g.doUpstreamOnce(ctx, route, payload, requestID)
		if err == nil {
			if resp.StatusCode >= 500 && attempt < attempts && route.Retry.RetryOn5xx {
				g.metrics.UpstreamRetries.WithLabelValues(route.Provider, model, route.Name, "5xx").Inc()
				_ = resp.Body.Close()
				sleepBackoff(ctx, route.Retry.Backoff)
				lastErr = errors.New("upstream 5xx")
				continue
			}
			if resp.StatusCode >= 500 {
				breaker.recordFailure(route.CircuitBreaker, time.Now())
			} else {
				breaker.recordSuccess()
			}
			return resp, nil
		}

		lastErr = err
		if !shouldRetry(err, route.Retry) || attempt >= attempts {
			breaker.recordFailure(route.CircuitBreaker, time.Now())
			return nil, err
		}

		g.metrics.UpstreamRetries.WithLabelValues(route.Provider, model, route.Name, retryReason(err)).Inc()
		sleepBackoff(ctx, route.Retry.Backoff)
	}

	breaker.recordFailure(route.CircuitBreaker, time.Now())
	return nil, lastErr
}

func (g *Gateway) doUpstreamOnce(ctx context.Context, route config.RouteConfig, payload []byte, requestID string) (*http.Response, error) {
	chatPath := route.ChatPath
	if chatPath == "" {
		chatPath = "/v1/chat/completions"
	}
	if !strings.HasPrefix(chatPath, "/") {
		chatPath = "/" + chatPath
	}

	upstreamURL, err := url.Parse(strings.TrimRight(route.BaseURL, "/") + chatPath)
	if err != nil {
		return nil, err
	}

	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Authorization", "Bearer "+route.APIKey)
	if requestID != "" {
		upstreamReq.Header.Set("X-Request-ID", requestID)
	}

	return g.httpClient.Do(upstreamReq)
}

func (g *Gateway) breakerFor(routeName string) *circuitState {
	g.mu.Lock()
	defer g.mu.Unlock()
	state, ok := g.breakers[routeName]
	if !ok {
		state = &circuitState{}
		g.breakers[routeName] = state
	}
	return state
}

func (s *circuitState) allow(cfg config.CircuitBreakerConfig, now time.Time) bool {
	if !cfg.Enabled {
		return true
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.openUntil.IsZero() {
		return true
	}
	if now.Before(s.openUntil) {
		return false
	}
	if s.halfOpenInFlight >= cfg.HalfOpenMaxRequests {
		return false
	}
	s.halfOpenInFlight++
	return true
}

func (s *circuitState) recordSuccess() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consecutiveFails = 0
	s.openUntil = time.Time{}
	s.halfOpenInFlight = 0
}

func (s *circuitState) recordFailure(cfg config.CircuitBreakerConfig, now time.Time) {
	if !cfg.Enabled {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.halfOpenInFlight > 0 {
		s.halfOpenInFlight--
	}
	s.consecutiveFails++
	if s.consecutiveFails >= cfg.FailureThreshold {
		s.openUntil = now.Add(cfg.OpenInterval)
		s.halfOpenInFlight = 0
	}
}

func shouldRetry(err error, cfg config.RetryConfig) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if !cfg.RetryOnTimeout {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func retryReason(err error) string {
	if err == nil {
		return "unknown"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	return "request_error"
}

func sleepBackoff(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (g *Gateway) writeConfigAudit(decision string, currentVersion string, previousVersion string) {
	event := audit.Event{
		Timestamp:      time.Now().UTC(),
		RequestID:      decision + "-" + time.Now().UTC().Format("20060102150405"),
		ClientID:       "__system__",
		Provider:       "__system__",
		Model:          currentVersion,
		Route:          "__config__",
		RequestMethod:  "SYSTEM",
		RequestPath:    "/internal/config",
		Decision:       decision,
		StatusCode:     http.StatusOK,
		MatchedPolicies: []string{previousVersion},
	}
	_ = g.auditSink.Write(context.Background(), event)
}

func versionOf(state *runtimeState) string {
	if state == nil {
		return ""
	}
	return state.version
}
