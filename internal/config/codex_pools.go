package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// CodexQuotaPool keeps a display name separate from its immutable accounting identity.
type CodexQuotaPool struct {
	Name                string `yaml:"name" json:"name"`
	ProviderQuotaPolicy `yaml:",inline"`
}

var codexPoolIDPattern = regexp.MustCompile(`^codex-pool-[a-z0-9][a-z0-9-]{0,63}$`)

func IsCodexPoolID(id string) bool { return codexPoolIDPattern.MatchString(id) }

func (c *Config) CodexPools() (map[string]CodexQuotaPool, error) {
	pools := map[string]CodexQuotaPool{}
	if c == nil {
		return pools, nil
	}
	v, exists := c.Plugins.Configs["codex-key-quota"]
	if !exists || v.Raw.Kind == 0 {
		return pools, nil
	}
	var root struct {
		Pools map[string]CodexQuotaPool `yaml:"pools"`
	}
	if err := v.Raw.Decode(&root); err != nil {
		return nil, fmt.Errorf("decode Codex pools: %w", err)
	}
	if root.Pools != nil {
		pools = root.Pools
	}
	return pools, nil
}

func (c *Config) codexPluginSettings() (map[string]any, error) {
	settings := map[string]any{}
	if c != nil {
		if v, ok := c.Plugins.Configs["codex-key-quota"]; ok && v.Raw.Kind != 0 {
			if err := v.Raw.Decode(&settings); err != nil {
				return nil, err
			}
		}
	}
	return settings, nil
}

func (c *Config) setCodexPluginSettings(settings map[string]any) error {
	var node yaml.Node
	if err := node.Encode(settings); err != nil {
		return err
	}
	var instance PluginInstanceConfig
	if err := node.Decode(&instance); err != nil {
		return err
	}
	if c.Plugins.Configs == nil {
		c.Plugins.Configs = map[string]PluginInstanceConfig{}
	}
	c.Plugins.Configs["codex-key-quota"] = instance
	return nil
}

func (c *Config) SetCodexPools(pools map[string]CodexQuotaPool) error {
	settings, err := c.codexPluginSettings()
	if err != nil {
		return err
	}
	if len(pools) == 0 {
		delete(settings, "pools")
	} else {
		settings["pools"] = pools
	}
	if account, _ := settings["account-id"].(string); account == "" {
		for _, pool := range pools {
			if pool.Enabled {
				settings["enabled"] = true
				break
			}
		}
	}
	return c.setCodexPluginSettings(settings)
}

// ProjectCodexPool adapts a named pool to the established single-pool accounting contract.
// The detached view cannot mutate another pool or the original client allocations.
func (c *Config) ProjectCodexPool(id string) (*Config, error) {
	if c == nil {
		return nil, errors.New("configuration unavailable")
	}
	projected := c.CloneForRuntime()
	if id == "codex" {
		return projected, nil
	}
	pools, err := c.CodexPools()
	if err != nil {
		return nil, err
	}
	pool, exists := pools[id]
	if !exists {
		return nil, errors.New("Codex provider not found")
	}
	policy := pool.ProviderQuotaPolicy
	policy.ProviderName = pool.Name
	policy.BindingNamespace = id
	var node yaml.Node
	if err := node.Encode(policy); err != nil {
		return nil, err
	}
	var fields map[string]any
	if err := node.Decode(&fields); err != nil {
		return nil, err
	}
	settings, err := c.codexPluginSettings()
	if err != nil {
		return nil, err
	}
	if storage, exists := settings["storage"]; exists {
		fields["storage"] = storage
	}
	if err := projected.setCodexPluginSettings(fields); err != nil {
		return nil, err
	}
	for key := range pools {
		projected.CodexPoolProjectionIDs = append(projected.CodexPoolProjectionIDs, key)
	}
	for i := range projected.Clients {
		client := &projected.Clients[i]
		client.Quotas.Codex = client.Quotas.CodexPools[id]
		client.Quotas.CodexPools = nil
	}
	return projected, nil
}

// MergeCodexPool copies only the selected policy and allocations from a detached view.
func (c *Config) MergeCodexPool(id string, projected *Config) error {
	if c == nil || projected == nil {
		return errors.New("configuration unavailable")
	}
	if projected.Plugins.Enabled {
		c.Plugins.Enabled = true
	}
	policy, err := projected.QuotaPolicy("codex")
	if err != nil {
		return err
	}
	pools, err := c.CodexPools()
	if err != nil {
		return err
	}
	if id == "codex" {
		settings, errSettings := projected.codexPluginSettings()
		if errSettings != nil {
			return errSettings
		}
		settings["pools"] = pools
		if err := c.setCodexPluginSettings(settings); err != nil {
			return err
		}
	} else {
		pool, exists := pools[id]
		if !exists {
			return errors.New("Codex provider not found")
		}
		pool.ProviderQuotaPolicy = policy
		pool.Name = policy.ProviderName
		pool.BindingNamespace = id
		pools[id] = pool
		if err := c.SetCodexPools(pools); err != nil {
			return err
		}
	}
	for i := range c.Clients {
		for _, view := range projected.Clients {
			if c.Clients[i].ID != view.ID {
				continue
			}
			if id == "codex" {
				c.Clients[i].Quotas.Codex = view.Quotas.Codex
			} else if view.Quotas.Codex == nil {
				delete(c.Clients[i].Quotas.CodexPools, id)
				if len(c.Clients[i].Quotas.CodexPools) == 0 {
					c.Clients[i].Quotas.CodexPools = nil
				}
			} else {
				if c.Clients[i].Quotas.CodexPools == nil {
					c.Clients[i].Quotas.CodexPools = map[string]*CodexClientQuota{}
				}
				c.Clients[i].Quotas.CodexPools[id] = view.Quotas.Codex
			}
		}
	}
	return nil
}

