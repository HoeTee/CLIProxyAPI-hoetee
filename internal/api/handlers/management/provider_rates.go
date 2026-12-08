package management

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
)

var errGLMRateCatalogUnavailable = errors.New("GLM rate catalog is unavailable")

func (h *Handler) SetGLMRateStore(store *glmrates.Store) {
	h.mu.Lock()
	h.glmRateStore = store
	h.mu.Unlock()
}

func (h *Handler) GetGLMRates(c *gin.Context) {
	h.mu.Lock()
	store, cfg := h.glmRateStore, h.cfg.CloneForRuntime()
	h.mu.Unlock()
	if store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "GLM rate catalog is unavailable"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, glmRateResponseWithStore(store.Snapshot(), store, cfg, false))
}

func (h *Handler) SyncGLMRates(c *gin.Context) {
	h.mu.Lock()
	store, cfg := h.glmRateStore, h.cfg.CloneForRuntime()
	h.mu.Unlock()
	snapshot, errSync := h.refreshGLMRates(c.Request.Context(), cfg)
	if errors.Is(errSync, errGLMRateCatalogUnavailable) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": errSync.Error()})
		return
	}
	result := glmRateResponseWithStore(snapshot, store, cfg, errSync == nil)
	if errSync != nil {
		result["error"] = "Official rate synchronization failed; previously verified rates remain active"
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}

func (h *Handler) refreshGLMRates(ctx context.Context, cfg *config.Config) (glmrates.Snapshot, error) {
	h.mu.Lock()
	store, client := h.glmRateStore, h.glmRateHTTPClient
	h.mu.Unlock()
	if store == nil {
		return glmrates.Snapshot{}, errGLMRateCatalogUnavailable
	}
	if client == nil {
		client = helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0)
	}
	return store.Sync(ctx, client)
}

func glmOfficialSnapshot(snapshot glmrates.Snapshot) providerrates.Snapshot {
	return providerrates.Snapshot{
		Profile: glmquota.ProviderName, Source: snapshot.Catalog.Source, Version: snapshot.Catalog.Version,
		UpdatedAt: snapshot.Catalog.UpdatedAt, LastCheckedAt: snapshot.LastCheckedAt,
		LastSuccessAt: snapshot.LastSuccessAt, LastError: snapshot.LastError,
	}
}

func glmRateSources(store *glmrates.Store, cfg *config.Config) (active, configured, builtIn string) {
	builtIn = glmrates.DocumentURL
	if store != nil {
		configured = store.ConfiguredSourceURL()
	}
	if configured == "" && cfg != nil {
		configured = cfg.OfficialRateSources.Normalize().GLMCodingPlan
	}
	active = builtIn
	if store != nil {
		active = store.SourceURL()
	} else if configured != "" {
		active = configured
	}
	return active, configured, builtIn
}

func glmOfficialRateStatus(store *glmrates.Store, cfg *config.Config) *officialRateStatus {
	activeSource, configuredSource, defaultSource := glmRateSources(store, cfg)
	status := &officialRateStatus{
		Profile:          glmquota.ProviderName,
		Source:           activeSource,
		ConfiguredSource: configuredSource,
		DefaultSource:    defaultSource,
	}
	if store == nil {
		return status
	}
	snapshot := store.Snapshot()
	view := glmOfficialSnapshot(snapshot)
	if snapshot.Bootstrap || view.Source == "" {
		view.Source = activeSource
	}
	status.Snapshot = &view
	status.Bootstrap = snapshot.Bootstrap
	status.CanSync = !cfg.Home.Enabled
	policy, errPolicy := cfg.QuotaPolicy(glmquota.ProviderName)
	status.Models = glmModelReadiness(snapshot, cfg, policy, errPolicy == nil)
	status.Rules = glmOfficialRateRules(snapshot.Catalog, time.Now())
	return status
}

func glmOfficialRateRules(catalog glmrates.Catalog, now time.Time) []officialRateRule {
	if len(catalog.Models) == 0 {
		return nil
	}
	unit := catalog.Unit
	if unit == "" {
		unit = "points"
	}
	basis := rateBasis(catalog.Divisor)
	note := ""
	if mult := trimDecimalZeros(catalog.OffPeakMultiplier); mult != "" && mult != "1" {
		note = "off-peak: " + mult + "x"
	}
	rules := make([]officialRateRule, 0, len(catalog.Models))
	for model, rate := range catalog.Models {
		if promotion := rate.Promotion; promotion != nil && (now.Before(promotion.StartsAt) || !now.Before(promotion.EndsAt)) {
			rate.Input, rate.Cached, rate.Output = promotion.OriginalInput, promotion.OriginalCached, promotion.OriginalOutput
		}
		rules = append(rules, officialRateRule{
			Model:       model,
			Unit:        unit,
			Basis:       basis,
			Input:       rate.Input,
			CachedInput: rate.Cached,
			Output:      rate.Output,
			Note:        note,
		})
	}
	slices.SortFunc(rules, func(a, b officialRateRule) int {
		return strings.Compare(a.Model, b.Model)
	})
	return rules
}

func trimDecimalZeros(value string) string {
	if !strings.Contains(value, ".") {
		return value
	}
	trimmed := strings.TrimRight(value, "0")
	return strings.TrimRight(trimmed, ".")
}

