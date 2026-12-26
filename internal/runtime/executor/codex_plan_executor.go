package executor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	gjson "github.com/MoeForge/moego/ojson"
	"github.com/google/uuid"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/thinking"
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

const (
	managedCodexTurnStateTTL        = 30 * time.Minute
	managedCodexTurnStateMaxEntries = 2048
)

type managedCodexTurnStateEntry struct {
	state     string
	expiresAt time.Time
}

type managedCodexTurnStateCache struct {
	mu      sync.Mutex
	entries map[string]managedCodexTurnStateEntry
}

var managedCodexTurnStates = &managedCodexTurnStateCache{
	entries: make(map[string]managedCodexTurnStateEntry),
}

func managedCodexTurnStateKey(auth *coreauth.Auth, cacheKey string) string {
	cacheKey = strings.TrimSpace(cacheKey)
	if auth == nil || strings.TrimSpace(auth.ID) == "" || cacheKey == "" {
		return ""
	}
	return strings.TrimSpace(auth.ID) + "\x00" + cacheKey
}

func (c *managedCodexTurnStateCache) get(auth *coreauth.Auth, cacheKey string, now time.Time) string {
	key := managedCodexTurnStateKey(auth, cacheKey)
	if key == "" {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return ""
	}
	if now.After(entry.expiresAt) {
		delete(c.entries, key)
		return ""
	}
	return entry.state
}

func (c *managedCodexTurnStateCache) set(auth *coreauth.Auth, cacheKey, state string, now time.Time) {
	key := managedCodexTurnStateKey(auth, cacheKey)
	state = strings.TrimSpace(state)
	if key == "" || state == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= managedCodexTurnStateMaxEntries {
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= managedCodexTurnStateMaxEntries {
			clear(c.entries)
		}
	}
	c.entries[key] = managedCodexTurnStateEntry{
		state:     state,
		expiresAt: now.Add(managedCodexTurnStateTTL),
	}
}

