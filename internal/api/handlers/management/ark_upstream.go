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
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/usagehistory"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"github.com/tidwall/gjson"
)

type arkUsageReader interface {
	ArkMonthlyUsage(context.Context, string, time.Time) (usagehistory.ArkAccountMonthlyUsage, error)
}

// SetArkUsageReader attaches the SQLite ledger used to report per-user monthly local usage for Ark providers.
func (h *Handler) SetArkUsageReader(reader arkUsageReader) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.arkUsageReader = reader
	h.mu.Unlock()
}

func (h *Handler) readArkMonthlyUsage(ctx context.Context, accountID string, now time.Time) *usagehistory.ArkAccountMonthlyUsage {
	h.mu.Lock()
	reader := h.arkUsageReader
	h.mu.Unlock()
	if reader == nil || accountID == "" {
		return nil
	}
	summary, err := reader.ArkMonthlyUsage(ctx, accountID, now)
	if err != nil {
		return nil
	}
	return &summary
}

func isArkProtocol(protocol string) bool {
	return protocol == arkplan.Protocol || protocol == arkplan.EmbeddingProtocol
}

func (h *Handler) bindNewArkConnection(c *gin.Context, entry *config.OpenAICompatibility) bool {
	// A create payload may carry management settings beside the server-owned account binding.
	if !isArkProtocol(entry.Protocol) || entry.ArkPlan != nil && entry.ArkPlan.AccountID != "" || entry.ArkPAYG != nil {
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
		return true
	}
	if entry.ArkPlan == nil {
		entry.ArkPlan = &arkplan.Settings{}
	}
	entry.ArkPlan.AccountID = accountID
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
	status := gin.H{"provider": entry.ProviderKey(), "provider_name": entry.Name, "base_url": entry.BaseURL,
		"unit": arkplan.Unit, "state": state, "observation": observation,
		"allocations": entry.ArkPlan.Allocations, "latest_refresh": latest, "disabled": entry.Disabled,
		"unknown_quota":                     entry.ArkPlan.EffectiveUnknownQuota(),
		"management_credentials_configured": entry.ArkPlan.HasManagementCredentials()}
	if monthly := h.readArkMonthlyUsage(c.Request.Context(), entry.ArkPlan.AccountID, now); monthly != nil {
		status["monthly_usage"] = monthly
	}
	if refresh != nil {
		status["refresh"] = refresh
	}
	chatRates, imageRates := map[string]arkplan.ChatRate{}, map[string]arkplan.Rate{}
	for _, model := range entry.Models {
		if runtime.ChatRateAt != nil && slices.ContainsFunc(model.Operations, func(operation config.ModelOperation) bool {
			return operation == config.OperationChat || arkplan.IsEmbeddingOperation(string(operation))
		}) {
			if _, listed := chatRates[model.Name]; !listed {
				if rate, available := runtime.ChatRateAt(model.Name, now); available {
					chatRates[model.Name] = rate
				}
			}
		}
		if slices.Contains(model.Operations, config.OperationImageGeneration) {
			if rate, available := arkImageRateAt(runtime, model.Name, now); available {
				imageRates[model.Name] = rate
			}
		}
	}
	status["chat_rates"], status["image_rates"] = chatRates, imageRates
	if flash, available := arkImageRateAt(runtime, arkplan.Model, now); available {
		status["rate"] = flash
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
	defaultSource := providerrates.DefaultSourceURL(arkplan.Protocol)
	configuredSource := ""
	if store != nil {
		configuredSource = store.ConfiguredSources()[arkplan.Protocol]
	}
	if configuredSource == "" && cfg != nil {
		configuredSource = cfg.OfficialRateSources.ProviderOverrides()[arkplan.Protocol]
	}
	activeSource := defaultSource
	if store != nil {
		activeSource = store.SourceURL(arkplan.Protocol)
	} else if configuredSource != "" {
		activeSource = configuredSource
	}
	status["source"] = activeSource
	status["default_source"] = defaultSource
	if configuredSource != "" {
		status["configured_source"] = configuredSource
	}
	if store != nil {
		snapshot := store.Snapshot(arkplan.Protocol)
		if snapshot.Source == "" {
			snapshot.Source = activeSource
		}
		status["latest_rate_check"] = snapshot
		status["modality_rates"] = store.ArkModalityRatesAt(now)
	}
	c.JSON(http.StatusOK, status)
}

// arkImageRateAt reads one Seedream model's rate through the per-model lookup, falling back to the legacy flash lookup.
func arkImageRateAt(runtime *arkplan.Runtime, model string, at time.Time) (arkplan.Rate, bool) {
	switch {
	case runtime.ImageRateAt != nil:
		return runtime.ImageRateAt(model, at)
	case model == arkplan.Model && runtime.RateAt != nil:
		return runtime.RateAt(at)
	}
	return arkplan.Rate{}, false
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
	case string(config.OperationChat):
		h.probeArkChat(c, cfg, entry)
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

// preserveArkAllocations keeps compatibility and raw YAML saves outside the allocation and IAM credential write path.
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
			// JSON omits the write-only IAM pair, so an absent pair keeps the saved credentials.
			if plan.AccessKey == "" && plan.SecretKey == "" {
				plan.AccessKey, plan.SecretKey = old.ArkPlan.AccessKey, old.ArkPlan.SecretKey
			}
		}
		entry.ArkPlan = &plan
	}
	return nil
}

