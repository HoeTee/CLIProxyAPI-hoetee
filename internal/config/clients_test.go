package config

import (
	"fmt"
	"slices"
	"testing"
)

func TestParseConfigBytesClients(t *testing.T) {
	cfg, err := ParseConfigBytes([]byte(`clients:
  - id: alice
    api-key: client-secret
    quotas:
      codex: {weekly-usd: 50}
      deepseek: {limit-cny: 100}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Clients) != 1 || cfg.Clients[0].ID != "alice" || cfg.Clients[0].Quotas.Codex.WeeklyUSD != 50 || cfg.Clients[0].Quotas.DeepSeek.LimitCNY != 100 {
		t.Fatalf("unexpected clients config: %+v", cfg.Clients)
	}
}

func TestParseConfigBytesRejectsDuplicateClientIdentity(t *testing.T) {
	_, err := ParseConfigBytes([]byte(`clients:
  - {id: alice, api-key: first, quotas: {codex: {weekly-usd: 1}}}
  - {id: alice, api-key: second, quotas: {deepseek: {limit-cny: 1}}}
`))
	if err == nil {
		t.Fatal("duplicate client ID was accepted")
	}
}

func TestConfiguredOpenAICompatibleClientPermissions(t *testing.T) {
	const fixture = `openai-compatibility:
  - {name: 'Demo Proxy', base-url: 'https://example.test/v1', disabled: true}
  - {name: 'OpenAI-Compatible-Second', base-url: 'https://example.test/v1'}
  - {name: 'DeepSeek', base-url: 'https://api.deepseek.com/v1'}
  - {name: 'No URL'}
  - {name: 'Invalid, Name', base-url: 'https://example.test/v1'}
clients:
  - {id: alice, api-key: fixture-key, allowed-providers: %s}
`
	accepted := `[' OPENAI-COMPATIBLE-DEMO PROXY ', openai-compatible-demo proxy, openai-compatible-second, deepseek]`
	cfg, errParse := ParseConfigBytes([]byte(fmt.Sprintf(fixture, accepted)))
	if errParse != nil {
		t.Fatal(errParse)
	}
	want := []string{"deepseek", "openai-compatible-demo proxy", "openai-compatible-second"}
	if got := cfg.Clients[0].AllowedProviders; !slices.Equal(got, want) {
		t.Fatalf("allowed providers = %q, want %q", got, want)
	}
	if errValidate := cfg.SDKConfig.ValidateClients(); errValidate == nil {
		t.Fatal("standalone SDK configuration accepted a provider it cannot confirm")
	}
	for _, providers := range []string{
		`['demo proxy']`,
		`['openai-compatible-unknown']`,
		`['openai-compatible-deepseek']`,
		`['openai-compatible-no url']`,
		`['openai-compatible-invalid, name']`,
	} {
		if _, errParse := ParseConfigBytes([]byte(fmt.Sprintf(fixture, providers))); errParse == nil {
			t.Errorf("accepted unsupported allowed providers %s", providers)
		}
	}
}
