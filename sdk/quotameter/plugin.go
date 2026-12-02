package quotameter

import (
	"encoding/json"
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"
)

// QuotaPluginID identifies the accounting plugin for a managed protocol.
func QuotaPluginID(provider string) string {
	switch CanonicalProvider(provider) {
	case "codex":
		return "codex-key-quota"
	case "glm-coding-plan":
		return "glm-key-quota"
	case "deepseek":
		return "deepseek-key-quota"
	default:
		return ""
	}
}

// RequestsManagedQuota reports whether the configuration selects durable accounting.
func RequestsManagedQuota(node *yaml.Node) bool {
	if node != nil && node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	if node == nil || node.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		switch node.Content[i].Value {
		case "weekly-credits", "five-hour-points", "ledger-path", "provider-pools", "pools":
			return true
		}
	}
	return false
}

// ManagedRegistration negotiates core-owned durable accounting. It is separate
// from the read-only legacy token/USD plugin paths, which cannot enforce v2 units.
func ManagedRegistration(raw []byte, id string) (any, bool, error) {
	var req struct {
		ConfigYAML []byte `json:"config_yaml"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, false, err
	}
	var node yaml.Node
	if err := yaml.Unmarshal(req.ConfigYAML, &node); err != nil {
		return nil, false, err
	}
	if !RequestsManagedQuota(&node) {
		return nil, false, nil
	}
	type binding struct {
		Enabled     bool   `yaml:"enabled"`
		LedgerPath  string `yaml:"ledger-path"`
		AccountID   string `yaml:"account-id"`
		PoolID      string `yaml:"pool-id"`
		Reservation Amount `yaml:"reservation"`
	}
	var cfg struct {
		binding       `yaml:",inline"`
		Pools         map[string]binding `yaml:"pools"`
		ProviderPools map[string]binding `yaml:"provider-pools"`
	}
	if err := node.Decode(&cfg); err != nil {
		return nil, true, err
	}
	valid := func(p binding) bool {
		return p.LedgerPath != "" && p.AccountID != "" && p.PoolID != "" && p.Reservation > 0
	}
	if cfg.AccountID != "" && !valid(cfg.binding) {
		return nil, true, errors.New("managed quota requires ledger-path, account-id, pool-id and positive reservation")
	}
	found := valid(cfg.binding)
	for _, pools := range []map[string]binding{cfg.Pools, cfg.ProviderPools} {
		for name, pool := range pools {
			if pool.Enabled && !valid(pool) {
				return nil, true, fmt.Errorf("managed quota pool %q requires ledger-path, account-id, pool-id and positive reservation", name)
			}
			found = found || pool.Enabled && valid(pool)
		}
	}
	if !found {
		return nil, true, errors.New("managed quota requires a valid root or enabled named pool")
	}
	return map[string]any{"schema_version": 7, "metadata": map[string]any{"Name": id, "Version": "2.0.0", "Author": "router-for-me", "GitHubRepository": "https://github.com/router-for-me/CLIProxyAPI"}, "capabilities": map[string]any{"client_quota": true, "client_quota_version": ContractVersion}}, true, nil
}
