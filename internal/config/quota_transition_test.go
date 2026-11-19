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
