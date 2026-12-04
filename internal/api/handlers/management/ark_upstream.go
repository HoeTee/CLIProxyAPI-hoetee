package management

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"github.com/tidwall/gjson"
)

func isArkProtocol(protocol string) bool {
	return protocol == arkplan.Protocol || protocol == arkplan.EmbeddingProtocol
}

func (h *Handler) bindNewArkConnection(c *gin.Context, entry *config.OpenAICompatibility) bool {
	if !isArkProtocol(entry.Protocol) || entry.ArkPlan != nil || entry.ArkPAYG != nil {
		return true
	}
	if len(entry.APIKeyEntries) == 0 || entry.APIKeyEntries[0].APIKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "an Ark inference API key is required"})
		return false
	}
	for _, saved := range h.cfg.OpenAICompatibility {
		if saved.Protocol != entry.Protocol {
			continue
		}
		for _, key := range entry.APIKeyEntries {
			if key.APIKey != "" && slices.ContainsFunc(saved.APIKeyEntries, func(existing config.OpenAICompatibilityAPIKey) bool {
				return existing.APIKey == key.APIKey
			}) {
				c.JSON(http.StatusConflict, gin.H{"error": "this API key already belongs to an Ark connection, select that connection to add a model"})
				return false
			}
		}
	}
	accountID := "ark-" + rand.Text()
	if entry.Protocol == arkplan.EmbeddingProtocol {
		entry.ArkPAYG = &arkplan.EmbeddingPAYGSettings{AccountID: accountID}
	} else {
		entry.ArkPlan = &arkplan.Settings{AccountID: accountID}
	}
	return true
}

func arkAllocations(entry *config.OpenAICompatibility) *map[string]quotameter.Amount {
	if entry.ArkPAYG != nil {
		return &entry.ArkPAYG.Allocations
	}
	return &entry.ArkPlan.Allocations
}

func arkProvider(cfg *config.Config, id string) *config.OpenAICompatibility {
	if cfg == nil || cfg.Home.Enabled {
		return nil
	}
	for i := range cfg.OpenAICompatibility {
		entry := &cfg.OpenAICompatibility[i]
		if entry.ProviderKey() == id && (entry.Protocol == arkplan.Protocol && entry.ArkPlan != nil ||
			entry.Protocol == arkplan.EmbeddingProtocol && entry.ArkPAYG != nil) {
			return entry
		}
	}
	return nil
}

func (h *Handler) arkUpstream(c *gin.Context) (*config.Config, *config.OpenAICompatibility) {
	h.mu.Lock()
	cfg := h.cfg.CloneForRuntime()
	h.mu.Unlock()
	if entry := arkProvider(cfg, c.Param("provider")); entry != nil {
		return cfg, entry
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "Ark upstream not found"})
	return nil, nil
}

func (h *Handler) finishArkModelSave(c *gin.Context, id string, models []config.OpenAICompatibilityModel, snapshot configReloadSnapshot) {
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	h.mu.Lock()
	entry := arkProvider(h.runtimeConfig, id)
	applied := entry != nil && slices.EqualFunc(entry.Models, models, func(current, expected config.OpenAICompatibilityModel) bool {
		return reflect.DeepEqual(current, expected)
	})
	h.mu.Unlock()
	if !applied {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "saved to config.yaml but the model list is not active in the running service"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *Handler) GetArkUpstreamStatus(c *gin.Context) {
	cfg, entry := h.arkUpstream(c)
	if entry == nil {
		return
	}
	c.Header("Cache-Control", "no-store")
	h.arkStatus(c, cfg, entry, nil)
}

func (h *Handler) arkStatus(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility, refresh *arkplan.RefreshResult) {
	if entry.ArkPAYG != nil {
		h.arkEmbeddingStatus(c, entry)
		return
	}
	if cfg.ArkRuntime == nil || cfg.ArkRuntime() == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Ark status unavailable"})
		return
	}
	runtime := cfg.ArkRuntime()
	now := time.Now()
	observation, state, latest := runtime.QuotaStatus(*entry.ArkPlan, now)
	policy := entry.ArkPlan.UnknownQuota
	if policy == "" {
		policy = "deny"
	}
	status := gin.H{"provider": entry.ProviderKey(), "unit": arkplan.Unit, "state": state, "observation": observation,
		"allocations": entry.ArkPlan.Allocations, "latest_refresh": latest, "disabled": entry.Disabled,
		"unknown_quota": policy}
	if refresh != nil {
		status["refresh"] = refresh
	}
	if runtime.RateAt != nil {
		if rate, available := runtime.RateAt(now); available {
			status["rate"] = rate
		}
	}
	if runtime.VideoRateAt != nil {
		if rates, available := runtime.VideoRateAt(now); available {
			status["video_rate"] = rates
		}
	}
	status["audio_rates"] = arkAudioRateStatus(runtime, now)
	h.mu.Lock()
	store := h.officialRateStore
	h.mu.Unlock()
	if store != nil {
		status["latest_rate_check"] = store.Snapshot(arkplan.Protocol)
	}
	c.JSON(http.StatusOK, status)
}

