package config

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func boundQuotaConfig(t *testing.T, path string) *Config {
	t.Helper()
	var node yaml.Node
	if err := node.Encode(map[string]any{"enabled": false, "account-id": "account", "pool-id": "pool", "ledger-path": path}); err != nil {
		t.Fatal(err)
	}
	return &Config{Plugins: PluginsConfig{Configs: map[string]PluginInstanceConfig{"deepseek-key-quota": {Raw: node}}}}
}

func TestQuotaPolicyTransitionPreservesExistingLiability(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old.ndjson")
	previous := boundQuotaConfig(t, path)
	next := boundQuotaConfig(t, filepath.Join(dir, "new.ndjson"))
	if err := ValidateQuotaPolicyTransition(previous, next); err != nil {
		t.Fatalf("initial empty binding rejected: %v", err)
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateQuotaPolicyTransition(previous, next); err != nil {
		t.Fatalf("unused empty journal rejected: %v", err)
	}
	if err := os.WriteFile(path, []byte("durable liability\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateQuotaPolicyTransition(previous, next); err == nil {
		t.Fatal("changed journal erased liability")
	}
	if err := ValidateQuotaPolicyTransition(previous, &Config{}); err == nil {
		t.Fatal("removed provider erased binding")
	}
	if err := ValidateQuotaPolicyTransition(previous, previous.CloneForRuntime()); err != nil {
		t.Fatalf("unchanged disabled policy rejected: %v", err)
	}
	account := boundQuotaConfig(t, path)
	var replacement yaml.Node
	if err := replacement.Encode(map[string]any{"enabled": false, "account-id": "different-account", "pool-id": "pool", "ledger-path": path}); err != nil {
		t.Fatal(err)
	}
	account.Plugins.Configs["deepseek-key-quota"] = PluginInstanceConfig{Raw: replacement}
	if err := ValidateQuotaPolicyTransition(previous, account); err == nil {
		t.Fatal("changed account orphaned old liability")
	}
}

func TestQuotaPolicyTransitionRejectsUnreadableJournalAndLegacyOpeningBalance(t *testing.T) {
	dir := t.TempDir()
	previous := boundQuotaConfig(t, dir)
	if err := ValidateQuotaPolicyTransition(previous, boundQuotaConfig(t, filepath.Join(dir, "new.ndjson"))); err == nil {
		t.Fatal("non-file journal accepted as empty")
	}
	oldPath := filepath.Join(dir, "legacy.ndjson")
	if err := os.WriteFile(oldPath, []byte("old currency event\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var raw yaml.Node
	if err := raw.Encode(map[string]any{"enabled": false, "storage": map[string]any{"path": oldPath}}); err != nil {
		t.Fatal(err)
	}
	previous = &Config{Plugins: PluginsConfig{Configs: map[string]PluginInstanceConfig{"deepseek-key-quota": {Raw: raw}}}}
	if err := ValidateQuotaPolicyTransition(previous, boundQuotaConfig(t, filepath.Join(dir, "new.ndjson"))); err == nil {
		t.Fatal("legacy lifetime balance silently initialized as zero")
	}
}

func TestQuotaPolicyTransitionRetainsDefaultLegacyJournal(t *testing.T) {
	for _, tt := range []struct {
		provider, id, folder string
	}{
		{"codex", "codex-key-quota", "codex-key-quota"},
		{"glm-coding-plan", "glm-key-quota", "glm-coding-plan"},
		{"deepseek", "deepseek-key-quota", "deepseek-key-quota"},
	} {
		t.Run(tt.provider, func(t *testing.T) {
			t.Chdir(t.TempDir())
			path := filepath.Join("logs", tt.folder, "usage.ndjson")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			legacy := "recorded liability in the default ledger\n"
			if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
				t.Fatal(err)
			}
			old := &Config{Plugins: PluginsConfig{Configs: map[string]PluginInstanceConfig{tt.id: {}}}}
			newPolicy := func(enabled bool) *Config {
				var node yaml.Node
				if err := node.Encode(map[string]any{
					"enabled": enabled, "account-id": "account", "pool-id": "pool", "ledger-path": "managed.ndjson",
				}); err != nil {
					t.Fatal(err)
				}
				return &Config{Plugins: PluginsConfig{Configs: map[string]PluginInstanceConfig{tt.id: {Raw: node}}}}
			}
			if err := ValidateQuotaPolicyTransition(old, old.CloneForRuntime()); err != nil {
				t.Fatalf("an unrelated save with a legacy journal failed: %v", err)
			}
			for _, prior := range []*Config{old, newPolicy(false)} {
				if err := ValidateQuotaPolicyTransition(prior, newPolicy(true)); err == nil {
					t.Fatal("a new enforcing ledger silently ignored the default legacy journal")
				}
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != legacy {
				t.Fatal("the default legacy journal changed during validation")
			}
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := ValidateQuotaPolicyTransition(old, newPolicy(true)); err != nil {
				t.Fatalf("empty default legacy journal prevented cutover: %v", err)
			}
		})
	}
}

func TestNamedQuotaPolicyTransitionRetainsDefaultLegacyJournal(t *testing.T) {
	t.Chdir(t.TempDir())
	path := filepath.Join("logs", "deepseek-key-quota", "usage.ndjson")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("recorded CNY liability\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var node yaml.Node
	if err := node.Encode(map[string]any{
		"provider-pools": map[string]any{"deepseek-named": map[string]any{
			"enabled": true, "account-id": "account", "pool-id": "pool", "ledger-path": "managed.ndjson",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	previous := &Config{}
	next := &Config{Plugins: PluginsConfig{Configs: map[string]PluginInstanceConfig{"deepseek-key-quota": {Raw: node}}}}
	if err := ValidateQuotaPolicyTransition(previous, next); err == nil {
		t.Fatal("a named quota pool silently ignored the default legacy journal")
	}
}

func TestNamedCodexQuotaTransitionKeepsExistingJournalBindings(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := namedPoolFixture(t)
	legacy, err := cfg.LegacyQuotaLedgerPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	pools, err := cfg.CodexPools()
	if err != nil {
		t.Fatal(err)
	}
	const id = "codex-pool-business"
	for _, path := range []string{legacy, pools[id].LedgerPath} {
		if err = os.WriteFile(path, []byte("recorded liability\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	next := cfg.CloneForRuntime()
	pool := pools[id]
	pool.Name = "Renamed Business"
	pools[id] = pool
	if err = next.SetCodexPools(pools); err != nil {
		t.Fatal(err)
	}
	if err = ValidateQuotaPolicyTransition(cfg, next); err != nil {
		t.Fatalf("renaming a provider with existing usage failed: %v", err)
	}
	pool.AccountID = "another-business"
	pools[id] = pool
	if err = next.SetCodexPools(pools); err != nil {
		t.Fatal(err)
	}
	if err = ValidateQuotaPolicyTransition(cfg, next); err == nil {
		t.Fatal("another account replaced the owner of a nonempty managed journal")
	}

	redirected := cfg.CloneForRuntime()
	settings, err := redirected.codexPluginSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings["storage"] = map[string]string{"path": "empty.ndjson"}
	if err = redirected.setCodexPluginSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err = ValidateQuotaPolicyTransition(cfg, redirected); err == nil {
		t.Fatal("redirecting legacy storage hid a nonempty journal from the runtime check")
	}
}
