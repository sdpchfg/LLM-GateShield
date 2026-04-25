package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	_ "github.com/lib/pq"

	"github.com/llm-gateshield/llm-gateshield/internal/config"
)

type Event struct {
	Timestamp        time.Time     `json:"timestamp"`
	RequestID        string        `json:"request_id"`
	ClientID         string        `json:"client_id"`
	Provider         string        `json:"provider"`
	Model            string        `json:"model"`
	Route            string        `json:"route"`
	RequestMethod    string        `json:"request_method"`
	RequestPath      string        `json:"request_path"`
	SourceIP         string        `json:"source_ip"`
	Stream           bool          `json:"stream"`
	Decision         string        `json:"decision"`
	StatusCode       int           `json:"status_code"`
	UpstreamStatus   int           `json:"upstream_status"`
	Latency          time.Duration `json:"latency"`
	UpstreamLatency  time.Duration `json:"upstream_latency"`
	TTFT             time.Duration `json:"ttft"`
	AverageITL       time.Duration `json:"average_itl"`
	TPOT             time.Duration `json:"tpot"`
	InputTokens      int           `json:"input_tokens"`
	OutputTokens     int           `json:"output_tokens"`
	TotalTokens      int           `json:"total_tokens"`
	MatchedPolicies  []string      `json:"matched_policies"`
	AppliedRedaction []string      `json:"applied_redaction"`
	ErrorType        string        `json:"error_type"`
}

type Filter struct {
	ClientID  string
	RequestID string
	Provider  string
	Model     string
	Route     string
	Decision  string
	From      time.Time
	To        time.Time
	Limit     int
	Offset    int
}

type Sink interface {
	Write(context.Context, Event) error
	Query(context.Context, Filter) ([]Event, error)
	Close() error
}

func NewSink(cfg config.AuditConfig) (Sink, error) {
	switch cfg.Backend {
	case "", "memory":
		return NewMemorySink(), nil
	case "postgres":
		return NewPostgresSink(cfg.Postgres)
	default:
		return nil, fmt.Errorf("unsupported audit backend: %s", cfg.Backend)
	}
}

type MemorySink struct {
	mu     sync.Mutex
	events []Event
}

func NewMemorySink() *MemorySink {
	return &MemorySink{}
}

func (m *MemorySink) Write(_ context.Context, event Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	m.events = append(m.events, event)
	return nil
}

func (m *MemorySink) Query(_ context.Context, filter Filter) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	limit := normalizedLimit(filter.Limit)
	offset := normalizedOffset(filter.Offset)
	results := make([]Event, 0, limit)
	skipped := 0
	for i := len(m.events) - 1; i >= 0; i-- {
		event := m.events[i]
		if !matchesFilter(event, filter) {
			continue
		}
		if skipped < offset {
			skipped++
			continue
		}
		results = append(results, event)
		if len(results) >= limit {
			break
		}
	}
	return results, nil
}

func (m *MemorySink) Close() error {
	return nil
}

type PostgresSink struct {
	db        *sql.DB
	tableName string
}

func NewPostgresSink(cfg config.AuditPostgresConfig) (*PostgresSink, error) {
	db, err := sql.Open("postgres", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}

	timeout := cfg.ConnectTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	sink := &PostgresSink{
		db:        db,
		tableName: cfg.TableName,
	}

	if cfg.AutoCreateTable {
		if err := sink.ensureTable(ctx); err != nil {
			_ = db.Close()
			return nil, err
		}
	}

	return sink, nil
}

func (s *PostgresSink) Write(ctx context.Context, event Event) error {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}

	matchedPolicies, err := json.Marshal(event.MatchedPolicies)
	if err != nil {
		return fmt.Errorf("marshal matched policies: %w", err)
	}
	redactions, err := json.Marshal(event.AppliedRedaction)
	if err != nil {
		return fmt.Errorf("marshal redactions: %w", err)
	}

	query := fmt.Sprintf(`
INSERT INTO %s (
	ts, request_id, client_id, provider, model, route,
	request_method, request_path, source_ip, stream, decision,
	status_code, upstream_status_code, latency_ms, upstream_latency_ms,
	ttft_ms, avg_itl_ms, tpot_ms, input_tokens, output_tokens,
	total_tokens, matched_policies, redactions, error_type
) VALUES (
	$1, $2, $3, $4, $5, $6,
	$7, $8, $9, $10, $11,
	$12, $13, $14, $15,
	$16, $17, $18, $19, $20,
	$21, $22::jsonb, $23::jsonb, $24
)`, s.tableName)

	_, err = s.db.ExecContext(
		ctx,
		query,
		event.Timestamp,
		event.RequestID,
		event.ClientID,
		event.Provider,
		event.Model,
		event.Route,
		event.RequestMethod,
		event.RequestPath,
		event.SourceIP,
		event.Stream,
		event.Decision,
		event.StatusCode,
		event.UpstreamStatus,
		milliseconds(event.Latency),
		milliseconds(event.UpstreamLatency),
		milliseconds(event.TTFT),
		milliseconds(event.AverageITL),
		milliseconds(event.TPOT),
		event.InputTokens,
		event.OutputTokens,
		event.TotalTokens,
		string(matchedPolicies),
		string(redactions),
		event.ErrorType,
	)
	if err != nil {
		return fmt.Errorf("insert audit event: %w", err)
	}

	return nil
}

