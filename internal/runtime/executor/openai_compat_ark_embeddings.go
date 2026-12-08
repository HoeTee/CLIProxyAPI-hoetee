package executor

import (
	"context"
	"errors"
	"fmt"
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

// executeArkEmbedding serves PAYG embeddings in CNY and Agent Plan embeddings in AFP.
func (e *OpenAICompatExecutor) executeArkEmbedding(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, entry *config.OpenAICompatibility) (resp cliproxyexecutor.Response, err error) {
	op := opts.SourceFormat.String()
	path, _ := opts.Metadata[cliproxyexecutor.RequestPathMetadataKey].(string)
	expectedPath := "/v1/embeddings"
	if op == arkplan.EmbeddingMultimodal {
		expectedPath += "/multimodal"
	}
	if entry == nil || entry.Disabled || opts.Stream || path != expectedPath {
		return resp, arkEmbeddingError(http.StatusBadRequest, "model_operation_not_supported", "This credential does not support Ark embeddings")
	}
	// Both billing protocols send the configured upstream ID of the doubao-embedding-vision family.
	plan, upstreamModel := entry.Protocol == arkplan.Protocol, req.Model
	billingMode := "PAYG"
	if plan {
		billingMode = "Agent Plan"
		if entry.ArkPlan == nil || e.cfg == nil || e.cfg.Home.Enabled || !arkplan.SupportsEmbeddingModel(arkplan.Protocol, req.Model) {
			return resp, arkEmbeddingError(http.StatusBadRequest, "model_operation_not_supported", "This credential does not support Agent Plan embeddings")
		}
	} else if entry.Protocol != arkplan.EmbeddingProtocol || entry.ArkPAYG == nil || !arkplan.SupportsEmbeddingModel(arkplan.EmbeddingProtocol, req.Model) {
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
		return model.Name == req.Model && model.AllowsOperation(config.ModelOperation(op)) &&
			config.PublicModelName(entry.Prefix, alias) == request.Model
	}) {
		return resp, arkEmbeddingError(http.StatusBadRequest, "model_operation_not_supported", "The public model and operation are not configured for this credential")
	}
	baseURL, key := e.resolveCredentials(auth)
	if auth.AuthSourceKind() != cliproxyauth.AuthSourceConfig || auth.Provider != entry.ProviderKey() || baseURL != entry.BaseURL || key == "" ||
		!plan && !arkplan.ValidEmbeddingBaseURL(baseURL) ||
		!slices.ContainsFunc(entry.APIKeyEntries, func(item config.OpenAICompatibilityAPIKey) bool {
			return strings.TrimSpace(item.APIKey) == key && (item.Weight == nil || *item.Weight > 0)
		}) {
		return resp, &clienterror.GatewayError{Status: http.StatusUnauthorized, Code: "ark_credential_unavailable",
			Message: "Ark " + billingMode + " credential is unavailable"}
	}
	var runtime *arkplan.Runtime
	if e.cfg.ArkRuntime != nil {
		runtime = e.cfg.ArkRuntime()
	}
	if runtime == nil || runtime.Ledger == nil {
		return resp, arkEmbeddingError(http.StatusServiceUnavailable, "ark_history_unavailable", "Ark requires available SQLite usage history")
	}
	at := time.Now()
	clientID, _, _ := helps.ClientQuotaFromContext(ctx)
	snapshot := quotameter.AttemptSnapshot{
		ExecutionID: usage.ExecutionIDFromContext(ctx), TraceID: logging.GetRequestID(ctx), ClientID: clientID,
		Provider: entry.ProviderKey(), AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
		Usage: &quotameter.Usage{Model: req.Model, Mode: op},
	}
	var billing quotameter.AttemptSnapshot
	var paygRate arkplan.EmbeddingRate
	var planRate arkplan.ChatRate
	unit := "CNY"
	if plan {
		unit = "AFP"
		billing, err = admitArkPlanEmbedding(ctx, runtime, entry, request, snapshot, &planRate)
	} else {
		if runtime.EmbeddingRateAt != nil {
			paygRate, _ = runtime.EmbeddingRateAt(at)
		}
		billing, err = arkplan.AdmitEmbedding(ctx, runtime.Ledger, *entry.ArkPAYG, paygRate, request, snapshot)
	}
	if err != nil {
		var gateway *clienterror.GatewayError
		if errors.As(err, &gateway) {
			return resp, arkStop{err}
		}
		return resp, arkEmbeddingError(http.StatusServiceUnavailable, "ark_accounting_unavailable", "Ark could not reserve "+unit+" in usage history")
	}
	reporter := helps.NewExecutorUsageReporter(ctx, e, req.Model, auth)
	client := reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
	results := make([]arkplan.EmbeddingResult, 0, request.Count())
	var tokens arkplan.EmbeddingTokens
	observed := 0
	state, reason := "settled", ""
	for index := range request.Count() {
		result, used, status, errCall := arkplan.CallEmbeddingModel(ctx, client, baseURL, key, upstreamModel, request, index)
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
				code, message = "ark_upstream_auth", fmt.Sprintf("Ark rejected the %s credential or model access", billingMode)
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
		charge, chargeErr := arkplanEmbeddingCharge(plan, planRate, paygRate, tokens)
		switch {
		case chargeErr != nil:
			state, reason = "pending", "ark_embedding_charge_outside_reserve"
			err = arkEmbeddingError(http.StatusBadGateway, reason, "Ark embedding charge exceeded the verified reservation")
		case billing.Reason == "ark_plan_unverified":
			// The plan identity is unverified, so the exact charge stays held until a verified observation exists.
			state, reason, billing.Reserved = "pending", billing.Reason, max(billing.Reserved, charge)
		case !plan && charge > billing.Reserved:
			state, reason = "pending", "ark_embedding_charge_outside_reserve"
			err = arkEmbeddingError(http.StatusBadGateway, reason, "Ark embedding charge exceeded the verified reservation")
		default:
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

// admitArkPlanEmbedding quotes the AFP hold of one Agent Plan embedding request and reserves it.
func admitArkPlanEmbedding(ctx context.Context, runtime *arkplan.Runtime, entry *config.OpenAICompatibility, request arkplan.EmbeddingRequest,
	b quotameter.AttemptSnapshot, rate *arkplan.ChatRate) (quotameter.AttemptSnapshot, error) {
	reservation, err := runtime.AdmitQuoted(ctx, *entry.ArkPlan, b, func() (quotameter.Amount, quotameter.Rates, error) {
		rateMissing := &clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "ark_rate_unavailable", Message: "No verified Ark embedding AFP rate is available"}
		if runtime.ChatRateAt == nil {
			return 0, quotameter.Rates{}, rateMissing
		}
		var ok bool
		*rate, ok = runtime.ChatRateAt(b.Usage.Model, b.DispatchAt)
		hold, valid := arkplan.PlanEmbeddingCharge(*rate, request.PlanEmbeddingReservation())
		if !ok || !valid || rate.Source == "" || rate.Version == "" {
			return 0, quotameter.Rates{}, rateMissing
		}
		// Cached input is billed at the input coefficient, so the frozen catalog reproduces the settlement.
		return hold, quotameter.Rates{Provider: arkplan.Protocol, Version: rate.Version, Source: rate.Source, DispatchAt: b.DispatchAt,
			Catalog: map[string]quotameter.Price{b.Usage.Model + ":standard": {
				Input: rate.Input.String(), Cached: rate.Input.String(), Output: rate.Output.String(), Divisor: 10_000, Multiplier: "1",
			}}}, nil
	})
	if err != nil {
		return quotameter.AttemptSnapshot{}, err
	}
	return reservation.Billing, nil
}

// arkplanEmbeddingCharge prices observed tokens with the tariff of the request's billing protocol.
func arkplanEmbeddingCharge(plan bool, planRate arkplan.ChatRate, paygRate arkplan.EmbeddingRate, tokens arkplan.EmbeddingTokens) (quotameter.Amount, error) {
	if !plan {
		return paygRate.Charge(tokens)
	}
	charge, valid := arkplan.PlanEmbeddingCharge(planRate, tokens)
	if !valid {
		return 0, errors.New("Ark embedding usage is outside the verified plan rate")
	}
	return charge, nil
}

func arkEmbeddingError(status int, code, message string) error {
	return arkStop{&clienterror.GatewayError{Status: status, Code: code, Message: message}}
}
