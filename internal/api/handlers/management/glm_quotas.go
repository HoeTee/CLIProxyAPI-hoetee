package management

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
)

func (h *Handler) GetGLMClientQuotas(c *gin.Context) { h.getManagedClientQuotas(c, "glm-coding-plan") }
func (h *Handler) PatchGLMClientQuota(c *gin.Context) {
	h.patchManagedClientQuota(c, "glm-coding-plan")
}
func (h *Handler) GetGLMPlanQuota(c *gin.Context) {
	h.mu.Lock()
	cfg := h.cfg
	h.mu.Unlock()
	key := glmPlanKey(cfg)
	c.Header("Cache-Control", "no-store")
	if key == "" {
		c.JSON(http.StatusOK, gin.H{"configured": false})
		return
	}
	plan, err := glmquota.FetchPlan(c.Request.Context(), key)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "GLM Coding Plan quota unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"configured": true, "plan": plan})
}

func glmPlanKey(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	for _, provider := range cfg.OpenAICompatibility {
		if provider.Disabled || !strings.EqualFold(strings.TrimSpace(provider.Name), glmquota.ProviderName) ||
			!glmquota.IsOfficialEndpoint(provider.BaseURL) {
			continue
		}
		for _, entry := range provider.APIKeyEntries {
			if key := strings.TrimSpace(entry.APIKey); key != "" {
				return key
			}
		}
		return glmquota.Credential(provider.BaseURL, "")
	}
	return ""
}
