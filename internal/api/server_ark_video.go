package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/interfaces"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/util"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers/openai"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	log "github.com/sirupsen/logrus"
)

type arkVideoRoutes struct {
	handlers *openai.OpenAIAPIHandler
	ledger   arkplan.VideoLedger
}

func (s *Server) registerArkVideoRoutes(v1 *gin.RouterGroup, handlers *openai.OpenAIAPIHandler) {
	video := arkVideoRoutes{handlers: handlers}
	if s.usageHistory != nil {
		video.ledger = s.usageHistory
	}
	group := v1.Group("/video/tasks")
	group.Use(video.available)
	group.POST("", video.create)
	group.GET("", video.list)
	group.GET("/:id", video.get)
	group.DELETE("/:id", video.remove)
}

func (v arkVideoRoutes) fail(c *gin.Context, status int, code, message string) {
	v.handlers.WriteErrorResponse(c, &interfaces.ErrorMessage{StatusCode: status,
		Error: &clienterror.GatewayError{Status: status, Code: code, Message: message}})
}

func (v arkVideoRoutes) writeError(c *gin.Context, err error) {
	var gateway *clienterror.GatewayError
	switch {
	case errors.As(err, &gateway):
		v.handlers.WriteErrorResponse(c, &interfaces.ErrorMessage{StatusCode: gateway.Status, Error: gateway})
	case errors.Is(err, arkplan.ErrVideoNotFound):
		v.fail(c, http.StatusNotFound, "ark_video_task_not_found", "Ark video task not found")
	case errors.Is(err, arkplan.ErrVideoConflict):
		v.fail(c, http.StatusConflict, "ark_video_task_conflict", "Ark video task conflicts with an existing operation")
	default:
		v.fail(c, http.StatusServiceUnavailable, "ark_video_unavailable", "Ark video tasks are temporarily unavailable")
	}
}

func (v arkVideoRoutes) available(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if v.handlers.AuthManager == nil || v.handlers.AuthManager.HomeEnabled() || v.ledger == nil {
		v.fail(c, http.StatusServiceUnavailable, "ark_video_unavailable", "Ark video requires standalone configuration and SQLite usage history")
		c.Abort()
	}
}

func (v arkVideoRoutes) identity(c *gin.Context) (string, usage.RequestIdentity, string, bool) {
	raw, _ := c.Get("accessMetadata")
	meta, _ := raw.(map[string]string)
	client := meta[coreexecutor.ClientIDMetadataKey]
	identity, ok := v.handlers.ClientIdentityDirectory()[client]
	if !ok || identity.TenantID == "" {
		v.fail(c, http.StatusUnauthorized, "ark_video_client_required", "A registered client API key is required")
		return "", identity, "", false
	}
	return client, identity, meta[sdkaccess.ClientProvidersMetadataKey], true
}

var arkVideoIdempotencyKey = regexp.MustCompile(`^[!-~]{1,128}$`)

