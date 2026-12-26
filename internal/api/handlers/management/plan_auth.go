package management

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

// PlanService returns the separate official Plan store; legacy imports are excluded.
func (h *Handler) PlanService() (*codex.PlanService, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.planServiceLocked()
}

func (h *Handler) planServiceLocked() (*codex.PlanService, error) {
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
	var body struct {
		RegistrationID string `json:"registration_id"`
		ManualCallback bool   `json:"manual_callback"`
		ProviderName   string `json:"provider_name"`
		ModelPrefix    string `json:"model_prefix"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid sign-in request"})
		return
	}
	ip := c.ClientIP()
	if !body.ManualCallback && ip != "127.0.0.1" && ip != "::1" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "use manual_callback for a remote browser"})
		return
	}
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	profile := codex.PlanProfile{ProviderName: strings.TrimSpace(body.ProviderName), ModelPrefix: strings.TrimSpace(body.ModelPrefix)}
	reserve := body.RegistrationID == "" && (profile.ProviderName != "" || profile.ModelPrefix != "")
	draft := oauthProviderDraft{Name: profile.ProviderName, Prefix: profile.ModelPrefix, ExpiresAt: time.Now().Add(10 * time.Minute)}
	if reserve {
		if err := config.ValidateProviderNamespaceRows([]config.ProviderNamespace{{ID: "plan-draft", Name: profile.ProviderName, Prefix: profile.ModelPrefix}}); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := h.validatePlanProfile(codex.PlanStatus{}, profile, true); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		oauthProviderReservations.Lock()
		defer oauthProviderReservations.Unlock()
		if err := checkOAuthProviderReservations(draft); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
	}
	var flow codex.PlanSignIn
	if body.ManualCallback {
		flow, err = service.StartManual(c.Request.Context(), body.RegistrationID, profile)
	} else {
		flow, err = service.StartLoopback(c.Request.Context(), body.RegistrationID, profile)
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "could not start official Plan sign-in"})
		return
	}
	if reserve {
		oauthProviderReservations.drafts[flow.State] = draft
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, flow)
}

func (h *Handler) CancelPlanSignIn(c *gin.Context) {
	var body struct {
		State string `json:"state"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.State) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing state"})
		return
	}
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	cancelled := service.Cancel(body.State)
	if cancelled {
		releaseOAuthProviderReservation(body.State)
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"cancelled": cancelled})
}

