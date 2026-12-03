package executor

import (
	"context"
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
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func (e *OpenAICompatExecutor) executeArkEmbedding(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, entry *config.OpenAICompatibility) (resp cliproxyexecutor.Response, err error) {
	op := opts.SourceFormat.String()
	path, _ := opts.Metadata[cliproxyexecutor.RequestPathMetadataKey].(string)
	expectedPath := "/v1/embeddings"
	if op == arkplan.EmbeddingMultimodal {
		expectedPath += "/multimodal"
	}
	if entry == nil || entry.Disabled || entry.Protocol != arkplan.EmbeddingProtocol ||
		entry.ArkPAYG == nil || opts.Stream || req.Model != arkplan.EmbeddingModel || path != expectedPath {
		return resp, arkEmbeddingError(http.StatusBadRequest, "model_operation_not_supported", "This credential does not support Ark PAYG embeddings")
	}
	request, err := arkplan.ParseEmbeddingRequest(req.Payload, op)
	if err != nil {
		return resp, arkEmbeddingError(http.StatusBadRequest, "ark_embedding_request_invalid", err.Error())
	}
	if request.Model != helps.PayloadRequestedModel(opts, request.Model) || !slices.ContainsFunc(entry.Models, func(model config.OpenAICompatibilityModel) bool {
		alias := model.Alias
		if alias == "" {
			alias = model.Name
		}
		return model.Name == req.Model && model.SupportsOperation(config.ModelOperation(op)) &&
			config.PublicModelName(entry.Prefix, alias) == request.Model
	}) {
		return resp, arkEmbeddingError(http.StatusBadRequest, "model_operation_not_supported", "The public model and operation are not configured for this credential")
	}
	baseURL, key := e.resolveCredentials(auth)
	if auth.AuthSourceKind() != cliproxyauth.AuthSourceConfig || auth.Provider != entry.ProviderKey() ||
		!arkplan.ValidEmbeddingBaseURL(baseURL) || baseURL != entry.BaseURL || key == "" ||
		!slices.ContainsFunc(entry.APIKeyEntries, func(item config.OpenAICompatibilityAPIKey) bool {
			return strings.TrimSpace(item.APIKey) == key && (item.Weight == nil || *item.Weight > 0)
		}) {
		return resp, &clienterror.GatewayError{Status: http.StatusUnauthorized, Code: "ark_credential_unavailable", Message: "Ark PAYG credential is unavailable"}
	}
	var runtime *arkplan.Runtime
	if e.cfg.ArkRuntime != nil {
		runtime = e.cfg.ArkRuntime()
	}
	if runtime == nil || runtime.Ledger == nil {
		return resp, arkEmbeddingError(http.StatusServiceUnavailable, "ark_history_unavailable", "Ark requires available SQLite usage history")
	}
	at := time.Now()
	var rate arkplan.EmbeddingRate
	if runtime.EmbeddingRateAt != nil {
		rate, _ = runtime.EmbeddingRateAt(at)
	}
	clientID, _, _ := helps.ClientQuotaFromContext(ctx)
	billing, err := arkplan.AdmitEmbedding(ctx, runtime.Ledger, *entry.ArkPAYG, rate, request, quotameter.AttemptSnapshot{
		ExecutionID: usage.ExecutionIDFromContext(ctx), TraceID: logging.GetRequestID(ctx), ClientID: clientID,
		Provider: entry.ProviderKey(), AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
		Usage: &quotameter.Usage{Model: req.Model, Mode: op},
	})
	if err != nil {
		var gateway *clienterror.GatewayError
		if errors.As(err, &gateway) {
			return resp, arkStop{err}
		}
		return resp, arkEmbeddingError(http.StatusServiceUnavailable, "ark_accounting_unavailable", "Ark could not reserve CNY in usage history")
	}
	reporter := helps.NewExecutorUsageReporter(ctx, e, req.Model, auth)
	client := reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
	results := make([]arkplan.EmbeddingResult, 0, request.Count())
	var tokens arkplan.EmbeddingTokens
	observed := 0
	state, reason := "settled", ""
	for index := range request.Count() {
		result, used, status, errCall := arkplan.CallEmbedding(ctx, client, baseURL, key, request, index)
		if used != nil {
			tokens.Text += used.Text
			tokens.Image += used.Image
			observed++
		}
		switch {
		case errCall == nil:
			results = append(results, result)
			continue
		case status >= 400 && status < 500 && status != http.StatusRequestTimeout:
			code, message := "ark_upstream_rejected", "Ark rejected the embedding request"
			switch status {
			case http.StatusUnauthorized, http.StatusForbidden:
				code, message = "ark_upstream_auth", "Ark rejected the PAYG credential or model access"
			case http.StatusTooManyRequests:
				code, message = "ark_upstream_quota", "Ark rejected the embedding request due to rate limits"
			}
			gateway := &clienterror.GatewayError{Status: status, Code: code, Message: message}
			if observed == 0 {
				state, err = "released", gateway
			} else {
				err = arkStop{gateway}
			}
		default:
			reason = "ark_embedding_response_invalid"
			if used == nil {
				state, reason = "pending", "ark_embedding_usage_unobserved"
			}
			err = arkEmbeddingError(http.StatusBadGateway, reason, errCall.Error())
		}
		break
	}
	var detail usage.Detail
	if observed > 0 {
		total, output := tokens.Total(), int64(0)
		billing.Usage.Input, billing.Usage.Output = &total, &output
		billing.Usage.Tools = map[string]int64{"text_input_tokens": tokens.Text, "image_input_tokens": tokens.Image}
		billing.Usage.ToolsComplete, billing.Usage.Complete = state == "settled", state == "settled"
		detail = usage.Detail{InputTokens: total, TotalTokens: total, TokenFields: usage.ReportedInput | usage.ReportedOutput}
	}
	if state == "settled" {
		charge, chargeErr := rate.Charge(tokens)
		if chargeErr != nil || charge > billing.Reserved {
			state, reason = "pending", "ark_embedding_charge_outside_reserve"
			err = arkEmbeddingError(http.StatusBadGateway, reason, "Ark embedding charge exceeded the verified reservation")
		} else {
			billing.Charged, billing.Reserved = charge, 0
		}
	}
	billing.State, billing.Reason, billing.UpdatedAt = state, reason, time.Now()
	if finishErr := runtime.Ledger.FinishArk(context.WithoutCancel(ctx), billing); finishErr != nil {
		err = arkEmbeddingError(http.StatusServiceUnavailable, "ark_settlement_unavailable", "Ark embedding result could not be recorded in usage history")
	}
	if err != nil {
		reporter.PublishFailureWithDetail(ctx, detail, err)
		return resp, err
	}
	reporter.Publish(ctx, detail)
	resp.Payload, err = request.Response(request.Model, results, tokens)
	return resp, err
}

func arkEmbeddingError(status int, code, message string) error {
	return arkStop{&clienterror.GatewayError{Status: status, Code: code, Message: message}}
}
