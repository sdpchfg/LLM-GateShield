package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Version   string         `yaml:"version"`
	Server    ServerConfig   `yaml:"server"`
	Security  SecurityConfig `yaml:"security"`
	Providers ProviderConfig `yaml:"providers"`
	Policies  PoliciesConfig `yaml:"policies"`
	Redaction RedactionSet   `yaml:"redaction"`
	Audit     AuditConfig    `yaml:"audit"`
	Reload    ReloadConfig   `yaml:"reload"`
}

type ServerConfig struct {
	ListenAddress string        `yaml:"listen_address"`
	ReadTimeout   time.Duration `yaml:"read_timeout"`
	WriteTimeout  time.Duration `yaml:"write_timeout"`
	IdleTimeout   time.Duration `yaml:"idle_timeout"`
	MaxBodyBytes  int64         `yaml:"max_body_bytes"`
}

type SecurityConfig struct {
	TrustedProxyHeaders []string       `yaml:"trusted_proxy_headers"`
	Clients             []ClientConfig `yaml:"clients"`
}

type ClientConfig struct {
	ID            string          `yaml:"id"`
	APIKey        string          `yaml:"api_key"`
	IsAdmin       bool            `yaml:"is_admin"`
	AllowedModels []string        `yaml:"allowed_models"`
	RateLimit     RateLimitConfig `yaml:"rate_limit"`
}

type RateLimitConfig struct {
	RequestsPerMinute int `yaml:"requests_per_minute"`
	Burst             int `yaml:"burst"`
}

type ProviderConfig struct {
	DefaultRoute string          `yaml:"default_route"`
	Routes       []RouteConfig   `yaml:"routes"`
}

type RouteConfig struct {
	Name           string               `yaml:"name"`
	Provider       string               `yaml:"provider"`
	BaseURL        string               `yaml:"base_url"`
	ChatPath       string               `yaml:"chat_completions_path"`
	APIKey         string               `yaml:"api_key"`
	ModelMap       map[string]string    `yaml:"model_map"`
	Timeout        time.Duration        `yaml:"timeout"`
	Retry          RetryConfig          `yaml:"retry"`
	CircuitBreaker CircuitBreakerConfig `yaml:"circuit_breaker"`
}

type RetryConfig struct {
	MaxAttempts    int           `yaml:"max_attempts"`
	Backoff        time.Duration `yaml:"backoff"`
	RetryOn5xx     bool          `yaml:"retry_on_5xx"`
	RetryOnTimeout bool          `yaml:"retry_on_timeout"`
}

type CircuitBreakerConfig struct {
	Enabled                 bool          `yaml:"enabled"`
	FailureThreshold        int           `yaml:"failure_threshold"`
	OpenInterval            time.Duration `yaml:"open_interval"`
	HalfOpenMaxRequests     int           `yaml:"half_open_max_requests"`
}

type PoliciesConfig struct {
	Input  []PolicyConfig `yaml:"input"`
	Output []PolicyConfig `yaml:"output"`
}

type PolicyConfig struct {
	Name            string       `yaml:"name"`
	Enabled         bool         `yaml:"enabled"`
	Action          string       `yaml:"action"`
	MatchMode       string       `yaml:"match_mode"`
	Message         string       `yaml:"message"`
	AppliesToModels []string     `yaml:"applies_to_models"`
	AppliesToClients []string    `yaml:"applies_to_clients"`
	Rules           []RuleConfig `yaml:"rules"`
}

type RuleConfig struct {
	Name          string `yaml:"name"`
	Type          string `yaml:"type"`
	Pattern       string `yaml:"pattern"`
	CaseSensitive bool   `yaml:"case_sensitive"`
}

type RedactionSet struct {
	Input  []RedactionRule `yaml:"input"`
	Output []RedactionRule `yaml:"output"`
}

type RedactionRule struct {
	Name        string `yaml:"name"`
	Pattern     string `yaml:"pattern"`
	ReplaceWith string `yaml:"replace_with"`
}

type AuditConfig struct {
	Backend  string              `yaml:"backend"`
	Postgres AuditPostgresConfig `yaml:"postgres"`
}

type AuditPostgresConfig struct {
	DSN             string        `yaml:"dsn"`
	TableName       string        `yaml:"table_name"`
	ConnectTimeout  time.Duration `yaml:"connect_timeout"`
	AutoCreateTable bool          `yaml:"auto_create_table"`
}

