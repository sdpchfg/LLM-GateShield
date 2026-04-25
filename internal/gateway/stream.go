package gateway

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/llm-gateshield/llm-gateshield/internal/audit"
	"github.com/llm-gateshield/llm-gateshield/internal/config"
	"github.com/llm-gateshield/llm-gateshield/internal/policy"
)

const (
	streamFlushThreshold  = 128
	streamInspectTailSize = 256
)

func (g *Gateway) handleStream(
	w http.ResponseWriter,
	r *http.Request,
	state *runtimeState,
	baseEvent audit.Event,
	requestID string,
	route config.RouteConfig,
	model string,
	upstreamResp *http.Response,
	start time.Time,
	upstreamLatency time.Duration,
	inputMatches []policy.Match,
	inputRedactions []string,
	streamLabel string,
) {
	if upstreamResp.StatusCode >= 400 {
		body, _ := io.ReadAll(upstreamResp.Body)
		g.metrics.UpstreamErrors.WithLabelValues(route.Provider, model, "upstream_status", fmt.Sprintf("%d", upstreamResp.StatusCode)).Inc()
		writeSanitizedUpstreamError(w, upstreamResp.StatusCode, body)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "streaming is not supported by the response writer")
		return
	}

	scanner := bufio.NewScanner(upstreamResp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var stats streamStats
	var pending strings.Builder
	var emittedTail string
	var allOutputMatches []policy.Match
	var allOutputRedactions []string
	var headersWritten bool

	writeHeaders := func() {
		if headersWritten {
			return
		}
		copyHeaders(w.Header(), upstreamResp.Header)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(upstreamResp.StatusCode)
		headersWritten = true
	}

	writeChunk := func(content string, finishReason string) error {
		writeHeaders()
		if content != "" {
			if _, err := io.WriteString(w, buildStreamContentChunk(model, content)); err != nil {
				return err
			}
			flusher.Flush()
		}
		if finishReason != "" {
			if _, err := io.WriteString(w, buildStreamFinishChunk(model, finishReason)); err != nil {
				return err
			}
			flusher.Flush()
		}
		return nil
	}

	flushPending := func(final bool, finishReason string) (bool, error) {
		if pending.Len() == 0 && !final {
			return false, nil
		}

		pendingText := pending.String()
		inspectText := emittedTail + pendingText

		policyStart := time.Now()
		outputMatches := state.policies.Evaluate(policy.StageOutput, policy.Context{
			ClientID: baseEvent.ClientID,
			Model:    model,
		}, inspectText)
		g.metrics.PolicyEvaluationTime.WithLabelValues("output", summarizeAction(outputMatches)).Observe(time.Since(policyStart).Seconds())

		for _, match := range outputMatches {
			g.metrics.PolicyHits.WithLabelValues("output", match.PolicyName, match.Action).Inc()
			if match.Action == "block" {
				g.metrics.RequestsBlocked.WithLabelValues("output", match.PolicyName).Inc()
				event := baseEvent
				event.RequestID = requestID
				event.Decision = "blocked_output"
				event.StatusCode = http.StatusForbidden
				event.UpstreamStatus = upstreamResp.StatusCode
				event.Latency = time.Since(start)
				event.UpstreamLatency = upstreamLatency
				event.TTFT = stats.ttft(start)
				event.AverageITL = stats.averageITL()
				event.TPOT = durationPerToken(stats.generationDuration(), stats.usage.CompletionTokens)
				event.InputTokens = stats.usage.PromptTokens
				event.OutputTokens = stats.usage.CompletionTokens
				event.TotalTokens = stats.usage.TotalTokens
				event.MatchedPolicies = append(flattenMatches(inputMatches), flattenMatches(outputMatches)...)
				event.AppliedRedaction = append(inputRedactions, allOutputRedactions...)
				g.writeAudit(r.Context(), event)

				if !headersWritten {
					writeJSONError(w, http.StatusForbidden, "blocked_by_policy", match.Message)
				} else {
					_ = writeChunk("", "stop")
				}
				return true, nil
			}
		}
		allOutputMatches = append(allOutputMatches, outputMatches...)

		redactionStart := time.Now()
		redactedOutput, outputRedactions := state.redactor.ApplyOutput(pendingText)
		g.metrics.RedactionTime.WithLabelValues("output").Observe(time.Since(redactionStart).Seconds())
		for _, name := range outputRedactions {
			g.metrics.RedactionsTotal.WithLabelValues("output", name).Inc()
		}
		allOutputRedactions = append(allOutputRedactions, outputRedactions...)

		if redactedOutput != "" || final {
			if err := writeChunk(redactedOutput, finishReason); err != nil {
				return false, err
			}
		}

		emittedTail = trailingWindow(inspectText, streamInspectTailSize)
		pending.Reset()
		return false, nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}

		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			break
		}

		now := time.Now()
		if stats.firstChunkAt.IsZero() {
			stats.firstChunkAt = now
		}
		if !stats.lastChunkAt.IsZero() {
			stats.intervals = append(stats.intervals, now.Sub(stats.lastChunkAt))
		}
		stats.lastChunkAt = now
		stats.chunkCount++

		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}

		var textPart string
		var finishReason string
		for _, choice := range chunk.Choices {
			textPart += choice.Delta.Content
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
		}
		if chunk.Usage != nil {
			stats.usage = *chunk.Usage
		}
		if textPart != "" {
			pending.WriteString(textPart)
		}

		shouldFlush := finishReason != "" || pending.Len() >= streamFlushThreshold || strings.ContainsAny(textPart, "\n.!?,;:")
		if !shouldFlush {
			continue
		}

		blocked, err := flushPending(finishReason != "", finishReason)
		if err != nil {
			return
		}
		if blocked {
			return
		}
	}

	if err := scanner.Err(); err != nil {
		if !headersWritten {
			writeJSONError(w, http.StatusBadGateway, "upstream_error", "failed to read upstream stream")
		}
		return
	}

	if pending.Len() > 0 {
		blocked, err := flushPending(true, "stop")
		if err != nil || blocked {
			return
		}
	} else if headersWritten {
		_, _ = io.WriteString(w, buildStreamFinishChunk(model, "stop"))
		flusher.Flush()
	}

	totalLatency := time.Since(start)
	statusLabel := fmt.Sprintf("%d", upstreamResp.StatusCode)
	g.metrics.RequestsTotal.WithLabelValues(baseEvent.ClientID, route.Provider, model, route.Name, streamLabel, statusLabel).Inc()
	g.metrics.RequestLatency.WithLabelValues(baseEvent.ClientID, route.Provider, model, route.Name, streamLabel, statusLabel).Observe(totalLatency.Seconds())
	g.metrics.UpstreamLatency.WithLabelValues(route.Provider, model, route.Name, streamLabel, statusLabel).Observe(upstreamLatency.Seconds())
	if !stats.firstChunkAt.IsZero() {
		g.metrics.TTFT.WithLabelValues(route.Provider, model, route.Name).Observe(stats.ttft(start).Seconds())
	}
	if stats.chunkCount > 1 {
		g.metrics.ITL.WithLabelValues(route.Provider, model, route.Name).Observe(stats.averageITL().Seconds())
	}
	if stats.usage.PromptTokens > 0 {
		g.metrics.InputTokensTotal.WithLabelValues(baseEvent.ClientID, route.Provider, model, route.Name).Add(float64(stats.usage.PromptTokens))
	}
	if stats.usage.CompletionTokens > 0 {
		g.metrics.OutputTokensTotal.WithLabelValues(baseEvent.ClientID, route.Provider, model, route.Name).Add(float64(stats.usage.CompletionTokens))
		g.metrics.TPOT.WithLabelValues(route.Provider, model, route.Name).Observe(durationPerToken(stats.generationDuration(), stats.usage.CompletionTokens).Seconds())
		if stats.generationDuration() > 0 {
			g.metrics.OutputTokensPerSec.WithLabelValues(route.Provider, model, route.Name).Observe(float64(stats.usage.CompletionTokens) / stats.generationDuration().Seconds())
		}
	}
	if stats.usage.TotalTokens > 0 {
		g.metrics.TotalTokensTotal.WithLabelValues(baseEvent.ClientID, route.Provider, model, route.Name).Add(float64(stats.usage.TotalTokens))
		if totalLatency > 0 {
			g.metrics.TotalTokensPerSec.WithLabelValues(route.Provider, model, route.Name).Observe(float64(stats.usage.TotalTokens) / totalLatency.Seconds())
		}
	}

	event := baseEvent
	event.RequestID = requestID
	event.Decision = "allowed"
	event.StatusCode = upstreamResp.StatusCode
	event.UpstreamStatus = upstreamResp.StatusCode
	event.Latency = totalLatency
	event.UpstreamLatency = upstreamLatency
	event.TTFT = stats.ttft(start)
	event.AverageITL = stats.averageITL()
	event.TPOT = durationPerToken(stats.generationDuration(), stats.usage.CompletionTokens)
	event.InputTokens = stats.usage.PromptTokens
	event.OutputTokens = stats.usage.CompletionTokens
	event.TotalTokens = stats.usage.TotalTokens
	event.MatchedPolicies = append(flattenMatches(inputMatches), flattenMatches(allOutputMatches)...)
	event.AppliedRedaction = append(inputRedactions, allOutputRedactions...)
	g.writeAudit(r.Context(), event)
}

