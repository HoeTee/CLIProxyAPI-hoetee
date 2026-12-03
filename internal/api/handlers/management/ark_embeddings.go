package management

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func (h *Handler) arkEmbeddingStatus(c *gin.Context, entry *config.OpenAICompatibility) {
	status := gin.H{"provider": entry.ProviderKey(), "unit": arkplan.EmbeddingUnit, "disabled": entry.Disabled,
		"allocations": entry.ArkPAYG.Allocations}
	h.mu.Lock()
	store := h.officialRateStore
	h.mu.Unlock()
	if store != nil {
		status["latest_rate_check"] = store.Snapshot(arkplan.EmbeddingProtocol)
		if rate, ok := store.ArkEmbeddingRateAt(time.Now()); ok {
			status["rate"] = rate
		}
	}
	c.JSON(http.StatusOK, status)
}

func (h *Handler) probeArkEmbedding(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	if entry.Protocol != arkplan.EmbeddingProtocol || entry.ArkPAYG == nil || !arkplan.ValidEmbeddingBaseURL(entry.BaseURL) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ark embeddings require a PAYG connection"})
		return
	}
	operation := c.Param("operation")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, arkplan.MaxEmbeddingBody)
	var raw json.RawMessage
	if c.ShouldBindJSON(&raw) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide a valid embedding probe"})
		return
	}
	var selection struct {
		KeyIndex int `json:"key_index"`
	}
	if json.Unmarshal(raw, &selection) != nil || selection.KeyIndex < 0 || selection.KeyIndex >= len(entry.APIKeyEntries) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved Ark credential"})
		return
	}
	key := entry.APIKeyEntries[selection.KeyIndex]
	if strings.TrimSpace(key.APIKey) == "" || (key.Weight != nil && *key.Weight <= 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ark credential is unavailable"})
		return
	}
	request, err := arkplan.ParseEmbeddingRequest(raw, operation)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if request.Count() != 1 || !slices.ContainsFunc(entry.Models, func(model config.OpenAICompatibilityModel) bool {
		return model.Name == request.Model && model.Name == arkplan.EmbeddingModel && model.SupportsOperation(config.ModelOperation(operation))
	}) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved model operation and one probe input"})
		return
	}
	ctx := c.Request.Context()
	client := helps.NewProxyAwareHTTPClient(ctx, cfg, &coreauth.Auth{ProxyURL: key.ProxyURL}, 0)
	_, used, status, callErr := arkplan.CallEmbedding(ctx, client, entry.BaseURL, strings.TrimSpace(key.APIKey), request, 0)
	switch {
	case callErr == nil:
		c.JSON(http.StatusOK, gin.H{"state": "available", "status": status, "dimensions": request.Dimension(), "input_tokens": used})
	case status == 0:
		c.JSON(http.StatusOK, gin.H{"state": "network_error"})
	default:
		state := "upstream_error"
		switch status {
		case http.StatusUnauthorized, http.StatusForbidden:
			state = "authentication_error"
		case http.StatusTooManyRequests:
			state = "quota_error"
		case http.StatusOK:
			state = "invalid_response"
		}
		c.JSON(http.StatusOK, gin.H{"state": state, "status": status})
	}
}
