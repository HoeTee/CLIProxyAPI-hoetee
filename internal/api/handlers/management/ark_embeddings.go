package management

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func (h *Handler) arkEmbeddingStatus(c *gin.Context, entry *config.OpenAICompatibility) {
	now := time.Now()
	status := gin.H{"provider": entry.ProviderKey(), "provider_name": entry.Name, "base_url": entry.BaseURL,
		"unit": arkplan.EmbeddingUnit, "disabled": entry.Disabled,
		"allocations": entry.ArkPAYG.Allocations}
	if monthly := h.readArkMonthlyUsage(c.Request.Context(), entry.ArkPAYG.AccountID, now); monthly != nil {
		status["monthly_usage"] = monthly
	}
	h.mu.Lock()
	store := h.officialRateStore
	h.mu.Unlock()
	if store != nil {
		status["latest_rate_check"] = store.Snapshot(arkplan.EmbeddingProtocol)
		if rate, ok := store.ArkEmbeddingRateAt(now); ok {
			status["rate"] = rate
			status["modality_rates"] = providerrates.ArkModalityRates{
				Embedding: []providerrates.ArkEmbeddingModalityRule{{
					Model:           rate.Model,
					TextPerMillion:  rate.Text.String(),
					ImagePerMillion: rate.Image.String(),
					Unit:            arkplan.EmbeddingUnit,
					ValidUntil:      rate.ValidUntil,
				}},
			}
		}
	}
	c.JSON(http.StatusOK, status)
}

func (h *Handler) probeArkEmbedding(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	arkConnection := entry.Protocol == arkplan.EmbeddingProtocol && entry.ArkPAYG != nil && arkplan.ValidEmbeddingBaseURL(entry.BaseURL) ||
		entry.Protocol == arkplan.Protocol && entry.ArkPlan != nil
	if !arkConnection {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ark embeddings require a PAYG or Agent Plan connection"})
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
		KeyIndex   int    `json:"key_index"`
		ModelAlias string `json:"model_alias"`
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
	if request.Count() != 1 || !arkplan.SupportsEmbeddingModel(entry.Protocol, request.Model) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved model operation and one probe input"})
		return
	}
	if !checkArkProbeModel(c, entry, request.Model, selection.ModelAlias, config.ModelOperation(operation), false) {
		return
	}
	ctx := c.Request.Context()
	client := helps.NewProxyAwareHTTPClient(ctx, cfg, &coreauth.Auth{ProxyURL: key.ProxyURL}, 0)
	_, used, status, callErr := arkplan.CallEmbeddingModel(ctx, client, entry.BaseURL, strings.TrimSpace(key.APIKey), request.Model, request, 0)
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
