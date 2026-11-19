package quotameter

import (
	"encoding/json"
	"errors"

	"gopkg.in/yaml.v3"
)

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
	if len(node.Content) == 0 {
		return nil, false, nil
	}
	m := node.Content[0]
	managed := false
	for i := 0; i+1 < len(m.Content); i += 2 {
		switch m.Content[i].Value {
		case "weekly-credits", "five-hour-points", "ledger-path":
			managed = true
		}
	}
	if !managed {
		return nil, false, nil
	}
	var cfg struct {
		LedgerPath  string `yaml:"ledger-path"`
		AccountID   string `yaml:"account-id"`
		PoolID      string `yaml:"pool-id"`
		Reservation Amount `yaml:"reservation"`
	}
	if err := m.Decode(&cfg); err != nil {
		return nil, true, err
	}
	if cfg.LedgerPath == "" || cfg.AccountID == "" || cfg.PoolID == "" || cfg.Reservation <= 0 {
		return nil, true, errors.New("managed quota requires ledger-path, account-id, pool-id and positive reservation")
	}
	return map[string]any{"schema_version": 7, "metadata": map[string]any{"Name": id, "Version": "2.0.0", "Author": "router-for-me", "GitHubRepository": "https://github.com/router-for-me/CLIProxyAPI"}, "capabilities": map[string]any{"client_quota": true, "client_quota_version": ContractVersion}}, true, nil
}
