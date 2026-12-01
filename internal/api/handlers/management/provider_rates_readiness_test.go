package management

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
)

func TestGLMRateModelReadinessSeparatesIntentFromAvailability(t *testing.T) {
	for _, scenario := range []struct {
		name, reason string
		priced       bool
		change       func(*config.Config)
	}{
		{name: "ready", priced: true},
		{name: "unverified rate", reason: "rate_unverified"},
		{name: "legacy model toggle cannot override connection", priced: true, change: func(c *config.Config) {
			p, _ := c.QuotaPolicy("glm-coding-plan")
			p.AllowedModels = nil
			if err := quotaSetupSetPolicy(c, "glm-key-quota", p); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "policy missing", priced: true, reason: "policy_unconfigured", change: func(c *config.Config) { c.Plugins.Configs = nil }},
		{name: "policy disabled", priced: true, reason: "policy_disabled", change: func(c *config.Config) {
			p, _ := c.QuotaPolicy("glm-coding-plan")
			p.Enabled = false
			if err := quotaSetupSetPolicy(c, "glm-key-quota", p); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "provider disabled", priced: true, reason: "provider_disabled", change: func(c *config.Config) { c.OpenAICompatibility[0].Disabled = true }},
		{name: "credential missing", priced: true, reason: "credential_unavailable", change: func(c *config.Config) { c.OpenAICompatibility[0].APIKeyEntries = nil }},
		{name: "zero routing weight", priced: true, reason: "credential_unavailable", change: func(c *config.Config) { zero := 0; c.OpenAICompatibility[0].APIKeyEntries[0].Weight = &zero }},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			cfg := glmModelIntentFixture(t)
			if scenario.change != nil {
				scenario.change(cfg)
			}
			snapshot := glmrates.Snapshot{Catalog: glmrates.Catalog{Models: map[string]glmrates.ModelRate{}}}
			if scenario.priced {
				snapshot.Catalog.Models["glm-5.3"] = glmrates.ModelRate{Input: "1", Cached: "1", Output: "1"}
			}
			out := glmRateResponse(snapshot, cfg, false)
			model := out["models"].([]glmModelStatus)[0]
			if !model.Configured || model.UnavailableReason != scenario.reason || model.Callable != (scenario.reason == "") {
				t.Fatalf("model readiness = %#v; want reason %q", model, scenario.reason)
			}
			if scenario.reason == "rate_unverified" && !model.Enabled {
				t.Fatal("missing rate changed saved model intent")
			}
		})
	}
	if rows := glmRateResponse(glmrates.Snapshot{}, nil, false)["models"].([]glmModelStatus); len(rows) != 0 {
		t.Fatal("empty configuration invented models")
	}
}

func TestGLMModelReadinessUsesAnyEnabledConnection(t *testing.T) {
	cfg := glmModelIntentFixture(t)
	active := cfg.OpenAICompatibility[0]
	cfg.OpenAICompatibility[0].Disabled = true
	cfg.OpenAICompatibility = append(cfg.OpenAICompatibility, active)
	snapshot := glmrates.Snapshot{Catalog: glmrates.Catalog{Models: map[string]glmrates.ModelRate{"glm-5.3": {Input: "1", Cached: "1", Output: "1"}}}}
	model := glmRateResponse(snapshot, cfg, false)["models"].([]glmModelStatus)[0]
	if !model.Callable || model.UnavailableReason != "" {
		t.Fatalf("active duplicate connection was hidden: %#v", model)
	}
}