func (v arkVideoRoutes) create(c *gin.Context) {
	client, identity, allowed, ok := v.identity(c)
	if !ok {
		return
	}
	keys := c.Request.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !arkVideoIdempotencyKey.MatchString(keys[0]) || strings.Contains(keys[0], ",") {
		v.fail(c, http.StatusBadRequest, "ark_video_idempotency_key_required", "Provide one Idempotency-Key of 1 to 128 visible ASCII characters without a comma")
		return
	}
	const maxRequest = 64 << 20
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxRequest))
	if err != nil {
		v.fail(c, http.StatusRequestEntityTooLarge, "ark_video_request_too_large", "Could not read Ark video request within the 64 MiB limit")
		return
	}
	request, hash, err := arkplan.DecodeVideoRequest(raw)
	if err != nil {
		v.fail(c, http.StatusBadRequest, "ark_video_request_invalid", err.Error())
		return
	}
	digest := arkplan.VideoDigest(keys[0])
	task, err := v.ledger.VideoByKey(c.Request.Context(), client, identity.TenantID, digest)
	if err == nil {
		v.replay(c, task, hash, allowed)
		return
	}
	if !errors.Is(err, arkplan.ErrVideoNotFound) {
		v.writeError(c, err)
		return
	}
	var providers []string
	for _, provider := range util.GetProviderName(request.Model) {
		raw, _ := v.handlers.AuthManager.Executor(provider)
		if ex, ok := raw.(*executor.OpenAICompatExecutor); ok && ex.SupportsArkVideoAlias(provider, request.Model) {
			providers = append(providers, provider)
		}
	}
	if len(providers) == 0 {
		v.fail(c, http.StatusBadRequest, "model_operation_not_supported", "No configured Ark video model matches this public alias")
		return
	}
	id, err := uuid.NewV7()
	if err != nil {
		v.writeError(c, err)
		return
	}
	task = arkplan.VideoTask{ID: id.String(), Model: request.Model, Client: client, Identity: identity, KeyDigest: digest, RequestHash: hash}
	ctx, cancel := v.handlers.GetContextWithCancel(v.handlers, c, c.Request.Context())
	defer cancel()
	// Route directly to the configured auth manager. An optional model-router
	// plugin cannot turn a managed billable task into another kind of request.
	_, execErr := v.handlers.AuthManager.Execute(arkplan.WithVideoAdmission(ctx, task), providers,
		coreexecutor.Request{Model: request.Model, Payload: raw}, coreexecutor.Options{
			SourceFormat: sdktranslator.FromString(arkplan.VideoOperation),
			Metadata:     map[string]any{coreexecutor.ClientIDMetadataKey: client, sdkaccess.ClientProvidersMetadataKey: allowed},
		})
	task, err = v.ledger.VideoByKey(context.WithoutCancel(ctx), client, identity.TenantID, digest)
	if err == nil {
		v.replay(c, task, hash, allowed)
		return
	}
	if errors.Is(err, arkplan.ErrVideoNotFound) && execErr != nil {
		var gateway *clienterror.GatewayError
		if status := clienterror.HTTPStatusFromError(execErr); status == http.StatusForbidden && !errors.As(execErr, &gateway) {
			v.fail(c, status, "provider_not_allowed", "This client cannot use the requested Ark video provider")
		} else {
			v.writeError(c, execErr)
		}
		return
	}
	v.writeError(c, err)
}

func (v arkVideoRoutes) replay(c *gin.Context, task arkplan.VideoTask, hash, allowed string) {
	if !sdkaccess.ClientExplicitlyAllowsProvider(allowed, task.Provider) {
		v.writeError(c, arkplan.ErrVideoNotFound)
		return
	}
	if task.RequestHash != hash {
		v.fail(c, http.StatusConflict, "ark_video_idempotency_conflict", "The idempotency key already belongs to a different video request")
		return
	}
	if task.Rejection != 0 {
		v.fail(c, task.Rejection, "ark_video_create_rejected", "Ark rejected the video creation request")
		return
	}
	c.Header("Location", "/v1/video/tasks/"+task.ID)
	c.JSON(http.StatusAccepted, task.View())
}

func (v arkVideoRoutes) list(c *gin.Context) {
	client, identity, allowed, ok := v.identity(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	before := c.Query("before")
	if err != nil || limit < 1 || limit > 100 || before != "" && !arkplan.ValidVideoID(before) {
		v.fail(c, http.StatusBadRequest, "ark_video_page_invalid", "Invalid video task pagination")
		return
	}
	tasks, err := v.ledger.ListVideos(c.Request.Context(), client, identity.TenantID, allowed, before, limit+1)
	if err != nil {
		v.writeError(c, err)
		return
	}
	var cursor string
	if len(tasks) > limit {
		tasks = tasks[:limit]
		cursor = tasks[limit-1].ID
	}
	items := make([]arkplan.VideoResult, 0, len(tasks))
	for _, task := range tasks {
		items = append(items, task.View())
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "next_before": cursor})
}

func (v arkVideoRoutes) owned(c *gin.Context) (arkplan.VideoTask, bool) {
	client, identity, allowed, ok := v.identity(c)
	if !ok {
		return arkplan.VideoTask{}, false
	}
	task, err := v.ledger.VideoByID(c.Request.Context(), c.Param("id"))
	if err == nil && (task.Client != client || task.Identity.TenantID != identity.TenantID ||
		!sdkaccess.ClientExplicitlyAllowsProvider(allowed, task.Provider)) {
		err = arkplan.ErrVideoNotFound
	}
	if err != nil {
		v.writeError(c, err)
	}
	return task, err == nil
}

