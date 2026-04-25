package server

import (
	"context"
	"net"
	"net/http"

	"github.com/llm-gateshield/llm-gateshield/internal/config"
	"github.com/llm-gateshield/llm-gateshield/internal/gateway"
)

func New(cfg *config.Config, gw *gateway.Gateway, metricsHandler http.Handler) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready"))
	})
	mux.Handle("/metrics", metricsHandler)
	mux.HandleFunc("/v1/audit/events", gw.HandleAuditEvents)
	mux.HandleFunc("/v1/audit/events/export", gw.HandleAuditEventsExport)
	mux.HandleFunc("/v1/admin/config/version", gw.HandleConfigVersion)
	mux.HandleFunc("/v1/admin/config/rollback", gw.HandleConfigRollback)
	mux.HandleFunc("/v1/chat/completions", gw.HandleChatCompletions)

	return &http.Server{
		Addr:         cfg.Server.ListenAddress,
		Handler:      mux,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
		BaseContext: func(_ net.Listener) context.Context {
			return context.Background()
		},
	}
}