// arkPlanPatch carries the management settings that an ark-plan write may change.
// The account binding and monthly allocations never travel through this patch.
type arkPlanPatch struct {
	AccessKey           *string `json:"access-key"`
	SecretKey           *string `json:"secret-key"`
	ClearManagementKeys *bool   `json:"clear-management-keys"`
	AccessKeyEnv        *string `json:"access-key-env"`
	SecretKeyEnv        *string `json:"secret-key-env"`
	UnknownQuota        *string `json:"unknown-quota"`
	SnapshotTTLSeconds  *int    `json:"snapshot-ttl-seconds"`
}

// decodeArkPlanPatch reads one ark-plan JSON object. Credentials are write-only.
func decodeArkPlanPatch(raw json.RawMessage) (arkPlanPatch, error) {
	var patch arkPlanPatch
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return patch, nil
	}
	err := json.Unmarshal(raw, &patch)
	return patch, err
}

// applyArkPlanPatch merges management settings and reports whether the write explicitly replaces or clears the credentials.
func applyArkPlanPatch(settings *arkplan.Settings, patch arkPlanPatch) (credentialsWritten bool) {
	if patch.ClearManagementKeys != nil && *patch.ClearManagementKeys {
		settings.AccessKey, settings.SecretKey = "", ""
		credentialsWritten = true
	}
	if patch.AccessKey != nil {
		settings.AccessKey = strings.TrimSpace(*patch.AccessKey)
		credentialsWritten = true
	}
	if patch.SecretKey != nil {
		settings.SecretKey = strings.TrimSpace(*patch.SecretKey)
		credentialsWritten = true
	}
	if patch.AccessKeyEnv != nil {
		settings.AccessKeyEnv = strings.TrimSpace(*patch.AccessKeyEnv)
	}
	if patch.SecretKeyEnv != nil {
		settings.SecretKeyEnv = strings.TrimSpace(*patch.SecretKeyEnv)
	}
	if patch.UnknownQuota != nil {
		settings.UnknownQuota = strings.TrimSpace(*patch.UnknownQuota)
	}
	if patch.SnapshotTTLSeconds != nil {
		settings.SnapshotTTLSeconds = *patch.SnapshotTTLSeconds
	}
	return credentialsWritten
}

