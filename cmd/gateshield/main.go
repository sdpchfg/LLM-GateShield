package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/llm-gateshield/llm-gateshield/internal/audit"
	"github.com/llm-gateshield/llm-gateshield/internal/config"
	"github.com/llm-gateshield/llm-gateshield/internal/gateway"
	"github.com/llm-gateshield/llm-gateshield/internal/metrics"
	"github.com/llm-gateshield/llm-gateshield/internal/server"
)

func main() {
	cfgPath := os.Getenv("GATESHIELD_CONFIG")
	if cfgPath == "" {
		cfgPath = "configs/config.example.yaml"
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	metricsRegistry := metrics.New()
	auditSink, err := audit.NewSink(cfg.Audit)
	if err != nil {
		log.Fatalf("init audit sink: %v", err)
	}
	defer func() {
		if err := auditSink.Close(); err != nil {
			log.Printf("close audit sink: %v", err)
		}
	}()

	gw, err := gateway.New(cfg, metricsRegistry, auditSink)
	if err != nil {
		log.Fatalf("build gateway: %v", err)
	}

	srv := server.New(cfg, gw, metricsRegistry.Handler())
	watchCtx, watchCancel := context.WithCancel(context.Background())
	defer watchCancel()

	if cfg.Reload.Enabled {
		go watchConfig(watchCtx, cfgPath, cfg.Reload.Interval, gw)
	}

	go func() {
		log.Printf("listening on %s", cfg.Server.ListenAddress)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	watchCancel()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}

func watchConfig(ctx context.Context, path string, interval time.Duration, gw *gateway.Gateway) {
	watcher := config.NewWatcher(path, interval)
	err := watcher.Watch(ctx, func(cfg *config.Config) error {
		if err := gw.Reload(cfg); err != nil {
			log.Printf("hot reload failed: %v", err)
			return err
		}
		log.Printf("configuration reloaded")
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("config watcher exited: %v", err)
	}
}
