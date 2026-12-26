package management

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type overviewProvider struct {
	ID                string                     `json:"id"`
	Name              string                     `json:"name,omitempty"`
	Protocol          string                     `json:"protocol"`
	Status            string                     `json:"status"`
	Unit              string                     `json:"unit"`
	Monitored         bool                       `json:"monitored"`
	Credentials       []overviewCredential       `json:"credentials"`
	UnavailableModels []overviewUnavailableModel `json:"unavailable_models,omitempty"`
}

type overviewUnavailableModel struct {
	Public   string `json:"public"`
	Upstream string `json:"upstream,omitempty"`
	Reason   string `json:"reason"`
}

type overviewCredential struct {
	Kind        string               `json:"kind"`
	Name        string               `json:"name,omitempty"`
	Disabled    bool                 `json:"disabled"`
	Models      []string             `json:"models"`
	ModelRoutes []overviewModelRoute `json:"model_routes,omitempty"`
}

type overviewModelRoute struct {
	Upstream   string   `json:"upstream"`
	Public     string   `json:"public"`
	Operations []string `json:"operations,omitempty"`
}

func (h *Handler) SetCodexCatalogRefreshHook(hook func(context.Context, string) error) {
	h.mu.Lock()
	h.codexCatalogRefreshHook = hook
	h.mu.Unlock()
}

func (h *Handler) SetCodexCatalogLookupHook(hook func(string) ([]codex.CatalogModel, string, time.Time, bool)) {
	h.mu.Lock()
	h.codexCatalogLookupHook = hook
	h.mu.Unlock()
}

// GetProviderOverview exposes the effective model registry and client policies without API keys.
func (h *Handler) GetProviderOverview(c *gin.Context) {
	h.mu.Lock()
	cfg, manager, glmStore := h.cfg, h.authManager, h.glmRateStore
	refresh := h.codexCatalogRefreshHook
	h.mu.Unlock()
	if cfg == nil || manager == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "provider overview unavailable"})
		return
	}
	if c.Query("refresh") == "codex" && refresh != nil {
		if err := refresh(c.Request.Context(), ""); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "Codex model refresh failed; previous models remain available"})
			return
		}
	}
	providers := h.providerOverviewWithRates(cfg, manager, glmStore)
	type clientPolicy struct {
		ID     string              `json:"id"`
		Quotas config.ClientQuotas `json:"quotas"`
	}
	clients := make([]clientPolicy, 0, len(cfg.Clients))
	for _, client := range cfg.Clients {
		clients = append(clients, clientPolicy{ID: client.ID, Quotas: client.Quotas})
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"providers": providers, "clients": clients, "legacy_api_key_count": len(cfg.APIKeys),
		"model_count": len(registry.GetGlobalRegistry().GetAvailableModels("openai")),
	})
}

func (h *Handler) providerOverview(cfg *config.Config, manager *coreauth.Manager) []overviewProvider {
	return h.providerOverviewWithRates(cfg, manager, nil)
}

