package management

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
)

const refreshUpstreamQuotaOperation = "refresh-upstream"

type quotaSetupConnection struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Models   []string `json:"models"`
	Disabled bool     `json:"disabled"`
	Selected bool     `json:"selected"`
}

type quotaSetupRequest struct {
	ExpectedRevision string            `json:"expected_revision,omitempty"`
	ConnectionID     string            `json:"connection_id"`
	Limits           map[string]string `json:"limits,omitempty"`
	AllowedModels    []string          `json:"allowed_models,omitempty"`
}

type quotaSetupOperationRequest struct {
	quotaSetupRequest
	Operation string `json:"operation,omitempty"`
}

func quotaSetupAccount(auth *coreauth.Auth) string {
	if account := auth.Attributes["quota_account_id"]; account != "" {
		return account
	}
	return auth.ID
}

func (h *Handler) quotaSetupProvider(c *gin.Context) (string, string, bool) {
	h.mu.Lock()
	provider := h.cfg.ProtocolProvider(quotaProtocolProvider(c.Param("provider")))
	h.mu.Unlock()
	plugin, _, ok := quotaProvider(provider)
	if !ok {
		quotaFailure(c, http.StatusNotFound, "quota.unsupported_provider", "unsupported provider")
	}
	return provider, plugin, ok
}

func (h *Handler) quotaSetupSnapshot(c *gin.Context) (*config.Config, *coreauth.Manager, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil || h.authManager == nil {
		quotaFailure(c, http.StatusServiceUnavailable, "quota.connection_unavailable", "upstream connections unavailable")
		return nil, nil, false
	}
	cfg := h.cfg.CloneForRuntime()
	c.Set("quota.original_revision", quotaConfigRevision(cfg))
	if namedCodexProvider(c.Param("provider")) || cfg.IsCompatibilityPool(c.Param("provider")) {
		var err error
		cfg, err = quotaScopedConfig(cfg, c.Param("provider"))
		if err != nil {
			quotaFailure(c, http.StatusNotFound, "quota.unknown_provider", err.Error())
			return nil, nil, false
		}
	}
	return cfg, h.authManager, true
}

func quotaSetupConnections(cfg *config.Config, manager *coreauth.Manager, provider string) []quotaSetupConnection {
	policy, _ := cfg.QuotaPolicy(provider)
	rows := []quotaSetupConnection{}
	for _, auth := range manager.List() {
		if auth == nil || authBackingFileMissing(auth) || cfg.ProtocolProvider(authProviderKey(auth)) != provider {
			continue
		}
		models := quotaSetupModels(manager, auth)
		label := strings.TrimSpace(auth.Label)
		if label == "" {
			label = provider + " connection"
		}
		rows = append(rows, quotaSetupConnection{ID: auth.ID, Label: label, Models: models,
			Disabled: auth.Disabled || auth.Status == coreauth.StatusDisabled,
			Selected: policy.AccountID != "" && quotaSetupAccount(auth) == policy.AccountID})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Label != rows[j].Label {
			return rows[i].Label < rows[j].Label
		}
		return rows[i].ID < rows[j].ID
	})
	counts, ordinals := map[string]int{}, map[string]int{}
	used := map[string]bool{}
	for _, row := range rows {
		counts[row.Label]++
		used[row.Label] = true
	}
	for i := range rows {
		base := rows[i].Label
		if counts[base] < 2 {
			continue
		}
		for {
			ordinals[base]++
			label := fmt.Sprintf("%s · 连接 %d", base, ordinals[base])
			if !used[label] {
				rows[i].Label = label
				used[label] = true
				break
			}
		}
	}
	return rows
}

func quotaSetupModels(manager *coreauth.Manager, auth *coreauth.Auth) []string {
	seen := map[string]bool{}
	models := []string{}
	for _, model := range registry.GetGlobalRegistry().GetModelsForClient(auth.ID) {
		for _, name := range manager.ResolveExecutionModelNames(auth, model.ID) {
			name = strings.TrimSpace(name)
			if name != "" && !seen[name] {
				seen[name] = true
				models = append(models, name)
			}
		}
	}
	sort.Strings(models)
	return models
}

