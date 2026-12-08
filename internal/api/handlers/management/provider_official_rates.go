package management

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const syncOfficialRatesOperation = "sync-official-rates"

type officialRateRule struct {
	Model       string `json:"model"`
	Unit        string `json:"unit"`
	Basis       string `json:"basis,omitempty"`
	Input       string `json:"input,omitempty"`
	CachedInput string `json:"cached_input,omitempty"`
	Output      string `json:"output,omitempty"`
	PeakInput   string `json:"peak_input,omitempty"`
	PeakCached  string `json:"peak_cached_input,omitempty"`
	PeakOutput  string `json:"peak_output,omitempty"`
	Note        string `json:"note,omitempty"`
}

type officialRateStatus struct {
	Profile          string                  `json:"profile,omitempty"`
	Source           string                  `json:"source,omitempty"`
	ConfiguredSource string                  `json:"configured_source,omitempty"`
	DefaultSource    string                  `json:"default_source,omitempty"`
	Snapshot         *providerrates.Snapshot `json:"snapshot,omitempty"`
	MissingRates     []string                `json:"missing_rates,omitempty"`
	CanSync          bool                    `json:"can_sync"`
	Bootstrap        bool                    `json:"bootstrap,omitempty"`
	Models           []glmModelStatus        `json:"models,omitempty"`
	Rules            []officialRateRule      `json:"rules,omitempty"`
}

// SetOfficialRateStore connects the console to the same rate snapshots as the meter.
func (h *Handler) SetOfficialRateStore(store *providerrates.Store) {
	h.mu.Lock()
	h.officialRateStore = store
	h.mu.Unlock()
}

func officialRateConnection(cfg *config.Config, manager *coreauth.Manager, provider string) (string, *coreauth.Auth) {
	policy, _ := cfg.QuotaPolicy(provider)
	var connection *coreauth.Auth
	if manager != nil && policy.AccountID != "" {
		for _, auth := range manager.List() {
			if auth == nil || quotaSetupAccount(auth) != policy.AccountID {
				continue
			}
			key := authProviderKey(auth)
			if cfg.ProtocolProvider(key) != provider || (cfg.CompatibilityPoolProjectionID != "" && key != cfg.CompatibilityPoolProjectionID) {
				continue
			}
			connection = auth
			break
		}
	}
	if provider == "deepseek" {
		return providerrates.DeepSeek, connection
	}
	if provider == "codex" && connection != nil {
		return helps.CodexOfficialRateProfile(connection), connection
	}
	return "", connection
}

func officialRatePolicyStatus(store *providerrates.Store, cfg *config.Config, manager *coreauth.Manager, provider string) *officialRateStatus {
	if provider != "codex" && provider != "deepseek" {
		return nil
	}
	profile, auth := officialRateConnection(cfg, manager, provider)
	if profile == "" {
		return &officialRateStatus{Profile: profile}
	}
	defaultSource := providerrates.DefaultSourceURL(profile)
	configuredSource := ""
	if store != nil {
		configuredSource = store.ConfiguredSources()[profile]
	}
	if configuredSource == "" && cfg != nil {
		configuredSource = cfg.OfficialRateSources.ProviderOverrides()[profile]
	}
	activeSource := defaultSource
	if store != nil {
		activeSource = store.SourceURL(profile)
	} else if configuredSource != "" {
		activeSource = configuredSource
	}
	if store == nil {
		return &officialRateStatus{
			Profile:          profile,
			Source:           activeSource,
			ConfiguredSource: configuredSource,
			DefaultSource:    defaultSource,
		}
	}
	snapshot := store.Snapshot(profile)
	if snapshot.Source == "" {
		snapshot.Source = activeSource
	}
	status := &officialRateStatus{
		Profile:          profile,
		Source:           activeSource,
		ConfiguredSource: configuredSource,
		DefaultSource:    defaultSource,
		Snapshot:         &snapshot,
		CanSync:          manager != nil && !cfg.Home.Enabled,
		Rules:            officialRateRules(store, cfg, auth, provider, profile),
	}
	if auth != nil {
		policy, errPolicy := cfg.QuotaPolicy(provider)
		if errPolicy != nil {
			return status
		}
		base := quotameter.Rates{Provider: provider, Version: quotameter.CurrentRateVersion, DispatchAt: time.Now(),
			CalendarVersion: policy.CalendarVersion, CalendarSource: policy.CalendarSource,
			CalendarValidFrom: policy.CalendarValidFrom, CalendarValidUntil: policy.CalendarValidUntil, Holidays: policy.Holidays}
		rates := helps.OfficialProviderRates(cfg, auth, base)
		for _, model := range quotaSetupModels(manager, auth) {
			if _, errPrice := rates.Price(model, "standard"); errPrice != nil {
				status.MissingRates = append(status.MissingRates, model)
			}
		}
	}
	return status
}

