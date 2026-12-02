package synthesizer

import (
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestCompatibilityProviderRenameKeepsCredentialsAndSharedAccount(t *testing.T) {
	entry := config.OpenAICompatibility{Name: "Original", ProviderID: "openai-compatible-original", BaseURL: "https://api.deepseek.com/v1", Prefix: "public", APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "first"}, {APIKey: "second"}}}
	cfg := &config.Config{}
	cfg.OpenAICompatibility = []config.OpenAICompatibility{entry}
	synthesize := func() []string {
		auths, err := NewConfigSynthesizer().Synthesize(&SynthesisContext{Config: cfg, Now: time.Now(), IDGenerator: NewStableIDGenerator()})
		if err != nil || len(auths) != 2 {
			t.Fatalf("synthesize = %v, %v", auths, err)
		}
		ids := make([]string, len(auths))
		for index, auth := range auths {
			if auth.Provider != entry.ProviderID || auth.Attributes["quota_account_id"] != entry.ProviderID || auth.Prefix != "public" {
				t.Fatalf("provider identity was not shared: %+v", auth)
			}
			ids[index] = auth.ID
		}
		return ids
	}
	before := synthesize()
	cfg.OpenAICompatibility[0].Name = "Renamed"
	after := synthesize()
	for index := range before {
		if before[index] != after[index] {
			t.Fatalf("rename changed credential ID %q to %q", before[index], after[index])
		}
	}
}
