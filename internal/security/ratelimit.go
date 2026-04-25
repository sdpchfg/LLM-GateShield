package security

import (
	"sync"
	"time"

	"github.com/llm-gateshield/llm-gateshield/internal/config"
)

type Limiter struct {
	mu       sync.Mutex
	clients  map[string]*clientLimiter
	defaults map[string]config.RateLimitConfig
}

type clientLimiter struct {
	windowStart time.Time
	count       int
	limit       config.RateLimitConfig
}

func NewLimiter(clients []config.ClientConfig) *Limiter {
	defaults := make(map[string]config.RateLimitConfig, len(clients))
	for _, client := range clients {
		defaults[client.ID] = client.RateLimit
	}
	return &Limiter{
		clients:  make(map[string]*clientLimiter, len(clients)),
		defaults: defaults,
	}
}

func (l *Limiter) Allow(clientID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	cfg, ok := l.defaults[clientID]
	if !ok {
		return false
	}

	lim, ok := l.clients[clientID]
	if !ok {
		l.clients[clientID] = &clientLimiter{
			windowStart: now,
			count:       1,
			limit:       cfg,
		}
		return true
	}

	if now.Sub(lim.windowStart) >= time.Minute {
		lim.windowStart = now
		lim.count = 1
		return true
	}

	if lim.count >= cfg.RequestsPerMinute+cfg.Burst {
		return false
	}

	lim.count++
	return true
}
