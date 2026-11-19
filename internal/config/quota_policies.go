package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// ProviderQuotaPolicy is the shared, versioned policy decoded from plugin configuration.
type ProviderQuotaPolicy struct {
	Enabled            bool              `yaml:"enabled" json:"enabled"`
	FiveHourPoints     quotameter.Amount `yaml:"five-hour-points" json:"five-hour-points"`
	WeeklyPoints       quotameter.Amount `yaml:"weekly-points" json:"weekly-points"`
	WeeklyCredits      quotameter.Amount `yaml:"weekly-credits" json:"weekly-credits"`
	AllowedModels      []string          `yaml:"allowed-models" json:"allowed-models"`
	AccountID          string            `yaml:"account-id" json:"account-id"`
	PoolID             string            `yaml:"pool-id" json:"pool-id"`
	WeeklyAnchor       time.Time         `yaml:"weekly-anchor" json:"weekly-anchor"`
	LedgerPath         string            `yaml:"ledger-path" json:"ledger-path"`
	Reservation        quotameter.Amount `yaml:"reservation" json:"reservation"`
	CalendarVersion    string            `yaml:"calendar-version" json:"calendar-version"`
	CalendarValidFrom  time.Time         `yaml:"calendar-valid-from" json:"calendar-valid-from"`
	CalendarValidUntil time.Time         `yaml:"calendar-valid-until" json:"calendar-valid-until"`
	CalendarSource     string            `yaml:"calendar-source" json:"calendar-source"`
	Holidays           []string          `yaml:"holidays" json:"holidays"`
	AccountProtection  struct {
		StopUsedPercent int `yaml:"stop-used-percent" json:"stop-used-percent"`
		StateTTLSeconds int `yaml:"state-ttl-seconds" json:"state-ttl-seconds"`
	} `yaml:"account-protection" json:"account-protection"`
}

func (c *Config) QuotaPolicy(provider string) (ProviderQuotaPolicy, error) {
	provider = quotameter.CanonicalProvider(provider)
	var p ProviderQuotaPolicy
	id := provider + "-key-quota"
	if provider == "glm-coding-plan" {
		id = "glm-key-quota"
	}
	if c == nil {
		return p, errors.New("configuration is unavailable")
	}
	v, ok := c.Plugins.Configs[id]
	if !ok {
		return p, errors.New("quota policy is not configured")
	}
	if err := v.Raw.Decode(&p); err != nil {
		return p, err
	}
	if v.Enabled != nil {
		p.Enabled = *v.Enabled
	}
	return p, nil
}

// ValidateClients is shared by all complete configuration writes and startup.
func (c *Config) ValidateClients() error {
	if c == nil {
		return nil
	}
	if err := c.SDKConfig.ValidateClients(); err != nil {
		return err
	}
	ledgerPaths := map[string]string{}
	for _, provider := range []string{"glm-coding-plan", "codex", "deepseek"} {
		p, err := c.QuotaPolicy(provider)
		if err != nil {
			id := provider + "-key-quota"
			if provider == "glm-coding-plan" {
				id = "glm-key-quota"
			}
			if _, exists := c.Plugins.Configs[id]; exists {
				return fmt.Errorf("invalid %s policy: %w", provider, err)
			}
			for _, client := range c.Clients {
				if provider == "codex" && client.Quotas.Codex != nil && client.Quotas.Codex.WeeklyCredits > 0 {
					return fmt.Errorf("%s shared policy is required", provider)
				}
				if provider == "glm-coding-plan" && client.Quotas.GLM != nil && ((client.Quotas.GLM.FiveHourPoints != nil && *client.Quotas.GLM.FiveHourPoints > 0) || (client.Quotas.GLM.WeeklyPoints != nil && *client.Quotas.GLM.WeeklyPoints > 0)) {
					return fmt.Errorf("%s shared policy is required", provider)
				}
			}
			if provider == "deepseek" {
				if _, errTotals := c.quotaAllocationTotals(provider, false); errTotals != nil {
					return errTotals
				}
			}
			continue
		}
		if p.LedgerPath != "" {
			path, errPath := filepath.Abs(p.LedgerPath)
			if errPath != nil {
				return errPath
			}
			key := strings.ToLower(filepath.Clean(path))
			if previous, exists := ledgerPaths[key]; exists {
				return fmt.Errorf("%s and %s must use distinct financial journals", previous, provider)
			}
			ledgerPaths[key] = provider
			if c.AuthDir != "" {
				bindingPath, errBinding := filepath.Abs(filepath.Join(c.AuthDir, "managed-quota", "bindings.ndjson"))
				if errBinding != nil {
					return errBinding
				}
				if strings.EqualFold(path, bindingPath) {
					return errors.New("financial journal must differ from the quota binding journal")
				}
			}
		}
		if provider == "codex" && (p.AccountProtection.StopUsedPercent <= 0 || p.AccountProtection.StopUsedPercent > 100) {
			return errors.New("codex account protection threshold must be in (0, 100]")
		}
		if provider == "glm-coding-plan" && (p.FiveHourPoints <= 0 || p.WeeklyPoints <= 0 || len(p.AllowedModels) == 0) {
			return errors.New("GLM requires positive shared point capacities and allowed-models")
		}
		if provider == "codex" && p.WeeklyCredits <= 0 {
			return errors.New("Codex requires a positive shared weekly-credits capacity")
		}
		if provider == "deepseek" && p.CalendarVersion != "" {
			if p.CalendarSource == "" || p.CalendarValidFrom.IsZero() || !p.CalendarValidUntil.After(p.CalendarValidFrom) {
				return errors.New("DeepSeek calendar requires a source and ordered verified coverage dates")
			}
			for _, holiday := range p.Holidays {
				day, errDate := time.ParseInLocation("2006-01-02", holiday, time.FixedZone("Asia/Shanghai", 8*3600))
				if errDate != nil || day.Before(p.CalendarValidFrom) || !day.Before(p.CalendarValidUntil) {
					return errors.New("DeepSeek holiday is invalid or outside verified calendar coverage")
				}
			}
		}
		if _, errTotals := c.quotaAllocationTotals(provider, true); errTotals != nil {
			return errTotals
		}
	}
	return nil
}
