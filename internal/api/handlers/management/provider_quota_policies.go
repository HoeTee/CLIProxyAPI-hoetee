package management

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	"gopkg.in/yaml.v3"
)

const (
	quotaAutoRefreshCooldown      = 30 * time.Second
	quotaUpstreamUnverifiedReason = "upstream status is unverified, expired or restricted"
)

// QuotaRuntimeState is supplied by the enforcing meter, never inferred from a save.
type QuotaRuntimeState struct {
	Applied  bool           `json:"-"`
	Active   bool           `json:"active"`
	Reason   string         `json:"reason,omitempty"`
	Summary  any            `json:"summary,omitempty"`
	Clients  map[string]any `json:"-"`
	Upstream any            `json:"upstream,omitempty"`
}

// SetQuotaPolicyState connects management status to the actual admission engine.
func (h *Handler) SetQuotaPolicyState(read func(context.Context, string, *config.Config) (QuotaRuntimeState, error)) {
	h.mu.Lock()
	h.quotaPolicyState = read
	h.mu.Unlock()
}

type providerPolicyClient struct {
	ID               string          `json:"id"`
	DisplayName      string          `json:"display_name"`
	TenantID         string          `json:"tenant_id"`
	TenantName       string          `json:"tenant_name"`
	Disabled         bool            `json:"disabled"`
	AllowedProviders []string        `json:"allowed_providers"`
	Policy           json.RawMessage `json:"policy"`
	Usage            any             `json:"usage,omitempty"`
}

func quotaProvider(provider string) (plugin, field string, ok bool) {
	if namedCodexProvider(provider) {
		return "codex-key-quota", "codex", true
	}
	switch provider {
	case "codex":
		return "codex-key-quota", "codex", true
	case "deepseek":
		return deepSeekQuotaPluginID, "deepseek", true
	case "glm-coding-plan", "glm":
		return "glm-key-quota", "glm", true
	default:
		return "", "", false
	}
}

func (h *Handler) resolveQuotaProvider(id string) (string, string, bool) {
	h.mu.Lock()
	cfg := h.cfg
	h.mu.Unlock()
	return quotaProvider(cfg.ProtocolProvider(quotaProtocolProvider(id)))
}

