package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestValidateOfficialRateSourceURL(t *testing.T) {
	valid := []string{
		"https://learn.chatgpt.com/docs/pricing.md",
		"https://docs.bigmodel.cn/cn/coding-plan/overview.md?lang=zh",
		"https://api.deepseek.com/chat/completions",
		"http://localhost/pricing.md",
		"http://localhost:8080/pricing.md",
		"http://LOCALHOST:18080/pricing.md",
		"http://127.0.0.1:18080/pricing.md",
		"http://127.0.0.2:18080/pricing.md",
		"http://[::1]:18080/pricing.md",
	}
	for _, raw := range valid {
		if err := ValidateOfficialRateSourceURL(raw); err != nil {
			t.Errorf("ValidateOfficialRateSourceURL(%q) unexpectedly failed: %v", raw, err)
		}
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"whitespace only", "   "},
		{"leading space", " https://example.com/pricing.md"},
		{"trailing space", "https://example.com/pricing.md "},
		{"embedded space", "https://example.com/pricing page.md"},
		{"newline control char", "https://example.com/pricing.md\n"},
		{"nul control char", "https://example.com/pricing.md\x00"},
		{"non-loopback http domain", "http://example.com/pricing.md"},
		{"non-loopback http private ip", "http://192.168.1.10:8080/pricing.md"},
		{"non-loopback http zero ip", "http://0.0.0.0:8080/pricing.md"},
		{"ftp scheme", "ftp://example.com/pricing.md"},
		{"file scheme", "file:///etc/passwd"},
		{"javascript scheme", "javascript:alert(1)"},
		{"scheme-relative", "//example.com/pricing.md"},
		{"relative path", "/pricing.md"},
		{"missing host", "https:///pricing.md"},
		{"userinfo with password", "https://user:pass@example.com/pricing.md"},
		{"userinfo username only", "https://user@example.com/pricing.md"},
		{"fragment", "https://example.com/pricing.md#token-rates"},
		{"trailing empty fragment", "https://example.com/pricing.md#"},
		{"too long", "https://example.com/" + strings.Repeat("a", 2048)},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateOfficialRateSourceURL(tc.raw); err == nil {
				t.Errorf("ValidateOfficialRateSourceURL(%q) succeeded, want error", tc.raw)
			}
		})
	}
}

func TestOfficialRateSourcesConfigNormalizeAndOverrides(t *testing.T) {
	cfg := OfficialRateSourcesConfig{
		CodexPersonal: " https://mirror.example.com/codex-personal.md ",
		CodexBusiness: "\thttps://mirror.example.com/codex-business.html\n",
		DeepSeek:      "  https://mirror.example.com/deepseek/  ",
		GLMCodingPlan: " http://127.0.0.1:8080/glm.md ",
		ArkAgentPlan:  "  https://mirror.example.com/ark-plan.md",
		ArkPAYG:       "https://mirror.example.com/ark-payg.md  ",
		ExtractorURL:  "  http://localhost:9000/v1/chat/completions  ",
	}

	if err := cfg.Validate(); err == nil {
		t.Fatal("unnormalized config with surrounding whitespace passed Validate()")
	}

	normalized := cfg.Normalize()
	if err := normalized.Validate(); err != nil {
		t.Fatalf("normalized config failed Validate(): %v", err)
	}

	overrides := cfg.ProviderOverrides()
	want := map[string]string{
		"codex-personal": "https://mirror.example.com/codex-personal.md",
		"codex-business": "https://mirror.example.com/codex-business.html",
		"deepseek":       "https://mirror.example.com/deepseek/",
		"ark-agent-plan": "https://mirror.example.com/ark-plan.md",
		"ark-payg":       "https://mirror.example.com/ark-payg.md",
	}
	if len(overrides) != len(want) {
		t.Fatalf("ProviderOverrides() len = %d, want %d", len(overrides), len(want))
	}
	for k, v := range want {
		if overrides[k] != v {
			t.Errorf("ProviderOverrides()[%q] = %q, want %q", k, overrides[k], v)
		}
	}
}

func TestConfigValidateClientsChecksOfficialRateSources(t *testing.T) {
	rawYAML := `
official-rate-sources:
  codex-personal: "http://127.0.0.1:18080/codex-personal.md"
  codex-business: "https://mirror.example.com/codex-business.html"
  deepseek: "https://mirror.example.com/deepseek/"
  glm-coding-plan: "http://localhost:18080/glm.md"
  ark-agent-plan: "https://mirror.example.com/ark-plan.md"
  ark-payg: "https://mirror.example.com/ark-payg.md"
  extractor-url: "http://[::1]:18081/v1/chat/completions"
`
	var cfg Config
	if err := yaml.Unmarshal([]byte(rawYAML), &cfg); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatalf("ValidateClients() rejected valid official-rate-sources: %v", err)
	}

	// Empty config remains valid.
	var empty Config
	if err := empty.ValidateClients(); err != nil {
		t.Fatalf("ValidateClients() rejected empty official-rate-sources: %v", err)
	}

	// Non-loopback HTTP in any field must fail ValidateClients.
	cfg.OfficialRateSources.DeepSeek = "http://insecure.example.com/pricing/"
	if err := cfg.ValidateClients(); err == nil {
		t.Fatal("ValidateClients() accepted non-loopback http URL in official-rate-sources")
	}

	// Embedded credentials in extractor-url must fail ValidateClients.
	cfg.OfficialRateSources.DeepSeek = ""
	cfg.OfficialRateSources.ExtractorURL = "https://user:pass@api.deepseek.com/chat/completions"
	if err := cfg.ValidateClients(); err == nil {
		t.Fatal("ValidateClients() accepted credentials in official-rate-sources.extractor-url")
	}
}