func copyHeaders(dst, src http.Header) {
	for key, values := range src {
		if strings.EqualFold(key, "Content-Length") || strings.EqualFold(key, "X-Request-ID") {
			continue
		}
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func writeSanitizedUpstreamError(w http.ResponseWriter, status int, body []byte) {
	_ = body
	writeJSONError(w, status, "upstream_error", "upstream provider returned an error")
}

func writeJSONError(w http.ResponseWriter, status int, code string, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, fmt.Sprintf(`{"error":{"code":"%s","message":"%s"}}`, code, escapeJSONString(message)))
}

func escapeJSONString(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return replacer.Replace(s)
}

type streamStats struct {
	firstChunkAt time.Time
	lastChunkAt  time.Time
	chunkCount   int
	intervals    []time.Duration
	usage        Usage
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage,omitempty"`
}

func (s streamStats) ttft(start time.Time) time.Duration {
	if s.firstChunkAt.IsZero() {
		return 0
	}
	return s.firstChunkAt.Sub(start)
}

func (s streamStats) averageITL() time.Duration {
	if len(s.intervals) == 0 {
		return 0
	}
	var total time.Duration
	for _, interval := range s.intervals {
		total += interval
	}
	return total / time.Duration(len(s.intervals))
}

func (s streamStats) generationDuration() time.Duration {
	if s.firstChunkAt.IsZero() || s.lastChunkAt.IsZero() {
		return 0
	}
	return s.lastChunkAt.Sub(s.firstChunkAt)
}

func buildStreamContentChunk(model, content string) string {
	created := time.Now().Unix()
	return fmt.Sprintf(
		`data: {"id":"gateshield-stream","object":"chat.completion.chunk","created":%d,"model":"%s","choices":[{"index":0,"delta":{"content":"%s"},"finish_reason":null}]}`+"\n\n",
		created,
		escapeJSONString(model),
		escapeJSONString(content),
	)
}

func buildStreamFinishChunk(model, finishReason string) string {
	created := time.Now().Unix()
	return fmt.Sprintf(
		`data: {"id":"gateshield-stream","object":"chat.completion.chunk","created":%d,"model":"%s","choices":[{"index":0,"delta":{},"finish_reason":"%s"}]}`+"\n\ndata: [DONE]\n\n",
		created,
		escapeJSONString(model),
		escapeJSONString(finishReason),
	)
}

func trailingWindow(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[len(runes)-max:])
}
