package management

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

var newClientID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type clientRemovalHistory interface {
	MarkClientRemoved(context.Context, string) error
}

type clientSettings struct {
	ID               string              `json:"id"`
	DisplayName      string              `json:"display_name"`
	TenantID         string              `json:"tenant_id"`
	TenantName       string              `json:"tenant_name"`
	Note             string              `json:"note"`
	Disabled         bool                `json:"disabled"`
	AllowedProviders []string            `json:"allowed_providers"`
	Quotas           config.ClientQuotas `json:"quotas"`
}

type clientChange struct {
	ExpectedRevision string               `json:"expected_revision"`
	ID               string               `json:"id"`
	DisplayName      identityString       `json:"display_name"`
	TenantID         identityString       `json:"tenant_id"`
	Note             identityString       `json:"note"`
	Disabled         *bool                `json:"disabled"`
	AllowedProviders *[]string            `json:"allowed_providers"`
	Quotas           *config.ClientQuotas `json:"quotas"`
	Remove           bool                 `json:"remove"`
}

func (change clientChange) changesSettings() bool {
	return change.Disabled != nil || change.AllowedProviders != nil || change.Quotas != nil ||
		change.DisplayName.Present || change.TenantID.Present || change.Note.Present
}

type identityString struct {
	Present bool
	Value   string
}

func (field *identityString) UnmarshalJSON(raw []byte) error {
	field.Present = true
	if strings.TrimSpace(string(raw)) == "null" {
		return errors.New("identity fields cannot be null")
	}
	return json.Unmarshal(raw, &field.Value)
}

func visibleClient(client config.ClientConfig, cfg *config.Config) clientSettings {
	tenant := config.EffectiveTenantID(client)
	return clientSettings{ID: client.ID, DisplayName: config.EffectiveClientName(client), TenantID: tenant,
		TenantName: cfg.TenantName(tenant), Note: client.Note, Disabled: client.Disabled,
		AllowedProviders: append([]string{}, client.AllowedProviders...), Quotas: client.Quotas}
}

func (h *Handler) GetClients(c *gin.Context) {
	h.mu.Lock()
	if h.cfg == nil {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	clients := make([]clientSettings, 0, len(h.runtimeClients))
	for _, client := range h.runtimeClients {
		clients = append(clients, visibleClient(client, h.runtimeConfig))
	}
	revision := quotaConfigRevision(h.cfg)
	h.mu.Unlock()
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"clients": clients, "revision": revision})
}

func (h *Handler) SetClientRemovalHistory(store clientRemovalHistory) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clientRemovalHistory = store
}

func (h *Handler) PostClient(c *gin.Context) {
	var body clientChange
	if err := c.ShouldBindJSON(&body); err != nil || !newClientID.MatchString(body.ID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "client ID must contain 1 to 64 letters, digits, dots, hyphens or underscores, and begin with a letter or digit"})
		return
	}
	if body.Remove {
		c.JSON(http.StatusBadRequest, gin.H{"error": "remove is only accepted when editing an existing user"})
		return
	}
	h.changeClient(c, body.ID, body, true, true)
}

func (h *Handler) PatchClient(c *gin.Context) {
	var body clientChange
	if err := c.ShouldBindJSON(&body); err != nil || body.ID != "" || body.Remove == body.changesSettings() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide identity, disabled, allowed_providers, or quotas; client ID is fixed"})
		return
	}
	h.changeClient(c, c.Param("id"), body, false, false)
}

func (h *Handler) RotateClientKey(c *gin.Context) {
	var body clientChange
	if err := c.ShouldBindJSON(&body); err != nil || body.ID != "" || body.Remove || body.changesSettings() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide expected_revision only"})
		return
	}
	h.changeClient(c, c.Param("id"), body, false, true)
}

func (h *Handler) changeClient(c *gin.Context, id string, body clientChange, create, issueKey bool) {
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	var key string
	if issueKey {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "could not generate client key"})
			return
		}
		key = "cpa_" + base64.RawURLEncoding.EncodeToString(secret[:])
	}
	client, snapshot, saved := h.saveClientChange(c, id, body, create, key)
	if !saved {
		return
	}
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	if !h.clientChangeApplied(client, body.Remove) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "saved to config.yaml but not applied to the running service"})
		return
	}
	if body.Remove {
		h.mu.Lock()
		applied := quotaConfigRevision(h.runtimeConfig)
		h.mu.Unlock()
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"removed": true, "saved_revision": quotaConfigRevision(snapshot.cfg), "applied_revision": applied})
		return
	}
	response := gin.H{"client": visibleClient(client, snapshot.cfg)}
	h.mu.Lock()
	response["saved_revision"] = quotaConfigRevision(snapshot.cfg)
	response["applied_revision"] = quotaConfigRevision(h.runtimeConfig)
	h.mu.Unlock()
	for _, provider := range []string{"codex", "deepseek", "glm-coding-plan"} {
		_, field, _ := quotaProvider(provider)
		if len(quotaClientPolicy(client, field)) == 0 {
			continue
		}
		state, err := h.quotaPolicyResponse(c.Request.Context(), provider)
		if err != nil || state["applied_revision"] != response["saved_revision"] {
			response["applied_revision"] = ""
		}
	}
	if issueKey {
		response["api_key"] = key
	}
	status := http.StatusOK
	if create {
		status = http.StatusCreated
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(status, response)
}