func managedCodexLeadingPrefixDigest(body []byte) string {
	root := gjson.ParseBytes(body)
	var parts []string
	if inst := strings.TrimSpace(root.Get("instructions").String()); inst != "" {
		parts = append(parts, "inst:"+inst)
	}
	for _, item := range root.Get("input").Array() {
		if item.Get("role").String() != "developer" {
			break
		}
		if content := item.Get("content"); content.Exists() {
			parts = append(parts, "dev:"+content.Raw)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func managedCodexClientScope(ctx context.Context, opts coreexecutor.Options) string {
	if apiKey := strings.TrimSpace(helps.APIKeyFromContext(ctx)); apiKey != "" {
		return "key:" + apiKey
	}
	if clientID, _ := opts.Metadata[coreexecutor.ClientIDMetadataKey].(string); strings.TrimSpace(clientID) != "" {
		return "client:" + strings.TrimSpace(clientID)
	}
	return ""
}

func managedCodexExecutionSession(metadataSets ...map[string]any) string {
	for _, metadata := range metadataSets {
		if metadata == nil {
			continue
		}
		if v, ok := metadata[coreexecutor.ExecutionSessionMetadataKey].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func resolveManagedCodexCacheKey(ctx context.Context, req coreexecutor.Request, opts coreexecutor.Options, body []byte, clientHeaders http.Header) string {
	if key := strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String()); key != "" {
		return key
	}
	if clientHeaders != nil {
		for _, headerName := range []string{"Session-Id", "Session_id", "X-Session-Id"} {
			if value := strings.TrimSpace(headerValueCaseInsensitive(clientHeaders, headerName)); value != "" {
				return value
			}
		}
	}
	if execSession := managedCodexExecutionSession(opts.Metadata, req.Metadata); execSession != "" {
		return uuid.NewSHA1(uuid.NameSpaceOID, []byte("cli-proxy-api:codex:execution-session:"+execSession)).String()
	}
	clientScope := managedCodexClientScope(ctx, opts)
	if prefixDigest := managedCodexLeadingPrefixDigest(body); prefixDigest != "" {
		return uuid.NewSHA1(uuid.NameSpaceOID, []byte("cli-proxy-api:codex:prompt-prefix:"+clientScope+"\x00"+prefixDigest)).String()
	}
	if key := strings.TrimSpace(helps.DerivedSessionUUID("codex", opts.Metadata, req.Metadata)); key != "" {
		return key
	}
	if clientScope != "" {
		return uuid.NewSHA1(uuid.NameSpaceOID, []byte("cli-proxy-api:codex:prompt-cache:"+clientScope)).String()
	}
	return ""
}

func (e *CodexExecutor) prepareManagedCodexBody(req coreexecutor.Request, opts coreexecutor.Options, upstream helps.PlanUpstream) ([]byte, error) {
	body, _, err := e.prepareManagedCodexBodyWithCache(context.Background(), req, opts, upstream, opts.Headers)
	return body, err
}

func (e *CodexExecutor) prepareManagedCodexBodyWithCache(ctx context.Context, req coreexecutor.Request, opts coreexecutor.Options, upstream helps.PlanUpstream, clientHeaders http.Header) ([]byte, string, error) {
	suffix := thinking.ParseSuffix(req.Model)
	target := helps.PlanRequestContext{Upstream: upstream, Model: suffix.ModelName, Source: opts.SourceFormat}
	raw := opts.OriginalRequest
	if len(raw) == 0 {
		raw = req.Payload
	}
	body, err := helps.PreparePlanRequest(raw, target)
	if err != nil {
		return nil, "", err
	}
	if suffix.HasSuffix {
		body, err = thinking.ApplyThinking(body, req.Model, target.Source.String(), sdktranslator.FormatCodex.String(), "codex")
		if err != nil {
			return nil, "", err
		}
	}
	if cacheKey := resolveManagedCodexCacheKey(ctx, req, opts, body, clientHeaders); cacheKey != "" {
		body = helps.SetStringIfDifferent(body, "prompt_cache_key", cacheKey)
	}
	final := helps.ApplyPayloadConfigWithRequest(e.cfg, target.Model, sdktranslator.FormatCodex.String(), target.Source.String(), "", body, body,
		helps.PayloadRequestedModel(opts, target.Model), helps.PayloadRequestPath(opts), opts.Headers)
	if !bytes.Equal(final, body) {
		if err := helps.ValidatePlanPayloadRules(final, target); err != nil {
			return nil, "", fmt.Errorf("invalid managed Codex payload after configured rules: %w", err)
		}
	}
	finalCacheKey := strings.TrimSpace(gjson.GetBytes(final, "prompt_cache_key").String())
	return final, finalCacheKey, nil
}

func (e *CodexExecutor) planRequest(ctx context.Context, auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (*http.Request, *http.Client, []byte, error) {
	clientHeaders := privateCodexHeaderSource(codexRequestHeaders(ctx, opts.Headers))
	if !officialPlanAuth(auth) && helps.MonitoredCodexOAuth(e.cfg, auth) {
		if opts.Alt != "" || isCodexOpenAIImageRequest(opts) {
			return nil, nil, nil, statusErr{code: http.StatusBadRequest, msg: "monitored Codex OAuth supports the Responses and Chat text endpoints"}
		}
		body, cacheKey, err := e.prepareManagedCodexBodyWithCache(ctx, req, opts, helps.PlanUpstreamMonitoredOAuth, clientHeaders)
		if err != nil {
			return nil, nil, nil, coreauth.NewRequestScopedError(err.Error(), http.StatusBadRequest)
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", bytes.NewReader(body))
		if err != nil {
			return nil, nil, nil, err
		}
		token, _ := auth.Metadata["access_token"].(string)
		applyCodexHeadersFromSources(r, auth, token, true, e.cfg, clientHeaders)
		if cacheKey != "" {
			r.Header.Set("Session-Id", cacheKey)
			if strings.TrimSpace(r.Header.Get("X-Codex-Turn-State")) == "" {
				if turnState := managedCodexTurnStates.get(auth, cacheKey, time.Now()); turnState != "" {
					r.Header.Set("X-Codex-Turn-State", turnState)
				}
			}
		}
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
	body, cacheKey, err := e.prepareManagedCodexBodyWithCache(ctx, req, opts, helps.PlanUpstreamOfficialPlanSession, clientHeaders)
	if err != nil {
		return nil, nil, nil, coreauth.NewRequestScopedError(err.Error(), http.StatusBadRequest)
	}
	client := helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0))
	models, err := session.Models(ctx, client)
	if err != nil {
		return nil, nil, nil, err
	}
	allowed := false
	upstreamID := thinking.ParseSuffix(req.Model).ModelName
	for _, model := range models {
		if model.Slug == upstreamID {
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
	if cacheKey != "" {
		r.Header.Set("Session-Id", cacheKey)
	}
	helps.StripCodexOriginHeaders(r.Header)
	return r, client, body, nil
}

func (e *CodexExecutor) planResponseError(auth *coreauth.Auth, event string, data []byte, chat bool) error {
	if event == "response.completed" {
		return nil
	}
	if event == "response.incomplete" {
		reason := gjson.GetBytes(data, "response.incomplete_details.reason").String()
		if reason == "max_output_tokens" || (chat && reason == "content_filter") {
			return nil
		}
	}
	if failure, body, ok := codexTerminalFailureErr(data); ok {
		if failure.code == http.StatusUnauthorized && (chat || !officialPlanAuth(auth)) {
			helps.ObserveManagedUpstreamFailure(e.cfg, "codex", auth, failure.code, time.Now())
			return codexOAuthAccessError(body)
		}
		if chat {
			return failure
		}
	}
	return statusErr{code: http.StatusBadGateway, msg: "official Plan response ended with " + event}
}

func codexOAuthAccessError(body []byte) error {
	if codexauth.RequiresRelogin(errors.New(string(body))) {
		return &clienterror.GatewayError{
			Status: http.StatusServiceUnavailable, Code: "upstream_authentication_required",
			Message: "Upstream revoked the Codex OAuth credential. Reauthorize it in Authentication Files.",
		}
	}
	return helps.RefreshableOAuthRejection{GatewayError: &clienterror.GatewayError{
		Status: http.StatusServiceUnavailable, Code: "upstream_oauth_access_rejected",
		Message: "Upstream rejected the Codex OAuth access token. Refresh the credential in Authentication Files.",
	}}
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
	upstreamID := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, upstreamID, auth)
	defer reporter.TrackFailure(ctx, &err)
	attempt, err := helps.BeginManagedAttempt(ctx, e.cfg, "codex", auth, opts, upstreamID)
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
		if upstream.StatusCode == http.StatusUnauthorized && (!officialPlanAuth(auth) || opts.SourceFormat == sdktranslator.FormatOpenAI) {
			return resp, codexOAuthAccessError(raw)
		}
		return resp, nativeChatStatusError{statusErr: newOpenAICompatStatusError(upstream.StatusCode, upstream.Header, raw), headers: upstream.Header.Clone(), body: raw}
	}
	if turnState := strings.TrimSpace(upstream.Header.Get("X-Codex-Turn-State")); turnState != "" {
		managedCodexTurnStates.set(auth, strings.TrimSpace(r.Header.Get("Session-Id")), turnState, time.Now())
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
			terminal := planResponseTerminal(event, chat || !officialPlanAuth(auth))
			_ = attempt.ObserveJSON(data, terminal)
			if terminal {
				if usage, ok := helps.ParseCodexUsage(data); ok {
					reporter.Publish(ctx, usage)
				}
				if failure := e.planResponseError(auth, event, data, chat); failure != nil {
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
	upstreamID := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, upstreamID, auth)
	defer reporter.TrackFailure(ctx, &err)
	attempt, err := helps.BeginManagedAttempt(ctx, e.cfg, "codex", auth, opts, upstreamID)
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
		if upstream.StatusCode == http.StatusUnauthorized && (!officialPlanAuth(auth) || opts.SourceFormat == sdktranslator.FormatOpenAI) {
			return nil, codexOAuthAccessError(raw)
		}
		return nil, nativeChatStatusError{statusErr: newOpenAICompatStatusError(upstream.StatusCode, upstream.Header, raw), headers: upstream.Header.Clone(), body: raw}
	}
	if turnState := strings.TrimSpace(upstream.Header.Get("X-Codex-Turn-State")); turnState != "" {
		managedCodexTurnStates.set(auth, strings.TrimSpace(r.Header.Get("Session-Id")), turnState, time.Now())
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
				terminal := planResponseTerminal(event, chat || !officialPlanAuth(auth))
				_ = attempt.ObserveJSON(data, terminal)
				var failure error
				if terminal {
					if usage, ok := helps.ParseCodexUsage(data); ok {
						reporter.Publish(ctx, usage)
					}
					failure = e.planResponseError(auth, event, data, chat)
				}
				var rejected helps.RefreshableOAuthRejection
				if opts.SourceFormat == sdktranslator.FormatOpenAIResponse && !errors.As(failure, &rejected) {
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
