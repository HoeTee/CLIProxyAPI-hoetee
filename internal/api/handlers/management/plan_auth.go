package management

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
)

// PlanService returns the separate official Plan store; legacy imports are excluded.
func (h *Handler) PlanService() (*codex.PlanService, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil || strings.TrimSpace(h.cfg.AuthDir) == "" {
		return nil, errors.New("authentication directory is not configured")
	}
	dir := filepath.Join(h.cfg.AuthDir, "codex-plan-v1")
	if h.planService == nil || h.planServiceDir != dir {
		h.planService = codex.NewPlanServiceWithHTTPClient(dir, helps.NewProxyAwareHTTPClient(context.Background(), h.cfg, nil, 0))
		h.planServiceDir = dir
	}
	return h.planService, nil
}

// SetPlanConnectionHook publishes only verified, explicitly enabled Plan connections.
func (h *Handler) SetPlanConnectionHook(hook func(context.Context, *codex.PlanService, string) error) {
	h.mu.Lock()
	h.planConnectionHook = hook
	h.mu.Unlock()
}

func (h *Handler) publishPlanConnection(ctx context.Context, service *codex.PlanService, id string) error {
	h.mu.Lock()
	hook := h.planConnectionHook
	h.mu.Unlock()
	if hook == nil {
		return errors.New("Plan runtime activation is not available")
	}
	return hook(ctx, service, id)
}

func (h *Handler) GetPlanConnections(c *gin.Context) {
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	statuses, err := service.Statuses(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "official Plan connection status unavailable"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"connections": statuses, "connection_type": codex.PlanConnectionType})
}

func (h *Handler) StartPlanSignIn(c *gin.Context) {
	// Loopback authorization must be opened on the same machine as this server.
	ip := c.ClientIP()
	if ip != "127.0.0.1" && ip != "::1" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "start official Plan sign-in from a browser on this server's local machine"})
		return
	}
	var body struct {
		RegistrationID string `json:"registration_id"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid sign-in request"})
		return
	}
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	flow, err := service.StartLoopback(c.Request.Context(), body.RegistrationID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "could not start official Plan sign-in"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, flow)
}

func (h *Handler) GetPlanSignInFlow(c *gin.Context) {
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	flow, exists := service.Flow(c.Param("state"))
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "authorization attempt not found"})
		return
	}
	if flow.Error != "" {
		flow.Error = "Authorization could not be verified; start sign-in again."
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, flow)
}

func (h *Handler) RefreshPlanConnection(c *gin.Context) {
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	status, err := service.Refresh(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Plan refresh or identity/permission verification failed"})
		return
	}
	if status.State == "ready" {
		if err := h.publishPlanConnection(c.Request.Context(), service, status.RegistrationID); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"connection": status, "error": "verified credentials saved; runtime activation failed"})
			return
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"connection": status})
}

func (h *Handler) ConfirmPlanDeployment(c *gin.Context) {
	var body struct {
		Confirmed *bool  `json:"confirmed"`
		Evidence  string `json:"evidence"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || body.Confirmed == nil || (*body.Confirmed && strings.TrimSpace(body.Evidence) == "") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide confirmed and the official applicability evidence"})
		return
	}
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	status, err := service.ConfirmDeploymentEvidence(c.Request.Context(), c.Param("id"), *body.Confirmed, body.Evidence)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Plan identity or deployment eligibility could not be verified"})
		return
	}
	if err := h.publishPlanConnection(c.Request.Context(), service, status.RegistrationID); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"connection": status, "error": "deployment status saved; runtime activation pending"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"connection": status})
}