func (h *Handler) clientChangeApplied(want config.ClientConfig, removed bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, actual := range h.runtimeClients {
		if actual.ID == want.ID {
			return !removed && actual.APIKey == want.APIKey && actual.APIKeySHA256 == want.APIKeySHA256 && actual.Disabled == want.Disabled &&
				actual.DisplayName == want.DisplayName && actual.TenantID == want.TenantID && actual.Note == want.Note &&
				h.runtimeConfig != nil && h.runtimeConfig.TenantName(config.EffectiveTenantID(actual)) == h.cfg.TenantName(config.EffectiveTenantID(want)) &&
				slices.Equal(actual.AllowedProviders, want.AllowedProviders) && reflect.DeepEqual(actual.Quotas, want.Quotas)
		}
	}
	return removed && h.runtimeConfig != nil
}

func (h *Handler) saveClientChange(c *gin.Context, id string, body clientChange, create bool, key string) (config.ClientConfig, configReloadSnapshot, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return config.ClientConfig{}, configReloadSnapshot{}, false
	}
	if h.cfg.Home.Enabled {
		c.JSON(http.StatusConflict, gin.H{"error": "configuration is managed by Home"})
		return config.ClientConfig{}, configReloadSnapshot{}, false
	}
	if h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration reload is not ready; retry shortly"})
		return config.ClientConfig{}, configReloadSnapshot{}, false
	}
	previous := h.cfg
	if body.ExpectedRevision == "" || body.ExpectedRevision != quotaConfigRevision(previous) {
		c.JSON(http.StatusConflict, gin.H{"error": "configuration revision changed or missing; refresh before saving"})
		return config.ClientConfig{}, configReloadSnapshot{}, false
	}
	next := previous.CloneForRuntime()
	index := slices.IndexFunc(next.Clients, func(client config.ClientConfig) bool { return client.ID == id })
	if create {
		if index >= 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "client ID already exists"})
			return config.ClientConfig{}, configReloadSnapshot{}, false
		}
		index = len(next.Clients)
		next.Clients = append(next.Clients, config.ClientConfig{ID: id})
	} else if index < 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "client not found"})
		return config.ClientConfig{}, configReloadSnapshot{}, false
	}
	client := &next.Clients[index]
	if key != "" || body.Remove {
		oldDigest := client.APIKeySHA256
		if client.APIKey != "" {
			oldDigest = config.ClientKeyDigest(client.APIKey)
		}
		if oldDigest != "" {
			// A legacy entry for the same secret must not keep the rotated credential alive.
			next.APIKeys = slices.DeleteFunc(next.APIKeys, func(key string) bool {
				return config.ClientKeyDigest(strings.TrimSpace(key)) == oldDigest
			})
		}
		if key != "" {
			client.APIKey, client.APIKeySHA256 = "", config.ClientKeyDigest(key)
		}
	}
	if body.Remove {
		if h.clientRemovalHistory == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage history is unavailable; cannot preserve historical records for removal"})
			return config.ClientConfig{}, configReloadSnapshot{}, false
		}
		if err := h.clientRemovalHistory.MarkClientRemoved(context.WithoutCancel(c.Request.Context()), id); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "could not record the client removal in usage history"})
			return config.ClientConfig{}, configReloadSnapshot{}, false
		}
		client = &config.ClientConfig{ID: id}
		next.Clients = slices.Delete(next.Clients, index, index+1)
		for _, entry := range next.OpenAICompatibility {
			if entry.ArkPlan != nil {
				delete(entry.ArkPlan.Allocations, id)
			}
			if entry.ArkPAYG != nil {
				delete(entry.ArkPAYG.Allocations, id)
			}
		}
		next.RequireAPIKey = true
	}
	if body.Disabled != nil {
		client.Disabled = *body.Disabled
	}
	if body.AllowedProviders != nil {
		client.AllowedProviders = *body.AllowedProviders
	}
	if body.Quotas != nil {
		client.Quotas = *body.Quotas
	}
	if body.DisplayName.Present {
		client.DisplayName = body.DisplayName.Value
	}
	if body.TenantID.Present {
		client.TenantID = body.TenantID.Value
	}
	if body.Note.Present {
		client.Note = body.Note.Value
	}
	if err := next.ValidateClients(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return config.ClientConfig{}, configReloadSnapshot{}, false
	}
	h.cfg = next
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
	}
	return *client, snapshot, saved
}
