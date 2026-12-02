package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"gopkg.in/yaml.v3"
)

type CompatibilityQuotaPool struct {
	ProviderQuotaPolicy `yaml:",inline"`
	Allocations         map[string]ClientQuotas `yaml:"allocations,omitempty"`
}

func quotaPluginID(protocol string) string {
	if protocol == "glm-coding-plan" {
		return "glm-key-quota"
	}
	return protocol + "-key-quota"
}

func (cfg *Config) IsCompatibilityPool(id string) bool {
	if cfg == nil {
		return false
	}
	for _, entry := range cfg.OpenAICompatibility {
		if entry.ProviderKey() == id {
			protocol := entry.BillingProvider()
			return (protocol == "glm-coding-plan" || protocol == "deepseek") && quotameter.CanonicalProvider(id) != protocol
		}
	}
	return false
}

func (cfg *Config) compatibilityPoolSettings(protocol string) (map[string]any, error) {
	settings := map[string]any{}
	if value, ok := cfg.Plugins.Configs[quotaPluginID(protocol)]; ok && value.Raw.Kind != 0 {
		if err := value.Raw.Decode(&settings); err != nil {
			return nil, err
		}
	}
	return settings, nil
}

func (cfg *Config) setCompatibilityPoolSettings(protocol string, settings map[string]any) error {
	var node yaml.Node
	if err := node.Encode(settings); err != nil {
		return err
	}
	var instance PluginInstanceConfig
	if err := node.Decode(&instance); err != nil {
		return err
	}
	if cfg.Plugins.Configs == nil {
		cfg.Plugins.Configs = map[string]PluginInstanceConfig{}
	}
	cfg.Plugins.Configs[quotaPluginID(protocol)] = instance
	return nil
}

func (cfg *Config) CompatibilityPools(protocol string) (map[string]CompatibilityQuotaPool, error) {
	pools := map[string]CompatibilityQuotaPool{}
	value, ok := cfg.Plugins.Configs[quotaPluginID(protocol)]
	if !ok || value.Raw.Kind == 0 {
		return pools, nil
	}
	var root struct {
		Pools map[string]CompatibilityQuotaPool `yaml:"provider-pools"`
	}
	if err := value.Raw.Decode(&root); err != nil {
		return nil, err
	}
	if root.Pools != nil {
		pools = root.Pools
	}
	return pools, nil
}

func (cfg *Config) compatibilityPool(id string) (CompatibilityQuotaPool, error) {
	protocol := cfg.ProtocolProvider(id)
	pools, err := cfg.CompatibilityPools(protocol)
	if err != nil {
		return CompatibilityQuotaPool{}, err
	}
	if pool, ok := pools[id]; ok {
		return pool, nil
	}
	if !cfg.IsCompatibilityPool(id) {
		return CompatibilityQuotaPool{}, errors.New("API provider quota scope not found")
	}
	p := ProviderQuotaPolicy{AccountID: id, PoolID: id, BindingNamespace: id, Reservation: quotameter.Amount(quotameter.Scale)}
	if protocol == "deepseek" {
		p.Reservation = quotameter.Amount(quotameter.Scale / 100)
	}
	if cfg.AuthDir != "" {
		digest := sha256.Sum256([]byte(id))
		p.LedgerPath = filepath.Join(cfg.AuthDir, "managed-quota", "api-pool-"+hex.EncodeToString(digest[:12])+".ndjson")
	}
	p.AccountProtection.StateTTLSeconds = 60
	for _, entry := range cfg.OpenAICompatibility {
		if entry.ProviderKey() == id {
			p.ProviderName = entry.Name
			for _, model := range entry.Models {
				p.AllowedModels = append(p.AllowedModels, model.Name)
			}
		}
	}
	return CompatibilityQuotaPool{ProviderQuotaPolicy: p}, nil
}

func (cfg *Config) ProjectCompatibilityPool(id string) (*Config, error) {
	if cfg == nil {
		return nil, errors.New("configuration unavailable")
	}
	if cfg.CompatibilityPoolProjectionID == id {
		return cfg.CloneForRuntime(), nil
	}
	pool, err := cfg.compatibilityPool(id)
	if err != nil {
		return nil, err
	}
	protocol := cfg.ProtocolProvider(id)
	projected := cfg.CloneForRuntime()
	settings, err := cfg.compatibilityPoolSettings(protocol)
	if err != nil {
		return nil, err
	}
	delete(settings, "provider-pools")
	var node yaml.Node
	if err := node.Encode(pool.ProviderQuotaPolicy); err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if err := node.Decode(&fields); err != nil {
		return nil, err
	}
	for key, value := range fields {
		settings[key] = value
	}
	if err := projected.setCompatibilityPoolSettings(protocol, settings); err != nil {
		return nil, err
	}
	projected.CompatibilityPoolProjectionID = id
	for i := range projected.Clients {
		allocation := pool.Allocations[projected.Clients[i].ID]
		if protocol == "glm-coding-plan" {
			projected.Clients[i].Quotas.GLM = allocation.GLM
		} else {
			projected.Clients[i].Quotas.DeepSeek = allocation.DeepSeek
		}
	}
	return projected, nil
}

