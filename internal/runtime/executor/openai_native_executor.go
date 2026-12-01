package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func (e *OpenAICompatExecutor) nativeChatProvider() bool {
	p := strings.TrimPrefix(e.provider, "openai-compatible-")
	if e.cfg != nil {
		p = e.cfg.ProtocolProvider(e.provider)
	}
	return p == glmquota.ProviderName || p == "deepseek"
}

// Native Chat deliberately has no translator, thinking normalizer or payload patcher.
func nativeChatPayload(req coreexecutor.Request, opts coreexecutor.Options) ([]byte, error) {
	return nativeChatPayloadForAuth(nil, req, opts)
}

func nativeChatPayloadForAuth(auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) ([]byte, error) {
	if opts.SourceFormat != sdktranslator.FormatOpenAI || coreexecutor.ResponseFormatOrSource(opts) != sdktranslator.FormatOpenAI || opts.Alt != "" || openAICompatImageEndpointPath(opts) != "" {
		return nil, statusErr{code: http.StatusBadRequest, msg: "this provider supports native Chat Completions only"}
	}
	payload := req.Payload
	if len(opts.OriginalRequest) > 0 {
		payload = opts.OriginalRequest
	}
	if !gjson.ValidBytes(payload) {
		return nil, statusErr{code: http.StatusBadRequest, msg: "invalid native Chat JSON"}
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, statusErr{code: http.StatusBadRequest, msg: "native Chat payload must be a JSON object"}
	}
	seen := map[string]bool{}
	for decoder.More() {
		keyToken, errKey := decoder.Token()
		key, ok := keyToken.(string)
		if errKey != nil || !ok {
			return nil, statusErr{code: http.StatusBadRequest, msg: "invalid native Chat object"}
		}
		if key == "model" || key == "stream" {
			if seen[key] {
				return nil, statusErr{code: http.StatusBadRequest, msg: "duplicate native Chat routing field: " + key}
			}
			seen[key] = true
		}
		var value json.RawMessage
		if errValue := decoder.Decode(&value); errValue != nil {
			return nil, statusErr{code: http.StatusBadRequest, msg: "invalid native Chat field"}
		}
	}
	model := gjson.GetBytes(payload, "model")
	if auth != nil && req.Model != "" && model.Type == gjson.String && model.String() != req.Model {
		publishedOriginal := registry.GetGlobalRegistry().ClientOriginalModel(auth.ID, model.String())
		prefixedOriginal := strings.TrimSpace(auth.Prefix) != "" && model.String() == strings.TrimSpace(auth.Prefix)+"-"+req.Model
		if publishedOriginal == req.Model || prefixedOriginal {
			return sjson.SetBytes(payload, "model", req.Model)
		}
	}
	if model.Type != gjson.String || model.String() == "" || model.String() != req.Model {
		return nil, statusErr{code: http.StatusBadRequest, msg: "native Chat requires an unambiguous canonical upstream model ID; aliases and suffix rewriting are unsupported"}
	}
	return bytes.Clone(payload), nil
}

type nativeChatStatusError struct {
	statusErr
	headers http.Header
	body    []byte
}

func (e nativeChatStatusError) DirectResponse() bool         { return true }
func (e nativeChatStatusError) IsRequestScoped() bool        { return true }
func (e nativeChatStatusError) ResponseBody() []byte         { return bytes.Clone(e.body) }
func (e nativeChatStatusError) ResponseHeaders() http.Header { return e.headers.Clone() }

func (e *OpenAICompatExecutor) nativeChatRequest(ctx context.Context, auth *coreauth.Auth, payload []byte, opts coreexecutor.Options) (*http.Request, error) {
	baseURL, apiKey := e.resolveCredentials(auth)
	if baseURL == "" {
		return nil, statusErr{code: http.StatusUnauthorized, msg: "missing provider baseURL"}
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(baseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	// Only semantic request headers are forwarded. Downstream authentication and
	// connection-specific headers never become upstream credentials.
	blocked := map[string]bool{"authorization": true, "host": true, "content-length": true, "cookie": true, "connection": true, "keep-alive": true, "proxy-authenticate": true, "proxy-authorization": true, "te": true, "trailer": true, "transfer-encoding": true, "upgrade": true, "accept-encoding": true}
	for _, value := range opts.Headers.Values("Connection") {
		for _, key := range strings.Split(value, ",") {
			blocked[strings.ToLower(strings.TrimSpace(key))] = true
		}
	}
	for key, values := range opts.Headers {
		if blocked[strings.ToLower(key)] || strings.HasPrefix(strings.ToLower(key), "x-cpa-") || strings.EqualFold(key, "X-API-Key") {
			continue
		}
		r.Header[key] = append([]string(nil), values...)
	}
	r.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		r.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if auth != nil {
		// Explicit upstream connection headers are administrator-owned.
		for key, value := range auth.Attributes {
			if strings.HasPrefix(key, "header:") {
				name := strings.TrimPrefix(key, "header:")
				if !blocked[strings.ToLower(name)] {
					r.Header.Set(name, value)
				}
			}
		}
	}
	return r, nil
}

func (e *OpenAICompatExecutor) executeNativeChat(ctx context.Context, auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (resp coreexecutor.Response, err error) {
	payload, err := nativeChatPayloadForAuth(auth, req, opts)
	if err != nil {
		return resp, err
	}
	reporter := helps.NewExecutorUsageReporter(ctx, e, req.Model, auth)
	defer reporter.TrackFailure(ctx, &err)
	r, err := e.nativeChatRequest(ctx, auth, payload, opts)
	if err != nil {
		return resp, err
	}
	attempt, err := helps.BeginManagedAttempt(ctx, e.cfg, e.provider, auth, opts, req.Model)
	if err != nil {
		return resp, err
	}
	defer attempt.Finish()
	client := reporter.TrackHTTPClient(helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)))
	if err = attempt.Dispatch(); err != nil {
		return resp, err
	}
	upstream, err := client.Do(r)
	if err != nil {
		return resp, err
	}
	defer func() { _ = upstream.Body.Close() }()
	_ = helps.ObserveManagedUpstreamHeaders(e.cfg, e.provider, auth, upstream.Header, time.Now())
	helps.ObserveManagedUpstreamFailure(e.cfg, e.provider, auth, upstream.StatusCode, time.Now())
	body, err := io.ReadAll(upstream.Body)
	if err != nil {
		return resp, err
	}
	helps.RecordAPIResponseMetadata(ctx, e.cfg, upstream.StatusCode, upstream.Header.Clone())
	helps.AppendAPIResponseChunk(ctx, e.cfg, body)
	// Known usage is observed even when the HTTP request failed.
	reporter.ObserveResponseModel(body)
	reporter.Publish(ctx, helps.ParseOpenAIUsage(body))
	_ = attempt.ObserveJSON(body, true)
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		return resp, nativeChatStatusError{statusErr: newOpenAICompatStatusError(upstream.StatusCode, upstream.Header, body), headers: upstream.Header.Clone(), body: body}
	}
	reporter.EnsurePublished(ctx)
	return coreexecutor.Response{NativeChat: true, StatusCode: upstream.StatusCode, Payload: body, Headers: upstream.Header.Clone()}, nil
}