// keepArkCredentials preserves an explicit credential write or clear across routine preservation.
// Preservation restores the saved pair whenever a JSON round trip omits it, so the
// intended pair is reapplied to the prepared configuration before it is saved.
func keepArkCredentials(next *config.Config, providerID, accessKey, secretKey string) {
	for i := range next.OpenAICompatibility {
		entry := &next.OpenAICompatibility[i]
		if entry.ProviderKey() == providerID && entry.ArkPlan != nil {
			entry.ArkPlan.AccessKey, entry.ArkPlan.SecretKey = accessKey, secretKey
		}
	}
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

type arkBulkAllocationChange struct {
	Client   string          `json:"client"`
	Expected json.RawMessage `json:"expected_allocation"`
	Amount   json.RawMessage `json:"allocation"`
}

// PatchArkAllocationsBulk atomically updates multiple client allocations for an Ark upstream.
func (h *Handler) PatchArkAllocationsBulk(c *gin.Context) {
	var payload struct {
		Changes []arkBulkAllocationChange `json:"changes"`
	}
	if c.ShouldBindJSON(&payload) != nil || len(payload.Changes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide a non-empty changes list"})
		return
	}
	type parsedChange struct {
		client   string
		expected *quotameter.Amount
		amount   *quotameter.Amount
	}
	changes := make([]parsedChange, 0, len(payload.Changes))
	seen := make(map[string]struct{}, len(payload.Changes))
	for _, item := range payload.Changes {
		clientID := strings.TrimSpace(item.Client)
		if clientID == "" || len(item.Expected) == 0 || len(item.Amount) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "each change must include client, expected_allocation, and allocation"})
			return
		}
		if _, dup := seen[clientID]; dup {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("duplicate client %q in bulk allocation changes", clientID)})
			return
		}
		seen[clientID] = struct{}{}
		var expected, amount *quotameter.Amount
		if json.Unmarshal(item.Expected, &expected) != nil || json.Unmarshal(item.Amount, &amount) != nil ||
			(expected != nil && *expected < 0) || (amount != nil && *amount < 0) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "allocation must be null or a non-negative decimal with up to nine fractional digits"})
			return
		}
		changes = append(changes, parsedChange{client: clientID, expected: expected, amount: amount})
	}
	c.Header("Cache-Control", "no-store")
	providerID := c.Param("provider")
	h.mu.Lock()
	previous := h.cfg
	next := previous.CloneForRuntime()
	entry := arkProvider(next, providerID)
	if entry == nil {
		h.mu.Unlock()
		c.JSON(http.StatusNotFound, gin.H{"error": "Ark upstream not found"})
		return
	}
	if h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration reload is not ready; retry shortly"})
		return
	}
	allocations := arkAllocations(entry)
	for _, change := range changes {
		_, allocated := (*allocations)[change.client]
		clientExists := slices.ContainsFunc(next.Clients, func(client config.ClientConfig) bool { return client.ID == change.client })
		if !clientExists && (change.amount != nil || !allocated) {
			h.mu.Unlock()
			c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("Ark allocation client %q not found", change.client)})
			return
		}
		if !arkAllocationMatches(*allocations, change.client, change.expected) {
			h.mu.Unlock()
			c.JSON(http.StatusConflict, gin.H{"code": "quota.revision_conflict", "error": "allocation changed, reload the current values before editing"})
			return
		}
	}
	for _, change := range changes {
		if change.amount == nil {
			delete(*allocations, change.client)
		} else {
			if *allocations == nil {
				*allocations = make(map[string]quotameter.Amount)
			}
			(*allocations)[change.client] = *change.amount
		}
	}
	h.cfg = next
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	h.mu.Lock()
	live := arkProvider(h.runtimeConfig, providerID)
	applied := live != nil
	if applied {
		liveAllocations := *arkAllocations(live)
		for _, change := range changes {
			if !arkAllocationMatches(liveAllocations, change.client, change.amount) {
				applied = false
				break
			}
		}
	}
	var currentAllocations map[string]quotameter.Amount
	if live != nil {
		currentAllocations = maps.Clone(*arkAllocations(live))
	}
	h.mu.Unlock()
	if !applied {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "saved to config.yaml but allocations are not active in the running service"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"provider": providerID, "allocations": currentAllocations})
}

