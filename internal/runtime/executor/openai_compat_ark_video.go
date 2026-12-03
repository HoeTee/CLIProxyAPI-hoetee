package executor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
)

func (e *OpenAICompatExecutor) arkVideoEntry(provider string) *config.OpenAICompatibility {
	if e.cfg == nil || e.cfg.Home.Enabled {
		return nil
	}
	for i := range e.cfg.OpenAICompatibility {
		entry := &e.cfg.OpenAICompatibility[i]
		if !entry.Disabled && entry.ProviderKey() == provider && entry.Protocol == arkplan.Protocol && entry.ArkPlan != nil {
			return entry
		}
	}
	return nil
}

func (e *OpenAICompatExecutor) SupportsArkVideoAlias(provider, alias string) bool {
	entry := e.arkVideoEntry(provider)
	return entry != nil && slices.ContainsFunc(entry.Models, func(model config.OpenAICompatibilityModel) bool {
		return model.SupportsOperation(config.OperationVideoGeneration) && arkplan.SupportsVideoModel(model.Name) &&
			strings.EqualFold(config.PublicModelName(entry.Prefix, videoAlias(model)), alias)
	})
}

func videoAlias(model config.OpenAICompatibilityModel) string {
	if model.Alias != "" {
		return model.Alias
	}
	return model.Name
}

func (e *OpenAICompatExecutor) videoCredential(auth *coreauth.Auth, entry *config.OpenAICompatibility) (string, bool) {
	if auth == nil || auth.Disabled || auth.Status == coreauth.StatusDisabled || auth.AuthSourceKind() != coreauth.AuthSourceConfig ||
		entry == nil || auth.Provider != entry.ProviderKey() || auth.Attributes["provider_key"] != entry.ProviderKey() {
		return "", false
	}
	base, key := e.resolveCredentials(auth)
	if key == "" || base != entry.BaseURL {
		return "", false
	}
	return key, slices.ContainsFunc(entry.APIKeyEntries, func(candidate config.OpenAICompatibilityAPIKey) bool {
		return strings.TrimSpace(candidate.APIKey) == key && strings.TrimSpace(candidate.ProxyURL) == auth.ProxyURL &&
			(candidate.Weight == nil || *candidate.Weight > 0)
	})
}