type ReloadConfig struct {
	Enabled  bool          `yaml:"enabled"`
	Interval time.Duration `yaml:"interval"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func (c *Config) Validate() error {
	tableNamePattern := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

	if c.Server.ListenAddress == "" {
		return errors.New("server.listen_address is required")
	}
	if c.Server.MaxBodyBytes <= 0 {
		return errors.New("server.max_body_bytes must be > 0")
	}
	if len(c.Security.Clients) == 0 {
		return errors.New("security.clients requires at least one client")
	}
	if c.Providers.DefaultRoute == "" {
		return errors.New("providers.default_route is required")
	}
	if len(c.Providers.Routes) == 0 {
		return errors.New("providers.routes requires at least one route")
	}

	routeNames := make(map[string]struct{}, len(c.Providers.Routes))
	modelNames := make(map[string]struct{})
	for _, route := range c.Providers.Routes {
		if route.Name == "" {
			return errors.New("providers.routes.name is required")
		}
		if route.BaseURL == "" {
			return fmt.Errorf("providers.routes[%s].base_url is required", route.Name)
		}
		if route.Provider == "" {
			return fmt.Errorf("providers.routes[%s].provider is required", route.Name)
		}
		if route.APIKey == "" {
			return fmt.Errorf("providers.routes[%s].api_key is required", route.Name)
		}
		if len(route.ModelMap) == 0 {
			return fmt.Errorf("providers.routes[%s].model_map requires at least one model", route.Name)
		}
		for model := range route.ModelMap {
			modelNames[model] = struct{}{}
		}
		if route.Retry.MaxAttempts < 0 {
			return fmt.Errorf("providers.routes[%s].retry.max_attempts must be >= 0", route.Name)
		}
		if route.Retry.MaxAttempts > 0 && route.Retry.Backoff < 0 {
			return fmt.Errorf("providers.routes[%s].retry.backoff must be >= 0", route.Name)
		}
		if route.CircuitBreaker.Enabled {
			if route.CircuitBreaker.FailureThreshold <= 0 {
				return fmt.Errorf("providers.routes[%s].circuit_breaker.failure_threshold must be > 0", route.Name)
			}
			if route.CircuitBreaker.OpenInterval <= 0 {
				return fmt.Errorf("providers.routes[%s].circuit_breaker.open_interval must be > 0", route.Name)
			}
			if route.CircuitBreaker.HalfOpenMaxRequests <= 0 {
				return fmt.Errorf("providers.routes[%s].circuit_breaker.half_open_max_requests must be > 0", route.Name)
			}
		}
		routeNames[route.Name] = struct{}{}
	}

	if _, ok := routeNames[c.Providers.DefaultRoute]; !ok {
		return fmt.Errorf("providers.default_route %q not found", c.Providers.DefaultRoute)
	}

	clientIDs := make(map[string]struct{}, len(c.Security.Clients))
	for _, client := range c.Security.Clients {
		if client.ID == "" {
			return errors.New("security.clients.id is required")
		}
		if client.APIKey == "" {
			return fmt.Errorf("security.clients[%s].api_key is required", client.ID)
		}
		if client.RateLimit.RequestsPerMinute <= 0 {
			return fmt.Errorf("security.clients[%s].rate_limit.requests_per_minute must be > 0", client.ID)
		}
		if client.RateLimit.Burst <= 0 {
			return fmt.Errorf("security.clients[%s].rate_limit.burst must be > 0", client.ID)
		}
		clientIDs[client.ID] = struct{}{}
		for _, model := range client.AllowedModels {
			if model == "*" {
				continue
			}
			if _, ok := modelNames[model]; !ok {
				return fmt.Errorf("security.clients[%s].allowed_models references unknown model %q", client.ID, model)
			}
		}
	}

	if err := validatePolicyScopes("policies.input", c.Policies.Input, clientIDs, modelNames); err != nil {
		return err
	}
	if err := validatePolicyScopes("policies.output", c.Policies.Output, clientIDs, modelNames); err != nil {
		return err
	}

	if c.Audit.Backend == "" {
		c.Audit.Backend = "memory"
	}
	if c.Audit.Postgres.TableName == "" {
		c.Audit.Postgres.TableName = "audit_events"
	}
	switch c.Audit.Backend {
	case "memory":
	case "postgres":
		if c.Audit.Postgres.DSN == "" {
			return errors.New("audit.postgres.dsn is required when audit.backend=postgres")
		}
		if !tableNamePattern.MatchString(c.Audit.Postgres.TableName) {
			return errors.New("audit.postgres.table_name contains unsupported characters")
		}
	default:
		return fmt.Errorf("unsupported audit.backend %q", c.Audit.Backend)
	}

	if c.Reload.Enabled && c.Reload.Interval <= 0 {
		return errors.New("reload.interval must be > 0 when reload.enabled=true")
	}

	return nil
}

func validatePolicyScopes(section string, policies []PolicyConfig, clientIDs map[string]struct{}, modelNames map[string]struct{}) error {
	for _, policy := range policies {
		for _, clientID := range policy.AppliesToClients {
			if clientID == "*" {
				continue
			}
			if _, ok := clientIDs[clientID]; !ok {
				return fmt.Errorf("%s[%s].applies_to_clients references unknown client %q", section, policy.Name, clientID)
			}
		}
		for _, model := range policy.AppliesToModels {
			if model == "*" {
				continue
			}
			if _, ok := modelNames[model]; !ok {
				return fmt.Errorf("%s[%s].applies_to_models references unknown model %q", section, policy.Name, model)
			}
		}
	}
	return nil
}