func (h *Handler) PostArkUpstreamOperation(c *gin.Context) {
	cfg, entry := h.arkUpstream(c)
	if entry == nil {
		return
	}
	if entry.Disabled {
		c.JSON(http.StatusConflict, gin.H{"error": "Ark upstream is disabled"})
		return
	}
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	switch c.Param("operation") {
	case "refresh-quota":
		if entry.ArkPlan == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Ark PAYG uses local CNY allocations"})
			return
		}
		if cfg.ArkRuntime == nil || cfg.ArkRuntime() == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Ark quota service unavailable"})
			return
		}
		result := cfg.ArkRuntime().RefreshResult(ctx, *entry.ArkPlan, helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0))
		h.arkStatus(c, cfg, entry, &result)
	case "sync-official-rates":
		h.mu.Lock()
		store := h.officialRateStore
		h.mu.Unlock()
		if store == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Ark rate catalog unavailable"})
			return
		}
		snapshot, err := store.Sync(ctx, entry.Protocol, helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0))
		respondOfficialRateSync(c, snapshot, err)
	case arkplan.EmbeddingText, arkplan.EmbeddingMultimodal:
		h.probeArkEmbedding(c, cfg, entry)
	case arkplan.VideoOperation:
		h.probeArkVideo(c, cfg, entry)
	case "catalog", "image-generation":
		h.probeArkUpstream(c, cfg, entry)
	case string(config.OperationSpeech), string(config.OperationTranscription), string(config.OperationRealtimeAudio):
		h.probeArkAudio(c, cfg, entry, config.ModelOperation(c.Param("operation")))
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported Ark upstream operation"})
	}
}

// preserveArkAllocations keeps compatibility and raw YAML saves outside the allocation write path.
func preserveArkAllocations(next, previous *config.Config) error {
	previousEntries := make(map[string]config.OpenAICompatibility)
	if previous != nil {
		for _, entry := range previous.OpenAICompatibility {
			previousEntries[entry.ProviderKey()] = entry
		}
	}
	for i := range next.OpenAICompatibility {
		entry := &next.OpenAICompatibility[i]
		old, exists := previousEntries[entry.ProviderKey()]
		if exists && old.Protocol != entry.Protocol && (isArkProtocol(old.Protocol) || isArkProtocol(entry.Protocol)) {
			return fmt.Errorf("provider %q cannot switch Ark billing modes or protocols", entry.Name)
		}
		if entry.ArkPAYG != nil {
			settings := *entry.ArkPAYG
			settings.Allocations = nil
			if old.ArkPAYG != nil {
				if old.ArkPAYG.AccountID != settings.AccountID {
					return fmt.Errorf("provider %q cannot change its Ark PAYG account ID", entry.Name)
				}
				settings.Allocations = maps.Clone(old.ArkPAYG.Allocations)
			}
			entry.ArkPAYG = &settings
		}
		if entry.ArkPlan == nil {
			continue
		}
		plan := *entry.ArkPlan
		plan.Allocations = nil
		if old.ArkPlan != nil {
			plan.Allocations = maps.Clone(old.ArkPlan.Allocations)
		}
		entry.ArkPlan = &plan
	}
	return nil
}

func (h *Handler) PatchArkAllocation(c *gin.Context) {
	var change struct {
		Expected json.RawMessage `json:"expected_allocation"`
		Amount   json.RawMessage `json:"allocation"`
	}
	if c.ShouldBindJSON(&change) != nil || len(change.Expected) == 0 || len(change.Amount) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide expected_allocation and allocation"})
		return
	}
	var expected, amount *quotameter.Amount
	if json.Unmarshal(change.Expected, &expected) != nil || json.Unmarshal(change.Amount, &amount) != nil ||
		(expected != nil && *expected < 0) || (amount != nil && *amount < 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "allocation must be null or a non-negative decimal with up to nine fractional digits"})
		return
	}
	c.Header("Cache-Control", "no-store")
	providerID, clientID := c.Param("provider"), c.Param("client")
	snapshot, saved := h.saveArkAllocation(c, providerID, clientID, expected, amount)
	if !saved {
		return
	}
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	h.mu.Lock()
	entry := arkProvider(h.runtimeConfig, providerID)
	applied := entry != nil && arkAllocationMatches(*arkAllocations(entry), clientID, amount)
	h.mu.Unlock()
	if !applied {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "saved to config.yaml but the allocation is not active in the running service"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"provider": providerID, "client": clientID, "allocation": amount})
}

func arkAllocationMatches(allocations map[string]quotameter.Amount, id string, expected *quotameter.Amount) bool {
	current, found := allocations[id]
	if expected == nil {
		return !found
	}
	return found && current == *expected
}

