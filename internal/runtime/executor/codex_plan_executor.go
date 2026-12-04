package executor

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	gjson "github.com/MoeForge/moego/ojson"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	codexchat "github.com/router-for-me/CLIProxyAPI/v7/internal/translator/codex/openai/chat-completions"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func officialPlanAuth(auth *coreauth.Auth) bool {
	if auth == nil {
		return false
	}
	_, ok := auth.Runtime.(*codexauth.PlanSession)
	return ok || auth.Attributes["connection_type"] == codexauth.PlanConnectionType
}

func (e *CodexExecutor) prepareManagedCodexBody(req coreexecutor.Request, opts coreexecutor.Options, upstream helps.PlanUpstream) ([]byte, error) {
	target := helps.PlanRequestContext{Upstream: upstream, Model: req.Model, Source: opts.SourceFormat}
	raw := opts.OriginalRequest
	if len(raw) == 0 {
		raw = req.Payload
	}
	body, err := helps.PreparePlanRequest(raw, target)
	if err != nil {
		return nil, err
	}
	final := helps.ApplyPayloadConfigWithRequest(e.cfg, target.Model, sdktranslator.FormatCodex.String(), target.Source.String(), "", body, body,
		helps.PayloadRequestedModel(opts, target.Model), helps.PayloadRequestPath(opts), opts.Headers)
	if !bytes.Equal(final, body) {
		if err := helps.ValidatePlanPayloadRules(final, target); err != nil {
			return nil, fmt.Errorf("invalid managed Codex payload after configured rules: %w", err)
		}
	}
	return final, nil
}