func quotaConfigRevision(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	// Include private persisted fields (notably downstream key digests) in the
	// digest without returning them. Two stale tabs must not both rotate a key.
	body, err := yaml.Marshal(cfg)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func visibleQuotaPolicy(cfg *config.Config, plugin string) map[string]any {
	out := map[string]any{}
	if cfg == nil {
		return out
	}
	settings, err := pluginConfigJSONObject(cfg.Plugins.Configs[plugin])
	if err != nil {
		return out
	}
	for _, key := range quotaPolicyKeys(plugin) {
		if value, ok := settings[key]; ok {
			switch key {
			case "five-hour-points", "weekly-points", "weekly-credits", "reservation":
				out[key] = fmt.Sprint(value)
			case "limit-cny":
				if value == nil {
					continue
				}
				formatted := strings.TrimSpace(fmt.Sprint(value))
				if formatted != "" && formatted != "0" {
					out[key] = formatted
				}
			default:
				out[key] = value
			}
		}
	}
	if plugin == "glm-key-quota" {
		if p, err := cfg.QuotaPolicy("glm-coding-plan"); err == nil {
			out["allowed-models"] = p.AllowedModels
		}
	}
	return out
}

func quotaPolicyKeys(plugin string) []string {
	switch plugin {
	case "glm-key-quota":
		return []string{"five-hour-points", "weekly-points", "allowed-models", "weekly-anchor", "account-id", "pool-id", "ledger-path", "reservation", "account-protection"}
	case "codex-key-quota":
		return []string{"weekly-credits", "weekly-anchor", "local-weekly-window", "account-id", "pool-id", "ledger-path", "reservation", "account-protection"}
	default:
		return []string{"limit-cny", "account-id", "pool-id", "ledger-path", "reservation", "calendar-version", "calendar-source", "calendar-valid-from", "calendar-valid-until", "holidays", "account-protection"}
	}
}

func quotaClientPolicy(client config.ClientConfig, field string) json.RawMessage {
	data, err := json.Marshal(client.Quotas)
	if err != nil {
		return nil
	}
	var policies map[string]json.RawMessage
	if json.Unmarshal(data, &policies) != nil {
		return nil
	}
	return policies[field]
}

func (h *Handler) quotaPolicyResponse(ctx context.Context, provider string) (gin.H, error) {
	return h.quotaPolicyResponseForSnapshot(ctx, provider, nil, nil, false)
}

func (h *Handler) quotaPolicyResponseForSnapshot(ctx context.Context, provider string, saved *config.Config, observed *helps.ManagedUpstreamState, includeRates bool) (gin.H, error) {
	plugin, field, ok := h.resolveQuotaProvider(provider)
	if !ok {
		return nil, errors.New("unsupported provider")
	}
	h.mu.Lock()
	if h.cfg == nil && saved == nil {
		h.mu.Unlock()
		return nil, errors.New("configuration unavailable")
	}
	cfg := saved
	if cfg == nil {
		cfg = h.cfg.CloneForRuntime()
	}
	runtime := h.runtimeConfig
	readState := h.quotaPolicyState
	store, glmStore, manager := h.officialRateStore, h.glmRateStore, h.authManager
	h.mu.Unlock()
	revision := quotaConfigRevision(cfg)
	originalAccess := map[string][]string{}
	for _, client := range cfg.Clients {
		originalAccess[client.ID] = append([]string{}, client.AllowedProviders...)
	}
	var errScope error
	cfg, errScope = quotaScopedConfig(cfg, provider)
	if errScope != nil {
		return nil, errScope
	}
	if runtime != nil {
		runtime, _ = quotaScopedConfig(runtime, provider)
	}
	protocol := cfg.ProtocolProvider(quotaProtocolProvider(provider))
	state := QuotaRuntimeState{Reason: "quota engine status unavailable; managed requests remain paused"}
	reasonCode := "quota.runtime_unavailable"
	if readState != nil {
		var err error
		state, err = readState(ctx, protocol, cfg)
		if err != nil {
			state = QuotaRuntimeState{Reason: "quota ledger or runtime status unavailable"}
		} else if state.Active {
			reasonCode = ""
		} else {
			reasonCode = "quota.not_ready"
		}
	}
	upstream, _ := state.Upstream.(helps.ManagedUpstreamState)
	if observed != nil && !observed.ObservedAt.Before(upstream.ObservedAt) {
		upstream = *observed
	}
	assessment, err := cfg.AssessQuota(protocol, config.QuotaUpstreamEvidence{
		Provider: upstream.Provider, AccountID: upstream.AccountID, PoolID: upstream.PoolID,
		ObservedAt: upstream.ObservedAt, WeeklyReset: upstream.WeeklyReset,
		Verified:            upstream.Source != "" && upstream.UsedPercent >= 0 && upstream.UsedPercent <= 100,
		CodexNoWeeklyWindow: upstream.CodexNoWeeklyWindow,
		FiveHourCapacity:    upstream.FiveHourCapacity, WeeklyCapacity: upstream.WeeklyCapacity,
	}, time.Now())
	if err != nil {
		return nil, fmt.Errorf("assess provider quota: %w", err)
	}
	applied := ""
	if state.Applied && runtime != nil && reflect.DeepEqual(runtime.Clients, cfg.Clients) && reflect.DeepEqual(runtime.Tenants, cfg.Tenants) &&
		reflect.DeepEqual(visibleQuotaPolicy(runtime, plugin), visibleQuotaPolicy(cfg, plugin)) {
		applied = revision
	}
	rows := make([]providerPolicyClient, 0, len(cfg.Clients))
	for _, client := range cfg.Clients {
		rows = append(rows, providerPolicyClient{ID: client.ID, DisplayName: config.EffectiveClientName(client),
			TenantID: config.EffectiveTenantID(client), TenantName: cfg.TenantName(config.EffectiveTenantID(client)), Disabled: client.Disabled,
			AllowedProviders: originalAccess[client.ID], Policy: quotaClientPolicy(client, field), Usage: state.Clients[client.ID]})
	}
	response := gin.H{"provider": provider, "revision": revision, "saved_revision": revision, "applied_revision": applied, "saved": saved != nil,
		"policy": visibleQuotaPolicy(cfg, plugin), "clients": rows, "active": state.Active && applied != "",
		"reason": state.Reason, "reason_code": reasonCode, "summary": state.Summary, "upstream": state.Upstream, "assessment": assessment}
	if manager != nil {
		response["configured_connections"] = filteredQuotaSetupConnections(cfg, manager, provider, protocol)
	}
	if includeRates {
		if protocol == "glm-coding-plan" {
			response["official_rates"] = glmOfficialRateStatus(glmStore, cfg)
		} else if rates := officialRatePolicyStatus(store, cfg, manager, protocol); rates != nil {
			response["official_rates"] = rates
		}
	}
	return response, nil
}

func quotaFailure(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"code": code, "error": message})
}