// PatchArkPolicy updates quota admission policy settings (such as unknown-quota) on an Ark Agent Plan connection.
func (h *Handler) PatchArkPolicy(c *gin.Context) {
	var body struct {
		UnknownQuota *string `json:"unknown_quota"`
	}
	if c.ShouldBindJSON(&body) != nil || body.UnknownQuota == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide unknown_quota ('allow' or 'deny')"})
		return
	}
	policy := strings.ToLower(strings.TrimSpace(*body.UnknownQuota))
	if policy != "allow" && policy != "deny" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown_quota must be 'allow' or 'deny'"})
		return
	}
	c.Header("Cache-Control", "no-store")
	providerID := c.Param("provider")
	h.mu.Lock()
	previous := h.cfg
	next := previous.CloneForRuntime()
	entry := arkProvider(next, providerID)
	if entry == nil || entry.ArkPlan == nil {
		h.mu.Unlock()
		c.JSON(http.StatusNotFound, gin.H{"error": "Ark Agent Plan upstream not found"})
		return
	}
	if h.configReloadHook == nil || (h.configReloadReady != nil && !h.configReloadReady()) {
		h.mu.Unlock()
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "configuration reload is not ready; retry shortly"})
		return
	}
	entry.ArkPlan.UnknownQuota = policy
	h.cfg = next
	snapshot, saved := h.saveConfigAndSnapshotLocked(c)
	if !saved {
		h.cfg = previous
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	h.reloadConfigAfterManagementSave(context.WithoutCancel(c.Request.Context()), snapshot)
	h.mu.Lock()
	live := arkProvider(h.runtimeConfig, providerID)
	applied := live != nil && live.ArkPlan != nil && live.ArkPlan.EffectiveUnknownQuota() == policy
	h.mu.Unlock()
	if !applied {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "saved to config.yaml but the policy is not active in the running service"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"provider": providerID, "unknown_quota": policy})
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

// arkProbeInput selects one saved inference credential and one configured model for a management probe.
type arkProbeInput struct {
	Model      string `json:"model"`
	ModelAlias string `json:"model_alias"`
	Prompt     string `json:"prompt"`
	KeyIndex   int    `json:"key_index"`
}

// arkProbeClient returns a redirect-free client bound to the selected credential's proxy.
func arkProbeClient(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility, keyIndex int) (*http.Client, string, bool) {
	if keyIndex < 0 || keyIndex >= len(entry.APIKeyEntries) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved Ark credential"})
		return nil, "", false
	}
	key := entry.APIKeyEntries[keyIndex]
	if key.APIKey == "" || (key.Weight != nil && *key.Weight <= 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ark credential is unavailable"})
		return nil, "", false
	}
	client := helps.NewProxyAwareHTTPClient(c.Request.Context(), cfg, &coreauth.Auth{ProxyURL: key.ProxyURL}, 0)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client, key.APIKey, true
}

func (h *Handler) probeArkChat(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	var input arkProbeInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved Ark credential"})
		return
	}
	client, key, ok := arkProbeClient(c, cfg, entry, input.KeyIndex)
	if !ok {
		return
	}
	if strings.TrimSpace(input.Prompt) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide a test prompt"})
		return
	}
	if !checkArkProbeModel(c, entry, input.Model, input.ModelAlias, config.OperationChat, false) {
		return
	}
	body, err := json.Marshal(map[string]any{
		"model": input.Model, "messages": []map[string]string{{"role": "user", "content": input.Prompt}},
		"max_tokens": 32, "stream": false,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "could not construct Ark request"})
		return
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, strings.TrimRight(entry.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "could not construct Ark request"})
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.GetBody = nil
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
			parsed := gjson.ParseBytes(raw)
			if reply := parsed.Get("choices.0.message.content"); reply.Exists() {
				state = "available"
				result["reply"] = reply.String()
				if parsed.Get("usage.prompt_tokens").Exists() && parsed.Get("usage.completion_tokens").Exists() {
					result["usage"] = gin.H{"prompt_tokens": parsed.Get("usage.prompt_tokens").Int(),
						"completion_tokens": parsed.Get("usage.completion_tokens").Int(), "total_tokens": parsed.Get("usage.total_tokens").Int()}
				}
			}
		}
	}
	result["state"] = state
	c.JSON(http.StatusOK, result)
}

