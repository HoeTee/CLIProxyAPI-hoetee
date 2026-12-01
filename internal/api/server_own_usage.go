package api

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

type ownUsageRow struct {
	RequestID    string    `json:"request_id,omitempty"`
	At           time.Time `json:"at"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model,omitempty"`
	Outcome      string    `json:"outcome"`
	StatusCode   int       `json:"status_code,omitempty"`
	InputTokens  *int64    `json:"input_tokens"`
	OutputTokens *int64    `json:"output_tokens"`
	CachedTokens *int64    `json:"cached_tokens"`
}

func (s *Server) getOwnUsage(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	raw, _ := c.Get("accessMetadata")
	metadata, _ := raw.(map[string]string)
	clientID := metadata[coreexecutor.ClientIDMetadataKey]
	if clientID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "A client API key is required"})
		return
	}
	for _, field := range []string{"client", "client_id", "tenant", "tenant_id"} {
		if _, supplied := c.GetQuery(field); supplied {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Usage scope is determined by the API key"})
			return
		}
	}
	if s.usageHistory == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage history is unavailable"})
		return
	}
	filter, err := usageHistoryFilter(c, time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	filter.Client = clientID
	if _, registered := s.handlers.ClientIdentityDirectory()[clientID]; registered {
		filter.ConfiguredClients = []string{clientID}
	}
	result, err := s.usageHistory.Requests(c.Request.Context(), filter)
	if err != nil {
		usageHistoryQueryError(c, err)
		return
	}
	rows := make([]ownUsageRow, 0, len(result.Rows))
	for _, row := range result.Rows {
		rows = append(rows, ownUsageRow{
			RequestID: row.RequestID, At: row.At, Provider: row.Provider, Model: row.Model,
			Outcome: row.Outcome, StatusCode: row.StatusCode, InputTokens: row.InputTokens,
			OutputTokens: row.OutputTokens, CachedTokens: row.CachedTokens,
		})
	}
	c.JSON(http.StatusOK, gin.H{"rows": rows, "total": result.Total, "limit": result.Limit, "offset": result.Offset})
}
