package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/thinking"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

const (
	// arkChatReservationTokens caps the output a request holds before inference. Usage is settled exactly afterwards.
	arkChatReservationTokens = 4096
	// arkChatReservationFloor keeps a positive hold for requests without an output limit.
	arkChatReservationFloor = quotameter.Amount(10_000_000)
	// arkChatMaxResponse bounds one non-streaming completion body.
	arkChatMaxResponse = 32 << 20
)

// arkChatCall is one admitted Agent Plan chat attempt with its frozen tariff and reservation.
type arkChatCall struct {
	entry          *config.OpenAICompatibility
	runtime        *arkplan.Runtime
	rate           arkplan.ChatRate
	billing        quotameter.AttemptSnapshot
	reporter       *helps.UsageReporter
	model          string
	original       []byte
	translated     []byte
	from           sdktranslator.Format
	responseFormat sdktranslator.Format
}

// prepareArkChat validates the connection, translates the request, and reserves AFP before dispatch.
func (e *OpenAICompatExecutor) prepareArkChat(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, entry *config.OpenAICompatibility) (*arkChatCall, error) {
	if e.cfg == nil || e.cfg.Home.Enabled || entry == nil || entry.ArkPlan == nil || entry.Protocol != arkplan.Protocol ||
		entry.Disabled || auth == nil || auth.AuthSourceKind() != cliproxyauth.AuthSourceConfig || auth.Provider != entry.ProviderKey() {
		return nil, arkOperationError()
	}
	baseURL, key := e.resolveCredentials(auth)
	eligible := slices.ContainsFunc(entry.APIKeyEntries, func(credential config.OpenAICompatibilityAPIKey) bool {
		return key != "" && key == strings.TrimSpace(credential.APIKey) && (credential.Weight == nil || *credential.Weight > 0)
	})
	if !eligible || baseURL != entry.BaseURL {
		return nil, arkStop{&clienterror.GatewayError{Status: http.StatusUnauthorized, Code: "ark_credential_unavailable", Message: "Ark Agent Plan credential is unavailable"}}
	}
	model := thinking.ParseSuffix(req.Model).ModelName
	if !arkplan.SupportsChatModel(model) || !slices.ContainsFunc(entry.Models, func(row config.OpenAICompatibilityModel) bool {
		return row.Name == model && row.AllowsOperation(config.OperationChat)
	}) {
		return nil, arkOperationError()
	}
	original, translated, err := e.translateArkChat(ctx, req, opts, entry, model)
	if err != nil {
		return nil, err
	}
	var runtime *arkplan.Runtime
	if e.cfg.ArkRuntime != nil {
		runtime = e.cfg.ArkRuntime()
	}
	call := &arkChatCall{entry: entry, runtime: runtime, model: model, original: original, translated: translated,
		from: opts.SourceFormat, responseFormat: cliproxyexecutor.ResponseFormatOrSource(opts)}
	at := time.Now()
	clientID, _, _ := helps.ClientQuotaFromContext(ctx)
	call.billing = quotameter.AttemptSnapshot{
		ExecutionID: usage.ExecutionIDFromContext(ctx), TraceID: logging.GetRequestID(ctx),
		ClientID: clientID, Provider: entry.ProviderKey(),
		AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
		Usage: &quotameter.Usage{Model: model, Mode: string(config.OperationChat)},
	}
	limit := gjson.GetBytes(translated, "max_tokens").Int()
	if limit <= 0 {
		limit = gjson.GetBytes(translated, "max_completion_tokens").Int()
	}
	limit = min(max(limit, 0), arkChatReservationTokens)
	reservation, err := runtime.AdmitQuoted(ctx, *entry.ArkPlan, call.billing, func() (quotameter.Amount, quotameter.Rates, error) {
		rateMissing := &clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "ark_rate_unavailable", Message: "No verified Ark chat AFP rate is available"}
		if runtime.ChatRateAt == nil {
			return 0, quotameter.Rates{}, rateMissing
		}
		var ok bool
		call.rate, ok = runtime.ChatRateAt(model, at)
		hold, valid := call.rate.Charge(0, limit)
		if !ok || !valid || call.rate.Source == "" || call.rate.Version == "" {
			return 0, quotameter.Rates{}, rateMissing
		}
		// Cached input is billed at the input coefficient, so the frozen catalog reproduces the settlement.
		return max(hold, arkChatReservationFloor), quotameter.Rates{Provider: arkplan.Protocol, Version: call.rate.Version, Source: call.rate.Source, DispatchAt: at,
			Catalog: map[string]quotameter.Price{model + ":standard": {
				Input: call.rate.Input.String(), Cached: call.rate.Input.String(), Output: call.rate.Output.String(), Divisor: 10_000, Multiplier: "1",
			}}}, nil
	})
	if err != nil {
		var gateway *clienterror.GatewayError
		if errors.As(err, &gateway) {
			return nil, arkStop{err}
		}
		return nil, arkStop{&clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "ark_accounting_unavailable", Message: "Ark could not reserve AFP in usage history"}}
	}
	call.billing = reservation.Billing
	call.reporter = helps.NewExecutorUsageReporter(ctx, e, model, auth)
	return call, nil
}