func (v arkVideoRoutes) get(c *gin.Context) {
	task, ok := v.owned(c)
	if !ok {
		return
	}
	if task.State == "deleted" {
		v.writeError(c, arkplan.ErrVideoNotFound)
		return
	}
	if !task.Settled && task.UpstreamID != "" {
		var err error
		task, err = v.poll(c.Request.Context(), task)
		if err != nil {
			v.writeError(c, err)
			return
		}
	}
	if task.State == "deleted" {
		v.writeError(c, arkplan.ErrVideoNotFound)
		return
	}
	c.JSON(http.StatusOK, task.View())
}

func (v arkVideoRoutes) call(ctx context.Context, task arkplan.VideoTask, method, suffix string) (arkplan.VideoCallResult, bool, error) {
	manager := v.handlers.AuthManager
	if manager == nil || manager.HomeEnabled() {
		return arkplan.VideoCallResult{}, false, arkplan.ErrVideoConflict
	}
	auth, _ := manager.GetByID(task.Credential)
	raw, _ := manager.Executor(task.Provider)
	if ex, ok := raw.(*executor.OpenAICompatExecutor); ok {
		result, verified, err := ex.ArkVideoTaskCall(ctx, auth, task, method, suffix)
		if err == nil {
			return result, verified, nil
		}
		var gateway *clienterror.GatewayError
		if errors.As(err, &gateway) {
			return result, false, gateway
		}
		return result, false, &clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_video_transport_error", Message: "Ark video task request failed"}
	}
	return arkplan.VideoCallResult{}, false, &clienterror.GatewayError{Status: http.StatusServiceUnavailable,
		Code: "ark_video_original_credential_unavailable", Message: "The original Ark video provider is unavailable"}
}

func (v arkVideoRoutes) poll(ctx context.Context, task arkplan.VideoTask) (arkplan.VideoTask, error) {
	result, verified, err := v.call(ctx, task, http.MethodGet, "/"+task.UpstreamID)
	if err != nil {
		return task, err
	}
	if result.Status != http.StatusOK {
		return task, &clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_video_query_failed", Message: "Ark could not verify the current video task status"}
	}
	observed, err := arkplan.ParseVideoResult(result.Body, task.UpstreamID)
	if err != nil {
		return task, &clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_video_response_invalid", Message: err.Error()}
	}
	if observed.Model != "" && !arkplan.MatchesVideoModel(task.UpstreamModel, observed.Model) {
		return task, &clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_video_response_invalid", Message: "Ark returned a different video model"}
	}
	return v.ledger.ObserveVideo(context.WithoutCancel(ctx), task.ID, observed, time.Now(), verified)
}