func glmRateResponse(snapshot glmrates.Snapshot, cfg *config.Config, synced bool) gin.H {
	return glmRateResponseWithStore(snapshot, nil, cfg, synced)
}

func glmRateResponseWithStore(snapshot glmrates.Snapshot, store *glmrates.Store, cfg *config.Config, synced bool) gin.H {
	activeSource, configuredSource, defaultSource := glmRateSources(store, cfg)
	if snapshot.Bootstrap || snapshot.Catalog.Source == "" {
		snapshot.Catalog.Source = activeSource
	}
	names := make([]string, 0, len(snapshot.Catalog.Models))
	for name := range snapshot.Catalog.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	policy, errPolicy := cfg.QuotaPolicy(glmquota.ProviderName)
	configured := errPolicy == nil
	models := glmModelReadiness(snapshot, cfg, policy, configured)
	resp := gin.H{"snapshot": snapshot, "synced": synced, "available_models": names, "models": models,
		"policy_configured": configured, "revision": quotaConfigRevision(cfg), "enabled_models": append([]string{}, policy.AllowedModels...),
		"source": activeSource, "default_source": defaultSource}
	if configuredSource != "" {
		resp["configured_source"] = configuredSource
	}
	return resp
}

type glmModelStatus struct {
	Name              string `json:"name"`
	Alias             string `json:"alias"`
	Configured        bool   `json:"configured"`
	Enabled           bool   `json:"enabled"`
	Priced            bool   `json:"priced"`
	Callable          bool   `json:"callable"`
	UnavailableReason string `json:"unavailable_reason"`
}

func glmModelReadiness(snapshot glmrates.Snapshot, cfg *config.Config, policy config.ProviderQuotaPolicy, policyConfigured bool) []glmModelStatus {
	allowed := map[string]bool{}
	for _, name := range policy.AllowedModels {
		allowed[name] = true
	}
	type configuredModel struct {
		name, alias       string
		providerEnabled   bool
		credentialEnabled bool
	}
	configured := []configuredModel{}
	seen := map[string]int{}
	if cfg != nil {
		for _, provider := range cfg.OpenAICompatibility {
			if provider.BillingProvider() != glmquota.ProviderName ||
				(cfg.CompatibilityPoolProjectionID != "" && provider.ProviderKey() != cfg.CompatibilityPoolProjectionID) {
				continue
			}
			credentialEnabled := false
			for _, credential := range provider.APIKeyEntries {
				if strings.TrimSpace(credential.APIKey) != "" && (credential.Weight == nil || *credential.Weight > 0) {
					credentialEnabled = true
					break
				}
			}
			for _, model := range provider.Models {
				name := strings.TrimSpace(model.Name)
				if name == "" {
					continue
				}
				index, exists := seen[name]
				if !exists {
					index = len(configured)
					seen[name] = index
					configured = append(configured, configuredModel{name: name, alias: model.Alias})
				}
				configured[index].providerEnabled = configured[index].providerEnabled || !provider.Disabled
				configured[index].credentialEnabled = configured[index].credentialEnabled || !provider.Disabled && credentialEnabled
			}
		}
	}
	models := make([]glmModelStatus, 0, len(configured))
	for _, model := range configured {
		_, priced := snapshot.Catalog.Models[model.name]
		enabled := !policyConfigured || allowed[model.name]
		reason := ""
		switch {
		case !priced:
			reason = "rate_unverified"
		case !policyConfigured:
			reason = "policy_unconfigured"
		case !policy.Enabled:
			reason = "policy_disabled"
		case !enabled:
			reason = "model_disabled"
		case !model.providerEnabled:
			reason = "provider_disabled"
		case !model.credentialEnabled:
			reason = "credential_unavailable"
		}
		models = append(models, glmModelStatus{Name: model.name, Alias: model.alias, Configured: true,
			Enabled: enabled, Priced: priced, Callable: reason == "", UnavailableReason: reason})
	}
	return models
}

// reconcileGLMModelIntent updates the existing enable intent in the same save as inventory.
func reconcileGLMModelIntent(previous, next *config.Config) error {
	policy, errPolicy := previous.QuotaPolicy("glm-coding-plan")
	if errPolicy != nil {
		return nil
	}
	modelSet := func(cfg *config.Config) map[string]bool {
		out := map[string]bool{}
		for _, provider := range cfg.OpenAICompatibility {
			if strings.EqualFold(strings.TrimSpace(provider.Name), glmquota.ProviderName) && glmquota.IsOfficialEndpoint(provider.BaseURL) {
				for _, model := range provider.Models {
					if name := strings.TrimSpace(model.Name); name != "" {
						out[name] = true
					}
				}
			}
		}
		return out
	}
	before, after := modelSet(previous), modelSet(next)
	unchanged := len(before) == len(after)
	for name := range before {
		unchanged = unchanged && after[name]
	}
	if unchanged || len(after) == 0 {
		return nil
	}
	enabled := map[string]bool{}
	for _, name := range policy.AllowedModels {
		if after[name] {
			enabled[name] = true
		}
	}
	for name := range after {
		if !before[name] {
			enabled[name] = true
		}
	}
	policy.AllowedModels = make([]string, 0, len(enabled))
	for name := range enabled {
		policy.AllowedModels = append(policy.AllowedModels, name)
	}
	sort.Strings(policy.AllowedModels)
	return quotaSetupSetPolicy(next, "glm-key-quota", policy)
}