// translateArkChat builds the outbound Chat Completions payload through the standard compatibility pipeline.
func (e *OpenAICompatExecutor) translateArkChat(ctx context.Context, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, entry *config.OpenAICompatibility, model string) (original, translated []byte, err error) {
	from, to := opts.SourceFormat, sdktranslator.FromString("openai")
	originalPayload := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayload = opts.OriginalRequest
	}
	original, translated = helps.TranslateRequestPairWithAPIKeyModelCompatibility(ctx, opts.Headers, e.cfg, from, to, model, originalPayload, req.Payload, opts.Stream, helps.APIKeyModelIsCompat(req))
	translated, err = helps.ApplyRequestThinking(translated, req, opts, from.String(), to.String(), e.Identifier())
	if err != nil {
		return nil, nil, err
	}
	requestedModel := helps.PayloadRequestedModel(opts, req.Model)
	translated = helps.ApplyPayloadConfigWithRequest(e.cfg, model, to.String(), from.String(), "", translated, original, requestedModel, helps.PayloadRequestPath(opts), opts.Headers)
	if helps.ShouldNormalizeOpenAIToolResultsForModel(entry, model, requestedModel) {
		translated = helps.NormalizeOpenAIToolResultsTextOnly(translated)
	}
	translated = helps.NormalizeOpenAIMaxTokens(translated, helps.ShouldUseMaxCompletionTokensForModel(entry, model, requestedModel))
	if opts.Stream {
		// The terminal usage chunk is what settles a stream exactly.
		translated = helps.SetBoolIfDifferent(translated, "stream_options.include_usage", true)
	}
	return original, translated, nil
}

func (e *OpenAICompatExecutor) arkChatRequest(ctx context.Context, auth *cliproxyauth.Auth, opts cliproxyexecutor.Options, call *arkChatCall) (*http.Request, error) {
	_, key := e.resolveCredentials(auth)
	url := strings.TrimSuffix(call.entry.BaseURL, "/") + "/chat/completions"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(call.translated))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("User-Agent", "cli-proxy-openai-compat")
	if opts.Stream {
		request.Header.Set("Accept", "text/event-stream")
		request.Header.Set("Cache-Control", "no-cache")
	}
	// A billed generation must never be replayed automatically by http.Transport.
	request.GetBody = nil
	var attrs map[string]string
	if auth != nil {
		attrs = auth.Attributes
	}
	util.ApplyCustomHeadersFromAttrs(request, attrs, opts.Headers)
	var authID, authLabel, authType, authValue string
	if auth != nil {
		authID, authLabel = auth.ID, auth.Label
		authType, authValue = auth.AccountInfo()
	}
	helps.RecordAPIRequest(ctx, e.cfg, helps.UpstreamRequestLog{
		URL:       url,
		Method:    http.MethodPost,
		Headers:   request.Header.Clone(),
		Body:      call.translated,
		Provider:  e.Identifier(),
		AuthID:    authID,
		AuthLabel: authLabel,
		AuthType:  authType,
		AuthValue: authValue,
	})
	return request, nil
}

