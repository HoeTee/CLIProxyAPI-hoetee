package config

import (
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"gopkg.in/yaml.v3"
)

func deepSeekPolicyConfig(t *testing.T, limitCNY string, clientLimits ...string) *Config {
	t.Helper()
	var doc yaml.Node
	raw := "enabled: true\naccount-id: acct-ds\npool-id: pool-ds\nreservation: \"0.01\"\n"
	if limitCNY != "" {
		raw += "limit-cny: \"" + limitCNY + "\"\n"
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal deepseek policy node: %v", err)
	}
	enabled := true
	cfg := &Config{}
	cfg.Plugins.Enabled = true
	cfg.Plugins.Configs = map[string]PluginInstanceConfig{
		"deepseek-key-quota": {
			Enabled: &enabled,
			Raw:     *doc.Content[0],
		},
	}
	for i, lim := range clientLimits {
		amt, err := quotameter.ParseAmount(lim)
		if err != nil {
			t.Fatalf("parse client limit %q: %v", lim, err)
		}
		cfg.Clients = append(cfg.Clients, ClientConfig{
			ID:     "client-" + string(rune('a'+i)),
			APIKey: "secret-" + string(rune('a'+i)),
			Quotas: ClientQuotas{
				DeepSeek: &DeepSeekClientQuota{ExactLimitCNY: &amt},
			},
		})
	}
	return cfg
}

func TestAssessQuotaDeepSeekLocalCeilingAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	// Unset limit-cny (0) remains backward compatible with no local limit or overcommit warning.
	unsetCfg := deepSeekPolicyConfig(t, "", "60", "50")
	if err := unsetCfg.ValidateClients(); err != nil {
		t.Fatalf("ValidateClients rejected unset DeepSeek limit-cny: %v", err)
	}
	unsetAssessment, err := unsetCfg.AssessQuota("deepseek", QuotaUpstreamEvidence{}, now)
	if err != nil {
		t.Fatalf("AssessQuota(unset): %v", err)
	}
	if len(unsetAssessment.Dimensions) != 1 || unsetAssessment.Dimensions[0].Dimension != "limit-cny" {
		t.Fatalf("unexpected dimensions: %+v", unsetAssessment.Dimensions)
	}
	if unsetAssessment.Dimensions[0].LocalLimit != nil || unsetAssessment.Dimensions[0].Allocated.String() != "110" {
		t.Fatalf("unset limit-cny unexpectedly populated LocalLimit: %+v", unsetAssessment.Dimensions[0])
	}
	if len(unsetAssessment.Warnings) != 0 {
		t.Fatalf("unexpected warnings when limit-cny is unset: %+v", unsetAssessment.Warnings)
	}

	// Positive limit-cny populates LocalLimit and emits quota.allocations_exceed_local when exceeded.
	overCfg := deepSeekPolicyConfig(t, "100", "70", "50")
	if err := overCfg.ValidateClients(); err != nil {
		t.Fatalf("ValidateClients rejected positive DeepSeek limit-cny: %v", err)
	}
	overAssessment, err := overCfg.AssessQuota("deepseek", QuotaUpstreamEvidence{}, now)
	if err != nil {
		t.Fatalf("AssessQuota(over): %v", err)
	}
	if len(overAssessment.Dimensions) != 1 || overAssessment.Dimensions[0].LocalLimit == nil || overAssessment.Dimensions[0].LocalLimit.String() != "100" {
		t.Fatalf("expected LocalLimit=100, got %+v", overAssessment.Dimensions)
	}
	if len(overAssessment.Warnings) != 1 || overAssessment.Warnings[0].Code != "quota.allocations_exceed_local" || overAssessment.Warnings[0].Excess.String() != "20" {
		t.Fatalf("expected quota.allocations_exceed_local excess 20, got %+v", overAssessment.Warnings)
	}

	// Within limit-cny emits no warnings.
	okCfg := deepSeekPolicyConfig(t, "100", "40", "50")
	okAssessment, err := okCfg.AssessQuota("deepseek", QuotaUpstreamEvidence{}, now)
	if err != nil {
		t.Fatalf("AssessQuota(ok): %v", err)
	}
	if okAssessment.Dimensions[0].LocalLimit == nil || okAssessment.Dimensions[0].LocalLimit.String() != "100" || len(okAssessment.Warnings) != 0 {
		t.Fatalf("unexpected assessment within limit-cny: %+v", okAssessment)
	}

	// Negative limit-cny is rejected by ValidateClients.
	negCfg := deepSeekPolicyConfig(t, "-5", "10")
	errNeg := negCfg.ValidateClients()
	if errNeg == nil {
		t.Fatal("expected ValidateClients to reject negative DeepSeek limit-cny")
	}
	if !strings.Contains(errNeg.Error(), "DeepSeek local limit-cny must be nonnegative") && !strings.Contains(errNeg.Error(), "amount") {
		t.Fatalf("unexpected error for negative limit-cny: %v", errNeg)
	}
}
