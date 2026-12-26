package management

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func (h *Handler) planAuthFileEntries(nameFilter, authIndexFilter string) []gin.H {
	if authIndexFilter != "" {
		return nil
	}
	h.mu.Lock()
	cfg := h.cfg
	if cfg == nil || cfg.Home.Enabled {
		h.mu.Unlock()
		return nil
	}
	service, err := h.planServiceLocked()
	h.mu.Unlock()
	if err != nil {
		return nil
	}
	statuses, err := service.StoredStatuses()
	if err != nil {
		return nil
	}
	entries := make([]gin.H, 0, len(statuses))
	for _, status := range statuses {
		id := planAuthID(status.RegistrationID)
		if nameFilter != "" && nameFilter != id {
			continue
		}
		h.mu.Lock()
		providerID := planProviderID(h.cfg, status)
		supportsProviderQuota := providerID != planProviderID(nil, status)
		h.mu.Unlock()
		label := status.ProviderName
		if label == "" {
			label = "Unnamed Codex Plan"
		}
		aliases := config.CredentialModelAliases(status.ModelAliases)
		if aliases == nil {
			aliases = []config.OAuthModelAlias{}
		}
		entries = append(entries, gin.H{
			"id": id, "name": id, "label": label, "type": "codex", "provider": "codex", "protocol": "codex",
			"connection_type": codex.PlanConnectionType, "registration_id": status.RegistrationID, "protected": true,
			"provider_id": providerID, "provider_name": status.ProviderName, "prefix": status.ModelPrefix, "provider_setup_required": status.ProviderName == "",
			"model_aliases":           aliases,
			"supports_provider_quota": supportsProviderQuota,
			"email":                   status.Email, "plan_type": status.PlanType, "account_type": "oauth",
			"status": status.State, "status_message": status.Reason, "disabled": status.Disabled,
			"unavailable": status.State != "ready", "runtime_only": false, "source": "protected-plan", "cooldowns": nil,
		})
	}
	return entries
}

func authFileModelExclusions(metadata map[string]any) []string {
	raw, found := metadata["excluded_models"]
	if !found {
		raw = metadata["excluded-models"]
	}
	excluded := []string{}
	switch models := raw.(type) {
	case []string:
		excluded = append(excluded, models...)
	case []any:
		for _, value := range models {
			if model, ok := value.(string); ok {
				excluded = append(excluded, model)
			}
		}
	}
	result := excluded[:0]
	for _, model := range excluded {
		if model = strings.TrimSpace(model); model != "" {
			result = append(result, model)
		}
	}
	return result
}