// settle records the terminal AFP charge exactly once. Reported upstream usage settles the exact
// charge, while an unobserved outcome keeps its reservation pending with the given reason for review.
func (c *arkChatCall) settle(ctx context.Context, detail usage.Detail, pendingReason string) error {
	billing := c.billing
	billing.UpdatedAt = time.Now()
	charge, valid := c.rate.Charge(detail.InputTokens, detail.OutputTokens)
	reported := detail.TokenFields&usage.ReportedInput != 0 && detail.TokenFields&usage.ReportedOutput != 0
	if valid && reported {
		input, output, cached := detail.InputTokens, detail.OutputTokens, detail.CachedTokens
		billing.Usage.Input, billing.Usage.Output, billing.Usage.Cached = &input, &output, &cached
		billing.Usage.ToolsComplete, billing.Usage.Complete = true, true
		if billing.Reason == "ark_plan_unverified" {
			billing.State, billing.Reserved = "pending", max(billing.Reserved, charge)
		} else {
			billing.State, billing.Reason, billing.Charged, billing.Reserved = "settled", "", charge, 0
		}
	} else {
		billing.State = "pending"
		switch {
		case pendingReason != "":
			billing.Reason = pendingReason
		case reported && !valid:
			billing.Reason = "ark_chat_usage_invalid"
		default:
			billing.Reason = "ark_chat_usage_unobserved"
		}
	}
	if err := c.runtime.Ledger.FinishArk(context.WithoutCancel(ctx), billing); err != nil {
		return arkStop{&clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "ark_settlement_unavailable", Message: "Ark chat usage could not be recorded in usage history"}}
	}
	c.billing = billing
	return nil
}

// release drops the reservation after a definite upstream rejection.
func (c *arkChatCall) release(ctx context.Context) error {
	billing := c.billing
	billing.State, billing.Reason, billing.UpdatedAt = "released", "", time.Now()
	if err := c.runtime.Ledger.FinishArk(context.WithoutCancel(ctx), billing); err != nil {
		return arkStop{&clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "ark_settlement_unavailable", Message: "Ark chat result could not be recorded in usage history"}}
	}
	c.billing = billing
	return nil
}

func arkChatUpstreamError(status int) error {
	code, message := "ark_upstream_error", "Ark rejected the chat request"
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		code, message = "ark_upstream_auth", "Ark rejected the Agent Plan credential"
	case http.StatusTooManyRequests:
		code, message = "ark_upstream_quota", "Ark rejected the chat request due to quota or rate limits"
	}
	return &clienterror.GatewayError{Status: status, Code: code, Message: message}
}

func (e *OpenAICompatExecutor) executeArkChat(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, entry *config.OpenAICompatibility) (resp cliproxyexecutor.Response, err error) {
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)
	call, err := e.prepareArkChat(ctx, auth, req, opts, entry)
	if err != nil {
		return resp, err
	}
	defer call.reporter.TrackFailure(ctx, &err)
	client := helps.WithoutRedirects(call.reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)))
	request, err := e.arkChatRequest(ctx, auth, opts, call)
	if err != nil {
		return resp, err
	}
	upstream, err := client.Do(request)
	if err != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, err)
		if errSettle := call.settle(ctx, usage.Detail{}, "ark_delivery_unknown"); errSettle != nil {
			return resp, errSettle
		}
		if ctx.Err() != nil {
			return resp, arkStop{ctx.Err()}
		}
		return resp, arkStop{&clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_delivery_unknown", Message: "Ark chat delivery is unknown"}}
	}
	defer func() {
		if errClose := upstream.Body.Close(); errClose != nil {
			log.Errorf("openai compat executor: close response body error: %v", errClose)
		}
	}()
	helps.RecordAPIResponseMetadata(ctx, e.cfg, upstream.StatusCode, upstream.Header.Clone())
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		body, _ := io.ReadAll(upstream.Body)
		helps.AppendAPIResponseChunk(ctx, e.cfg, body)
		helps.LogWithRequestID(ctx).Debugf("request error, error status: %d, error message: %s", upstream.StatusCode, helps.SummarizeErrorBody(upstream.Header.Get("Content-Type"), body))
		if errRelease := call.release(ctx); errRelease != nil {
			return resp, errRelease
		}
		return resp, arkChatUpstreamError(upstream.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(upstream.Body, arkChatMaxResponse+1))
	helps.AppendAPIResponseChunk(ctx, e.cfg, body)
	if err != nil || len(body) > arkChatMaxResponse || !json.Valid(body) {
		if err != nil {
			helps.RecordAPIResponseError(ctx, e.cfg, err)
		}
		// The upstream accepted the request, so the billable outcome stays pending for review.
		if errSettle := call.settle(ctx, usage.Detail{}, "ark_chat_usage_unobserved"); errSettle != nil {
			return resp, errSettle
		}
		return resp, arkStop{&clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_response_invalid", Message: "Ark returned an invalid chat response"}}
	}
	call.reporter.ObserveResponseModel(body)
	detail := helps.ParseOpenAIUsage(body)
	if detail.TokenFields&usage.ReportedInput == 0 || detail.TokenFields&usage.ReportedOutput == 0 {
		logArkChatUsageMissing(ctx, body)
	}
	if errSettle := call.settle(ctx, detail, ""); errSettle != nil {
		return resp, errSettle
	}
	call.reporter.Publish(ctx, detail)
	var param any
	out := sdktranslator.TranslateNonStream(ctx, sdktranslator.FromString("openai"), call.responseFormat, req.Model, opts.OriginalRequest, call.translated, body, &param)
	if call.responseFormat == sdktranslator.FormatOpenAIResponse {
		out = helps.EnsureResponsesUsageDetails(out)
	}
	return cliproxyexecutor.Response{Payload: out, Headers: upstream.Header.Clone()}, nil
}