func (h *Handler) saveArkAllocation(c *gin.Context, providerID, clientID string, expected, amount *quotameter.Amount) (configReloadSnapshot, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	previous := h.cfg
	next := previous.CloneForRuntime()
	entry := arkProvider(next, providerID)
	if entry == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Ark upstream not found"})
		return configReloadSnapshot{}, false
	}
	if h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration reload is not ready; retry shortly"})
		return configReloadSnapshot{}, false
	}
	allocations := arkAllocations(entry)
	_, allocated := (*allocations)[clientID]
	clientExists := slices.ContainsFunc(next.Clients, func(client config.ClientConfig) bool { return client.ID == clientID })
	if !clientExists && (amount != nil || !allocated) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Ark allocation client not found"})
		return configReloadSnapshot{}, false
	}
	if !arkAllocationMatches(*allocations, clientID, expected) {
		c.JSON(http.StatusConflict, gin.H{"error": "allocation changed, reload the current value before editing"})
		return configReloadSnapshot{}, false
	}
	if amount == nil {
		delete(*allocations, clientID)
	} else {
		if *allocations == nil {
			*allocations = make(map[string]quotameter.Amount)
		}
		(*allocations)[clientID] = *amount
	}
	h.cfg = next
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
	}
	return snapshot, saved
}

func (h *Handler) probeArkUpstream(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	var input struct {
		Model      string `json:"model"`
		ModelAlias string `json:"model_alias"`
		Prompt     string `json:"prompt"`
		KeyIndex   int    `json:"key_index"`
	}
	if c.ShouldBindJSON(&input) != nil || input.KeyIndex < 0 || input.KeyIndex >= len(entry.APIKeyEntries) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved Ark credential"})
		return
	}
	key := entry.APIKeyEntries[input.KeyIndex]
	if key.APIKey == "" || (key.Weight != nil && *key.Weight <= 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ark credential is unavailable"})
		return
	}
	method, path := http.MethodGet, "/models"
	var body []byte
	isImage := c.Param("operation") == "image-generation"
	if isImage {
		if !checkArkProbeModel(c, entry, input.Model, input.ModelAlias, config.OperationImageGeneration, false) {
			return
		}
		raw, _ := json.Marshal(map[string]string{"prompt": input.Prompt})
		var err error
		if body, err = arkplan.PrepareImage(raw, input.Model); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		method, path = http.MethodPost, "/images/generations"
	}
	ctx := c.Request.Context()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(entry.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "could not construct Ark request"})
		return
	}
	req.Header.Set("Authorization", "Bearer "+key.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.GetBody = nil
	client := helps.NewProxyAwareHTTPClient(ctx, cfg, &coreauth.Auth{ProxyURL: key.ProxyURL}, 0)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"state": "network_error"})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	state := "upstream_error"
	result := gin.H{"status": resp.StatusCode}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		state = "authentication_error"
	case http.StatusTooManyRequests:
		state = "quota_error"
	case http.StatusOK:
		const maxProbe = 1 << 20
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxProbe+1))
		state = "invalid_response"
		if readErr == nil && len(raw) <= maxProbe {
			if isImage {
				if count, err := arkplan.CountOutputs(raw); err == nil && count == 1 {
					state = "available"
					for _, image := range gjson.GetBytes(raw, "data").Array() {
						if url := image.Get("url").String(); url != "" {
							result["image_url"] = url
							break
						}
					}
				}
			} else {
				var catalog struct{ Data *[]struct{ ID string } }
				if json.Unmarshal(raw, &catalog) == nil && catalog.Data != nil {
					state = "available"
					models := make([]string, 0)
					seen := make(map[string]bool)
					for _, model := range *catalog.Data {
						if id := strings.TrimSpace(model.ID); id != "" && !seen[id] {
							models = append(models, id)
							seen[id] = true
						}
					}
					result["models"] = models
				}
			}
		}
	}
	result["state"] = state
	c.JSON(http.StatusOK, result)
}

func checkArkProbeModel(c *gin.Context, entry *config.OpenAICompatibility, name, alias string, operation config.ModelOperation, followUp bool) bool {
	found := false
	for _, model := range entry.Models {
		public := strings.TrimSpace(model.Alias)
		if public == "" {
			public = model.Name
		}
		if model.Name != name || !model.SupportsOperation(operation) || (alias != "" && config.PublicModelName(entry.Prefix, public) != alias) {
			continue
		}
		if model.Disabled && !followUp {
			message := "Ark model is disabled"
			if alias == "" {
				message = "An Ark model for this operation is disabled. Select an enabled public model alias."
			}
			c.JSON(http.StatusConflict, gin.H{"error": message})
			return false
		}
		found = true
	}
	if !found {
		c.JSON(http.StatusBadRequest, gin.H{"error": "model operation is not configured"})
	}
	return found
}