func (e *CodexExecutor) planRequest(ctx context.Context, auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (*http.Request, *http.Client, []byte, error) {
	if !officialPlanAuth(auth) && helps.MonitoredCodexOAuth(e.cfg, auth) {
		if opts.Alt != "" || isCodexOpenAIImageRequest(opts) {
			return nil, nil, nil, statusErr{code: http.StatusBadRequest, msg: "monitored Codex OAuth supports the Responses and Chat text endpoints"}
		}
		body, err := e.prepareManagedCodexBody(req, opts, helps.PlanUpstreamMonitoredOAuth)
		if err != nil {
			return nil, nil, nil, coreauth.NewRequestScopedError(err.Error(), http.StatusBadRequest)
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", bytes.NewReader(body))
		if err != nil {
			return nil, nil, nil, err
		}
		token, _ := auth.Metadata["access_token"].(string)
		applyCodexHeadersFromSources(r, auth, token, true, e.cfg, privateCodexHeaderSource(codexRequestHeaders(ctx, opts.Headers)))
		scope, _ := auth.Metadata["account_id"].(string)
		r.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
		r.Header.Set("ChatGPT-Account-ID", strings.TrimSpace(scope))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "text/event-stream")
		helps.StripCodexOriginHeaders(r.Header)
		client := helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
		return r, client, body, nil
	}
	session, ok := auth.Runtime.(*codexauth.PlanSession)
	if !ok {
		return nil, nil, nil, statusErr{code: http.StatusForbidden, msg: "official Plan requires a verified identity, granted Plan scope and confirmed deployment eligibility"}
	}
	if opts.Alt != "" || isCodexOpenAIImageRequest(opts) {
		return nil, nil, nil, statusErr{code: http.StatusBadRequest, msg: "official Plan connection does not support this endpoint"}
	}
	if opts.SourceFormat != sdktranslator.FormatOpenAI && opts.SourceFormat != sdktranslator.FormatOpenAIResponse {
		return nil, nil, nil, statusErr{code: http.StatusBadRequest, msg: "official Plan supports Responses and the documented Chat adapter"}
	}
	body, err := e.prepareManagedCodexBody(req, opts, helps.PlanUpstreamOfficialPlanSession)
	if err != nil {
		return nil, nil, nil, coreauth.NewRequestScopedError(err.Error(), http.StatusBadRequest)
	}
	client := helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
	models, err := session.Models(ctx, client)
	if err != nil {
		return nil, nil, nil, err
	}
	allowed := false
	for _, model := range models {
		if model.Slug == req.Model {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, nil, nil, statusErr{code: http.StatusForbidden, msg: "model is not in this verified Plan account catalog"}
	}
	token, err := session.AccessToken(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, codexauth.PlanResource+"/responses", bytes.NewReader(body))
	if err != nil {
		return nil, nil, nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "text/event-stream")
	r.Header.Set("Authorization", "Bearer "+token)
	helps.StripCodexOriginHeaders(r.Header)
	return r, client, body, nil
}

func planResponseError(event string, data []byte, chat bool) error {
	if event == "response.completed" {
		return nil
	}
	if event == "response.incomplete" {
		reason := gjson.GetBytes(data, "response.incomplete_details.reason").String()
		if reason == "max_output_tokens" || (chat && reason == "content_filter") {
			return nil
		}
	}
	if chat {
		if failure, body, ok := codexTerminalFailureErr(data); ok {
			if failure.code == http.StatusUnauthorized {
				return codexOAuthAccessError(body)
			}
			return failure
		}
	}
	return statusErr{code: http.StatusBadGateway, msg: "official Plan response ended with " + event}
}

func codexOAuthAccessError(body []byte) error {
	switch gjson.GetBytes(body, "error.code").String() {
	case "invalid_grant", "token_revoked", "refresh_token_reused", "refresh_token_revoked":
		return &clienterror.GatewayError{
			Status: http.StatusServiceUnavailable, Code: "upstream_authentication_required",
			Message: "Upstream revoked the Codex OAuth credential. Reauthorize it in Authentication Files.",
		}
	default:
		return &clienterror.GatewayError{
			Status: http.StatusServiceUnavailable, Code: "upstream_oauth_access_rejected",
			Message: "Upstream rejected the Codex OAuth access token. Refresh the credential in Authentication Files.",
		}
	}
}

func planResponseTerminal(event string, chat bool) bool {
	return event == "response.completed" || event == "response.failed" || event == "response.incomplete" || (chat && event == "error")
}

// readPlanEvent preserves the complete SSE frame while extracting joined data
// solely for the adapter and meter. A truncated or missing terminal event fails.
func readPlanEvent(reader *bufio.Reader) ([]byte, []byte, error) {
	var frame, data []byte
	for {
		line, err := reader.ReadBytes('\n')
		frame = append(frame, line...)
		if len(frame) > 16*1024*1024 {
			return nil, nil, fmt.Errorf("Plan SSE frame exceeds supported limit")
		}
		trimmed := bytes.TrimRight(line, "\r\n")
		if bytes.HasPrefix(trimmed, []byte("data:")) {
			value := bytes.TrimPrefix(trimmed, []byte("data:"))
			if len(value) > 0 && value[0] == ' ' {
				value = value[1:]
			}
			data = append(data, value...)
			data = append(data, '\n')
		}
		if len(trimmed) == 0 && len(frame) > 0 {
			return frame, bytes.TrimSuffix(data, []byte("\n")), nil
		}
		if err != nil {
			if err == io.EOF && len(frame) > 0 {
				return frame, bytes.TrimSuffix(data, []byte("\n")), io.ErrUnexpectedEOF
			}
			return frame, nil, err
		}
	}
}

func (e *CodexExecutor) executeManagedCodex(ctx context.Context, auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (resp coreexecutor.Response, err error) {
	r, client, body, err := e.planRequest(ctx, auth, req, opts)
	if err != nil {
		return resp, err
	}
	reporter := helps.NewExecutorUsageReporter(ctx, e, req.Model, auth)
	defer reporter.TrackFailure(ctx, &err)
	attempt, err := helps.BeginManagedAttempt(ctx, e.cfg, "codex", auth, opts, req.Model)
	if err != nil {
		return resp, err
	}
	defer attempt.Finish()
	if err = attempt.Dispatch(); err != nil {
		return resp, err
	}
	upstream, err := reporter.TrackHTTPClient(client).Do(r)
	if err != nil {
		return resp, err
	}
	defer func() { _ = upstream.Body.Close() }()
	_ = helps.ObserveManagedUpstreamHeaders(e.cfg, "codex", auth, upstream.Header, time.Now())
	helps.ObserveManagedUpstreamFailure(e.cfg, "codex", auth, upstream.StatusCode, time.Now())
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		raw, _ := io.ReadAll(upstream.Body)
		_ = attempt.ObserveJSON(raw, true)
		if upstream.StatusCode == http.StatusUnauthorized && opts.SourceFormat == sdktranslator.FormatOpenAI {
			return resp, codexOAuthAccessError(raw)
		}
		return resp, nativeChatStatusError{statusErr: newOpenAICompatStatusError(upstream.StatusCode, upstream.Header, raw), headers: upstream.Header.Clone(), body: raw}
	}
	reader := bufio.NewReader(upstream.Body)
	chat := opts.SourceFormat == sdktranslator.FormatOpenAI
	original := opts.OriginalRequest
	if len(original) == 0 {
		original = req.Payload
	}
	outputItems := make(map[int64][]byte)
	var unorderedItems [][]byte
	for {
		_, data, readErr := readPlanEvent(reader)
		if len(data) > 0 && gjson.ValidBytes(data) {
			_ = helps.ObserveManagedUpstreamHeaders(e.cfg, "codex", auth, helps.ParseCodexQuotaEventHeaders(data), time.Now())
			helps.ObserveManagedUpstreamEvent(e.cfg, "codex", auth, data, time.Now())
			event := gjson.GetBytes(data, "type").String()
			if chat && event == "response.output_item.done" {
				collectCodexOutputItemDone(data, outputItems, &unorderedItems)
			}
			terminal := planResponseTerminal(event, chat)
			_ = attempt.ObserveJSON(data, terminal)
			if terminal {
				if usage, ok := helps.ParseCodexUsage(data); ok {
					reporter.Publish(ctx, usage)
				}
				if failure := planResponseError(event, data, chat); failure != nil {
					return resp, failure
				}
				if opts.SourceFormat == sdktranslator.FormatOpenAIResponse {
					return coreexecutor.Response{Payload: []byte(gjson.GetBytes(data, "response").Raw), Headers: upstream.Header.Clone()}, nil
				}
				var param any
				data = patchCodexCompletedOutput(data, outputItems, unorderedItems)
				out := codexchat.ConvertManagedCodexResponseToOpenAINonStream(ctx, req.Model, original, body, data, &param)
				return coreexecutor.Response{Payload: out, Headers: upstream.Header.Clone()}, nil
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return resp, statusErr{code: http.StatusBadGateway, msg: "official Plan stream ended without response.completed"}
			}
			return resp, readErr
		}
	}
}

func (e *CodexExecutor) executeManagedCodexStream(ctx context.Context, auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (_ *coreexecutor.StreamResult, err error) {
	r, client, body, err := e.planRequest(ctx, auth, req, opts)
	if err != nil {
		return nil, err
	}
	reporter := helps.NewExecutorUsageReporter(ctx, e, req.Model, auth)
	defer reporter.TrackFailure(ctx, &err)
	attempt, err := helps.BeginManagedAttempt(ctx, e.cfg, "codex", auth, opts, req.Model)
	if err != nil {
		return nil, err
	}
	if err = attempt.Dispatch(); err != nil {
		attempt.Finish()
		return nil, err
	}
	upstream, err := reporter.TrackHTTPClient(client).Do(r)
	if err != nil {
		attempt.Finish()
		return nil, err
	}
	_ = helps.ObserveManagedUpstreamHeaders(e.cfg, "codex", auth, upstream.Header, time.Now())
	helps.ObserveManagedUpstreamFailure(e.cfg, "codex", auth, upstream.StatusCode, time.Now())
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		raw, _ := io.ReadAll(upstream.Body)
		_ = upstream.Body.Close()
		_ = attempt.ObserveJSON(raw, true)
		attempt.Finish()
		if upstream.StatusCode == http.StatusUnauthorized && opts.SourceFormat == sdktranslator.FormatOpenAI {
			return nil, codexOAuthAccessError(raw)
		}
		return nil, nativeChatStatusError{statusErr: newOpenAICompatStatusError(upstream.StatusCode, upstream.Header, raw), headers: upstream.Header.Clone(), body: raw}
	}
	out := make(chan coreexecutor.StreamChunk)
	chat := opts.SourceFormat == sdktranslator.FormatOpenAI
	original := opts.OriginalRequest
	if len(original) == 0 {
		original = req.Payload
	}
	go func() {
		defer close(out)
		defer attempt.Finish()
		defer func() { _ = upstream.Body.Close() }()
		reader := bufio.NewReader(upstream.Body)
		var param any
		outputItems := make(map[int64][]byte)
		var unorderedItems [][]byte
		emit := func(chunk coreexecutor.StreamChunk) bool {
			select {
			case out <- chunk:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for {
			frame, data, readErr := readPlanEvent(reader)
			if len(data) > 0 && gjson.ValidBytes(data) {
				_ = helps.ObserveManagedUpstreamHeaders(e.cfg, "codex", auth, helps.ParseCodexQuotaEventHeaders(data), time.Now())
				helps.ObserveManagedUpstreamEvent(e.cfg, "codex", auth, data, time.Now())
				event := gjson.GetBytes(data, "type").String()
				if chat && event == "response.output_item.done" {
					collectCodexOutputItemDone(data, outputItems, &unorderedItems)
				}
				terminal := planResponseTerminal(event, chat)
				_ = attempt.ObserveJSON(data, terminal)
				var failure error
				if terminal {
					if usage, ok := helps.ParseCodexUsage(data); ok {
						reporter.Publish(ctx, usage)
					}
					failure = planResponseError(event, data, chat)
				}
				if opts.SourceFormat == sdktranslator.FormatOpenAIResponse {
					if !emit(coreexecutor.StreamChunk{Payload: frame}) {
						return
					}
				} else if failure == nil {
					if terminal {
						data = patchCodexCompletedOutput(data, outputItems, unorderedItems)
					}
					for _, chunk := range codexchat.ConvertManagedCodexResponseToOpenAI(ctx, req.Model, original, body, append([]byte("data: "), data...), &param) {
						if !emit(coreexecutor.StreamChunk{Payload: chunk}) {
							return
						}
					}
				}
				if terminal {
					if failure != nil {
						reporter.PublishFailure(ctx, failure)
						emit(coreexecutor.StreamChunk{Err: failure})
					}
					return
				}
			}
			if readErr != nil {
				failure := readErr
				if readErr == io.EOF {
					failure = fmt.Errorf("official Plan stream ended without response.completed")
				}
				reporter.PublishFailure(ctx, failure)
				emit(coreexecutor.StreamChunk{Err: failure})
				return
			}
		}
	}()
	return &coreexecutor.StreamResult{Headers: upstream.Header.Clone(), Chunks: out}, nil
}

func officialPlanUnavailableError() error {
	return statusErr{code: http.StatusBadRequest, msg: strings.Join([]string{"official Plan does not support this transport", "use the HTTP Responses endpoint"}, "; ")}
}
