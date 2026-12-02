package management

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func (h *Handler) arkUpstream(c *gin.Context) (*config.Config, *config.OpenAICompatibility) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg != nil && !h.cfg.Home.Enabled {
		cfg := h.cfg.CloneForRuntime()
		for i := range cfg.OpenAICompatibility {
			entry := &cfg.OpenAICompatibility[i]
			if entry.ProviderKey() == c.Param("provider") && entry.ArkPlan != nil {
				return cfg, entry
			}
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "Ark upstream not found"})
	return nil, nil
}

func (h *Handler) GetArkUpstreamStatus(c *gin.Context) {
	cfg, entry := h.arkUpstream(c)
	if entry == nil {
		return
	}
	c.Header("Cache-Control", "no-store")
	h.arkStatus(c, cfg, entry)
}

func (h *Handler) arkStatus(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	if cfg.ArkRuntime == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Ark status unavailable"})
		return
	}
	runtime := cfg.ArkRuntime()
	now := time.Now()
	observation, state := runtime.Status(*entry.ArkPlan, now)
	status := gin.H{"unit": arkplan.Unit, "state": state, "observation": observation, "allocations": entry.ArkPlan.Allocations}
	if runtime.RateAt != nil {
		if rate, available := runtime.RateAt(now); available {
			status["rate"] = rate
		}
	}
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
		if cfg.ArkRuntime == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Ark quota service unavailable"})
			return
		}
		_ = cfg.ArkRuntime().Refresh(ctx, *entry.ArkPlan, helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0))
		h.arkStatus(c, cfg, entry)
	case "sync-official-rates":
		h.mu.Lock()
		store := h.officialRateStore
		h.mu.Unlock()
		if store == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Ark rate catalog unavailable"})
			return
		}
		snapshot, err := store.Sync(ctx, arkplan.Protocol, helps.NewProxyAwareHTTPClient(ctx, cfg, nil, 0))
		respondOfficialRateSync(c, snapshot, err)
	case "catalog", "image-generation":
		h.probeArkUpstream(c, cfg, entry)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported Ark upstream operation"})
	}
}

func (h *Handler) probeArkUpstream(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	var input struct {
		Model    string `json:"model"`
		Prompt   string `json:"prompt"`
		KeyIndex int    `json:"key_index"`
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
		var found bool
		for _, model := range entry.Models {
			found = found || (input.Model == model.Name && model.SupportsOperation(config.OperationImageGeneration))
		}
		if !found {
			c.JSON(http.StatusBadRequest, gin.H{"error": "model operation is not configured"})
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
				}
			} else {
				var catalog struct{ Data *[]struct{ ID string } }
				if json.Unmarshal(raw, &catalog) == nil && catalog.Data != nil {
					state = "available"
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"state": state, "status": resp.StatusCode})
}
