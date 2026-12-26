package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// ProviderQuotaPolicy is the shared, versioned policy decoded from plugin configuration.
type ProviderQuotaPolicy struct {
	CreatedOrder       uint64            `yaml:"created-order,omitempty" json:"-"`
	ProviderName       string            `yaml:"provider-name,omitempty" json:"provider-name,omitempty"`
	BindingNamespace   string            `yaml:"binding-namespace,omitempty" json:"binding-namespace,omitempty"`
	Enabled            bool              `yaml:"enabled" json:"enabled"`
	FiveHourPoints     quotameter.Amount `yaml:"five-hour-points" json:"five-hour-points"`
	WeeklyPoints       quotameter.Amount `yaml:"weekly-points" json:"weekly-points"`
	WeeklyCredits      quotameter.Amount `yaml:"weekly-credits" json:"weekly-credits"`
	LimitCNY           quotameter.Amount `yaml:"limit-cny,omitempty" json:"limit-cny,omitempty"`
	AllowedModels      []string          `yaml:"allowed-models" json:"allowed-models"`
	AccountID          string            `yaml:"account-id" json:"account-id"`
	PoolID             string            `yaml:"pool-id" json:"pool-id"`
	WeeklyAnchor       time.Time         `yaml:"weekly-anchor" json:"weekly-anchor"`
	LocalWeeklyWindow  bool              `yaml:"local-weekly-window,omitempty" json:"local-weekly-window,omitempty"`
	LedgerPath         string            `yaml:"ledger-path" json:"ledger-path"`
	Reservation        quotameter.Amount `yaml:"reservation" json:"reservation"`
	CalendarVersion    string            `yaml:"calendar-version" json:"calendar-version"`
	CalendarValidFrom  time.Time         `yaml:"calendar-valid-from" json:"calendar-valid-from"`
	CalendarValidUntil time.Time         `yaml:"calendar-valid-until" json:"calendar-valid-until"`
	CalendarSource     string            `yaml:"calendar-source" json:"calendar-source"`
	Holidays           []string          `yaml:"holidays" json:"holidays"`
	AccountProtection  struct {
		StopUsedPercent int `yaml:"stop-used-percent,omitempty" json:"stop-used-percent,omitempty"`
		StateTTLSeconds int `yaml:"state-ttl-seconds" json:"state-ttl-seconds"`
	} `yaml:"account-protection" json:"account-protection"`
}

// CalendarCovers reports whether there is verified holiday coverage at the given time.
func (p ProviderQuotaPolicy) CalendarCovers(at time.Time) bool {
	return p.CalendarVersion != "" && p.CalendarSource != "" && !p.CalendarValidFrom.IsZero() &&
		!at.Before(p.CalendarValidFrom) && at.Before(p.CalendarValidUntil)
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
	if provider == "codex" && !slices.Contains(c.CodexPoolProjectionIDs, p.BindingNamespace) {
		p.BindingNamespace = ""
	}
	if v.Enabled != nil {
		p.Enabled = *v.Enabled
	}
	if provider == "glm-coding-plan" {
		scope := provider
		if c.CompatibilityPoolProjectionID != "" {
			scope = c.CompatibilityPoolProjectionID
		}
		if models, configured := c.ConfiguredQuotaModels(scope); configured {
			p.AllowedModels = models
		}
	}
	return p, nil
}

// ValidateClients is shared by all complete configuration writes and startup.
func (c *Config) ValidateClients() error {
	if c == nil {
		return nil
	}
	if errSources := c.OfficialRateSources.Validate(); errSources != nil {
		return errSources
	}
	if errNames := c.ValidateOpenAICompatibilityNames(); errNames != nil {
		return errNames
	}
	pools, errPools := c.CodexPools()
	if errPools != nil {
		return errPools
	}
	if err := c.validateQuotaJournalNamespaces(); err != nil {
		return err
	}
	if err := c.ValidateCompatibilityPools(); err != nil {
		return err
	}
	if err := c.ValidateCodexPools(); err != nil {
		return err
	}
	ids := make([]string, 0, len(pools))
	ids = append(ids, c.CodexPoolProjectionIDs...)
	for id := range pools {
		ids = append(ids, id)
	}
	if err := c.SDKConfig.validateClients(c.OpenAICompatibility, ids...); err != nil {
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
		if p.AccountID == "" && (provider == "glm-coding-plan" || provider == "deepseek") {
			if pools, err := c.CompatibilityPools(provider); err == nil && len(pools) > 0 {
				continue
			}
		}
		if !p.Enabled && p.FiveHourPoints == 0 && p.WeeklyPoints == 0 && p.WeeklyCredits == 0 && p.LimitCNY == 0 {
			continue
		}
		if provider == "codex" && ((!p.Enabled && p.WeeklyCredits == 0) || (p.AccountID == "" && len(pools) > 0)) {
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
		if provider == "codex" && (p.AccountProtection.StopUsedPercent < 0 || p.AccountProtection.StopUsedPercent > 100) {
			return errors.New("codex account protection threshold must be in [0, 100]")
		}
		if provider == "glm-coding-plan" && (p.FiveHourPoints <= 0 || p.WeeklyPoints <= 0) {
			return errors.New("GLM requires positive shared point capacities")
		}
		if provider == "codex" && p.WeeklyCredits <= 0 {
			return errors.New("Codex requires a positive shared weekly-credits capacity")
		}
		if provider == "deepseek" && p.LimitCNY < 0 {
			return errors.New("DeepSeek local limit-cny must be nonnegative")
		}
		if p.LocalWeeklyWindow && (provider != "codex" || p.WeeklyAnchor.IsZero() || p.WeeklyAnchor.After(time.Now())) {
			return errors.New("a Codex local weekly window requires a weekly anchor at or before the current time")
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
