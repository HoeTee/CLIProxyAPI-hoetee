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
	"github.com/router-for-me/CLIProxyAPI/v7/internal/thinking"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func (e *OpenAICompatExecutor) executeArkAudio(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, entry *config.OpenAICompatibility, operation config.ModelOperation) (resp cliproxyexecutor.Response, err error) {
	if e.cfg == nil || e.cfg.Home.Enabled || entry == nil || entry.ArkPlan == nil || entry.Protocol != arkplan.Protocol ||
		entry.Disabled || auth == nil || auth.AuthSourceKind() != cliproxyauth.AuthSourceConfig || auth.Provider != entry.ProviderKey() {
		return resp, arkStop{arkAudioGatewayError(http.StatusBadRequest, "model_operation_not_supported", "This operation requires a configured Ark Agent Plan voice model")}
	}
	baseURL, key := e.resolveCredentials(auth)
	eligible := slices.ContainsFunc(entry.APIKeyEntries, func(credential config.OpenAICompatibilityAPIKey) bool {
		return key != "" && key == strings.TrimSpace(credential.APIKey) && (credential.Weight == nil || *credential.Weight > 0)
	})
	if !eligible || baseURL != entry.BaseURL {
		return resp, arkStop{arkAudioGatewayError(http.StatusUnauthorized, "ark_credential_unavailable", "Ark voice credential is unavailable")}
	}
	model := thinking.ParseSuffix(req.Model).ModelName
	if !arkplan.SupportsAudioModel(model, string(operation)) || !slices.ContainsFunc(entry.Models, func(row config.OpenAICompatibilityModel) bool {
		return row.Name == model && row.SupportsOperation(operation)
	}) {
		return resp, arkStop{arkAudioGatewayError(http.StatusBadRequest, "model_operation_not_supported", "The selected credential does not expose this Ark voice operation")}
	}
	input := arkplan.AudioInputFromContext(ctx)
	var speech arkplan.SpeechInput
	var bound int64
	switch operation {
	case config.OperationSpeech:
		if decodeErr := json.Unmarshal(req.Payload, &speech); decodeErr != nil {
			return resp, arkStop{arkAudioGatewayError(http.StatusBadRequest, "ark_audio_request_invalid", "Invalid speech request")}
		}
		if validateErr := speech.Validate(); validateErr != nil {
			return resp, arkStop{arkAudioGatewayError(http.StatusBadRequest, "ark_audio_request_invalid", validateErr.Error())}
		}
		bound = speech.ReservationCharacters()
	case config.OperationTranscription:
		bound, err = arkplan.WAVDurationMS(input.WAV)
		if err != nil || input.Start != nil {
			return resp, arkStop{arkAudioGatewayError(http.StatusBadRequest, "ark_audio_request_invalid", "Invalid transcription WAV input")}
		}
	case config.OperationRealtimeAudio:
		bound = input.MaxDurationMS
		if input.Start == nil || bound < 1 || bound > arkplan.MaxASRDurationMS {
			return resp, arkStop{arkAudioGatewayError(http.StatusBadRequest, "ark_audio_request_invalid", "Invalid Ark realtime session")}
		}
	}

	var runtime *arkplan.Runtime
	if e.cfg.ArkRuntime != nil {
		runtime = e.cfg.ArkRuntime()
	}
	clientID, _, _ := helps.ClientQuotaFromContext(ctx)
	at := time.Now()
	billing := quotameter.AttemptSnapshot{
		ExecutionID: usage.ExecutionIDFromContext(ctx), TraceID: logging.GetRequestID(ctx),
		ClientID: clientID, Provider: entry.ProviderKey(),
		AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
		Usage: &quotameter.Usage{Model: model, Mode: string(operation)},
	}
	measure, divisor := arkplan.AudioMeasure(model)
	var rate arkplan.AudioRate
	reservation, err := runtime.AdmitQuoted(ctx, *entry.ArkPlan, billing, func() (quotameter.Amount, quotameter.Rates, error) {
		rateMissing := arkAudioGatewayError(http.StatusServiceUnavailable, "ark_rate_unavailable", "No verified Ark voice AFP rate is available")
		if runtime.AudioRateAt == nil {
			return 0, quotameter.Rates{}, rateMissing
		}
		var ok bool
		rate, ok = runtime.AudioRateAt(model, at)
		hold, valid := rate.Charge(model, bound)
		if !ok || !valid || rate.Source == "" || rate.Version == "" {
			return 0, quotameter.Rates{}, rateMissing
		}
		return hold, quotameter.Rates{Provider: arkplan.Protocol, Version: rate.Version, Source: rate.Source, DispatchAt: at,
			Catalog: map[string]quotameter.Price{model + ":standard": {
				Input: rate.Coefficient.String(), Cached: "0", Output: "0", Divisor: divisor, Multiplier: "1",
			}}}, nil
	})
	if err != nil {
		var gateway *clienterror.GatewayError
		if errors.As(err, &gateway) {
			return resp, arkStop{err}
		}
		return resp, arkStop{arkAudioGatewayError(http.StatusServiceUnavailable, "ark_accounting_unavailable", "Ark could not reserve AFP in usage history")}
	}
	billing = reservation.Billing
	reporter := helps.NewExecutorUsageReporter(ctx, e, model, auth)
	defer reporter.TrackFailure(ctx, &err)

	var quantity int64
	if operation == config.OperationSpeech {
		client := helps.WithoutRedirects(reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)))
		resp.Payload, quantity, err = arkplan.Synthesize(ctx, client, baseURL, key, speech)
	} else {
		dialer, dialErr := helps.ArkAudioDialer(ctx, e.cfg, auth)
		if dialErr != nil {
			err = dialErr
		} else {
			var result arkplan.ASRResult
			result, err = arkplan.Transcribe(ctx, dialer, baseURL, key, input)
			if err == nil {
				quantity = result.DurationMS
				resp.Payload, err = json.Marshal(result)
			}
		}
	}

	billing.UpdatedAt = time.Now()
	requestErr := err
	if requestErr != nil {
		billing.State, billing.Reason = "released", ""
		var failure *arkplan.AudioFailure
		if errors.As(requestErr, &failure) && failure.Pending {
			billing.State, billing.Reason = "pending", "ark_audio_outcome_unknown"
		}
	} else {
		billing.Usage.Tools = map[string]int64{measure: quantity}
		billing.Usage.ToolsComplete, billing.Usage.Complete = true, true
		if charge, valid := rate.Charge(model, quantity); !valid {
			billing.State, billing.Reason = "pending", "ark_audio_usage_invalid"
			requestErr = &arkplan.AudioFailure{Code: "invalid_response", Pending: true}
		} else if billing.Reason == "ark_plan_unverified" {
			billing.State = "pending"
			billing.Reserved = max(billing.Reserved, charge)
		} else {
			billing.State, billing.Reason, billing.Charged, billing.Reserved = "settled", "", charge, 0
		}
	}
	if errFinish := runtime.Ledger.FinishArk(context.WithoutCancel(ctx), billing); errFinish != nil {
		return cliproxyexecutor.Response{}, arkStop{arkAudioGatewayError(http.StatusServiceUnavailable, "ark_settlement_unavailable", "Ark voice usage could not be recorded in usage history")}
	}
	if requestErr != nil {
		err = requestErr
		var failure *arkplan.AudioFailure
		if errors.As(requestErr, &failure) {
			status := failure.Status
			if status < 400 || status > 599 {
				status = http.StatusBadGateway
			}
			if ctx.Err() != nil {
				return cliproxyexecutor.Response{}, arkStop{ctx.Err()}
			}
			return cliproxyexecutor.Response{}, arkStop{arkAudioGatewayError(status, "ark_audio_"+failure.Code, failure.Error())}
		}
		return cliproxyexecutor.Response{}, arkStop{requestErr}
	}
	reporter.Publish(ctx, usage.Detail{})
	return resp, nil
}

func arkAudioGatewayError(status int, code, message string) *clienterror.GatewayError {
	return &clienterror.GatewayError{Status: status, Code: code, Message: message}
}