// Return durable-save evidence even when the runtime or its read model is unavailable.
func (h *Handler) savedQuotaPolicyResponse(ctx context.Context, provider string, snapshot configReloadSnapshot, observed *helps.ManagedUpstreamState) gin.H {
	response, err := h.quotaPolicyResponseForSnapshot(ctx, provider, snapshot.cfg, observed, false)
	if err == nil {
		return response
	}
	revision := quotaConfigRevision(snapshot.cfg)
	return gin.H{"provider": provider, "saved": true, "revision": revision, "saved_revision": revision, "applied_revision": "",
		"active": false, "reason_code": "quota.runtime_unavailable", "reason": "saved but runtime state unavailable"}
}

func (h *Handler) inQuotaRefreshCooldown(key string, now time.Time) bool {
	h.quotaRefreshCooldownMu.Lock()
	defer h.quotaRefreshCooldownMu.Unlock()
	if h.quotaRefreshCooldown == nil {
		return false
	}
	failedAt, ok := h.quotaRefreshCooldown[key]
	if !ok {
		return false
	}
	return now.Sub(failedAt) < quotaAutoRefreshCooldown
}

func (h *Handler) setQuotaRefreshCooldown(key string, failedAt time.Time) {
	h.quotaRefreshCooldownMu.Lock()
	defer h.quotaRefreshCooldownMu.Unlock()
	if h.quotaRefreshCooldown == nil {
		h.quotaRefreshCooldown = make(map[string]time.Time)
	}
	h.quotaRefreshCooldown[key] = failedAt
}

func (h *Handler) clearQuotaRefreshCooldown(key string) {
	h.quotaRefreshCooldownMu.Lock()
	defer h.quotaRefreshCooldownMu.Unlock()
	delete(h.quotaRefreshCooldown, key)
}

func (h *Handler) ensureFreshManagedUpstream(ctx context.Context, provider string) {
	h.mu.Lock()
	if h.cfg == nil || h.quotaPolicyState == nil || h.authManager == nil {
		h.mu.Unlock()
		return
	}
	cfg := h.cfg.CloneForRuntime()
	readState := h.quotaPolicyState
	manager := h.authManager
	h.mu.Unlock()

	if cfg.Home.Enabled {
		return
	}
	scopedCfg, errScope := quotaScopedConfig(cfg, provider)
	if errScope != nil {
		return
	}
	protocol := scopedCfg.ProtocolProvider(quotaProtocolProvider(provider))
	p, errPolicy := scopedCfg.QuotaPolicy(protocol)
	if errPolicy != nil || !p.Enabled || p.AccountID == "" || p.PoolID == "" || p.LedgerPath == "" {
		return
	}
	state, errState := readState(ctx, protocol, scopedCfg)
	if errState != nil || state.Active || state.Reason != quotaUpstreamUnverifiedReason {
		return
	}
	auth := findBoundEnabledQuotaConnection(scopedCfg, manager, protocol, p.AccountID)
	if auth == nil {
		return
	}
	key := protocol + ":" + p.AccountID + ":" + p.PoolID
	if h.inQuotaRefreshCooldown(key, time.Now()) {
		return
	}
	_, _, _ = h.quotaRefreshGroup.Do(key, func() (any, error) {
		if h.inQuotaRefreshCooldown(key, time.Now()) {
			return nil, nil
		}
		errRefresh := helps.RefreshManagedUpstreamState(ctx, scopedCfg, protocol, auth)
		if errRefresh != nil {
			h.setQuotaRefreshCooldown(key, time.Now())
			return nil, errRefresh
		}
		h.clearQuotaRefreshCooldown(key)
		return nil, nil
	})
}

