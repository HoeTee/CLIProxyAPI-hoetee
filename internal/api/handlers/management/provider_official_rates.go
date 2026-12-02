package management

import (
	"errors"
	"net/http"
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

type officialRateStatus struct {
	Profile      string                  `json:"profile,omitempty"`
	Snapshot     *providerrates.Snapshot `json:"snapshot,omitempty"`
	MissingRates []string                `json:"missing_rates,omitempty"`
	CanSync      bool                    `json:"can_sync"`
	Bootstrap    bool                    `json:"bootstrap,omitempty"`
	Models       []glmModelStatus        `json:"models,omitempty"`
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
	if profile == "" || store == nil {
		return &officialRateStatus{Profile: profile}
	}
	snapshot := store.Snapshot(profile)
	status := &officialRateStatus{Profile: profile, Snapshot: &snapshot, CanSync: manager != nil && !cfg.Home.Enabled}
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
