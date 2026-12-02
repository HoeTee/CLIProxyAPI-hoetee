package config

import (
	"github.com/router-for-me/CLIProxyAPI/v7/internal/provideridentity"
	"testing"
)

func TestOAuthInstanceClientPermissionSurvivesConfigValidation(t *testing.T) {
	id := provideridentity.New("claude", "saved-credential")
	cfg := &Config{SDKConfig: SDKConfig{Clients: []ClientConfig{{ID: "member", APIKey: "fixture-client", AllowedProviders: []string{id}}}}}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	cfg.Clients[0].AllowedProviders = []string{"oauth-claude-invalid"}
	if err := cfg.ValidateClients(); err == nil {
		t.Fatal("malformed OAuth provider scope accepted")
	}
}
