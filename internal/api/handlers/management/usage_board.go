package management

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/usagehistory"
)

type UsageBoardProvider struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Enabled          bool   `json:"enabled"`
	Status           string `json:"status"`
	Unit             string `json:"unit,omitempty"`
	PoolID           string `json:"-"`
	Protocol         string `json:"-"`
	HistoryAvailable bool   `json:"-"`
}

type usageBoardClient struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	TenantID    string `json:"tenant_id"`
}

type UsageBoardTenant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type UsageBoardOptions struct {
	Revision      string                    `json:"revision"`
	Providers     []UsageBoardProvider      `json:"providers"`
	Tenants       []UsageBoardTenant        `json:"tenants"`
	Clients       []usageBoardClient        `json:"-"`
	Compatibility []usageBoardCompatibility `json:"-"`
}

type usageBoardCompatibility struct {
	Name     string `json:"name"`
	BaseURL  string `json:"base-url"`
	Disabled bool   `json:"disabled"`
}

func usageBoardCompatibilityID(entry config.OpenAICompatibility) string {
	id := entry.ProviderKey()
	if protocol := entry.BillingProvider(); entry.ArkPlan == nil && entry.ArkPAYG == nil && id == "openai-compatible-"+protocol {
		return protocol
	}
	return id
}

func (h *Handler) usageBoardProviders(cfg *config.Config) []UsageBoardProvider {
	rows := h.providerOverview(cfg, h.authManager)
	result := make([]UsageBoardProvider, 0, len(rows))
	poolOwners, unpooledOwners := map[string]int{}, map[string]int{}
	pooledAliases := map[string]bool{}
	for _, item := range rows {
		row := UsageBoardProvider{ID: item.ID, Name: item.Name, Status: item.Status, Unit: item.Unit, Protocol: item.Protocol,
			Enabled: cfg.UsageBoard == nil || cfg.UsageBoard.Providers[item.ID], PoolID: quotaHistoryScope(cfg, item.ID)}
		historyKey := usagehistory.BoardProviderMatchKey(row.ID)
		if row.PoolID == "" {
			unpooledOwners[historyKey]++
		} else {
			poolOwners[row.PoolID]++
			pooledAliases[historyKey] = true
			pooledAliases[usagehistory.BoardProviderMatchKey(row.Protocol)] = true
		}
		result = append(result, row)
	}
	for i := range result {
		row := &result[i]
		if row.PoolID != "" {
			row.HistoryAvailable = poolOwners[row.PoolID] == 1
		} else {
			key := usagehistory.BoardProviderMatchKey(row.ID)
			row.HistoryAvailable = !pooledAliases[key] && unpooledOwners[key] == 1
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if a, b := strings.ToLower(result[i].Name), strings.ToLower(result[j].Name); a != b {
			return a < b
		}
		return result[i].ID < result[j].ID
	})
	return result
}

func initialUsageBoardConfig(providers []UsageBoardProvider) *config.UsageBoardConfig {
	board := &config.UsageBoardConfig{Providers: make(map[string]bool, len(providers))}
	for _, row := range providers {
		board.Providers[row.ID] = true
	}
	return board
}

// InitializeUsageBoardProviders preserves the current board's scope once, before serving board traffic.
func (h *Handler) InitializeUsageBoardProviders() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil || h.cfg.Home.Enabled || h.cfg.UsageBoard != nil {
		return nil
	}
	next := h.cfg.CloneForRuntime()
	next.UsageBoard = initialUsageBoardConfig(h.usageBoardProviders(next))
	// Plan credentials can be restored after route registration.
	// Preserve migration defaults without adding unregistered connections to the directory.
	pools, _ := next.CodexPools()
	for id := range pools {
		next.UsageBoard.Providers[id] = true
	}
	if err := config.SaveConfigPreserveComments(h.configFilePath, next); err != nil {
		return err
	}
	h.cfg.UsageBoard = next.UsageBoard
	h.runtimeConfig = next.CloneForRuntime()
	h.persistedConfig = next.CloneForRuntime()
	return nil
}

func (h *Handler) GetUsageBoardProviders(c *gin.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration unavailable"})
		return
	}
	c.Header("Cache-Control", "no-store")
	registrations := make([]string, 0, len(h.runtimeClients))
	for _, client := range h.runtimeClients {
		keyDigest := client.APIKeySHA256
		if keyDigest == "" {
			keyDigest = config.ClientKeyDigest(client.APIKey)
		}
		registrations = append(registrations, client.ID+"\x00"+keyDigest)
	}
	sort.Strings(registrations)
	encoded, _ := json.Marshal(registrations)
	digest := sha256.Sum256(encoded)
	c.Header("X-Usage-Client-Revision", hex.EncodeToString(digest[:]))
	c.JSON(http.StatusOK, gin.H{"revision": quotaConfigRevision(h.cfg), "providers": h.usageBoardProviders(h.cfg)})
}