func (v arkVideoRoutes) remove(c *gin.Context) {
	task, ok := v.owned(c)
	if !ok {
		return
	}
	if task.State == "deleted" {
		c.Status(http.StatusNoContent)
		return
	}
	ctx := c.Request.Context()
	if !task.Settled && task.UpstreamID != "" {
		var err error
		task, err = v.poll(ctx, task)
		if err != nil {
			v.writeError(c, err)
			return
		}
	}
	switch task.State {
	case "deleted":
		c.Status(http.StatusNoContent)
		return
	case "cancelled":
		c.JSON(http.StatusOK, task.View())
		return
	case "queued", "succeeded", "failed", "expired":
		if task.State != "queued" && !task.Settled {
			v.fail(c, http.StatusConflict, "ark_video_settlement_pending", "Complete video settlement before deleting the upstream task")
			return
		}
	default:
		v.fail(c, http.StatusConflict, "ark_video_delete_unavailable", "This video task cannot be cancelled or deleted in its current state")
		return
	}
	result, _, err := v.call(ctx, task, http.MethodDelete, "/"+task.UpstreamID)
	if err != nil {
		v.writeError(c, err)
		return
	}
	if task.State == "queued" {
		// A task can start or finish before Ark handles DELETE. Confirm the
		// actual state before releasing any AFP even when DELETE returned 2xx.
		task, err = v.poll(ctx, task)
		if err != nil {
			v.writeError(c, err)
			return
		}
		if task.State != "cancelled" {
			v.fail(c, http.StatusConflict, "ark_video_cancellation_unconfirmed", "Ark has not confirmed cancellation")
			return
		}
		c.JSON(http.StatusOK, task.View())
		return
	}
	if result.Status != http.StatusOK && result.Status != http.StatusNoContent && result.Status != http.StatusNotFound {
		v.fail(c, http.StatusBadGateway, "ark_video_delete_failed", "Ark did not delete the video task")
		return
	}
	if _, err = v.ledger.DeleteVideo(context.WithoutCancel(ctx), task.ID); err != nil {
		v.writeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) reconcileArkVideo(c *gin.Context) {
	v := arkVideoRoutes{handlers: openai.NewOpenAIAPIHandler(s.handlers)}
	if s.usageHistory != nil {
		v.ledger = s.usageHistory
	}
	v.available(c)
	if c.IsAborted() {
		return
	}
	var input struct {
		UpstreamID string `json:"upstream_id"`
	}
	if c.ShouldBindJSON(&input) != nil || !arkplan.ValidVideoID(input.UpstreamID) {
		v.fail(c, http.StatusBadRequest, "ark_video_upstream_id_invalid", "Provide the upstream video task ID from the original create receipt")
		return
	}
	ctx := c.Request.Context()
	task, err := v.ledger.VideoByID(ctx, c.Param("id"))
	if err != nil {
		v.writeError(c, err)
		return
	}
	if task.UpstreamID == input.UpstreamID && task.State != "deleted" {
		if !task.Settled {
			task, err = v.poll(ctx, task)
			if err != nil {
				v.writeError(c, err)
				return
			}
		}
		c.JSON(http.StatusOK, task.View())
		return
	}
	if task.State != "creation_unknown" {
		v.writeError(c, arkplan.ErrVideoConflict)
		return
	}
	query := url.Values{"page_size": {"1"}, "filter.task_ids": {input.UpstreamID}}
	response, verified, err := v.call(ctx, task, http.MethodGet, "?"+query.Encode())
	if err != nil {
		v.writeError(c, err)
		return
	}
	var page struct {
		Items []arkplan.VideoResult `json:"items"`
	}
	if response.Status != http.StatusOK || json.Unmarshal(response.Body, &page) != nil || len(page.Items) != 1 {
		v.fail(c, http.StatusBadGateway, "ark_video_reconciliation_unverified", "Ark did not verify the upstream video task")
		return
	}
	result := page.Items[0]
	dispatched := task.Billing.DispatchAt.Unix()
	if result.ID != input.UpstreamID || !result.ValidStatus() || result.SafetyID != task.SafetyID ||
		!arkplan.MatchesVideoModel(task.UpstreamModel, result.Model) ||
		result.CreatedAt < dispatched-120 || result.CreatedAt > dispatched+300 {
		v.writeError(c, arkplan.ErrVideoConflict)
		return
	}
	persist := context.WithoutCancel(ctx)
	if task, err = v.ledger.BindVideo(persist, task.ID, result.ID); err == nil {
		task, err = v.ledger.ObserveVideo(persist, task.ID, result, time.Now(), verified)
	}
	if err != nil {
		v.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, task.View())
}

func (s *Server) pollArkVideos(ctx context.Context) {
	if s.usageHistory == nil || s.handlers.AuthManager == nil || s.handlers.AuthManager.HomeEnabled() {
		return
	}
	video := arkVideoRoutes{handlers: openai.NewOpenAIAPIHandler(s.handlers), ledger: s.usageHistory}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	const workers = 10
	active := make(chan struct{}, workers)
	var pending sync.WaitGroup
	defer pending.Wait()
	for {
		if available := workers - len(active); available > 0 {
			tasks, err := video.ledger.VideosToPoll(ctx, time.Now(), available)
			if err != nil && ctx.Err() == nil {
				log.Warn("Ark video: could not read recoverable task queue")
			}
			for _, task := range tasks {
				active <- struct{}{}
				pending.Go(func() {
					defer func() { <-active }()
					_, _ = video.poll(ctx, task)
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) startArkVideoPolling() func() {
	ctx, cancel := context.WithCancel(context.Background())
	s.server.RegisterOnShutdown(cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.pollArkVideos(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}
