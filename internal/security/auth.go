package security

import (
	"strings"

	"github.com/llm-gateshield/llm-gateshield/internal/config"
)

type Client struct {
	ID            string
	APIKey        string
	IsAdmin       bool
	AllowedModels map[string]struct{}
}

type Authenticator struct {
	clientsByKey map[string]Client
}

func NewAuthenticator(clients []config.ClientConfig) *Authenticator {
	index := make(map[string]Client, len(clients))
	for _, client := range clients {
		models := make(map[string]struct{}, len(client.AllowedModels))
		for _, model := range client.AllowedModels {
			models[model] = struct{}{}
		}
		index[client.APIKey] = Client{
			ID:            client.ID,
			APIKey:        client.APIKey,
			IsAdmin:       client.IsAdmin,
			AllowedModels: models,
		}
	}
	return &Authenticator{clientsByKey: index}
}

func (a *Authenticator) Authenticate(authHeader string) (Client, bool) {
	token := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	client, ok := a.clientsByKey[token]
	return client, ok
}

func (c Client) CanAccessModel(model string) bool {
	if _, ok := c.AllowedModels["*"]; ok {
		return true
	}
	_, ok := c.AllowedModels[model]
	return ok
}
