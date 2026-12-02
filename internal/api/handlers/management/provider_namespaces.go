package management

import (
	"fmt"
	"path"
	"sort"
	"strings"

	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func (h *Handler) providerNamespaceRows(cfg *config.Config, replacement *coreauth.Auth) []config.ProviderNamespace {
	rows := cfg.ProviderNamespaces()
	if h.authManager == nil {
		return rows
	}
	auths, sourceModels := h.oauthNamespaceAuths(replacement)
	sort.SliceStable(auths, func(i, j int) bool {
		if !auths[i].CreatedAt.Equal(auths[j].CreatedAt) {
			return auths[i].CreatedAt.Before(auths[j].CreatedAt)
		}
		return auths[i].ID < auths[j].ID
	})
	visiblePlans := make(map[string]struct{})
	for _, auth := range auths {
		if auth == nil || auth.AuthSourceKind() == coreauth.AuthSourceConfig || h.isNonCredentialAuth(auth) {
			continue
		}
		if coreauth.IsProtectedPlanAuth(auth) && cfg != nil && !cfg.Home.Enabled {
			pools, errPools := cfg.CodexPools()
			policy, errPolicy := cfg.QuotaPolicy("codex")
			if errPools == nil && (len(pools) > 0 || errPolicy == nil && policy.Enabled && policy.AccountID != "") {
				if _, _, errBinding := cfg.CodexPolicyForAccount(quotaSetupAccount(auth)); errBinding != nil {
					continue
				}
			}
		}
		if kind, _ := auth.AccountInfo(); kind == "api_key" {
			continue
		}
		id, name := "oauth:"+auth.ID, "oauth:"+auth.ID
		if profileID := auth.OAuthProviderID(); profileID != "" {
			id, name = profileID, auth.OAuthProviderName()
		}
		if auth.Provider == "codex" {
			if poolID, policy, err := cfg.CodexPolicyForAccount(quotaSetupAccount(auth)); err == nil {
				id, name = poolID, policy.ProviderName
				if poolID != "codex" {
					pools, _ := cfg.CodexPools()
					name = pools[poolID].Name
				}
			}
		}
		if coreauth.IsProtectedPlanAuth(auth) {
			if profileName := auth.OAuthProviderName(); profileName != "" {
				name = profileName
			}
			visiblePlans[auth.ID] = struct{}{}
		}
		if strings.TrimSpace(name) == "" {
			name = auth.FileName
		}
		if strings.TrimSpace(name) == "" {
			name = auth.ID
		}
		row := config.ProviderNamespace{ID: id, Name: name, Prefix: auth.Prefix}
		previous, _ := h.authManager.GetByID(auth.ID)
		oldPrefix := auth.Prefix
		if previous != nil {
			oldPrefix = previous.Prefix
		}
		if models, source := sourceModels[auth.ID]; source {
			row.Models = append(row.Models, models...)
		} else {
			for _, model := range registry.GetGlobalRegistry().GetModelsForClient(auth.ID) {
				modelID := model.ID
				if oldPrefix != "" {
					modelID = strings.TrimPrefix(strings.TrimPrefix(modelID, oldPrefix+"/"), oldPrefix+"-")
				}
				row.Models = append(row.Models, modelID)
			}
		}
		if len(row.Models) == 0 && auth.Provider == "codex" && !strings.HasPrefix(id, "oauth:") {
			row.Models = codexNamespaceModels(cfg, auth)
		}
		rows = append(rows, row)
	}
	if cfg != nil && !cfg.Home.Enabled {
		if service, errService := h.planServiceLocked(); errService == nil {
			statuses, _ := service.StoredStatuses()
			for _, status := range statuses {
				if _, exists := visiblePlans[planAuthID(status.RegistrationID)]; exists || status.ProviderName == "" && status.ModelPrefix == "" {
					continue
				}
				name := status.ProviderName
				if name == "" {
					name = planAuthID(status.RegistrationID)
				}
				rows = append(rows, config.ProviderNamespace{ID: planProviderID(cfg, status), Name: name, Prefix: status.ModelPrefix})
			}
		}
	}
	return rows
}

func (h *Handler) validateProviderNamespaces(cfg *config.Config, replacement *coreauth.Auth) error {
	rows := h.providerNamespaceRows(cfg, replacement)
	previous := h.providerNamespaceRows(h.persistedConfig, nil)
	if replacement != nil {
		targetID := replacement.OAuthProviderID()
		if targetID == "" {
			targetID = "oauth:" + replacement.ID
		}
		if replacement.Provider == "codex" {
			if id, _, err := cfg.CodexPolicyForAccount(quotaSetupAccount(replacement)); err == nil {
				targetID = id
			}
		}
		for _, target := range rows {
			if target.ID != targetID {
				continue
			}
			if err := config.ValidateProviderNamespaceRows([]config.ProviderNamespace{target}); err != nil {
				return fmt.Errorf("provider configuration conflict: %w", err)
			}
			for _, other := range rows {
				if other.ID == targetID {
					continue
				}
				if err := config.ValidateProviderNamespaceTransition(previous, []config.ProviderNamespace{other, target}); err != nil {
					return fmt.Errorf("provider configuration conflict: %w", err)
				}
			}
			return nil
		}
	}
	if err := config.ValidateProviderNamespaceTransition(previous, rows); err != nil {
		return fmt.Errorf("provider configuration conflict: %w", err)
	}
	return nil
}

// QuotaHistoryScope resolves an existing provider filter to its immutable pool.
func (h *Handler) QuotaHistoryScope(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return quotaHistoryScope(h.cfg, id)
}

func quotaHistoryScope(cfg *config.Config, id string) string {
	if cfg == nil {
		return ""
	}
	scoped, err := quotaScopedConfig(cfg, id)
	if err != nil {
		return ""
	}
	protocol := cfg.ProtocolProvider(quotaProtocolProvider(id))
	policy, err := scoped.QuotaPolicy(protocol)
	if err != nil || policy.AccountID == "" {
		return ""
	}
	return policy.PoolID
}

func codexNamespaceModels(cfg *config.Config, auth *coreauth.Auth) []string {
	plan := strings.ToLower(strings.TrimSpace(auth.Attributes["plan_type"]))
	if plan == "" {
		token, _ := auth.Metadata["id_token"].(string)
		if claims, err := codexauth.ParseJWTToken(token); err == nil {
			plan = strings.ToLower(strings.TrimSpace(claims.CodexAuthInfo.ChatgptPlanType))
		}
	}
	var catalog []*registry.ModelInfo
	switch plan {
	case "pro", "prolite":
		catalog = registry.GetCodexProModels()
	case "plus":
		catalog = registry.GetCodexPlusModels()
	case "team", "business", "enterprise", "edu":
		catalog = registry.GetCodexTeamModels()
	case "free":
		catalog = registry.GetCodexFreeModels()
	}
	models := []string{}
	exclusions := append([]string{}, cfg.OAuthExcludedModels["codex"]...)
	if excluded := auth.Attributes["excluded_models"]; excluded != "" {
		exclusions = strings.Split(excluded, ",")
	}
	for _, model := range catalog {
		excluded := false
		for _, pattern := range exclusions {
			if match, _ := path.Match(strings.ToLower(strings.TrimSpace(pattern)), strings.ToLower(model.ID)); match {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		aliases := []string{}
		keepOriginal := true
		for _, alias := range cfg.OAuthModelAlias["codex"] {
			if alias.Name == model.ID {
				aliases = append(aliases, alias.Alias)
				keepOriginal = keepOriginal && alias.Fork
			}
		}
		if keepOriginal {
			models = append(models, model.ID)
		}
		models = append(models, aliases...)
	}
	return models
}
