package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func namedPoolFixture(t *testing.T) *Config {
	t.Helper()
	dir := t.TempDir()
	raw := fmt.Sprintf(`auth-dir: %q
clients:
  - id: alpha
    api-key: fixture-alpha
    allowed-providers: [codex, codex-pool-business]
    quotas:
      codex: {weekly-credits: "2"}
      codex-pools:
        codex-pool-business: {weekly-credits: "3"}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: personal
      pool-id: original-personal
      weekly-credits: "10"
      reservation: "1"
      ledger-path: %q
      account-protection: {stop-used-percent: 90}
      pools:
        codex-pool-business:
          name: "Business"
          enabled: true
          account-id: business
          pool-id: original-business
          weekly-credits: "20"
          reservation: "1"
          ledger-path: %q
          account-protection: {stop-used-percent: 90}
`, filepath.ToSlash(dir), filepath.ToSlash(filepath.Join(dir, "personal.ndjson")), filepath.ToSlash(filepath.Join(dir, "business.ndjson")))
	cfg, err := ParseConfigBytes([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCodexPoolProjectionAndMergeKeepOtherLiabilities(t *testing.T) {
	cfg := namedPoolFixture(t)
	root, _ := cfg.QuotaPolicy("codex")
	view, err := cfg.ProjectCodexPool("codex-pool-business")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := view.QuotaPolicy("codex")
	if p.AccountID != "business" || p.BindingNamespace != "codex-pool-business" || view.Clients[0].Quotas.Codex.WeeklyCredits.String() != "3" {
		t.Fatal("wrong projected account or allocation")
	}
	view.Clients[0].Quotas.Codex.WeeklyCredits = quotameter.Amount(4 * quotameter.Scale)
	if cfg.Clients[0].Quotas.CodexPools["codex-pool-business"].WeeklyCredits.String() != "3" {
		t.Fatal("projection changed original allocation")
	}
	if err := cfg.MergeCodexPool("codex-pool-business", view); err != nil {
		t.Fatal(err)
	}
	after, _ := cfg.QuotaPolicy("codex")
	if after.AccountID != root.AccountID || after.PoolID != root.PoolID || after.LedgerPath != root.LedgerPath || after.WeeklyCredits != root.WeeklyCredits || cfg.Clients[0].Quotas.Codex.WeeklyCredits.String() != "2" {
		t.Fatal("business save changed personal pool")
	}
	if cfg.Clients[0].Quotas.CodexPools["codex-pool-business"].WeeklyCredits.String() != "4" {
		t.Fatal("scoped allocation was not saved")
	}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
}

func TestNamedCodexPoolProjectsOnlyItsPolicy(t *testing.T) {
	cfg := namedPoolFixture(t)
	settings, err := cfg.codexPluginSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings["pricing"] = map[string]any{"fixture-model": map[string]int{"input": 2}}
	settings["weekly-reset-anchor"] = "2026-11-16T00:00:00Z"
	settings["reservation-usd"] = 1
	if err := cfg.setCodexPluginSettings(settings); err != nil {
		t.Fatal(err)
	}
	view, err := cfg.ProjectCodexPool("codex-pool-business")
	if err != nil {
		t.Fatal(err)
	}
	detached, err := view.codexPluginSettings()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pricing", "weekly-reset-anchor", "reservation-usd"} {
		if _, exists := detached[key]; exists {
			t.Fatalf("named pool inherited root %q", key)
		}
	}
	root, err := cfg.codexPluginSettings()
	if err != nil {
		t.Fatal(err)
	}
	if root["weekly-reset-anchor"] != settings["weekly-reset-anchor"] {
		t.Fatal("projection changed root configuration")
	}
	policy, err := view.QuotaPolicy("codex")
	if err != nil || policy.AccountID != "business" || policy.PoolID != "original-business" || policy.WeeklyCredits.String() != "20" {
		t.Fatalf("named pool policy changed: %+v, %v", policy, err)
	}
}

func TestCodexPoolNamesAndAccountsCannotCollide(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(map[string]CodexQuotaPool)
	}{
		{"name", func(pools map[string]CodexQuotaPool) {
			p := pools["codex-pool-business"]
			p.Name = "  BUSINESS  "
			p.AccountID = "different"
			p.LedgerPath += "-second"
			pools["codex-pool-second"] = p
		}},
		{"account", func(pools map[string]CodexQuotaPool) {
			p := pools["codex-pool-business"]
			p.Name = "Second"
			p.LedgerPath += "-second"
			pools["codex-pool-second"] = p
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := namedPoolFixture(t)
			pools, _ := cfg.CodexPools()
			test.change(pools)
			if err := cfg.SetCodexPools(pools); err != nil {
				t.Fatal(err)
			}
			if err := cfg.ValidateClients(); err == nil {
				t.Fatal("duplicate identity accepted")
			}
		})
	}
}

func TestCodexPoolRenamePreservesAccountJournalAndGrants(t *testing.T) {
	cfg := namedPoolFixture(t)
	pools, _ := cfg.CodexPools()
	before := pools["codex-pool-business"]
	after := before
	after.Name = "公司工作区"
	pools["codex-pool-business"] = after
	if err := cfg.SetCodexPools(pools); err != nil {
		t.Fatal(err)
	}
	id, p, err := cfg.CodexPolicyForAccount("business")
	if err != nil || id != "codex-pool-business" || p.AccountID != before.AccountID || p.PoolID != before.PoolID || p.LedgerPath != before.LedgerPath {
		t.Fatal("rename altered accounting identity")
	}
	if !cfg.CodexClientAllowsAccount("alpha", "business") || cfg.CodexClientAllowsAccount("missing", "business") || cfg.CodexClientAllowsAccount("alpha", "unknown") {
		t.Fatal("client account scope not enforced")
	}
	cfg.Clients[0].AllowedProviders = []string{"codex"}
	if cfg.CodexClientAllowsAccount("alpha", "business") {
		t.Fatal("generic codex grant escaped to a named pool")
	}
	if _, _, err := cfg.CodexPolicyForAccount(strings.Repeat("?", 4)); err == nil {
		t.Fatal("unknown account resolved")
	}
}

func TestCodexPoolCanBeNamedBeforeItsBudgetIsConfigured(t *testing.T) {
	cfg := &Config{AuthDir: t.TempDir()}
	p := CodexQuotaPool{Name: "公司", ProviderQuotaPolicy: ProviderQuotaPolicy{AccountID: "business", PoolID: "business"}}
	if err := cfg.SetCodexPools(map[string]CodexQuotaPool{"codex-pool-business": p}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	if cfg.CodexClientAllowsAccount("any", "business") {
		t.Fatal("naming granted invocation")
	}
	p.Enabled = true
	p.WeeklyCredits = quotameter.Amount(10 * quotameter.Scale)
	p.Reservation = quotameter.Amount(quotameter.Scale)
	if err := cfg.SetCodexPools(map[string]CodexQuotaPool{"codex-pool-business": p}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatalf("omitted stop-used-percent must be valid: %v", err)
	}
	p.AccountProtection.StopUsedPercent = 90
	if err := cfg.SetCodexPools(map[string]CodexQuotaPool{"codex-pool-business": p}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatalf("legacy stop-used-percent=90 must remain valid: %v", err)
	}
	p.AccountProtection.StopUsedPercent = 101
	if err := cfg.SetCodexPools(map[string]CodexQuotaPool{"codex-pool-business": p}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateClients(); err == nil {
		t.Fatal("out-of-range stop-used-percent should be rejected")
	}
	instance := cfg.Plugins.Configs["codex-key-quota"]
	if instance.Enabled == nil || !*instance.Enabled {
		t.Fatal("first active named pool did not enable its host plugin")
	}
}

func TestCodexRootCannotSelectAnotherBindingNamespace(t *testing.T) {
	cfg := namedPoolFixture(t)
	settings, err := cfg.codexPluginSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings["binding-namespace"] = "codex-pool-business"
	if err := cfg.setCodexPluginSettings(settings); err != nil {
		t.Fatal(err)
	}
	root, err := cfg.QuotaPolicy("codex")
	if err != nil || root.BindingNamespace != "" {
		t.Fatal("root policy selected a fresh binding namespace")
	}
	view, err := cfg.ProjectCodexPool("codex-pool-business")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := view.QuotaPolicy("codex")
	if err != nil || pool.BindingNamespace != "codex-pool-business" {
		t.Fatal("projected pool lost its stable binding namespace")
	}
}