// logArkChatUsageMissing records why an attempt stays pending without echoing the response content.
func logArkChatUsageMissing(ctx context.Context, body []byte) {
	helps.LogWithRequestID(ctx).WithField("upstream_error_code", gjson.GetBytes(body, "error.code").String()).
		Warn("Ark chat: upstream returned no token usage; the AFP reservation stays pending")
}

func (e *OpenAICompatExecutor) executeArkChatStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, entry *config.OpenAICompatibility) (_ *cliproxyexecutor.StreamResult, err error) {
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)
	call, err := e.prepareArkChat(ctx, auth, req, opts, entry)
	if err != nil {
		return nil, err
	}
	defer call.reporter.TrackFailure(ctx, &err)
	client := helps.WithoutRedirects(call.reporter.TrackHTTPClient(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)))
	request, err := e.arkChatRequest(ctx, auth, opts, call)
	if err != nil {
		return nil, err
	}
	upstream, err := client.Do(request)
	if err != nil {
		helps.RecordAPIResponseError(ctx, e.cfg, err)
		if errSettle := call.settle(ctx, usage.Detail{}, "ark_delivery_unknown"); errSettle != nil {
			return nil, errSettle
		}
		if ctx.Err() != nil {
			return nil, arkStop{ctx.Err()}
		}
		return nil, arkStop{&clienterror.GatewayError{Status: http.StatusBadGateway, Code: "ark_delivery_unknown", Message: "Ark chat delivery is unknown"}}
	}
	helps.RecordAPIResponseMetadata(ctx, e.cfg, upstream.StatusCode, upstream.Header.Clone())
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		body, _ := io.ReadAll(upstream.Body)
		helps.AppendAPIResponseChunk(ctx, e.cfg, body)
		helps.LogWithRequestID(ctx).Debugf("request error, error status: %d, error message: %s", upstream.StatusCode, helps.SummarizeErrorBody(upstream.Header.Get("Content-Type"), body))
		if errClose := upstream.Body.Close(); errClose != nil {
			log.Errorf("openai compat executor: close response body error: %v", errClose)
		}
		if errRelease := call.release(ctx); errRelease != nil {
			return nil, errRelease
		}
		return nil, arkChatUpstreamError(upstream.StatusCode)
	}
	out := make(chan cliproxyexecutor.StreamChunk)
	go e.streamArkChat(ctx, req, opts, call, upstream, out)
	return &cliproxyexecutor.StreamResult{Headers: upstream.Header.Clone(), Chunks: out}, nil
}