func (h *Handler) providerOverviewWithRates(cfg *config.Config, manager *coreauth.Manager, glmStore *glmrates.Store) []overviewProvider {
	byID := make(map[string]*overviewProvider)
	compatibility := make(map[string]*overviewProvider)
	compatConfigs := make(map[string]*config.OpenAICompatibility)
	for i := range cfg.OpenAICompatibility {
		entry := &cfg.OpenAICompatibility[i]
		if strings.TrimSpace(entry.BaseURL) == "" {
			continue
		}
		id := usageBoardCompatibilityID(*entry)
		protocol := entry.BillingProvider()
		if protocol == "" {
			protocol = "openai-compatibility"
		}
		status := "configured"
		if entry.Disabled {
			status = "disabled"
		}
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			name = id
		}
		item := &overviewProvider{ID: id, Name: name, Protocol: protocol, Status: status, Credentials: []overviewCredential{}}
		providerKey := entry.ProviderKey()
		byID[id], compatibility[providerKey], compatConfigs[providerKey] = item, item, entry
	}
	var auths []*coreauth.Auth
	if manager != nil {
		auths = manager.List()
	}
	codexPools, _ := cfg.CodexPools()
	reg := registry.GetGlobalRegistry()
	for _, auth := range auths {
		if auth == nil || h.isNonCredentialAuth(auth) || auth.OAuthProviderSetupPending() || authBackingFileMissing(auth) {
			continue
		}
		id := apiKeyUsageProviderKey(auth)
		name := strings.TrimSpace(auth.Attributes["compat_name"])
		protocol := quotameter.CanonicalProvider(auth.Provider)
		if profileID := auth.OAuthProviderID(); profileID != "" {
			id, name = profileID, auth.OAuthProviderName()
		}
		if auth.Provider == "codex" {
			if poolID, policy, err := cfg.CodexPolicyForAccount(quotaSetupAccount(auth)); err == nil {
				id, name = poolID, policy.ProviderName
				if poolID != "codex" {
					name = codexPools[poolID].Name
				}
				if name == "" {
					name = "Codex"
				}
			}
		}
		if coreauth.IsProtectedPlanAuth(auth) {
			name = auth.OAuthProviderName()
			if name == "" {
				name = "Unnamed Codex Plan"
			}
		}
		providerKey := strings.TrimSpace(auth.Attributes["provider_key"])
		if providerKey == "" && auth.Attributes["compat_name"] != "" {
			providerKey = config.OpenAICompatibleProviderKey(strings.TrimSpace(auth.Attributes["compat_name"]))
		}
		if item := compatibility[providerKey]; item != nil {
			if item.Status == "disabled" && len(item.Credentials) == 0 {
				continue
			}
			id, name, protocol = item.ID, item.Name, item.Protocol
		} else if providerKey == "openai-compatibility" || strings.HasPrefix(providerKey, "openai-compatible-") || auth.Attributes["compat_name"] != "" {
			if auth.AuthSourceKind() == coreauth.AuthSourceConfig {
				continue
			}
			id = providerKey
		}
		provider := byID[id]
		if provider == nil {
			if name == "" {
				name = id
			}
			provider = &overviewProvider{ID: id, Name: name, Protocol: protocol, Status: "disabled"}
			byID[id] = provider
		}
		if name != "" {
			provider.Name = name
		}
		kind, _ := auth.AccountInfo()
		credential := overviewCredential{Kind: kind, Disabled: auth.Disabled || auth.Status == coreauth.StatusDisabled, Models: []string{}}
		if !credential.Disabled {
			provider.Status = "active"
		}
		if kind == "oauth" {
			credential.Name = auth.FileName
			if coreauth.IsProtectedPlanAuth(auth) {
				credential.Name = auth.ID
			}
		}
		compatEntry := resolveOverviewCompatEntry(cfg, compatConfigs, auth, providerKey)
		var chatProvider bool
		switch oauthProtocol(auth) {
		case "codex", "anthropic", "gemini", "antigravity", "kimi", "kimi-ai", "devin", "xai", "meta":
			chatProvider = compatEntry == nil && auth.AuthKind() != coreauth.AuthKindAPIKey
		}
		for _, model := range reg.GetModelsForClient(auth.ID) {
			credential.Models = append(credential.Models, model.ID)
			upstream := model.MetadataModelID
			if upstream == "" && chatProvider {
				upstream = model.RouteModelID
				if upstream == "" {
					upstream = model.ID
				}
			}
			ops, compatUpstream := compatibilityModelOperations(compatEntry, auth.Prefix, model)
			if chatProvider && len(ops) == 0 {
				ops = []string{string(config.OperationChat)}
			}
			if upstream == "" && compatUpstream != "" {
				upstream = compatUpstream
			}
			if upstream != "" || len(ops) > 0 {
				credential.ModelRoutes = append(credential.ModelRoutes, overviewModelRoute{
					Upstream:   upstream,
					Public:     model.ID,
					Operations: ops,
				})
			}
		}
		sort.Strings(credential.Models)
		sort.Slice(credential.ModelRoutes, func(i, j int) bool { return credential.ModelRoutes[i].Public < credential.ModelRoutes[j].Public })
		provider.Credentials = append(provider.Credentials, credential)
	}
	var (
		glmRatesLoaded bool
		glmRates       quotameter.Rates
		hasGLMRates    bool
	)
	hasVerifiedGLMRate := func(upstream string) bool {
		if !glmRatesLoaded {
			glmRatesLoaded = true
			now := time.Now()
			if cfg.GLMRateSource != nil {
				if rates, err := cfg.GLMRateSource(now); err == nil {
					glmRates = rates
					hasGLMRates = true
				}
			}
			if !hasGLMRates && glmStore != nil {
				if rates, err := glmStore.RatesAt(now); err == nil {
					glmRates = rates
					hasGLMRates = true
				}
			}
		}
		if !hasGLMRates {
			return false
		}
		price, errPrice := glmRates.Price(upstream, "standard")
		return errPrice == nil && validOverviewModelPrice(price)
	}
	unavailableByProvider := make(map[*overviewProvider]map[string]overviewUnavailableModel)
	for i := range cfg.OpenAICompatibility {
		entry := &cfg.OpenAICompatibility[i]
		if strings.TrimSpace(entry.BaseURL) == "" || entry.Disabled {
			continue
		}
		provider := compatibility[entry.ProviderKey()]
		if provider == nil || provider.Status == "disabled" {
			continue
		}
		registeredSet := make(map[string]struct{})
		hasEnabledCred := false
		for _, cred := range provider.Credentials {
			if cred.Disabled {
				continue
			}
			hasEnabledCred = true
			for _, modelID := range cred.Models {
				if trimmed := strings.TrimSpace(modelID); trimmed != "" {
					registeredSet[trimmed] = struct{}{}
				}
			}
		}
		if len(provider.Credentials) > 0 && !hasEnabledCred {
			continue
		}
		prefix := strings.TrimSpace(entry.Prefix)
		isGLMCodingPlan := entry.BillingProvider() == "glm-coding-plan"
		for _, configured := range entry.Models {
			if configured.Disabled {
				continue
			}
			name := strings.TrimSpace(configured.Name)
			alias := strings.TrimSpace(configured.Alias)
			base := alias
			if base == "" {
				base = name
			}
			if base == "" {
				continue
			}
			publicID := config.PublicModelName(prefix, base)
			if _, ok := registeredSet[publicID]; ok {
				continue
			}
			if prefix != "" {
				if _, ok := registeredSet[prefix+"/"+base]; ok {
					continue
				}
			}
			reason := "not_registered"
			if isGLMCodingPlan && !hasVerifiedGLMRate(name) {
				reason = "missing_verified_rate"
			}
			bucket := unavailableByProvider[provider]
			if bucket == nil {
				bucket = make(map[string]overviewUnavailableModel)
				unavailableByProvider[provider] = bucket
			}
			if existing, exists := bucket[publicID]; !exists || (existing.Reason != "missing_verified_rate" && reason == "missing_verified_rate") {
				bucket[publicID] = overviewUnavailableModel{
					Public:   publicID,
					Upstream: name,
					Reason:   reason,
				}
			}
		}
	}
	for provider, bucket := range unavailableByProvider {
		if len(bucket) == 0 {
			continue
		}
		items := make([]overviewUnavailableModel, 0, len(bucket))
		for _, item := range bucket {
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Public < items[j].Public })
		provider.UnavailableModels = items
	}
	providers := make([]overviewProvider, 0, len(byID))
	for _, provider := range byID {
		provider.Unit = quotameter.BillingUnit(provider.Protocol)
		provider.Monitored = provider.Unit != ""
		credentials := provider.Credentials
		sort.SliceStable(credentials, func(i, j int) bool {
			a, b := credentials[i], credentials[j]
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
			if a.Name != b.Name {
				return a.Name < b.Name
			}
			return strings.Join(a.Models, "\x00") < strings.Join(b.Models, "\x00")
		})
		providers = append(providers, *provider)
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i].ID < providers[j].ID })
	return providers
}

