package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	management "github.com/router-for-me/CLIProxyAPI/v7/internal/api/handlers/management"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/usagehistory"
	log "github.com/sirupsen/logrus"
)

func (s *Server) registerUsageBoardRoutes() {
	if strings.TrimSpace(os.Getenv("USAGE_BOARD_KEY")) != "" {
		if err := s.mgmt.InitializeUsageBoardProviders(); err != nil {
			log.WithError(err).Warn("usage board: failed to persist existing monitoring scope")
		}
	}
	board := s.engine.Group("/v0/usage-board", usageBoardAuth)
	board.GET("/options", s.getUsageBoardOptions)
	board.GET("/clients", s.getUsageBoardClients)
	board.GET("/usage-history/summary", s.usageBoardHistory(s.writeUsageHistorySummary, true))
	board.GET("/usage-history/requests", s.usageBoardHistory(s.writeUsageHistoryRequests, false))
}

func usageBoardAuth(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	secret := strings.TrimSpace(os.Getenv("USAGE_BOARD_KEY"))
	if secret == "" {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "usage board is not configured"})
		return
	}
	scheme, token, _ := strings.Cut(strings.TrimSpace(c.GetHeader("Authorization")), " ")
	got, want := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(secret))
	if !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		c.Header("WWW-Authenticate", "Bearer")
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid usage board credential"})
		return
	}
	c.Next()
}

// managementOrUsageBoard keeps the board's credential on its existing read endpoints.
func (s *Server) managementOrUsageBoard() gin.HandlerFunc {
	managementAuth := s.mgmt.Middleware()
	return func(c *gin.Context) {
		secret := strings.TrimSpace(os.Getenv("USAGE_BOARD_KEY"))
		var provided string
		if authorization := c.GetHeader("Authorization"); authorization != "" {
			if scheme, token, ok := strings.Cut(authorization, " "); ok && strings.EqualFold(scheme, "Bearer") {
				provided = token
			} else {
				provided = authorization
			}
		}
		if provided == "" {
			provided = c.GetHeader("X-Management-Key")
		}
		got, want := sha256.Sum256([]byte(provided)), sha256.Sum256([]byte(secret))
		if secret == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			managementAuth(c)
			return
		}
		c.Abort()
		c.Header("Cache-Control", "no-store")
		if c.Request.Method != http.MethodGet {
			c.JSON(http.StatusForbidden, gin.H{"error": "operation is not allowed with the usage board credential"})
			return
		}
		switch c.FullPath() {
		case "/v0/management/usage-history/summary":
			s.usageBoardHistory(s.writeUsageHistorySummary, true)(c)
		case "/v0/management/usage-history/requests":
			s.usageBoardHistory(s.writeUsageHistoryRequests, false)(c)
		case "/v0/management/provider-overview", "/v0/management/openai-compatibility", "/v0/management/tenants", "/v0/management/clients":
			s.getLegacyUsageBoardDirectory(c)
		default:
			c.JSON(http.StatusForbidden, gin.H{"error": "operation is not allowed with the usage board credential"})
		}
	}
}

func (s *Server) getLegacyUsageBoardDirectory(c *gin.Context) {
	opts, ok := s.resolveUsageBoardScope(c, false)
	if !ok {
		return
	}
	switch c.FullPath() {
	case "/v0/management/provider-overview":
		type legacyProvider struct {
			ID          string  `json:"id"`
			Name        string  `json:"name"`
			Unit        string  `json:"unit"`
			Monitored   bool    `json:"monitored"`
			Credentials []gin.H `json:"credentials"`
		}
		providers := make([]legacyProvider, 0, len(opts.Providers))
		for _, row := range opts.Providers {
			providers = append(providers, legacyProvider{
				ID: row.ID, Name: row.Name, Unit: row.Unit, Monitored: true,
				Credentials: []gin.H{{"disabled": row.Status != "active"}},
			})
		}
		c.JSON(http.StatusOK, gin.H{"providers": providers, "clients": []gin.H{}, "legacy_api_key_count": 0, "model_count": 0})
	case "/v0/management/openai-compatibility":
		c.JSON(http.StatusOK, gin.H{"openai-compatibility": opts.Compatibility})
	case "/v0/management/tenants":
		c.JSON(http.StatusOK, gin.H{"tenants": opts.Tenants, "revision": opts.Revision})
	case "/v0/management/clients":
		c.JSON(http.StatusOK, gin.H{"clients": opts.Clients, "revision": opts.Revision})
	}
}

func (s *Server) resolveUsageBoardScope(c *gin.Context, needsTenant bool) (management.UsageBoardOptions, bool) {
	tenant := strings.TrimSpace(c.Query("tenant"))
	opts, err := s.mgmt.UsageBoardScope(tenant)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "usage board scope unavailable"})
		return opts, false
	}
	if needsTenant && !slices.ContainsFunc(opts.Tenants, func(t management.UsageBoardTenant) bool { return t.ID == tenant }) {
		c.JSON(http.StatusForbidden, gin.H{"error": "tenant not allowed"})
		return opts, false
	}
	if revision := c.Query("revision"); revision != "" && revision != opts.Revision {
		c.JSON(http.StatusConflict, gin.H{"error": "usage board scope changed"})
		return opts, false
	}
	return opts, true
}

func (s *Server) getUsageBoardOptions(c *gin.Context) {
	if opts, ok := s.resolveUsageBoardScope(c, false); ok {
		c.JSON(http.StatusOK, opts)
	}
}

func (s *Server) getUsageBoardClients(c *gin.Context) {
	if opts, ok := s.resolveUsageBoardScope(c, true); ok {
		c.JSON(http.StatusOK, gin.H{"clients": opts.Clients})
	}
}

func (s *Server) usageBoardHistory(write func(*gin.Context, usagehistory.Filter), supportsTenantActivity bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		filter, err := usageHistoryFilter(c, time.Now())
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		activity := supportsTenantActivity && wantsTenantActivity(c)
		opts, ok := s.resolveUsageBoardScope(c, !activity || filter.Tenant != "")
		if !ok {
			return
		}
		filter.BoardProviders = []usagehistory.BoardProviderScope{}
		allowed := filter.Provider == ""
		for _, row := range opts.Providers {
			if filter.Provider == "" || row.ID == filter.Provider {
				allowed = true
				if row.HistoryAvailable {
					filter.BoardProviders = append(filter.BoardProviders, usagehistory.BoardProviderScope{
						Provider: row.ID, Protocol: row.Protocol, PoolID: row.PoolID,
					})
				}
			}
		}
		if !allowed {
			c.JSON(http.StatusForbidden, gin.H{"error": "provider monitoring is not allowed"})
			return
		}
		filter.Provider = ""
		if activity {
			tenants := make([]string, 0, len(opts.Tenants))
			for _, tenant := range opts.Tenants {
				tenants = append(tenants, tenant.ID)
			}
			s.writeUsageHistoryTenantActivity(c, filter, tenants)
			return
		}
		write(c, filter)
	}
}