// streamArkChat forwards one upstream SSE stream and settles its terminal usage exactly once.
func (e *OpenAICompatExecutor) streamArkChat(ctx context.Context, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, call *arkChatCall, upstream *http.Response, out chan cliproxyexecutor.StreamChunk) {
	defer close(out)
	defer func() {
		if errClose := upstream.Body.Close(); errClose != nil {
			log.Errorf("openai compat executor: close response body error: %v", errClose)
		}
	}()
	var once sync.Once
	var streamUsage helps.StreamUsageBuffer
	pendingReason := ""
	// Every exit settles once: reported usage settles exactly, otherwise the reason keeps the reservation pending.
	defer func() {
		once.Do(func() {
			detail, _ := streamUsage.Detail()
			if errSettle := call.settle(ctx, detail, pendingReason); errSettle != nil {
				helps.LogWithRequestID(ctx).Error("Ark chat: stream settlement could not be recorded")
			}
			if !streamUsage.Publish(ctx, call.reporter) {
				call.reporter.EnsurePublished(ctx)
			}
		})
	}()
	to := sdktranslator.FromString("openai")
	forward := func(chunks [][]byte) bool {
		for i := range chunks {
			select {
			case out <- cliproxyexecutor.StreamChunk{Payload: chunks[i]}:
			case <-ctx.Done():
				pendingReason = "ark_delivery_unknown"
				return false
			}
		}
		return true
	}
	// Upstream error payloads stay out of client errors and logs; only a fixed message is reported.
	fail := func(streamErr error, reason string) {
		pendingReason = reason
		helps.RecordAPIResponseError(ctx, e.cfg, streamErr)
		call.reporter.PublishFailure(ctx, streamErr)
		select {
		case out <- cliproxyexecutor.StreamChunk{Err: streamErr}:
		case <-ctx.Done():
		}
	}
	upstreamFailure := func(message string) {
		fail(statusErr{code: http.StatusBadGateway, msg: message}, "ark_chat_usage_unobserved")
	}
	claudeInputTokens := helps.NewClaudeInputTokenState(call.from, to, call.responseFormat, call.original)
	var param any
	translate := func(payload []byte) [][]byte {
		return helps.TranslateStreamWithClaudeInputTokens(ctx, to, call.responseFormat, req.Model, opts.OriginalRequest, call.translated, payload, &param, claudeInputTokens)
	}
	var frameData [][]byte
	var upstreamEvent string
	var seenDone bool
	processFrame := func() bool {
		eventName := upstreamEvent
		upstreamEvent = ""
		dataLines := frameData
		frameData = nil
		if len(dataLines) == 0 {
			if openAICompatErrorEvent(eventName) {
				upstreamFailure("upstream error event ended without data")
				return true
			}
			return false
		}
		for _, dataLine := range dataLines {
			if len(dataLines) > 1 && bytes.Equal(bytes.TrimSpace(dataLine), []byte("[DONE]")) {
				upstreamFailure("upstream stream ended with incomplete data before [DONE]")
				return true
			}
		}
		dataPayload := bytes.TrimSpace(bytes.Join(dataLines, []byte("\n")))
		isDone := bytes.Equal(dataPayload, []byte("[DONE]"))
		switch {
		case isDone && openAICompatErrorEvent(eventName):
			upstreamFailure("upstream error event ended before [DONE]")
			return true
		case !isDone && !json.Valid(dataPayload):
			upstreamFailure("upstream stream ended with incomplete SSE data frame")
			return true
		case !isDone:
			if streamErr, isError := openAICompatStreamDataError(dataPayload, eventName); isError {
				fail(statusErr{code: streamErr.code, msg: "upstream stream returned an error payload"}, "ark_chat_usage_unobserved")
				return true
			}
		}
		seenDone = isDone
		return !forward(translate(append([]byte("data: "), dataPayload...))) || isDone
	}

	scanner := bufio.NewScanner(upstream.Body)
	scanner.Buffer(nil, 52_428_800)
	for scanner.Scan() {
		line := scanner.Bytes()
		helps.AppendAPIResponseChunk(ctx, e.cfg, line)
		call.reporter.ObserveResponseModel(line)
		streamUsage.ObserveOpenAIStream(line)
		trimmedLine := bytes.TrimSpace(line)
		switch {
		case len(trimmedLine) == 0:
			if processFrame() {
				return
			}
		case bytes.HasPrefix(trimmedLine, []byte("data:")):
			frameData = append(frameData, bytes.Clone(bytes.TrimSpace(trimmedLine[len("data:"):])))
		case bytes.HasPrefix(trimmedLine, []byte("event:")):
			upstreamEvent = strings.TrimSpace(string(trimmedLine[len("event:"):]))
		case bytes.HasPrefix(trimmedLine, []byte(":")) || bytes.HasPrefix(trimmedLine, []byte("id:")) || bytes.HasPrefix(trimmedLine, []byte("retry:")):
		default:
			upstreamFailure("upstream stream returned an unexpected line")
			return
		}
	}
	if errScan := scanner.Err(); errScan != nil {
		fail(errScan, "ark_delivery_unknown")
		return
	}
	if !seenDone && len(frameData) > 0 && processFrame() {
		return
	}
	if !seenDone {
		if call.responseFormat == sdktranslator.FormatOpenAIResponse {
			// Responses clients require an explicit terminal event instead of a silent end of stream.
			fail(statusErr{code: http.StatusBadGateway, msg: "upstream stream closed before [DONE]"}, "ark_chat_usage_unobserved")
			return
		}
		// Other protocols keep compatibility with providers that omit [DONE].
		if !forward(translate([]byte("data: [DONE]"))) {
			return
		}
	}
}