func resolveOverviewCompatEntry(cfg *config.Config, compatConfigs map[string]*config.OpenAICompatibility, auth *coreauth.Auth, providerKey string) *config.OpenAICompatibility {
	if cfg == nil || auth == nil {
		return nil
	}
	if idxStr := strings.TrimSpace(auth.Attributes["config_index"]); idxStr != "" {
		if idx, err := strconv.Atoi(idxStr); err == nil && idx >= 0 && idx < len(cfg.OpenAICompatibility) {
			candidate := &cfg.OpenAICompatibility[idx]
			if providerKey == "" || candidate.ProviderKey() == providerKey {
				return candidate
			}
		}
	}
	if entry := compatConfigs[providerKey]; entry != nil {
		return entry
	}
	return compatConfigs[strings.TrimSpace(auth.Provider)]
}

func compatibilityModelOperations(entry *config.OpenAICompatibility, authPrefix string, model *registry.ModelInfo) ([]string, string) {
	if model == nil {
		return nil, ""
	}
	if entry == nil {
		if model.Type == registry.OpenAIImageModelType {
			return []string{string(config.OperationImageGeneration)}, ""
		}
		return nil, ""
	}
	prefix := strings.TrimSpace(entry.Prefix)
	if prefix == "" {
		prefix = strings.TrimSpace(authPrefix)
	}
	seen := make(map[string]struct{})
	var upstream string
	for _, configured := range entry.Models {
		if configured.Disabled {
			continue
		}
		name := strings.TrimSpace(configured.Name)
		alias := strings.TrimSpace(configured.Alias)
		base := alias
		if base == "" {
			base = name
		}
		if base == "" {
			continue
		}
		matched := model.ID == config.PublicModelName(prefix, base) ||
			(prefix != "" && model.ID == prefix+"/"+base) ||
			(model.RouteModelID != "" && model.RouteModelID == base) ||
			(prefix == "" && model.ID == base)
		if !matched {
			continue
		}
		if upstream == "" && name != "" {
			upstream = name
		}
		if len(configured.Operations) > 0 {
			for _, op := range configured.Operations {
				if normalized := strings.ToLower(strings.TrimSpace(string(op))); normalized != "" {
					seen[normalized] = struct{}{}
				}
			}
		} else if configured.Image {
			seen[string(config.OperationImageGeneration)] = struct{}{}
		}
	}
	if len(seen) == 0 {
		if model.Type == registry.OpenAIImageModelType {
			return []string{string(config.OperationImageGeneration)}, upstream
		}
		return nil, upstream
	}
	ops := make([]string, 0, len(seen))
	for op := range seen {
		ops = append(ops, op)
	}
	sort.Strings(ops)
	return ops, upstream
}

func validOverviewModelPrice(price quotameter.Price) bool {
	for _, value := range []string{price.Input, price.Cached, price.Output} {
		if amount, err := quotameter.ParseAmount(value); err != nil || amount < 0 {
			return false
		}
	}
	return price.Divisor > 0
}