func (e *OpenAICompatExecutor) executeArkVideo(ctx context.Context, auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options, rateAt func(time.Time) (arkplan.VideoRates, bool)) (coreexecutor.Response, error) {
	var response coreexecutor.Response
	task, admitted := arkplan.VideoAdmission(ctx)
	if !admitted || opts.Stream || auth == nil {
		return response, arkStop{videoGatewayError(http.StatusBadRequest, "ark_video_route_required", "Use the Ark video task route")}
	}
	entry := e.arkVideoEntry(auth.Provider)
	key, ok := e.videoCredential(auth, entry)
	if !ok {
		return response, videoGatewayError(http.StatusServiceUnavailable, "ark_video_credential_unavailable", "Ark video credential is unavailable")
	}
	if !slices.ContainsFunc(entry.Models, func(model config.OpenAICompatibilityModel) bool {
		return model.Name == req.Model && model.SupportsOperation(config.OperationVideoGeneration) &&
			strings.EqualFold(config.PublicModelName(entry.Prefix, videoAlias(model)), task.Model)
	}) {
		return response, arkStop{videoGatewayError(http.StatusBadRequest, "model_operation_not_supported", "The configured credential does not support this Ark video model")}
	}
	input, requestHash, err := arkplan.DecodeVideoRequest(req.Payload)
	if err != nil || task.RequestHash != requestHash {
		return response, arkStop{videoGatewayError(http.StatusBadRequest, "ark_video_request_invalid", "Invalid Ark video request")}
	}
	task.Provider, task.Account, task.Credential, task.Origin = entry.ProviderKey(), entry.ArkPlan.AccountID, auth.ID, entry.BaseURL
	task.UpstreamModel, task.InputVideo = req.Model, input.HasVideo()
	task.SafetyID = arkplan.VideoDigest(task.Account + "\x00" + task.Identity.TenantID + "\x00" + task.Client)
	payload, err := input.Prepare(req.Model, task.SafetyID)
	if err != nil {
		return response, arkStop{videoGatewayError(http.StatusBadRequest, "ark_video_request_invalid", err.Error())}
	}
	runtime := e.arkVideoRuntime()
	if runtime == nil {
		return response, arkStop{videoGatewayError(http.StatusServiceUnavailable, "ark_history_unavailable", "Ark video requires SQLite usage history")}
	}
	ledger, ok := runtime.Ledger.(arkplan.VideoLedger)
	if !ok {
		return response, arkStop{videoGatewayError(http.StatusServiceUnavailable, "ark_history_unavailable", "Ark video requires SQLite usage history")}
	}
	now := time.Now()
	if rateAt == nil {
		return response, arkStop{videoGatewayError(http.StatusServiceUnavailable, "ark_rate_unavailable", "No verified Ark video AFP rates are available")}
	}
	rates, ok := rateAt(now)
	frozen := rates.Freeze(req.Model, task.InputVideo)
	amount, quoted := input.Reserve(req.Model, frozen)
	if !ok || !quoted {
		return response, arkStop{videoGatewayError(http.StatusServiceUnavailable, "ark_rate_unavailable", "No verified Ark video AFP rate is available for this model and resolution")}
	}
	billing := quotameter.AttemptSnapshot{ExecutionID: task.ID, TraceID: logging.GetRequestID(ctx),
		ClientID: task.Client, Provider: task.Provider, AdmittedAt: now, DispatchAt: now, BillingAt: now, UpdatedAt: now,
		Usage: &quotameter.Usage{Model: req.Model, Mode: arkplan.VideoOperation}}
	reservation, err := runtime.VideoReservation(*entry.ArkPlan, billing, frozen, amount)
	if err != nil {
		return response, arkStop{err}
	}
	inserted, err := ledger.ReserveVideo(ctx, task, reservation)
	if err != nil {
		var gateway *clienterror.GatewayError
		if errors.As(err, &gateway) {
			return response, arkStop{err}
		}
		return response, arkStop{videoGatewayError(http.StatusServiceUnavailable, "ark_video_reservation_unavailable", "Ark video reservation could not be saved")}
	}
	if !inserted {
		return response, nil
	}

	client := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	result, err := arkplan.CallVideo(ctx, client, entry.BaseURL, key, http.MethodPost, "", payload)
	if err == nil && result.Status >= 200 && result.Status < 300 {
		var receipt struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(result.Body, &receipt) == nil && arkplan.ValidVideoID(receipt.ID) {
			_, err = ledger.BindVideo(context.WithoutCancel(ctx), task.ID, receipt.ID)
		}
	} else if err == nil && definiteVideoRejection(result.Status) {
		err = ledger.RejectVideo(context.WithoutCancel(ctx), task.ID, result.Status)
	}
	if err != nil {
		log.WithFields(log.Fields{"task_id": task.ID, "provider": task.Provider, "upstream_status": result.Status}).
			Warn("Ark video: creation outcome is unresolved")
	}
	// A lost response or failed receipt write leaves the pre-dispatch reservation
	// in creation_unknown. The task route returns the committed state from SQLite.
	return response, nil
}

func definiteVideoRejection(status int) bool {
	switch status {
	case 400, 401, 403, 404, 405, 413, 415, 422, 429:
		return true
	default:
		return false
	}
}

func (e *OpenAICompatExecutor) arkVideoRuntime() *arkplan.Runtime {
	if e.cfg != nil && e.cfg.ArkRuntime != nil {
		return e.cfg.ArkRuntime()
	}
	return nil
}

func (e *OpenAICompatExecutor) ArkVideoTaskCall(ctx context.Context, auth *coreauth.Auth, task arkplan.VideoTask, method, suffix string) (arkplan.VideoCallResult, bool, error) {
	entry := e.arkVideoEntry(task.Provider)
	key, ok := e.videoCredential(auth, entry)
	if !ok || auth.ID != task.Credential || entry.ArkPlan.AccountID != task.Account || entry.BaseURL != task.Origin {
		return arkplan.VideoCallResult{}, false, videoGatewayError(http.StatusServiceUnavailable, "ark_video_original_credential_unavailable", "The original Ark video credential is unavailable")
	}
	verified := false
	if runtime := e.arkVideoRuntime(); runtime != nil {
		_, status := runtime.Status(*entry.ArkPlan, time.Now())
		verified = status == "fresh"
	}
	client := helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)
	result, err := arkplan.CallVideo(ctx, client, entry.BaseURL, key, method, suffix, nil)
	return result, verified, err
}

func videoGatewayError(status int, code, message string) *clienterror.GatewayError {
	return &clienterror.GatewayError{Status: status, Code: code, Message: message}
}