func (h *Handler) PatchUsageBoardProviders(c *gin.Context) {
	var body struct {
		ExpectedRevision string `json:"expected_revision" binding:"required"`
		Provider         string `json:"provider" binding:"required"`
		Enabled          *bool  `json:"enabled" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide expected_revision, provider and enabled"})
		return
	}
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	h.mu.Lock()
	previous := h.cfg
	if previous == nil || h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration reload is not ready"})
		return
	}
	if previous.Home.Enabled || body.ExpectedRevision != quotaConfigRevision(previous) {
		h.mu.Unlock()
		c.JSON(http.StatusConflict, gin.H{"error": "configuration is managed by Home or its revision changed; refresh before saving"})
		return
	}
	providers := h.usageBoardProviders(previous)
	found := false
	for _, row := range providers {
		if row.ID == body.Provider {
			found = true
			break
		}
	}
	if !found {
		h.mu.Unlock()
		c.JSON(http.StatusNotFound, gin.H{"error": "provider not found"})
		return
	}
	next := previous.CloneForRuntime()
	if next.UsageBoard == nil {
		next.UsageBoard = initialUsageBoardConfig(providers)
	}
	if next.UsageBoard.Providers == nil {
		next.UsageBoard.Providers = map[string]bool{}
	}
	next.UsageBoard.Providers[body.Provider] = *body.Enabled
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
	applied := h.runtimeConfig != nil && reflect.DeepEqual(h.runtimeConfig.UsageBoard, next.UsageBoard)
	h.mu.Unlock()
	if !applied {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "saved to config.yaml but not applied to the running service"})
		return
	}
	h.GetUsageBoardProviders(c)
}

// UsageBoardScope returns only allowed providers and tenants from the running configuration.
func (h *Handler) UsageBoardScope(tenant string) (UsageBoardOptions, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cfg := h.runtimeConfig
	if cfg == nil || cfg.Home.Enabled || cfg.UsageBoard == nil {
		return UsageBoardOptions{}, errors.New("usage board scope unavailable")
	}
	allowedTenants := make(map[string]bool)
	rawTenants := os.Getenv("USAGE_BOARD_TENANTS")
	if strings.TrimSpace(rawTenants) == "" {
		rawTenants = "union_staff"
	}
	for _, id := range strings.Split(rawTenants, ",") {
		allowedTenants[strings.TrimSpace(id)] = true
	}
	opts := UsageBoardOptions{Providers: []UsageBoardProvider{}, Tenants: []UsageBoardTenant{}, Clients: []usageBoardClient{}, Compatibility: []usageBoardCompatibility{}}
	revisionParts := []string{quotaConfigRevision(cfg)}
	visibleProviders := make(map[string]bool)
	for _, row := range h.usageBoardProviders(cfg) {
		if row.Enabled {
			opts.Providers = append(opts.Providers, row)
			visibleProviders[row.ID] = true
			revisionParts = append(revisionParts, row.ID, row.Status, row.Protocol, row.PoolID)
			if !row.HistoryAvailable {
				revisionParts = append(revisionParts, "ambiguous")
			}
		}
	}
	for _, entry := range cfg.OpenAICompatibility {
		id := usageBoardCompatibilityID(entry)
		if !visibleProviders[id] || id != legacyUsageBoardCompatibilityID(entry.Name) {
			continue
		}
		origin, err := url.Parse(entry.BaseURL)
		if err != nil || origin.Host == "" {
			continue
		}
		metadataURL := (&url.URL{Scheme: origin.Scheme, Host: origin.Host}).String()
		opts.Compatibility = append(opts.Compatibility, usageBoardCompatibility{Name: entry.Name, BaseURL: metadataURL, Disabled: entry.Disabled})
	}
	visibleTenantIDs := make(map[string]bool)
	for _, row := range visibleTenants(cfg) {
		if allowedTenants[row.ID] {
			opts.Tenants = append(opts.Tenants, UsageBoardTenant{ID: row.ID, Name: row.Name})
			visibleTenantIDs[row.ID] = true
			revisionParts = append(revisionParts, row.ID)
		}
	}
	for _, client := range cfg.Clients {
		id := config.EffectiveTenantID(client)
		if visibleTenantIDs[id] && (tenant == "" || id == tenant) {
			opts.Clients = append(opts.Clients, usageBoardClient{ID: client.ID, DisplayName: config.EffectiveClientName(client), TenantID: id})
		}
	}
	revisionInput, _ := json.Marshal(revisionParts)
	digest := sha256.Sum256(revisionInput)
	opts.Revision = hex.EncodeToString(digest[:])
	return opts, nil
}

// The original board derives OpenAI-compatible provider IDs from these names.
func legacyUsageBoardCompatibilityID(name string) string {
	name = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "openai-compatible-")
	switch name {
	case "":
		return "openai-compatibility"
	case "deepseek", "glm-coding-plan", "openai-compatibility":
		return name
	default:
		return "openai-compatible-" + name
	}
}