func (h *Handler) CompletePlanSignIn(c *gin.Context) {
	var body struct {
		State       string `json:"state"`
		RedirectURL string `json:"redirect_url"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || body.State == "" || body.RedirectURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide state and the full redirect_url"})
		return
	}
	c.Header("Cache-Control", "no-store")
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "authorization service unavailable"})
		return
	}
	defer func() {
		if flow, ok := service.Flow(body.State); ok {
			releaseCompletedPlanReservation(flow)
		}
	}()
	status, err := service.CompleteManual(c.Request.Context(), body.State, body.RedirectURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "callback is invalid, expired, already submitted, or verification failed"})
		return
	}
	if status.State == "ready" {
		if err := h.publishPlanConnection(c.Request.Context(), service, status.RegistrationID); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "verified credentials saved; runtime activation failed"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"connection": status})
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
	releaseCompletedPlanReservation(flow)
	if flow.Error != "" {
		flow.Error = "Authorization could not be verified; start sign-in again."
	}
	if flow.Status == "complete" && flow.Connection != nil && flow.Connection.State == "ready" {
		if h.authManager != nil {
			if _, active := h.authManager.GetByID(planAuthID(flow.Connection.RegistrationID)); !active {
				if err := h.publishPlanConnection(c.Request.Context(), service, flow.Connection.RegistrationID); err != nil {
					flow.Error = "Verified credentials saved. Runtime activation failed."
				}
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, flow)
}

func releaseCompletedPlanReservation(flow codex.PlanFlowStatus) {
	switch flow.Status {
	case "complete", "failed", "expired":
		oauthProviderReservations.Lock()
		delete(oauthProviderReservations.drafts, flow.State)
		oauthProviderReservations.Unlock()
	}
}

func (h *Handler) RefreshPlanConnection(c *gin.Context) {
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	if prefix, ok := c.GetQuery("model_prefix"); ok {
		prefix = strings.TrimSpace(prefix)
		h.updatePlanConnection(c, service, planProfilePatch{ModelPrefix: &prefix}, true)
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

type planProfilePatch struct {
	ModelAliases  json.RawMessage `json:"model_aliases"`
	LegacyAliases json.RawMessage `json:"model-aliases"`
	ProviderName  *string         `json:"provider_name"`
	ModelPrefix   *string         `json:"model_prefix"`
	Disabled      *bool           `json:"disabled"`
}

func (h *Handler) UpdatePlanConnection(c *gin.Context) {
	var patch planProfilePatch
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	errDecode := decoder.Decode(&patch)
	if patch.ModelAliases == nil {
		patch.ModelAliases = patch.LegacyAliases
	}
	if errDecode != nil || (patch.ModelAliases == nil && patch.ProviderName == nil && patch.ModelPrefix == nil && patch.Disabled == nil) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "provide provider_name, model_prefix, model_aliases or disabled"})
		return
	}
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	h.updatePlanConnection(c, service, patch, false)
}

func (h *Handler) updatePlanConnection(c *gin.Context, service *codex.PlanService, patch planProfilePatch, legacyPrefix bool) {
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	ctx, id := c.Request.Context(), c.Param("id")
	status, err := service.StoredStatus(id)
	if err != nil {
		if legacyPrefix {
			c.JSON(http.StatusConflict, gin.H{"error": "a verified, active Plan connection is required"})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "Plan connection not found"})
		return
	}
	if legacyPrefix && status.State != "ready" {
		c.JSON(http.StatusConflict, gin.H{"error": "a verified, active Plan connection is required"})
		return
	}
	profile := status.PlanProfile
	if patch.ModelAliases != nil {
		aliases, errAliases := config.ParseCredentialModelAliases(patch.ModelAliases)
		if errAliases != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": errAliases.Error()})
			return
		}
		profile.ModelAliases = aliases
	}
	if patch.ProviderName != nil {
		profile.ProviderName = strings.TrimSpace(*patch.ProviderName)
	}
	if patch.ModelPrefix != nil {
		profile.ModelPrefix = strings.TrimSpace(*patch.ModelPrefix)
	}
	if patch.Disabled != nil {
		profile.Disabled = *patch.Disabled
	}
	if patch.ModelAliases != nil || patch.ProviderName != nil || patch.ModelPrefix != nil || (status.Disabled && !profile.Disabled) {
		name := profile.ProviderName
		if patch.ProviderName == nil && name == "" {
			name = planAuthID(id)
		}
		if err := config.ValidateProviderNamespaceRows([]config.ProviderNamespace{{ID: id, Name: name, Prefix: profile.ModelPrefix}}); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := h.validatePlanProfile(status, profile, patch.ProviderName != nil); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
	}
	if !profile.Equal(status.PlanProfile) {
		updated, errSave := service.UpdateProfile(id, profile)
		if errSave != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "could not save the Plan provider settings"})
			return
		}
		var wasPublished bool
		if h.authManager != nil {
			_, wasPublished = h.authManager.GetByID(planAuthID(id))
		}
		if !strings.HasPrefix(id, "pending-") && (profile.Disabled || status.Disabled || status.State == "ready" || wasPublished) {
			publishCtx := ctx
			if profile.Disabled {
				publishCtx = context.WithoutCancel(ctx)
			}
			if errPublish := h.publishPlanConnection(publishCtx, service, id); errPublish != nil && !errors.Is(errPublish, codex.ErrPlanCatalogStale) {
				if profile.Disabled {
					c.JSON(http.StatusServiceUnavailable, gin.H{"connection": updated, "error": "Plan was disabled in storage; runtime update is pending"})
					return
				}
				if _, errRestore := service.UpdateProfile(id, status.PlanProfile); errRestore != nil {
					c.JSON(http.StatusServiceUnavailable, gin.H{"connection": updated, "error": "could not publish the Plan provider or restore its saved settings"})
					return
				}
				if message, ok := h.planModelConflictMessage(errPublish); ok {
					c.JSON(http.StatusConflict, gin.H{"error": message})
					return
				}
				code := http.StatusServiceUnavailable
				if legacyPrefix {
					code = http.StatusConflict
				}
				c.JSON(code, gin.H{"error": "could not publish the Plan provider; the previous setting was restored"})
				return
			}
			if current, errRead := service.StoredStatus(id); errRead == nil {
				updated = current
			}
		}
		status = updated
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"connection": status})
}

func (h *Handler) RemovePlanConnection(c *gin.Context) {
	service, err := h.PlanService()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	h.clientChangeMu.Lock()
	defer h.clientChangeMu.Unlock()
	id := c.Param("id")
	if err := service.Remove(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Plan connection not found"})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "could not remove the Plan connection"})
		return
	}
	if !strings.HasPrefix(id, "pending-") {
		if err := h.publishPlanConnection(context.WithoutCancel(c.Request.Context()), service, id); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Plan connection removed from storage; runtime update is pending"})
			return
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func planAuthID(id string) string { return "plan:" + id }

func (h *Handler) planModelConflictMessage(err error) (string, bool) {
	var conflict *registry.ModelNamespaceConflictError
	if !errors.As(err, &conflict) {
		return "", false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	name := conflict.Owner
	for _, row := range h.providerNamespaceRows(h.cfg, nil) {
		if row.ID == conflict.Owner {
			name = row.Name
			break
		}
	}
	return fmt.Sprintf("public model %q is occupied by provider %q. Choose a different model prefix.", conflict.Model, name), true
}

func planProviderID(cfg *config.Config, status codex.PlanStatus) string {
	if cfg != nil && status.Subject != "" {
		if id, _, err := cfg.CodexPolicyForAccount(status.Subject); err == nil {
			return id
		}
	}
	return coreauth.NewOAuthProviderID("codex", planAuthID(status.RegistrationID))
}

func (h *Handler) validatePlanProfile(status codex.PlanStatus, profile codex.PlanProfile, requireName bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg == nil || h.cfg.Home.Enabled {
		return errors.New("Plan provider settings are unavailable")
	}
	id, name := planProviderID(h.cfg, status), profile.ProviderName
	if !requireName && name == "" {
		name = planAuthID(status.RegistrationID)
	}
	target := config.ProviderNamespace{ID: id, Name: name, Prefix: profile.ModelPrefix}
	auth := &coreauth.Auth{ID: planAuthID(status.RegistrationID), Provider: "codex", Attributes: map[string]string{"connection_type": codex.PlanConnectionType}}
	coreauth.SetOAuthModelAliasesAttribute(auth, profile.ModelAliases)
	target.Models = oauthNamespaceModels(h.cfg, auth, registryUpstreamIDs(auth.ID, status.ModelPrefix))
	if err := config.ValidateProviderNamespaceRows([]config.ProviderNamespace{target}); err != nil {
		return err
	}
	for _, row := range h.providerNamespaceRows(h.cfg, nil) {
		if row.ID != id && row.ID != "oauth:"+planAuthID(status.RegistrationID) {
			if err := config.ValidateProviderNamespaceRows([]config.ProviderNamespace{row, target}); err != nil {
				return err
			}
		}
	}
	return nil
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
		if message, ok := h.planModelConflictMessage(err); ok {
			c.JSON(http.StatusServiceUnavailable, gin.H{"connection": status, "error": message})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"connection": status, "error": "deployment status saved; runtime activation pending"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"connection": status})
}
