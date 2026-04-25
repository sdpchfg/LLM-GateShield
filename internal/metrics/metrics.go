package metrics

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Registry struct {
	registry             *prometheus.Registry
	RequestsTotal        *prometheus.CounterVec
	Inflight             *prometheus.GaugeVec
	RequestLatency       *prometheus.HistogramVec
	UpstreamLatency      *prometheus.HistogramVec
	TTFT                 *prometheus.HistogramVec
	ITL                  *prometheus.HistogramVec
	TPOT                 *prometheus.HistogramVec
	InputTokensTotal     *prometheus.CounterVec
	OutputTokensTotal    *prometheus.CounterVec
	TotalTokensTotal     *prometheus.CounterVec
	OutputTokensPerSec   *prometheus.HistogramVec
	TotalTokensPerSec    *prometheus.HistogramVec
	AuthFailures         *prometheus.CounterVec
	RateLimitRejections  *prometheus.CounterVec
	PolicyHits           *prometheus.CounterVec
	RequestsBlocked      *prometheus.CounterVec
	RedactionsTotal      *prometheus.CounterVec
	UpstreamErrors       *prometheus.CounterVec
	UpstreamRetries      *prometheus.CounterVec
	CircuitOpenRejects   *prometheus.CounterVec
	PolicyEvaluationTime *prometheus.HistogramVec
	RedactionTime        *prometheus.HistogramVec
}

func New() *Registry {
	r := &Registry{
		registry: prometheus.NewRegistry(),
		RequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_requests_total",
			Help: "Total accepted LLM requests",
		}, []string{"client_id", "provider", "model", "route", "stream", "status"}),
		Inflight: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "llm_inflight_requests",
			Help: "Current inflight requests",
		}, []string{"client_id", "provider", "model", "route"}),
		RequestLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_request_latency_seconds",
			Help:    "Total request latency",
			Buckets: prometheus.DefBuckets,
		}, []string{"client_id", "provider", "model", "route", "stream", "status"}),
		UpstreamLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_upstream_latency_seconds",
			Help:    "Upstream request latency",
			Buckets: prometheus.DefBuckets,
		}, []string{"provider", "model", "route", "stream", "status"}),
		TTFT: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_ttft_seconds",
			Help:    "Time to first token or first bytes",
			Buckets: prometheus.DefBuckets,
		}, []string{"provider", "model", "route"}),
		ITL: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_itl_seconds",
			Help:    "Average inter-token latency",
			Buckets: prometheus.DefBuckets,
		}, []string{"provider", "model", "route"}),
		TPOT: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_tpot_seconds",
			Help:    "Time per output token",
			Buckets: prometheus.DefBuckets,
		}, []string{"provider", "model", "route"}),
		InputTokensTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_input_tokens_total",
			Help: "Total input tokens",
		}, []string{"client_id", "provider", "model", "route"}),
		OutputTokensTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_output_tokens_total",
			Help: "Total output tokens",
		}, []string{"client_id", "provider", "model", "route"}),
		TotalTokensTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_total_tokens_total",
			Help: "Total tokens",
		}, []string{"client_id", "provider", "model", "route"}),
		OutputTokensPerSec: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_output_tokens_per_second",
			Help:    "Output tokens per second",
			Buckets: prometheus.DefBuckets,
		}, []string{"provider", "model", "route"}),
		TotalTokensPerSec: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_total_tokens_per_second",
			Help:    "Total tokens per second",
			Buckets: prometheus.DefBuckets,
		}, []string{"provider", "model", "route"}),
		AuthFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_auth_failures_total",
			Help: "Authentication failures",
		}, []string{"reason"}),
		RateLimitRejections: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_rate_limit_rejections_total",
			Help: "Rate limit rejections",
		}, []string{"client_id", "route"}),
		PolicyHits: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_policy_hits_total",
			Help: "Policy hits",
		}, []string{"stage", "policy_name", "action"}),
		RequestsBlocked: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_requests_blocked_total",
			Help: "Blocked requests or responses",
		}, []string{"stage", "policy_name"}),
		RedactionsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_redactions_total",
			Help: "Redaction count",
		}, []string{"stage", "rule_name"}),
		UpstreamErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_upstream_errors_total",
			Help: "Upstream errors",
		}, []string{"provider", "model", "error_type", "status"}),
		UpstreamRetries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_upstream_retries_total",
			Help: "Upstream retry attempts",
		}, []string{"provider", "model", "route", "reason"}),
		CircuitOpenRejects: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "llm_circuit_open_rejections_total",
			Help: "Requests rejected because circuit breaker is open",
		}, []string{"provider", "model", "route"}),
		PolicyEvaluationTime: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_policy_eval_seconds",
			Help:    "Policy evaluation duration",
			Buckets: prometheus.DefBuckets,
		}, []string{"stage", "action"}),
		RedactionTime: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "llm_redaction_seconds",
			Help:    "Redaction duration",
			Buckets: prometheus.DefBuckets,
		}, []string{"stage"}),
	}

	r.registry.MustRegister(
		r.RequestsTotal,
		r.Inflight,
		r.RequestLatency,
		r.UpstreamLatency,
		r.TTFT,
		r.ITL,
		r.TPOT,
		r.InputTokensTotal,
		r.OutputTokensTotal,
		r.TotalTokensTotal,
		r.OutputTokensPerSec,
		r.TotalTokensPerSec,
		r.AuthFailures,
		r.RateLimitRejections,
		r.PolicyHits,
		r.RequestsBlocked,
		r.RedactionsTotal,
		r.UpstreamErrors,
		r.UpstreamRetries,
		r.CircuitOpenRejects,
		r.PolicyEvaluationTime,
		r.RedactionTime,
	)

	return r
}

func (r *Registry) Handler() http.Handler {
	return promhttp.HandlerFor(r.registry, promhttp.HandlerOpts{})
}
