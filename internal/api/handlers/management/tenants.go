package management

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

type tenantSettings struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MemberCount int    `json:"member_count"`
}

func visibleTenants(cfg *config.Config) []tenantSettings {
	rows := []tenantSettings{}
	if cfg == nil {
		return rows
	}
	ids := []string{config.DefaultTenantID}
	for _, tenant := range cfg.Tenants {
		if tenant.ID != config.DefaultTenantID {
			ids = append(ids, tenant.ID)
		}
	}
	for _, id := range ids {
		row := tenantSettings{ID: id, Name: cfg.TenantName(id)}
		for _, client := range cfg.Clients {
			if config.EffectiveTenantID(client) == id {
				row.MemberCount++
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (h *Handler) GetTenants(c *gin.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil || h.runtimeConfig == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"tenants": visibleTenants(h.runtimeConfig), "revision": quotaConfigRevision(h.cfg)})
}

func (h *Handler) PostTenant(c *gin.Context)  { h.changeTenant(c, true) }
func (h *Handler) PatchTenant(c *gin.Context) { h.changeTenant(c, false) }

func (h *Handler) changeTenant(c *gin.Context, create bool) {
	var body struct {
		ExpectedRevision string         `json:"expected_revision"`
		ID               string         `json:"id"`
		Name             identityString `json:"name"`
		Remove           bool           `json:"remove"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Remove == body.Name.Present || (body.Remove && create) ||
		(!body.Remove && config.ValidateIdentityText(body.Name.Value, 80, true) != nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide a valid tenant name"})
		return
	}
	id := body.ID
	if !create {
		if id != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "tenant ID is fixed"})
			return
		}
		id = c.Param("id")
	}
	if !config.ValidTenantID(id) || (create && strings.EqualFold(id, config.DefaultTenantID)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid or reserved tenant ID"})
		return
	}
	if body.Remove && id == config.DefaultTenantID {
		c.JSON(http.StatusConflict, gin.H{"error": "the default tenant cannot be removed"})
		return
	}
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	h.mu.Lock()
	previous := h.cfg
	if previous != nil && previous.Home.Enabled {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "configuration is managed by Home"})
		return
	}
	if previous == nil || h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration reload is not ready"})
		return
	}
	if body.ExpectedRevision == "" || body.ExpectedRevision != quotaConfigRevision(previous) {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "configuration is managed by Home or its revision changed; refresh before saving"})
		return
	}
	next := previous.CloneForRuntime()
	index := slices.IndexFunc(next.Tenants, func(t config.TenantConfig) bool { return t.ID == id })
	if create && index >= 0 {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "tenant ID already exists"})
		return
	}
	if !create && index < 0 && id != config.DefaultTenantID {
		h.mu.Unlock()
		c.JSON(http.StatusNotFound, gin.H{"error": "tenant not found"})
		return
	}
	if body.Remove {
		for _, client := range next.Clients {
			if config.EffectiveTenantID(client) == id {
				h.mu.Unlock()
				c.JSON(http.StatusConflict, gin.H{"error": "move or remove the tenant's users before removing the tenant"})
				return
			}
		}
		next.Tenants = slices.Delete(next.Tenants, index, index+1)
	} else if index < 0 {
		next.Tenants = append(next.Tenants, config.TenantConfig{ID: id, Name: strings.TrimSpace(body.Name.Value)})
	} else {
		next.Tenants[index].Name = strings.TrimSpace(body.Name.Value)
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
	h.mu.Lock()
	applied := h.runtimeConfig != nil && reflect.DeepEqual(h.runtimeConfig.Tenants, next.Tenants) && reflect.DeepEqual(h.runtimeClients, next.Clients)
	revision := quotaConfigRevision(next)
	h.mu.Unlock()
	if !applied {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "saved to config.yaml but not applied to the running service"})
		return
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"tenants": visibleTenants(next), "saved_revision": revision, "applied_revision": revision})
}