func rateBasis(divisor int64) string {
	switch divisor {
	case 1_000_000:
		return "per_1m_tokens"
	case 10_000:
		return "per_10k_tokens"
	default:
		if divisor > 0 {
			return fmt.Sprintf("per_%d_tokens", divisor)
		}
		return ""
	}
}

func officialRateRules(store *providerrates.Store, cfg *config.Config, auth *coreauth.Auth, provider, profile string) []officialRateRule {
	standard, peak, ok := store.RatePrices(profile)
	if !ok {
		switch provider {
		case "codex":
			base := quotameter.Rates{Provider: provider, Version: quotameter.CurrentRateVersion, DispatchAt: time.Now()}
			rates := helps.OfficialProviderRates(cfg, auth, base)
			if len(rates.Catalog) == 0 {
				_ = rates.Freeze()
			}
			standard = rates.Catalog
		case "deepseek":
			shanghai := time.FixedZone("Asia/Shanghai", 8*60*60)
			offPeakAt := time.Date(2026, 11, 15, 10, 0, 0, 0, shanghai)
			peakAt := time.Date(2026, 11, 16, 10, 0, 0, 0, shanghai)
			resolve := func(at time.Time) map[string]quotameter.Price {
				base := quotameter.Rates{
					Provider:           provider,
					Version:            quotameter.CurrentRateVersion,
					DispatchAt:         at,
					CalendarVersion:    "builtin",
					CalendarSource:     "builtin",
					CalendarValidFrom:  at.Add(-24 * time.Hour),
					CalendarValidUntil: at.Add(24 * time.Hour),
				}
				rates := helps.OfficialProviderRates(cfg, auth, base)
				if len(rates.Catalog) == 0 {
					_ = rates.Freeze()
				}
				return rates.Catalog
			}
			standard = resolve(offPeakAt)
			peak = resolve(peakAt)
		}
	}
	if len(standard) == 0 {
		return nil
	}
	unit := "Credits"
	if provider == "deepseek" {
		unit = "CNY"
	}
	rules := make([]officialRateRule, 0, len(standard))
	for key, price := range standard {
		model, speed, found := strings.Cut(key, ":")
		if found && speed != "standard" {
			continue
		}
		basis := rateBasis(price.Divisor)
		if basis == "" {
			basis = "per_1m_tokens"
		}
		rule := officialRateRule{
			Model:       model,
			Unit:        unit,
			Basis:       basis,
			Input:       price.Input,
			CachedInput: price.Cached,
			Output:      price.Output,
		}
		if provider == "codex" {
			if fast, hasFast := standard[model+":fast"]; hasFast && fast.Multiplier != "" && fast.Multiplier != "1" {
				rule.Note = "fast: " + fast.Multiplier + "x"
			}
		} else if provider == "deepseek" {
			if peakPrice, hasPeak := peak[key]; hasPeak {
				rule.PeakInput = peakPrice.Input
				rule.PeakCached = peakPrice.Cached
				rule.PeakOutput = peakPrice.Output
			}
		}
		rules = append(rules, rule)
	}
	slices.SortFunc(rules, func(a, b officialRateRule) int {
		return strings.Compare(a.Model, b.Model)
	})
	return rules
}

func (h *Handler) syncOfficialProviderRates(c *gin.Context, cfg *config.Config, manager *coreauth.Manager, provider string) {
	if provider == glmquota.ProviderName {
		snapshot, err := h.refreshGLMRates(c.Request.Context(), cfg)
		if errors.Is(err, errGLMRateCatalogUnavailable) {
			quotaFailure(c, http.StatusServiceUnavailable, "quota.rate_catalog_unavailable", err.Error())
			return
		}
		respondOfficialRateSync(c, glmOfficialSnapshot(snapshot), err)
		return
	}
	if provider != "codex" && provider != "deepseek" {
		quotaFailure(c, http.StatusBadRequest, "quota.unsupported_rate_operation", "official rate synchronization is unavailable for this provider")
		return
	}
	h.mu.Lock()
	store := h.officialRateStore
	h.mu.Unlock()
	if store == nil {
		quotaFailure(c, http.StatusServiceUnavailable, "quota.rate_catalog_unavailable", "official rate catalog is unavailable")
		return
	}
	profile, _ := officialRateConnection(cfg, manager, provider)
	if profile == "" {
		quotaFailure(c, http.StatusConflict, "quota.rate_profile_unavailable", "a saved Codex connection is required to identify its rate card")
		return
	}
	client := helps.NewProxyAwareHTTPClient(c.Request.Context(), cfg, nil, 0)
	snapshot, err := store.Sync(c.Request.Context(), profile, client)
	respondOfficialRateSync(c, snapshot, err)
}

func respondOfficialRateSync(c *gin.Context, snapshot providerrates.Snapshot, err error) {
	response := gin.H{"synced": err == nil, "snapshot": snapshot}
	if err != nil {
		response["error"] = "official rate synchronization failed; previously verified rates remain active"
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, response)
}
