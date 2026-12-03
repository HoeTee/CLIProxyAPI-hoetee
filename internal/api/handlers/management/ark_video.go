package management

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func (h *Handler) probeArkVideo(c *gin.Context, cfg *config.Config, entry *config.OpenAICompatibility) {
	var input struct {
		Model    string `json:"model"`
		Prompt   string `json:"prompt"`
		KeyIndex int    `json:"key_index"`
		TaskID   string `json:"task_id"`
	}
	if c.ShouldBindJSON(&input) != nil || input.KeyIndex < 0 || input.KeyIndex >= len(entry.APIKeyEntries) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "select a saved Ark credential"})
		return
	}
	key := entry.APIKeyEntries[input.KeyIndex]
	if strings.TrimSpace(key.APIKey) == "" || key.Weight != nil && *key.Weight <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ark credential is unavailable"})
		return
	}
	if !arkplan.SupportsVideoModel(input.Model) || !slices.ContainsFunc(entry.Models, func(model config.OpenAICompatibilityModel) bool {
		return input.Model == model.Name && model.SupportsOperation(config.OperationVideoGeneration)
	}) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "video model operation is not configured"})
		return
	}
	var payload []byte
	method, suffix := http.MethodGet, "/"+input.TaskID
	if input.TaskID == "" {
		raw, _ := json.Marshal(map[string]any{"model": input.Model, "resolution": "480p", "duration": 4,
			"content": []map[string]string{{"type": "text", "text": input.Prompt}}})
		request, _, err := arkplan.DecodeVideoRequest(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		payload, err = request.Prepare(input.Model, arkplan.VideoDigest(entry.ArkPlan.AccountID+"\x00management-probe"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		method, suffix = http.MethodPost, ""
	} else if !arkplan.ValidVideoID(input.TaskID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid Ark video task ID"})
		return
	}
	ctx := c.Request.Context()
	client := helps.NewProxyAwareHTTPClient(ctx, cfg, &coreauth.Auth{ProxyURL: key.ProxyURL}, 0)
	result, err := arkplan.CallVideo(ctx, client, entry.BaseURL, key.APIKey, method, suffix, payload)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"state": "network_error"})
		return
	}
	out := gin.H{"state": "upstream_error", "status": result.Status}
	switch result.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		out["state"] = "authentication_error"
	case http.StatusTooManyRequests:
		out["state"] = "quota_error"
	case http.StatusOK, http.StatusCreated, http.StatusAccepted:
		out["state"] = "invalid_response"
		if method == http.MethodPost {
			var receipt struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(result.Body, &receipt) == nil && arkplan.ValidVideoID(receipt.ID) {
				out["state"], out["task_id"] = "available", receipt.ID
			}
		} else if task, err := arkplan.ParseVideoResult(result.Body, input.TaskID); err == nil {
			out["state"], out["task_id"], out["task_status"], out["usage"] = "available", task.ID, task.Status, task.Usage
		}
	}
	c.JSON(http.StatusOK, out)
}