func (c *Config) CodexPolicyForAccount(account string) (string, ProviderQuotaPolicy, error) {
	var found ProviderQuotaPolicy
	id := ""
	if p, err := c.QuotaPolicy("codex"); err == nil && p.AccountID != "" && p.AccountID == account {
		id, found = "codex", p
	}
	pools, err := c.CodexPools()
	if err != nil {
		return "", found, err
	}
	for key, p := range pools {
		if p.AccountID == account {
			if id != "" {
				return "", found, errors.New("credential is bound to multiple Codex pools")
			}
			id, found = key, p.ProviderQuotaPolicy
			found.BindingNamespace = key
		}
	}
	if id == "" {
		return "", found, errors.New("selected credential does not match quota account")
	}
	return id, found, nil
}

func (c *Config) CodexClientQuota(client ClientConfig, account string) *CodexClientQuota {
	id, _, err := c.CodexPolicyForAccount(account)
	if err != nil {
		return nil
	}
	if id == "codex" {
		return client.Quotas.Codex
	}
	return client.Quotas.CodexPools[id]
}

const (
	CodexAccessPermissionDenied  = "provider_not_allowed"
	CodexAccessAllocationMissing = "quota_allocation_required"
	CodexAccessPolicyUnavailable = "quota_policy_unavailable"
)

func (c *Config) CodexClientAllowsAccount(clientID, account string) bool {
	return c.CodexClientAccountDenial(clientID, account) == ""
}

// CodexClientAccountDenial identifies the first unavailable admission requirement.
func (c *Config) CodexClientAccountDenial(clientID, account string) string {
	id, p, err := c.CodexPolicyForAccount(account)
	if err != nil || !p.Enabled {
		return CodexAccessPolicyUnavailable
	}
	for _, client := range c.Clients {
		if client.ID == clientID && !client.Disabled {
			if len(client.AllowedProviders) > 0 && !slices.Contains(client.AllowedProviders, id) {
				return CodexAccessPermissionDenied
			}
			if p.WeeklyCredits <= 0 {
				return CodexAccessPolicyUnavailable
			}
			q := c.CodexClientQuota(client, account)
			if q == nil || q.WeeklyCredits <= 0 {
				return CodexAccessAllocationMissing
			}
			return ""
		}
	}
	return CodexAccessPermissionDenied
}

func (c *Config) ValidateCodexPools() error {
	pools, err := c.CodexPools()
	if err != nil {
		return err
	}
	names, accounts, paths := map[string]string{}, map[string]string{}, map[string]string{}
	nameExists := func(name string) bool {
		for existing := range names {
			if strings.EqualFold(existing, name) {
				return true
			}
		}
		return false
	}
	for _, entry := range c.OpenAICompatibility {
		if name := strings.TrimSpace(entry.Name); name != "" && strings.TrimSpace(entry.BaseURL) != "" {
			names[name] = "API provider"
		}
	}
	if root, errRoot := c.QuotaPolicy("codex"); errRoot == nil {
		if root.AccountID != "" {
			name := strings.TrimSpace(root.ProviderName)
			if name == "" {
				name = "Codex"
			}
			if nameExists(name) {
				return errors.New("duplicate provider name")
			}
			names[name] = "codex"
		}
		if root.AccountID != "" {
			accounts[root.AccountID] = "codex"
		}
		if root.LedgerPath != "" {
			path, _ := filepath.Abs(root.LedgerPath)
			paths[strings.ToLower(filepath.Clean(path))] = "codex"
		}
	}
	for id, pool := range pools {
		if !IsCodexPoolID(id) || pool.AccountID == "" || strings.TrimSpace(pool.Name) == "" {
			return errors.New("Codex providers require a stable ID, name and connection")
		}
		name := strings.TrimSpace(pool.Name)
		if nameExists(name) {
			return fmt.Errorf("duplicate provider name %q", pool.Name)
		}
		names[name] = id
		if accounts[pool.AccountID] != "" {
			return errors.New("credential is already bound to a Codex provider")
		}
		accounts[pool.AccountID] = id
		if pool.LedgerPath != "" {
			path, errPath := filepath.Abs(pool.LedgerPath)
			if errPath != nil {
				return errPath
			}
			key := strings.ToLower(filepath.Clean(path))
			if paths[key] != "" {
				return errors.New("Codex pools must use distinct financial journals")
			}
			paths[key] = id
		}
		view, errView := c.ProjectCodexPool(id)
		if errView != nil {
			return errView
		}
		if errView = view.ValidateClients(); errView != nil {
			return fmt.Errorf("invalid Codex provider %s: %w", id, errView)
		}
	}
	for _, client := range c.Clients {
		for id, quota := range client.Quotas.CodexPools {
			if _, exists := pools[id]; !exists {
				return errors.New("client allocation references an unknown Codex provider")
			}
			if quota != nil && (quota.WeeklyCredits < 0 || quota.WeeklyUSD != 0) {
				return errors.New("Codex pool allocations require nonnegative local credits")
			}
		}
	}
	return nil
}