func (cfg *Config) MergeCompatibilityPool(id string, projected *Config) error {
	protocol := cfg.ProtocolProvider(id)
	pool, err := cfg.compatibilityPool(id)
	if err != nil {
		return err
	}
	policy, err := projected.QuotaPolicy(protocol)
	if err != nil {
		return err
	}
	if pool.AccountID != policy.AccountID || pool.PoolID != policy.PoolID || pool.LedgerPath != policy.LedgerPath {
		return errors.New("provider accounting identity cannot be changed")
	}
	pool.ProviderQuotaPolicy = policy
	pool.BindingNamespace = id
	pool.Allocations = map[string]ClientQuotas{}
	for _, client := range projected.Clients {
		q := ClientQuotas{}
		if protocol == "glm-coding-plan" {
			q.GLM = client.Quotas.GLM
		} else {
			q.DeepSeek = client.Quotas.DeepSeek
		}
		if q.GLM != nil || q.DeepSeek != nil {
			pool.Allocations[client.ID] = q
		}
	}
	pools, err := cfg.CompatibilityPools(protocol)
	if err != nil {
		return err
	}
	pools[id] = pool
	settings, err := cfg.compatibilityPoolSettings(protocol)
	if err != nil {
		return err
	}
	settings["provider-pools"] = pools
	if policy.Enabled {
		settings["enabled"] = true
	}
	cfg.Plugins.Enabled = cfg.Plugins.Enabled || projected.Plugins.Enabled
	return cfg.setCompatibilityPoolSettings(protocol, settings)
}

func (cfg *Config) ValidateCompatibilityPools() error {
	if cfg.CompatibilityPoolProjectionID != "" {
		return nil
	}
	paths := map[string]string{}
	for _, protocol := range []string{"glm-coding-plan", "deepseek"} {
		if root, err := cfg.QuotaPolicy(protocol); err == nil && root.LedgerPath != "" {
			path, _ := filepath.Abs(root.LedgerPath)
			paths[strings.ToLower(path)] = protocol
		}
		pools, err := cfg.CompatibilityPools(protocol)
		if err != nil {
			return err
		}
		for id, pool := range pools {
			if !cfg.IsCompatibilityPool(id) || cfg.ProtocolProvider(id) != protocol || pool.AccountID != id || pool.PoolID != id {
				return fmt.Errorf("invalid named API provider quota scope %q", id)
			}
			if pool.LedgerPath != "" {
				path, errPath := filepath.Abs(pool.LedgerPath)
				if errPath != nil {
					return errPath
				}
				key := strings.ToLower(path)
				if owner := paths[key]; owner != "" {
					return fmt.Errorf("providers %q and %q must use distinct financial journals", owner, id)
				}
				paths[key] = id
			}
			view, errView := cfg.ProjectCompatibilityPool(id)
			if errView != nil {
				return errView
			}
			if errView = view.ValidateClients(); errView != nil {
				return fmt.Errorf("invalid provider %q quota: %w", id, errView)
			}
		}
	}
	return nil
}

func (cfg *Config) validateQuotaJournalNamespaces() error {
	paths := map[string]string{}
	add := func(id, path string) error {
		if path == "" {
			return nil
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		key := strings.ToLower(filepath.Clean(absolute))
		if owner, exists := paths[key]; exists && owner != id {
			return fmt.Errorf("providers %q and %q must use distinct financial journals", owner, id)
		}
		paths[key] = id
		return nil
	}
	for _, protocol := range []string{"codex", "glm-coding-plan", "deepseek"} {
		if p, err := cfg.QuotaPolicy(protocol); err == nil {
			if err := add(protocol, p.LedgerPath); err != nil {
				return err
			}
		}
	}
	codexPools, err := cfg.CodexPools()
	if err != nil {
		return err
	}
	for id, pool := range codexPools {
		if err := add(id, pool.LedgerPath); err != nil {
			return err
		}
	}
	for _, protocol := range []string{"glm-coding-plan", "deepseek"} {
		pools, err := cfg.CompatibilityPools(protocol)
		if err != nil {
			return err
		}
		for id, pool := range pools {
			if err := add(id, pool.LedgerPath); err != nil {
				return err
			}
		}
	}
	return nil
}