// arkDiscoveredModel describes one official Ark model and the operations it supports.
type arkDiscoveredModel struct {
	ID         string   `json:"id"`
	Operations []string `json:"operations"`
}

func (h *Handler) arkOfficialCatalogModelsForEntry(entry *config.OpenAICompatibility, now time.Time) []arkDiscoveredModel {
	if entry == nil {
		return []arkDiscoveredModel{}
	}
	h.mu.Lock()
	store := h.officialRateStore
	h.mu.Unlock()
	return arkOfficialCatalogModels(store, entry.Protocol, now)
}

func arkOfficialCatalogModels(store *providerrates.Store, protocol string, now time.Time) []arkDiscoveredModel {
	opsByModel := make(map[string]map[string]struct{})
	add := func(id string, ops ...string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		set := opsByModel[id]
		if set == nil {
			set = make(map[string]struct{}, len(ops))
			opsByModel[id] = set
		}
		for _, op := range ops {
			if op != "" {
				set[op] = struct{}{}
			}
		}
	}

	switch protocol {
	case arkplan.EmbeddingProtocol:
		add(arkplan.EmbeddingModel, string(config.OperationEmbeddings), string(config.OperationMultimodalEmbeddings))
		if store != nil {
			if rate, ok := store.ArkEmbeddingRateAt(now); ok {
				add(rate.Model, string(config.OperationEmbeddings), string(config.OperationMultimodalEmbeddings))
			}
		}
	case arkplan.Protocol:
		if store != nil {
			modalityRates := store.ArkModalityRatesAt(now)
			for _, row := range modalityRates.Chat {
				add(row.Model, string(config.OperationChat))
			}
			for _, row := range modalityRates.Image {
				add(row.Model, string(config.OperationImageGeneration))
			}
			for _, row := range modalityRates.Embedding {
				add(row.Model, string(config.OperationEmbeddings), string(config.OperationMultimodalEmbeddings))
			}
			for _, row := range modalityRates.Video {
				add(row.Model, string(config.OperationVideoGeneration))
			}
			for _, row := range modalityRates.Audio {
				if strings.Contains(strings.ToLower(row.Model), "asr") || row.Basis == "per_hour" {
					add(row.Model, string(config.OperationTranscription), string(config.OperationRealtimeAudio))
				} else {
					add(row.Model, string(config.OperationSpeech))
				}
			}
		}
	}

	models := make([]arkDiscoveredModel, 0, len(opsByModel))
	for id, opSet := range opsByModel {
		ops := make([]string, 0, len(opSet))
		for op := range opSet {
			ops = append(ops, op)
		}
		slices.Sort(ops)
		models = append(models, arkDiscoveredModel{
			ID:         id,
			Operations: ops,
		})
	}
	slices.SortFunc(models, func(a, b arkDiscoveredModel) int {
		return strings.Compare(a.ID, b.ID)
	})
	return models
}

func (h *Handler) probeArkUpstream(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	var input arkProbeInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved Ark credential"})
		return
	}
	client, key, ok := arkProbeClient(c, cfg, entry, input.KeyIndex)
	if !ok {
		return
	}
	method, path := http.MethodGet, "/models"
	var body []byte
	isImage := c.Param("operation") == "image-generation"
	var officialModels []arkDiscoveredModel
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
	} else {
		officialModels = h.arkOfficialCatalogModelsForEntry(entry, time.Now())
	}
	ctx := c.Request.Context()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(entry.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "could not construct Ark request"})
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.GetBody = nil
	resp, err := client.Do(req)
	if err != nil {
		out := gin.H{"state": "network_error"}
		if !isImage {
			out["official_models"] = officialModels
		}
		c.JSON(http.StatusOK, out)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	state := "upstream_error"
	result := gin.H{"status": resp.StatusCode}
	if !isImage {
		result["official_models"] = officialModels
	}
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
