package gateway

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/llm-gateshield/llm-gateshield/internal/audit"
)

type auditListResponse struct {
	Items []audit.Event `json:"items"`
	Count int           `json:"count"`
	Limit int           `json:"limit"`
	Offset int          `json:"offset"`
}

func (g *Gateway) HandleAuditEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	state := g.snapshot()
	client, ok := state.authenticator.Authenticate(r.Header.Get("Authorization"))
	if !ok {
		g.metrics.AuthFailures.WithLabelValues("invalid_api_key").Inc()
		writeJSONError(w, http.StatusUnauthorized, "invalid_api_key", "authentication failed")
		return
	}
	if !client.IsAdmin {
		writeJSONError(w, http.StatusForbidden, "forbidden", "admin permission required")
		return
	}

	filter, err := parseAuditFilter(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	events, err := g.auditSink.Query(r.Context(), filter)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to query audit events")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(auditListResponse{
		Items: events,
		Count: len(events),
		Limit: filter.Limit,
		Offset: filter.Offset,
	})
}

func (g *Gateway) HandleAuditEventsExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	state := g.snapshot()
	client, ok := state.authenticator.Authenticate(r.Header.Get("Authorization"))
	if !ok {
		g.metrics.AuthFailures.WithLabelValues("invalid_api_key").Inc()
		writeJSONError(w, http.StatusUnauthorized, "invalid_api_key", "authentication failed")
		return
	}
	if !client.IsAdmin {
		writeJSONError(w, http.StatusForbidden, "forbidden", "admin permission required")
		return
	}

	filter, err := parseAuditFilter(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	events, err := g.auditSink.Query(r.Context(), filter)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal_error", "failed to query audit events")
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="audit-events.csv"`)
	writer := csv.NewWriter(w)
	defer writer.Flush()

	_ = writer.Write([]string{
		"timestamp", "request_id", "client_id", "provider", "model", "route",
		"decision", "status_code", "upstream_status", "stream", "latency_ms",
		"upstream_latency_ms", "ttft_ms", "avg_itl_ms", "tpot_ms",
		"input_tokens", "output_tokens", "total_tokens", "error_type",
	})

	for _, event := range events {
		_ = writer.Write([]string{
			event.Timestamp.Format(time.RFC3339),
			event.RequestID,
			event.ClientID,
			event.Provider,
			event.Model,
			event.Route,
			event.Decision,
			strconv.Itoa(event.StatusCode),
			strconv.Itoa(event.UpstreamStatus),
			strconv.FormatBool(event.Stream),
			strconv.FormatInt(event.Latency.Milliseconds(), 10),
			strconv.FormatInt(event.UpstreamLatency.Milliseconds(), 10),
			strconv.FormatInt(event.TTFT.Milliseconds(), 10),
			strconv.FormatInt(event.AverageITL.Milliseconds(), 10),
			strconv.FormatInt(event.TPOT.Milliseconds(), 10),
			strconv.Itoa(event.InputTokens),
			strconv.Itoa(event.OutputTokens),
			strconv.Itoa(event.TotalTokens),
			event.ErrorType,
		})
	}
}

type configVersionResponse struct {
	CurrentVersion  string `json:"current_version"`
	PreviousVersion string `json:"previous_version"`
}

func (g *Gateway) HandleConfigVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	state := g.snapshot()
	client, ok := state.authenticator.Authenticate(r.Header.Get("Authorization"))
	if !ok {
		g.metrics.AuthFailures.WithLabelValues("invalid_api_key").Inc()
		writeJSONError(w, http.StatusUnauthorized, "invalid_api_key", "authentication failed")
		return
	}
	if !client.IsAdmin {
		writeJSONError(w, http.StatusForbidden, "forbidden", "admin permission required")
		return
	}

	current, previous := g.versions()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(configVersionResponse{
		CurrentVersion: current,
		PreviousVersion: previous,
	})
}

func (g *Gateway) HandleConfigRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	state := g.snapshot()
	client, ok := state.authenticator.Authenticate(r.Header.Get("Authorization"))
	if !ok {
		g.metrics.AuthFailures.WithLabelValues("invalid_api_key").Inc()
		writeJSONError(w, http.StatusUnauthorized, "invalid_api_key", "authentication failed")
		return
	}
	if !client.IsAdmin {
		writeJSONError(w, http.StatusForbidden, "forbidden", "admin permission required")
		return
	}

	if !g.Rollback() {
		writeJSONError(w, http.StatusConflict, "no_previous_version", "no previous configuration available")
		return
	}

	current, previous := g.versions()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(configVersionResponse{
		CurrentVersion: current,
		PreviousVersion: previous,
	})
}

func parseAuditFilter(r *http.Request) (audit.Filter, error) {
	query := r.URL.Query()
	filter := audit.Filter{
		ClientID:  query.Get("client_id"),
		RequestID: query.Get("request_id"),
		Provider:  query.Get("provider"),
		Model:     query.Get("model"),
		Route:     query.Get("route"),
		Decision:  query.Get("decision"),
	}

	if rawLimit := query.Get("limit"); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil {
			return audit.Filter{}, err
		}
		filter.Limit = limit
	}
	if rawOffset := query.Get("offset"); rawOffset != "" {
		offset, err := strconv.Atoi(rawOffset)
		if err != nil {
			return audit.Filter{}, err
		}
		filter.Offset = offset
	}

	if rawFrom := query.Get("from"); rawFrom != "" {
		from, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			return audit.Filter{}, err
		}
		filter.From = from
	}

	if rawTo := query.Get("to"); rawTo != "" {
		to, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			return audit.Filter{}, err
		}
		filter.To = to
	}

	return filter, nil
}