func filteredQuotaSetupConnections(cfg *config.Config, manager *coreauth.Manager, scope, protocol string) []quotaSetupConnection {
	rows := quotaSetupConnections(cfg, manager, protocol)
	if namedCodexProvider(scope) || cfg.IsCompatibilityPool(scope) {
		filtered := rows[:0]
		for _, row := range rows {
			if row.Selected {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}
	return rows
}

func findBoundEnabledQuotaConnection(cfg *config.Config, manager *coreauth.Manager, protocol, accountID string) *coreauth.Auth {
	if cfg == nil || manager == nil || accountID == "" {
		return nil
	}
	for _, auth := range manager.List() {
		if auth == nil || authBackingFileMissing(auth) {
			continue
		}
		if auth.Disabled || auth.Status == coreauth.StatusDisabled {
			continue
		}
		if quotaSetupAccount(auth) != accountID {
			continue
		}
		key := authProviderKey(auth)
		if cfg.ProtocolProvider(key) != protocol {
			continue
		}
		if cfg.CompatibilityPoolProjectionID != "" && key != cfg.CompatibilityPoolProjectionID {
			continue
		}
		return auth
	}
	return nil
}

// GetProviderQuotaConnections exposes registered connection choices, never credentials.
func (h *Handler) GetProviderQuotaConnections(c *gin.Context) {
	provider, _, ok := h.quotaSetupProvider(c)
	if !ok {
		return
	}
	cfg, manager, ok := h.quotaSetupSnapshot(c)
	if !ok {
		return
	}
	rows := filteredQuotaSetupConnections(cfg, manager, c.Param("provider"), provider)
	selected := ""
	for _, row := range rows {
		if row.Selected && !row.Disabled {
			selected = row.ID
			break
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"connections": rows, "selected_connection_id": selected})
}

func decodeQuotaSetup(c *gin.Context, allowOperation bool) (quotaSetupOperationRequest, bool) {
	var body quotaSetupOperationRequest
	var payload any = &body.quotaSetupRequest
	if allowOperation {
		payload = &body
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(payload) != nil {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_request", "select an upstream connection")
		return body, false
	}
	if body.Operation != "" {
		if (body.Operation != syncOfficialRatesOperation && body.Operation != refreshUpstreamQuotaOperation) ||
			body.ConnectionID != "" || body.ExpectedRevision != "" || body.Limits != nil || body.AllowedModels != nil {
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_request", "provide one supported quota operation")
			return body, false
		}
	} else if strings.TrimSpace(body.ConnectionID) == "" {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_request", "select an upstream connection")
		return body, false
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_request", "provide one setup request")
		return body, false
	}
	return body, true
}

func quotaSetupCredential(manager *coreauth.Manager, provider, id string) (*coreauth.Auth, error) {
	auth, exists := manager.GetByID(id)
	if !exists || auth == nil || quotameter.CanonicalProvider(apiKeyUsageProviderKey(auth)) != provider {
		return nil, errors.New("the selected connection no longer exists; refresh upstream connections")
	}
	if auth.Disabled || auth.Status == coreauth.StatusDisabled {
		return nil, errors.New("the selected upstream connection is disabled")
	}
	return auth, nil
}

func authProviderKey(auth *coreauth.Auth) string {
	if auth == nil {
		return ""
	}
	if key := auth.Attributes["provider_key"]; key != "" {
		return key
	}
	return auth.Provider
}

func quotaSetupCredentialForConfig(cfg *config.Config, manager *coreauth.Manager, provider, id string) (*coreauth.Auth, error) {
	auth, exists := manager.GetByID(id)
	if !exists || auth == nil || cfg.ProtocolProvider(authProviderKey(auth)) != provider {
		return nil, errors.New("the selected connection no longer exists; refresh upstream connections")
	}
	if auth.Disabled || auth.Status == coreauth.StatusDisabled {
		return nil, errors.New("the selected upstream connection is disabled")
	}
	if cfg.CompatibilityPoolProjectionID != "" && authProviderKey(auth) != cfg.CompatibilityPoolProjectionID {
		return nil, errors.New("the selected connection belongs to a different provider")
	}
	return auth, nil
}

func quotaSetupPolicy(cfg *config.Config, provider, plugin string, auth *coreauth.Auth) (config.ProviderQuotaPolicy, error) {
	p, err := cfg.QuotaPolicy(provider)
	if err != nil {
		if _, exists := cfg.Plugins.Configs[plugin]; exists {
			return p, errors.New("existing quota configuration is invalid")
		}
	}
	account := quotaSetupAccount(auth)
	if p.AccountID != "" && p.AccountID != account && p.LedgerPath != "" {
		// Preview must never rebind an existing enforcing journal to another account.
		return p, errors.New("this provider is already bound to a different connection; a verified migration is required")
	}
	p.AccountID = account
	if p.PoolID == "" {
		sum := sha256.Sum256([]byte(provider + "\x00" + account))
		p.PoolID = provider + "-" + hex.EncodeToString(sum[:6])
	}
	if p.LedgerPath == "" {
		if cfg.AuthDir == "" {
			return p, errors.New("the persistent authentication directory is unavailable")
		}
		p.LedgerPath = filepath.Join(cfg.AuthDir, "managed-quota", provider+".ndjson")
	}
	if p.Reservation <= 0 {
		p.Reservation = quotameter.Amount(quotameter.Scale)
		if provider == "deepseek" {
			p.Reservation = quotameter.Amount(quotameter.Scale / 100)
		}
	}
	if p.AccountProtection.StateTTLSeconds <= 0 {
		p.AccountProtection.StateTTLSeconds = 60
	}
	if provider == "codex" {
		p.AccountProtection.StopUsedPercent = 0
	}
	if provider == "deepseek" {
		applyDefaultDeepSeekCalendar(&p, time.Now())
	}
	return p, nil
}

// applyDefaultDeepSeekCalendar populates the verified 2026 China statutory holiday
// schedule (Guobanfa Mingdian [2025] No. 7) when no calendar is configured and now
// falls within its coverage window.
func applyDefaultDeepSeekCalendar(p *config.ProviderQuotaPolicy, now time.Time) {
	if p == nil || p.CalendarVersion != "" {
		return
	}
	validFrom := time.Date(2025, 12, 31, 16, 0, 0, 0, time.UTC)  // 2026-01-01 00:00:00+08:00 (inclusive)
	validUntil := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC) // 2027-01-01 00:00:00+08:00 (exclusive)
	if now.Before(validFrom) || !now.Before(validUntil) {
		return
	}
	p.CalendarVersion = "cn-holidays-2026-guobanfa-2025-7"
	p.CalendarSource = "https://www.gov.cn (Guobanfa Mingdian [2025] No. 7)"
	p.CalendarValidFrom = validFrom
	p.CalendarValidUntil = validUntil
	p.Holidays = []string{
		// New Year
		"2026-01-01", "2026-01-02", "2026-01-03",
		// Spring Festival
		"2026-02-15", "2026-02-16", "2026-02-17", "2026-02-18", "2026-02-19",
		"2026-02-20", "2026-02-21", "2026-02-22", "2026-02-23",
		// Qingming Festival
		"2026-04-04", "2026-04-05", "2026-04-06",
		// Labor Day
		"2026-05-01", "2026-05-02", "2026-05-03", "2026-05-04", "2026-05-05",
		// Dragon Boat Festival
		"2026-06-19", "2026-06-20", "2026-06-21",
		// Mid-Autumn Festival
		"2026-09-25", "2026-09-26", "2026-09-27",
		// National Day
		"2026-10-01", "2026-10-02", "2026-10-03", "2026-10-04", "2026-10-05", "2026-10-06", "2026-10-07",
	}
}

func quotaSetupSetPolicy(cfg *config.Config, plugin string, p config.ProviderQuotaPolicy) error {
	if plugin == "glm-key-quota" {
		scope := "glm-coding-plan"
		if cfg.CompatibilityPoolProjectionID != "" {
			scope = cfg.CompatibilityPoolProjectionID
		}
		if models, configured := cfg.ConfiguredQuotaModels(scope); configured {
			p.AllowedModels = models
		}
	}
	settings, err := pluginConfigJSONObject(cfg.Plugins.Configs[plugin])
	if err != nil {
		return err
	}
	if settings == nil {
		settings = map[string]any{}
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var fields map[string]any
	if err = json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for key, value := range fields {
		settings[key] = value
	}
	if p.CreatedOrder > 0 {
		settings["created-order"] = json.Number(strconv.FormatUint(p.CreatedOrder, 10))
	}
	if p.WeeklyAnchor.IsZero() {
		delete(settings, "weekly-anchor")
	}
	if p.LimitCNY == 0 {
		delete(settings, "limit-cny")
	}
	node, err := yamlNodeFromJSONObject(settings)
	if err != nil {
		return err
	}
	instance, err := pluginInstanceConfigFromNode(node)
	if err != nil {
		return err
	}
	ensurePluginConfigMap(cfg)
	cfg.Plugins.Configs[plugin] = instance
	return nil
}

func inspectQuotaSetup(c *gin.Context, cfg *config.Config, provider, plugin string, auth *coreauth.Auth, p config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
	if err := quotaSetupSetPolicy(cfg, plugin, p); err != nil {
		return helps.ManagedUpstreamState{}, err
	}
	state, err := helps.InspectManagedUpstreamState(c.Request.Context(), cfg, provider, auth)
	if err != nil {
		return state, err
	}
	now := time.Now()
	if state.Source == "" || state.ObservedAt.IsZero() || state.ObservedAt.After(now.Add(time.Minute)) || now.Sub(state.ObservedAt) > time.Duration(p.AccountProtection.StateTTLSeconds)*time.Second || state.UsedPercent < 0 || state.UsedPercent > 100 {
		return state, errors.New("upstream package state could not be verified; refresh the selected connection")
	}
	if provider != "deepseek" && !(provider == "codex" && state.CodexNoWeeklyWindow) && !state.WeeklyReset.After(now) {
		return state, errors.New("upstream weekly reset could not be verified")
	}
	if (provider == "glm-coding-plan" && (state.FiveHourCapacity == nil || *state.FiveHourCapacity <= 0 || state.WeeklyCapacity == nil || *state.WeeklyCapacity <= 0)) ||
		(provider == "deepseek" && (state.Remaining == nil || *state.Remaining < 0)) {
		return state, errors.New("the upstream connection does not provide a verified package capacity; no local allowance was inferred")
	}
	return state, nil
}

func quotaSetupCapacity(provider string, state helps.ManagedUpstreamState) map[string]string {
	capacity := map[string]string{}
	add := func(key string, value *quotameter.Amount) {
		if value != nil && *value >= 0 {
			capacity[key] = value.String()
		}
	}
	switch provider {
	case "glm-coding-plan":
		add("five-hour-points", state.FiveHourCapacity)
		add("weekly-points", state.WeeklyCapacity)
	case "deepseek":
		add("balance-cny", state.Remaining)
	}
	return capacity
}

// PreviewProviderQuotaConnection reads the selected package without saving policy or bindings.
func (h *Handler) PreviewProviderQuotaConnection(c *gin.Context) {
	provider, plugin, ok := h.quotaSetupProvider(c)
	if !ok {
		return
	}
	body, ok := decodeQuotaSetup(c, false)
	if !ok {
		return
	}
	cfg, manager, ok := h.quotaSetupSnapshot(c)
	if !ok {
		return
	}
	auth, err := quotaSetupCredentialForConfig(cfg, manager, provider, body.ConnectionID)
	if err != nil {
		quotaFailure(c, http.StatusConflict, "quota.connection_unavailable", err.Error())
		return
	}
	preview := cfg.CloneForRuntime()
	if provider == "codex" {
		if err := preview.SetCodexPools(nil); err != nil {
			quotaFailure(c, 400, "quota.invalid_policy", err.Error())
			return
		}
	}
	policy, _ := preview.QuotaPolicy(provider)
	if policy.AccountID != quotaSetupAccount(auth) {
		policy.AccountID, policy.PoolID, policy.LedgerPath = "", "", ""
	}
	if err := quotaSetupSetPolicy(preview, plugin, policy); err != nil {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", err.Error())
		return
	}
	p, err := quotaSetupPolicy(preview, provider, plugin, auth)
	if err != nil {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", err.Error())
		return
	}
	state, err := inspectQuotaSetup(c, preview, provider, plugin, auth, p)
	response := gin.H{"connection_id": auth.ID, "verified": err == nil, "allowed": false, "capacity": map[string]string{}, "weekly_reset": nil, "observed_at": nil}
	if provider == "codex" {
		response["manual_budget_required"] = true
	}
	if err != nil {
		response["reason_code"] = "quota.upstream_unverified"
		response["reason"] = "套餐状态暂不可用：" + err.Error()
		if provider == "codex" {
			display, errDisplay := helps.ReadCodexOAuthWeeklyQuota(c.Request.Context(), cfg, auth)
			if errDisplay == nil {
				response["weekly_used_percent"] = display.WeeklyUsedPercent
				response["weekly_reset"] = display.WeeklyReset
				response["observed_at"] = display.ObservedAt
			}
		}
	} else {
		response["allowed"] = state.Allowed
		response["reason"] = state.Reason
		response["capacity"] = quotaSetupCapacity(provider, state)
		response["observed_at"] = state.ObservedAt
		if state.CodexNoWeeklyWindow {
			response["codex_no_weekly_window"] = true
		}
		if provider == "codex" && state.WeeklyUsedPercent != "" {
			response["weekly_used_percent"] = state.WeeklyUsedPercent
		}
		if !state.WeeklyReset.IsZero() {
			response["weekly_reset"] = state.WeeklyReset
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, response)
}

// SetupProviderQuota selects a registered connection and derives internal settings.
func (h *Handler) SetupProviderQuota(c *gin.Context) {
	provider, plugin, ok := h.quotaSetupProvider(c)
	if !ok {
		return
	}
	body, ok := decodeQuotaSetup(c, true)
	if !ok {
		return
	}
	cfg, manager, ok := h.quotaSetupSnapshot(c)
	if !ok {
		return
	}
	if cfg.Home.Enabled {
		quotaFailure(c, http.StatusConflict, "quota.home_managed", "configuration is managed by Home")
		return
	}
	if body.Operation == syncOfficialRatesOperation {
		h.syncOfficialProviderRates(c, cfg, manager, provider)
		return
	}
	if body.Operation == refreshUpstreamQuotaOperation {
		h.refreshProviderQuotaUpstream(c, cfg, manager, provider)
		return
	}
	if body.ExpectedRevision == "" || c.GetString("quota.original_revision") != body.ExpectedRevision {
		quotaFailure(c, http.StatusConflict, "quota.revision_conflict", "configuration revision changed; refresh before saving")
		return
	}
	auth, err := quotaSetupCredentialForConfig(cfg, manager, provider, body.ConnectionID)
	if err != nil {
		quotaFailure(c, http.StatusConflict, "quota.connection_unavailable", err.Error())
		return
	}
	p, err := quotaSetupPolicy(cfg, provider, plugin, auth)
	if err != nil {
		quotaFailure(c, http.StatusConflict, "quota.binding_conflict", err.Error())
		return
	}
	if provider == "codex" {
		if err = applyQuotaSetupLimits(&p, provider, helps.ManagedUpstreamState{}, body.Limits); err != nil {
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_limit", err.Error())
			return
		}
	}
	state, err := inspectQuotaSetup(c, cfg, provider, plugin, auth, p)
	upstreamVerified := err == nil
	if err != nil && provider != "codex" {
		quotaFailure(c, http.StatusConflict, "quota.upstream_unverified", "套餐状态暂不可用，尚未保存："+err.Error())
		return
	}
	if provider != "codex" {
		err = applyQuotaSetupLimits(&p, provider, state, body.Limits)
	}
	if err != nil && provider != "codex" {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_limit", err.Error())
		return
	}
	if provider == "glm-coding-plan" {
		models := body.AllowedModels
		if models == nil {
			models = p.AllowedModels
		}
		if models == nil {
			models = quotaSetupModels(manager, auth)
		}
		models, err = normalizeQuotaSetupModels(manager, auth, models)
		if err != nil {
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_models", err.Error())
			return
		}
		p.AllowedModels = append([]string{}, models...)
	}
	if provider != "codex" && upstreamVerified && !state.WeeklyReset.IsZero() {
		if provider == "glm-coding-plan" {
			validatedAnchor, errCycle := helps.ValidateManagedUpstreamCycle(cfg, provider, p, state)
			if errCycle != nil {
				quotaFailure(c, http.StatusConflict, "quota.binding_conflict", errCycle.Error())
				return
			}
			p.WeeklyAnchor = validatedAnchor
		} else if p.WeeklyAnchor.IsZero() {
			p.WeeklyAnchor = state.WeeklyReset.Add(-7 * 24 * time.Hour)
		} else {
			start := quotameter.CycleStart(p.WeeklyAnchor, state.WeeklyReset)
			delta := state.WeeklyReset.Sub(start)
			if delta > 5*time.Second && start.Add(7*24*time.Hour).Sub(state.WeeklyReset) > 5*time.Second {
				quotaFailure(c, http.StatusConflict, "quota.binding_conflict", "upstream weekly boundary changed; verified migration is required")
				return
			}
		}
	}
	p.Enabled = true
	if err = quotaSetupSetPolicy(cfg, plugin, p); err != nil {
		quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", "invalid quota setup")
		return
	}
	cfg.Plugins.Enabled = true
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	h.mu.Lock()
	previous := h.cfg
	if previous == nil || quotaConfigRevision(previous) != body.ExpectedRevision {
		h.mu.Unlock()
		quotaFailure(c, http.StatusConflict, "quota.revision_conflict", "configuration revision changed; refresh before saving")
		return
	}
	if h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		h.mu.Unlock()
		quotaFailure(c, http.StatusServiceUnavailable, "quota.runtime_unavailable", "configuration reload is not ready")
		return
	}
	if _, err = quotaSetupCredentialForConfig(cfg, manager, provider, body.ConnectionID); err != nil {
		h.mu.Unlock()
		quotaFailure(c, http.StatusConflict, "quota.connection_unavailable", err.Error())
		return
	}
	if namedCodexProvider(c.Param("provider")) || previous.IsCompatibilityPool(c.Param("provider")) {
		merged := previous.CloneForRuntime()
		var errScope error
		if namedCodexProvider(c.Param("provider")) {
			errScope = merged.MergeCodexPool(c.Param("provider"), cfg)
		} else {
			errScope = merged.MergeCompatibilityPool(c.Param("provider"), cfg)
		}
		if errScope != nil {
			h.mu.Unlock()
			quotaFailure(c, http.StatusBadRequest, "quota.invalid_policy", errScope.Error())
			return
		}
		cfg = merged
	}
	h.cfg = cfg
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
	}
	h.mu.Unlock()
	if !saved {
		return
	}
	var observed *helps.ManagedUpstreamState
	var errCommit error
	if upstreamVerified {
		errCommit = helps.CommitManagedUpstreamState(snapshot.cfg, provider, auth, state)
		if errCommit != nil {
			helps.InvalidateManagedUpstreamState(provider, p.AccountID, p.PoolID)
		}
		observed = &state
	} else {
		helps.InvalidateManagedUpstreamState(provider, p.AccountID, p.PoolID)
	}
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	response := h.savedQuotaPolicyResponse(c.Request.Context(), c.Param("provider"), snapshot, observed)
	if errCommit != nil {
		response["active"] = false
		response["reason_code"] = "quota.not_ready"
		response["reason"] = "上游状态已核验；本地统计周期尚未就绪，请刷新上游状态后重试。"
		log.WithError(errCommit).Warn("quota accounting cycle commit failed")
	}
	if provider == "codex" {
		response["manual_budget_required"] = true
		response["upstream_verified"] = upstreamVerified
		if !upstreamVerified {
			response["active"] = false
			response["reason_code"] = "quota.upstream_unverified"
			response["reason"] = "本地周预算已保存；上游状态尚未核验，调用保持暂停。"
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, response)
}

func (h *Handler) refreshProviderQuotaUpstream(c *gin.Context, cfg *config.Config, manager *coreauth.Manager, provider string) {
	policy, errPolicy := cfg.QuotaPolicy(provider)
	if errPolicy != nil || policy.AccountID == "" {
		quotaFailure(c, http.StatusConflict, "quota.not_ready", "select and save an upstream connection first")
		return
	}
	auth := findBoundEnabledQuotaConnection(cfg, manager, provider, policy.AccountID)
	if auth == nil {
		quotaFailure(c, http.StatusConflict, "quota.connection_unavailable", "the bound upstream connection is unavailable or disabled")
		return
	}
	errRefresh := helps.RefreshManagedUpstreamState(c.Request.Context(), cfg, provider, auth)
	if errRefresh == nil && policy.PoolID != "" {
		h.clearQuotaRefreshCooldown(provider + ":" + policy.AccountID + ":" + policy.PoolID)
	}
	response, errResp := h.quotaPolicyResponseForSnapshot(c.Request.Context(), c.Param("provider"), nil, nil, true)
	if errResp != nil {
		quotaFailure(c, http.StatusServiceUnavailable, "quota.runtime_unavailable", errResp.Error())
		return
	}
	response["refreshed"] = errRefresh == nil
	if errRefresh != nil {
		response["refresh_error"] = errRefresh.Error()
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, response)
}

func applyQuotaSetupLimits(p *config.ProviderQuotaPolicy, provider string, state helps.ManagedUpstreamState, limits map[string]string) error {
	if provider == "codex" {
		for key := range limits {
			if key != "weekly-credits" {
				return errors.New("unsupported local limit: " + key)
			}
		}
		value, err := quotameter.ParseAmount(limits["weekly-credits"])
		if err != nil || value <= 0 {
			return errors.New("请手动填写大于 0 的本地每周 Credits 预算，最多 9 位小数；不会从上游百分比推算")
		}
		p.WeeklyCredits = value
		if p.Reservation > value {
			p.Reservation = value
		}
		return nil
	}
	if provider == "deepseek" {
		for key := range limits {
			if key != "limit-cny" {
				return errors.New("unsupported local limit: " + key)
			}
		}
		if raw, exists := limits["limit-cny"]; exists && strings.TrimSpace(raw) != "" {
			value, err := quotameter.ParseAmount(strings.TrimSpace(raw))
			if err != nil || value <= 0 {
				return fmt.Errorf("limit-cny must be positive and have at most nine fractional digits")
			}
			p.LimitCNY = value
			if p.Reservation > value {
				p.Reservation = value
			}
		} else {
			p.LimitCNY = 0
		}
		return nil
	}
	capacities := quotaSetupCapacity(provider, state)
	allowed := map[string]*quotameter.Amount{}
	switch provider {
	case "glm-coding-plan":
		allowed["five-hour-points"], allowed["weekly-points"] = &p.FiveHourPoints, &p.WeeklyPoints
	}
	for key := range limits {
		if allowed[key] == nil {
			return errors.New("unsupported local limit: " + key)
		}
	}
	for key, destination := range allowed {
		capacity, err := quotameter.ParseAmount(capacities[key])
		if err != nil || capacity <= 0 {
			return errors.New("upstream capacity is unavailable; no local budget was inferred")
		}
		value := capacity
		if raw, exists := limits[key]; exists {
			value, err = quotameter.ParseAmount(raw)
			if err != nil || value <= 0 {
				return fmt.Errorf("%s must be positive and have at most nine fractional digits", key)
			}
		}
		*destination = value
		p.Reservation = min(p.Reservation, value, capacity)
	}
	return nil
}

func normalizeQuotaSetupModels(manager *coreauth.Manager, auth *coreauth.Auth, models []string) ([]string, error) {
	available := map[string]bool{}
	for _, model := range quotaSetupModels(manager, auth) {
		available[model] = true
	}
	routes := map[string][]string{}
	for _, model := range registry.GetGlobalRegistry().GetModelsForClient(auth.ID) {
		routes[model.ID] = manager.ResolveExecutionModelNames(auth, model.ID)
	}
	if len(models) == 0 {
		return []string{}, nil
	}
	seen, canonical := map[string]bool{}, map[string]bool{}
	for _, model := range models {
		if seen[model] {
			return nil, errors.New("select distinct models registered for the selected connection")
		}
		seen[model] = true
		if available[model] {
			canonical[model] = true
			continue
		}
		if len(routes[model]) == 0 {
			return nil, errors.New("select distinct models registered for the selected connection")
		}
		for _, name := range routes[model] {
			if available[name] {
				canonical[name] = true
			}
		}
	}
	result := make([]string, 0, len(canonical))
	for name := range canonical {
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}