// GetProviderQuotaPolicy reports desired configuration and independently verified runtime state.
func (h *Handler) GetProviderQuotaPolicy(c *gin.Context) {
	if namedCodexProvider(c.Param("provider")) {
		h.mu.Lock()
		pools, err := h.cfg.CodexPools()
		_, exists := pools[c.Param("provider")]
		h.mu.Unlock()
		if err == nil && !exists {
			quotaFailure(c, http.StatusNotFound, "quota.unknown_provider", "provider not found")
			return
		}
	}
	if _, _, ok := h.resolveQuotaProvider(c.Param("provider")); !ok {
		quotaFailure(c, http.StatusNotFound, "quota.unsupported_provider", "unsupported provider")
		return
	}
	h.ensureFreshManagedUpstream(c.Request.Context(), c.Param("provider"))
	body, err := h.quotaPolicyResponseForSnapshot(c.Request.Context(), c.Param("provider"), nil, nil, true)
	if err != nil {
		quotaFailure(c, http.StatusServiceUnavailable, "quota.runtime_unavailable", err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, body)
}

// PatchProviderQuotaPolicy atomically changes the shared pool and selected allocations.
func (h *Handler) PatchProviderQuotaPolicy(c *gin.Context) {
	provider := c.Param("provider")
	plugin, field, ok := h.resolveQuotaProvider(provider)
	if !ok {
		quotaFailure(c, http.StatusNotFound, "quota.unsupported_provider", "unsupported provider")
		return
	}
	var body struct {
		ExpectedRevision string                     `json:"expected_revision"`
		Policy           map[string]json.RawMessage `json:"policy"`
		Clients          []struct {
			ID     string          `json:"id"`
			Policy json.RawMessage `json:"policy"`
		} `json:"clients"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		strings.TrimSpace(body.ExpectedRevision) == "" || (body.Policy == nil && body.Clients == nil) {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_request", "provide expected_revision and policy or clients")
		return
	}
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	h.mu.Lock()
	previous := h.cfg
	if previous == nil {
		h.mu.Unlock()
		quotaFailure(c, http.StatusServiceUnavailable, "quota.runtime_unavailable", "configuration unavailable")
		return
	}
	if previous.Home.Enabled {
		h.mu.Unlock()
		quotaFailure(c, http.StatusConflict, "quota.home_managed", "configuration is managed by Home")
		return
	}
	if quotaConfigRevision(previous) != body.ExpectedRevision {
		h.mu.Unlock()
		quotaFailure(c, http.StatusConflict, "quota.revision_conflict", "configuration revision changed; refresh before saving")
		return
	}
	if h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		h.mu.Unlock()
		quotaFailure(c, http.StatusServiceUnavailable, "quota.runtime_unavailable", "configuration reload is not ready")
		return
	}
	next := previous.CloneForRuntime()
	scoped := namedCodexProvider(provider) || previous.IsCompatibilityPool(provider)
	if scoped {
		var errScope error
		next, errScope = quotaScopedConfig(previous, provider)
		if errScope != nil {
			h.mu.Unlock()
			quotaFailure(c, http.StatusNotFound, "quota.unknown_provider", errScope.Error())
			return
		}
	}
	if body.Policy != nil {
		allowed := map[string]bool{}
		for _, key := range quotaPolicyKeys(plugin) {
			allowed[key] = true
		}
		settings, err := pluginConfigJSONObject(next.Plugins.Configs[plugin])
		if err != nil {
			h.mu.Unlock()
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", "invalid current provider policy")
			return
		}
		if settings == nil {
			settings = map[string]any{}
		}
		for key, raw := range body.Policy {
			if scoped && (key == "account-id" || key == "pool-id" || key == "ledger-path" || key == "weekly-anchor" || key == "local-weekly-window") {
				h.mu.Unlock()
				quotaFailure(c, http.StatusBadRequest, "quota.binding_conflict", "named provider accounting identity and upstream cycle cannot be changed by a policy patch")
				return
			}
			if !allowed[key] {
				h.mu.Unlock()
				quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", "unsupported policy field: "+key)
				return
			}
			var value any
			decoderValue := json.NewDecoder(bytes.NewReader(raw))
			decoderValue.UseNumber()
			if decoderValue.Decode(&value) != nil {
				h.mu.Unlock()
				quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", "invalid policy value")
				return
			}
			settings[key] = value
		}
		node, err := yamlNodeFromJSONObject(settings)
		if err != nil {
			h.mu.Unlock()
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", "invalid provider policy")
			return
		}
		updated, err := pluginInstanceConfigFromNode(node)
		if err != nil {
			h.mu.Unlock()
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", err.Error())
			return
		}
		ensurePluginConfigMap(next)
		next.Plugins.Configs[plugin] = updated
	}
	seen := map[string]bool{}
	for _, change := range body.Clients {
		if seen[change.ID] {
			h.mu.Unlock()
			quotaFailure(c, http.StatusBadRequest, "quota.duplicate_client", "duplicate client ID")
			return
		}
		seen[change.ID] = true
		index := -1
		for i := range next.Clients {
			if next.Clients[i].ID == change.ID {
				index = i
				break
			}
		}
		if index < 0 {
			h.mu.Unlock()
			quotaFailure(c, http.StatusNotFound, "quota.unknown_client", "client not found: "+change.ID)
			return
		}
		if err := replaceQuotaClientPolicy(&next.Clients[index], field, change.Policy); err != nil {
			h.mu.Unlock()
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_allocation", err.Error())
			return
		}
	}
	if scoped {
		merged := previous.CloneForRuntime()
		var errScope error
		if namedCodexProvider(provider) {
			errScope = merged.MergeCodexPool(provider, next)
		} else {
			errScope = merged.MergeCompatibilityPool(provider, next)
		}
		if errScope != nil {
			h.mu.Unlock()
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", errScope.Error())
			return
		}
		next = merged
	}
	if err := next.ValidateClients(); err != nil {
		h.mu.Unlock()
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_allocation", err.Error())
		return
	}
	h.cfg = next
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
	}
	h.mu.Unlock()
	if !saved {
		return
	}
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, h.savedQuotaPolicyResponse(c.Request.Context(), provider, snapshot, nil))
}

func replaceQuotaClientPolicy(client *config.ClientConfig, field string, value json.RawMessage) error {
	if len(value) == 0 {
		return errors.New("client policy is required")
	}
	data, err := json.Marshal(client.Quotas)
	if err != nil {
		return err
	}
	var policies map[string]json.RawMessage
	if err := json.Unmarshal(data, &policies); err != nil {
		return err
	}
	if policies == nil {
		policies = map[string]json.RawMessage{}
	}
	policies[field] = value
	data, err = json.Marshal(policies)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var result config.ClientQuotas
	if err := decoder.Decode(&result); err != nil {
		return fmt.Errorf("invalid client quota: %w", err)
	}
	client.Quotas = result
	return nil
}

func (h *Handler) getManagedClientQuotas(c *gin.Context, provider string) {
	c.Params = append(c.Params, gin.Param{Key: "provider", Value: provider})
	h.GetProviderQuotaPolicy(c)
}

func (h *Handler) patchManagedClientQuota(c *gin.Context, provider string) {
	var body struct {
		ID               string          `json:"id"`
		ExpectedRevision string          `json:"expected_revision"`
		Policy           json.RawMessage `json:"policy"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || strings.TrimSpace(body.ID) == "" || len(body.Policy) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide id, expected_revision and policy using current provider units"})
		return
	}
	data, err := json.Marshal(gin.H{"expected_revision": body.ExpectedRevision, "clients": []any{gin.H{"id": body.ID, "policy": body.Policy}}})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid policy"})
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(data))
	c.Params = append(c.Params, gin.Param{Key: "provider", Value: provider})
	h.PatchProviderQuotaPolicy(c)
}
