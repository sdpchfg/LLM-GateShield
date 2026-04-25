package config

import (
	"context"
	"os"
	"time"
)

type Watcher struct {
	path     string
	interval time.Duration
}

func NewWatcher(path string, interval time.Duration) *Watcher {
	return &Watcher{
		path:     path,
		interval: interval,
	}
}

func (w *Watcher) Watch(ctx context.Context, onChange func(*Config) error) error {
	info, err := os.Stat(w.path)
	if err != nil {
		return err
	}
	lastModTime := info.ModTime()

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			info, err := os.Stat(w.path)
			if err != nil {
				continue
			}
			if !info.ModTime().After(lastModTime) {
				continue
			}

			cfg, err := Load(w.path)
			if err != nil {
				continue
			}
			if err := onChange(cfg); err != nil {
				continue
			}
			lastModTime = info.ModTime()
		}
	}
}
