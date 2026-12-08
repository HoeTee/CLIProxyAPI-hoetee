package executor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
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

type arkStop struct{ error }

func (e arkStop) Unwrap() error       { return e.error }
func (e arkStop) IsRequestStop() bool { return true }

func arkOperationError() error {
	return arkStop{&clienterror.GatewayError{Status: http.StatusBadRequest, Code: "model_operation_not_supported", Message: "The operation is not supported by this Ark connection"}}
}

func (e *OpenAICompatExecutor) executeArkImage(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, entry *config.OpenAICompatibility) (resp cliproxyexecutor.Response, err error) {
	baseURL, key := e.resolveCredentials(auth)
	if key == "" || baseURL != entry.BaseURL {
		return resp, &clienterror.GatewayError{Status: http.StatusUnauthorized, Code: "ark_credential_unavailable", Message: "Ark Agent Plan credential is unavailable"}
	}
	model := thinking.ParseSuffix(req.Model).ModelName
	payload, err := arkplan.PrepareImage(req.Payload, model)
	if err != nil {
		return resp, arkStop{&clienterror.GatewayError{Status: http.StatusBadRequest, Code: "ark_image_request_invalid", Message: err.Error()}}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+openAICompatImagesGenerationsPath, bytes.NewReader(payload))
	if err != nil {
		return resp, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("User-Agent", "cli-proxy-openai-compat")
	// A generation POST must never be automatically replayed by http.Transport.
	request.GetBody = nil
	var runtime *arkplan.Runtime
	if e.cfg.ArkRuntime != nil {
		runtime = e.cfg.ArkRuntime()
	}
	at := time.Now()
	clientID, _, _ := helps.ClientQuotaFromContext(ctx)
	b := quotameter.AttemptSnapshot{
		ExecutionID: usage.ExecutionIDFromContext(ctx), TraceID: logging.GetRequestID(ctx),
		ClientID: clientID, Provider: entry.ProviderKey(),
		AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
		Usage: &quotameter.Usage{Model: model, Mode: "image-generation"},
	}
	reservation, err := runtime.AdmitImage(ctx, *entry.ArkPlan, model, b)
	if err != nil {
		var gateway *clienterror.GatewayError
		if errors.As(err, &gateway) {
			return resp, arkStop{err}
		}
		return resp, arkStop{&clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "ark_accounting_unavailable", Message: "Ark could not reserve AFP in usage history"}}
	}
	b = reservation.Billing
	reporter := helps.NewExecutorUsageReporter(ctx, e, model, auth)
	defer reporter.TrackFailure(ctx, &err)
	client := *reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	finish := func(state, reason string, count int64) error {
		b.State, b.Reason, b.UpdatedAt = state, reason, time.Now()
		if count >= 0 {
			b.Usage.Tools = map[string]int64{"output_image": count}
			b.Usage.ToolsComplete, b.Usage.Complete = true, true
		}
		if state == "settled" {
			b.Charged = quotameter.Amount(int64(b.Reserved) * count)
			b.Reserved = 0
		}
		if err := runtime.Ledger.FinishArk(context.WithoutCancel(ctx), b); err != nil {
			return arkStop{&clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "ark_settlement_unavailable", Message: "Ark result could not be recorded in usage history"}}
		}
		return nil
	}
	upstream, err := client.Do(request)
	if err != nil {
		if errFinish := finish("pending", "ark_delivery_unknown", -1); errFinish != nil {
			return resp, errFinish
		}
		return resp, arkStop{&clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_delivery_unknown", Message: "Ark generation delivery is unknown"}}
	}
	defer func() { _ = upstream.Body.Close() }()
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		if errFinish := finish("released", "", -1); errFinish != nil {
			return resp, errFinish
		}
		code, message := "ark_upstream_error", "Ark rejected the generation request"
		switch upstream.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			code, message = "ark_upstream_auth", "Ark rejected the Agent Plan credential"
		case http.StatusTooManyRequests:
			code, message = "ark_upstream_quota", "Ark rejected the request due to quota or rate limits"
		}
		return resp, &clienterror.GatewayError{Status: upstream.StatusCode, Code: code, Message: message}
	}
	const maxImageResponse = 1 << 20
	body, err := io.ReadAll(io.LimitReader(upstream.Body, maxImageResponse+1))
	count, errOutput := arkplan.CountOutputs(body)
	if err != nil || len(body) > maxImageResponse || errOutput != nil || (b.Reserved > 0 && count > math.MaxInt64/int64(b.Reserved)) {
		if errFinish := finish("pending", "ark_output_unobserved", -1); errFinish != nil {
			return resp, errFinish
		}
		return resp, arkStop{&clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_response_invalid", Message: "Ark returned an invalid image generation response"}}
	}
	state, reason := "settled", ""
	if b.Reason == "ark_plan_unverified" {
		state, reason = "pending", b.Reason
	}
	if errFinish := finish(state, reason, count); errFinish != nil {
		return resp, errFinish
	}
	if count != 1 {
		return resp, arkStop{&clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_response_invalid", Message: "Ark did not return a single URL image"}}
	}
	reporter.Publish(ctx, helps.ParseOpenAIUsage(body))
	return cliproxyexecutor.Response{Payload: body, Headers: upstream.Header.Clone()}, nil
}