func (e *OpenAICompatExecutor) executeNativeChatStream(ctx context.Context, auth *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (_ *coreexecutor.StreamResult, err error) {
	payload, err := nativeChatPayloadForAuth(auth, req, opts)
	if err != nil {
		return nil, err
	}
	reporter := helps.NewExecutorUsageReporter(ctx, e, req.Model, auth)
	defer reporter.TrackFailure(ctx, &err)
	r, err := e.nativeChatRequest(ctx, auth, payload, opts)
	if err != nil {
		return nil, err
	}
	attempt, err := helps.BeginManagedAttempt(ctx, e.cfg, e.provider, auth, opts, req.Model)
	if err != nil {
		return nil, err
	}
	client := reporter.TrackHTTPClient(helps.WithoutRedirects(helps.NewProxyAwareHTTPClient(ctx, e.cfg, auth, 0)))
	if err = attempt.Dispatch(); err != nil {
		attempt.Finish()
		return nil, err
	}
	upstream, err := client.Do(r)
	if err != nil {
		attempt.Finish()
		return nil, err
	}
	_ = helps.ObserveManagedUpstreamHeaders(e.cfg, e.provider, auth, upstream.Header, time.Now())
	helps.ObserveManagedUpstreamFailure(e.cfg, e.provider, auth, upstream.StatusCode, time.Now())
	if upstream.StatusCode < 200 || upstream.StatusCode >= 300 {
		body, readErr := io.ReadAll(upstream.Body)
		_ = upstream.Body.Close()
		_ = attempt.ObserveJSON(body, true)
		attempt.Finish()
		if readErr != nil {
			return nil, readErr
		}
		return nil, nativeChatStatusError{statusErr: newOpenAICompatStatusError(upstream.StatusCode, upstream.Header, body), headers: upstream.Header.Clone(), body: body}
	}
	out := make(chan coreexecutor.StreamChunk)
	go func() {
		defer close(out)
		defer func() { _ = upstream.Body.Close() }()
		defer attempt.Finish()
		var streamUsage helps.StreamUsageBuffer
		defer streamUsage.Publish(ctx, reporter)
		reader := bufio.NewReaderSize(upstream.Body, 64*1024)
		var frame []byte
		for {
			line, readErr := reader.ReadBytes('\n')
			if len(line) > 0 {
				_ = attempt.ObserveSSE(line)
				helps.AppendAPIResponseChunk(ctx, e.cfg, line)
				// Metering is observational. Preserve all event fields and line endings.
				trimmed := bytes.TrimSpace(line)
				if bytes.HasPrefix(trimmed, []byte("data:")) {
					data := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
					if len(frame)+len(data) < 4*1024*1024 {
						frame = append(frame, data...)
						frame = append(frame, '\n')
					}
				}
				if len(trimmed) == 0 && len(frame) > 0 {
					reporter.ObserveResponseModel(frame)
					streamUsage.ObserveOpenAIStream(append([]byte("data: "), bytes.TrimSpace(frame)...))
					frame = nil
				}
				select {
				case out <- coreexecutor.StreamChunk{Payload: bytes.Clone(line)}:
				case <-ctx.Done():
					return
				}
			}
			if readErr != nil {
				if readErr != io.EOF {
					reporter.PublishFailure(ctx, fmt.Errorf("native Chat stream read: %w", readErr))
					select {
					case out <- coreexecutor.StreamChunk{Err: readErr}:
					case <-ctx.Done():
					}
				}
				return
			}
		}
	}()
	return &coreexecutor.StreamResult{NativeChat: true, StatusCode: upstream.StatusCode, Headers: upstream.Header.Clone(), Chunks: out}, nil
}