func (s *PostgresSink) Query(ctx context.Context, filter Filter) ([]Event, error) {
	limit := normalizedLimit(filter.Limit)
	offset := normalizedOffset(filter.Offset)
	args := make([]interface{}, 0, 8)
	conditions := make([]string, 0, 8)

	addString := func(column string, value string) {
		if value == "" {
			return
		}
		args = append(args, value)
		conditions = append(conditions, fmt.Sprintf("%s = $%d", column, len(args)))
	}

	addString("client_id", filter.ClientID)
	addString("request_id", filter.RequestID)
	addString("provider", filter.Provider)
	addString("model", filter.Model)
	addString("route", filter.Route)
	addString("decision", filter.Decision)

	if !filter.From.IsZero() {
		args = append(args, filter.From.UTC())
		conditions = append(conditions, fmt.Sprintf("ts >= $%d", len(args)))
	}
	if !filter.To.IsZero() {
		args = append(args, filter.To.UTC())
		conditions = append(conditions, fmt.Sprintf("ts <= $%d", len(args)))
	}

	query := fmt.Sprintf(`
SELECT
	ts, request_id, client_id, provider, model, route,
	request_method, request_path, source_ip, stream, decision,
	status_code, upstream_status_code, latency_ms, upstream_latency_ms,
	ttft_ms, avg_itl_ms, tpot_ms, input_tokens, output_tokens,
	total_tokens, matched_policies, redactions, error_type
FROM %s`, s.tableName)

	if len(conditions) > 0 {
		query += "\nWHERE " + strings.Join(conditions, " AND ")
	}

	args = append(args, limit, offset)
	query += fmt.Sprintf("\nORDER BY ts DESC\nLIMIT $%d OFFSET $%d", len(args)-1, len(args))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query audit events: %w", err)
	}
	defer rows.Close()

	events := make([]Event, 0, limit)
	for rows.Next() {
		var event Event
		var latencyMS float64
		var upstreamLatencyMS sql.NullFloat64
		var ttftMS sql.NullFloat64
		var avgITLMS sql.NullFloat64
		var tpotMS sql.NullFloat64
		var matchedPoliciesRaw []byte
		var redactionsRaw []byte

		if err := rows.Scan(
			&event.Timestamp,
			&event.RequestID,
			&event.ClientID,
			&event.Provider,
			&event.Model,
			&event.Route,
			&event.RequestMethod,
			&event.RequestPath,
			&event.SourceIP,
			&event.Stream,
			&event.Decision,
			&event.StatusCode,
			&event.UpstreamStatus,
			&latencyMS,
			&upstreamLatencyMS,
			&ttftMS,
			&avgITLMS,
			&tpotMS,
			&event.InputTokens,
			&event.OutputTokens,
			&event.TotalTokens,
			&matchedPoliciesRaw,
			&redactionsRaw,
			&event.ErrorType,
		); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}

		event.Latency = fromMilliseconds(latencyMS)
		if upstreamLatencyMS.Valid {
			event.UpstreamLatency = fromMilliseconds(upstreamLatencyMS.Float64)
		}
		if ttftMS.Valid {
			event.TTFT = fromMilliseconds(ttftMS.Float64)
		}
		if avgITLMS.Valid {
			event.AverageITL = fromMilliseconds(avgITLMS.Float64)
		}
		if tpotMS.Valid {
			event.TPOT = fromMilliseconds(tpotMS.Float64)
		}

		_ = json.Unmarshal(matchedPoliciesRaw, &event.MatchedPolicies)
		_ = json.Unmarshal(redactionsRaw, &event.AppliedRedaction)

		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit events: %w", err)
	}

	return events, nil
}

func (s *PostgresSink) Close() error {
	return s.db.Close()
}

func (s *PostgresSink) ensureTable(ctx context.Context) error {
	query := fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS %s (
	id BIGSERIAL PRIMARY KEY,
	ts TIMESTAMPTZ NOT NULL,
	request_id TEXT NOT NULL,
	client_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	model TEXT NOT NULL,
	route TEXT NOT NULL,
	request_method TEXT NOT NULL,
	request_path TEXT NOT NULL,
	source_ip TEXT,
	stream BOOLEAN NOT NULL,
	decision TEXT NOT NULL,
	status_code INT NOT NULL,
	upstream_status_code INT,
	latency_ms DOUBLE PRECISION NOT NULL,
	upstream_latency_ms DOUBLE PRECISION,
	ttft_ms DOUBLE PRECISION,
	avg_itl_ms DOUBLE PRECISION,
	tpot_ms DOUBLE PRECISION,
	input_tokens BIGINT,
	output_tokens BIGINT,
	total_tokens BIGINT,
	matched_policies JSONB NOT NULL DEFAULT '[]'::jsonb,
	redactions JSONB NOT NULL DEFAULT '[]'::jsonb,
	error_type TEXT,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);`, s.tableName)

	if _, err := s.db.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("ensure audit table: %w", err)
	}
	return nil
}

func normalizedLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func normalizedOffset(offset int) int {
	if offset <= 0 {
		return 0
	}
	return offset
}

func matchesFilter(event Event, filter Filter) bool {
	if filter.ClientID != "" && event.ClientID != filter.ClientID {
		return false
	}
	if filter.RequestID != "" && event.RequestID != filter.RequestID {
		return false
	}
	if filter.Provider != "" && event.Provider != filter.Provider {
		return false
	}
	if filter.Model != "" && event.Model != filter.Model {
		return false
	}
	if filter.Route != "" && event.Route != filter.Route {
		return false
	}
	if filter.Decision != "" && event.Decision != filter.Decision {
		return false
	}
	if !filter.From.IsZero() && event.Timestamp.Before(filter.From) {
		return false
	}
	if !filter.To.IsZero() && event.Timestamp.After(filter.To) {
		return false
	}
	return true
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Milliseconds())
}

func fromMilliseconds(ms float64) time.Duration {
	return time.Duration(ms * float64(time.Millisecond))
}
