package executor

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gjson "github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func TestOfficialPlanRequestOptionsRejectBeforeCatalog(t *testing.T) {
	const model = "fixture-model"
	const native = `{"store":false,"stream":true,"input":[]}`
	const chat = `{"messages":[{"role":"user","content":"fixture"}]}`
	for _, tc := range []struct {
		name, original, path string
		source               sdktranslator.Format
		params               map[string]any
	}{
		{"original_chat_limit", `{"messages":[],"max_completion_tokens":32}`, "max_completion_tokens", sdktranslator.FormatOpenAI, nil},
		{"original_native_top_logprobs", `{"store":false,"stream":true,"input":[],"top_logprobs":0}`, "top_logprobs", sdktranslator.FormatOpenAIResponse, nil},
		{"injected_chat_limit", chat, "max_output_tokens", sdktranslator.FormatOpenAI, map[string]any{"max_output_tokens": "32"}},
		{"injected_native_top_logprobs", native, "top_logprobs", sdktranslator.FormatOpenAIResponse, map[string]any{"top_logprobs": "0"}},
		{"injected_native_moderation", native, "moderation.policy.input.mode", sdktranslator.FormatOpenAIResponse, map[string]any{"moderation": `{"policy":{"input":{"mode":"block"}}}`}},
		{"injected_chat_stream_obfuscation", chat, "stream_options.include_obfuscation", sdktranslator.FormatOpenAI, map[string]any{"stream_options.include_obfuscation": "false"}},
		{"injected_hosted_tool", native, "tools[0].type", sdktranslator.FormatOpenAIResponse, map[string]any{"tools": `[{"type":"file_search"}]`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{Payload: config.PayloadConfig{OverrideRaw: []config.PayloadRule{{
				Models: []config.PayloadModelRule{{Name: model, Protocol: sdktranslator.FormatCodex.String()}},
				Params: tc.params,
			}}}}
			auth := &coreauth.Auth{Runtime: &codexauth.PlanSession{}}
			transport := officialPlanFixtureTransport(func(*http.Request) (*http.Response, error) {
				t.Error("invalid options reached upstream")
				return nil, errors.New("unexpected upstream request")
			})
			ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(transport))
			req := coreexecutor.Request{Model: model, Payload: []byte(native)}
			opts := coreexecutor.Options{SourceFormat: tc.source, OriginalRequest: []byte(tc.original)}
			executor := NewCodexExecutor(cfg)
			_, _, _, err := executor.planRequest(ctx, auth, req, opts)
			var requestErr *coreauth.Error
			if !errors.As(err, &requestErr) || !requestErr.IsRequestScoped() || requestErr.StatusCode() != http.StatusBadRequest ||
				!strings.Contains(requestErr.Message, tc.path) {
				t.Fatalf("want request-scoped 400 naming %s, got %v", tc.path, err)
			}
			if strings.Contains(tc.name, "chat_limit") {
				_, oauthErr := executor.prepareManagedCodexBody(req, opts, helps.PlanUpstreamMonitoredOAuth)
				if oauthErr != nil {
					t.Fatalf("monitored OAuth Chat limit was rejected: %v", oauthErr)
				}
			}
		})
	}
}

func TestManagedCodexCacheKeyAlignment(t *testing.T) {
	executor := NewCodexExecutor(&config.Config{})
	const model = "gpt-6.2-sol"

	t.Run("body prompt_cache_key mirrored to cache key", func(t *testing.T) {
		raw := []byte(`{"model":"gpt-6.2-sol","store":false,"stream":true,"prompt_cache_key":"caller-key-1","input":[{"role":"user","content":"hi"}]}`)
		body, key, err := executor.prepareManagedCodexBodyWithCache(context.Background(),
			coreexecutor.Request{Model: model, Payload: raw},
			coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAIResponse, OriginalRequest: raw},
			helps.PlanUpstreamMonitoredOAuth, nil)
		if err != nil {
			t.Fatal(err)
		}
		if key != "caller-key-1" || gjson.GetBytes(body, "prompt_cache_key").String() != "caller-key-1" {
			t.Fatalf("cache key = %q, body = %s", key, body)
		}
	})

	t.Run("legacy Session_id header populates prompt_cache_key", func(t *testing.T) {
		raw := []byte(`{"model":"gpt-6.2-sol","messages":[{"role":"system","content":"shared"},{"role":"user","content":"hi"}]}`)
		headers := http.Header{"Session_id": []string{"legacy-session-42"}}
		body, key, err := executor.prepareManagedCodexBodyWithCache(context.Background(),
			coreexecutor.Request{Model: model, Payload: raw},
			coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw, Headers: headers},
			helps.PlanUpstreamMonitoredOAuth, headers)
		if err != nil {
			t.Fatal(err)
		}
		if key != "legacy-session-42" || gjson.GetBytes(body, "prompt_cache_key").String() != "legacy-session-42" {
			t.Fatalf("cache key = %q, body = %s", key, body)
		}
		if gjson.GetBytes(body, "input.0.role").String() != "developer" || gjson.GetBytes(body, "instructions").Exists() {
			t.Fatalf("leading system did not map to developer input item: %s", body)
		}
	})

	t.Run("plain Chat client derives stable key from API key", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ginCtx, _ := gin.CreateTestContext(recorder)
		ginCtx.Set("userApiKey", "client-secret-key")
		ctx := context.WithValue(context.Background(), "gin", ginCtx)
		raw := []byte(`{"model":"gpt-6.2-sol","messages":[{"role":"user","content":"hi"}]}`)
		body1, key1, err := executor.prepareManagedCodexBodyWithCache(ctx,
			coreexecutor.Request{Model: model, Payload: raw},
			coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw},
			helps.PlanUpstreamMonitoredOAuth, nil)
		if err != nil {
			t.Fatal(err)
		}
		body2, key2, err := executor.prepareManagedCodexBodyWithCache(ctx,
			coreexecutor.Request{Model: model, Payload: raw},
			coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw},
			helps.PlanUpstreamMonitoredOAuth, nil)
		if err != nil {
			t.Fatal(err)
		}
		if key1 == "" || key1 != key2 || gjson.GetBytes(body1, "prompt_cache_key").String() != key1 || gjson.GetBytes(body2, "prompt_cache_key").String() != key2 {
			t.Fatalf("expected identical non-empty derived keys, got %q and %q", key1, key2)
		}
	})

	t.Run("shared system prompt ignores changing derived session ID from different user questions", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ginCtx, _ := gin.CreateTestContext(recorder)
		ginCtx.Set("userApiKey", "client-secret-key")
		ctx := context.WithValue(context.Background(), "gin", ginCtx)

		raw1 := []byte(`{"model":"gpt-6.2-sol","messages":[{"role":"system","content":"shared long system prefix"},{"role":"user","content":"question 1"}]}`)
		raw2 := []byte(`{"model":"gpt-6.2-sol","messages":[{"role":"system","content":"shared long system prefix"},{"role":"user","content":"question 2"}]}`)
		rawOther := []byte(`{"model":"gpt-6.2-sol","messages":[{"role":"system","content":"completely different system prefix"},{"role":"user","content":"question 1"}]}`)

		_, key1, err := executor.prepareManagedCodexBodyWithCache(ctx,
			coreexecutor.Request{Model: model, Payload: raw1},
			coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw1, Metadata: map[string]any{coreexecutor.DerivedSessionIDMetadataKey: "derived-q1"}},
			helps.PlanUpstreamMonitoredOAuth, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, key2, err := executor.prepareManagedCodexBodyWithCache(ctx,
			coreexecutor.Request{Model: model, Payload: raw2},
			coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw2, Metadata: map[string]any{coreexecutor.DerivedSessionIDMetadataKey: "derived-q2"}},
			helps.PlanUpstreamMonitoredOAuth, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, keyOther, err := executor.prepareManagedCodexBodyWithCache(ctx,
			coreexecutor.Request{Model: model, Payload: rawOther},
			coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: rawOther, Metadata: map[string]any{coreexecutor.DerivedSessionIDMetadataKey: "derived-q1"}},
			helps.PlanUpstreamMonitoredOAuth, nil)
		if err != nil {
			t.Fatal(err)
		}
		if key1 == "" || key1 != key2 {
			t.Fatalf("shared system prefix produced different cache keys: %q vs %q", key1, key2)
		}
		if keyOther == "" || keyOther == key1 {
			t.Fatalf("distinct system prefixes collided on cache key: %q", keyOther)
		}
	})

	t.Run("turn state cache honors TTL without wall clock sleep", func(t *testing.T) {
		cache := &managedCodexTurnStateCache{entries: make(map[string]managedCodexTurnStateEntry)}
		auth := &coreauth.Auth{ID: "codex-auth-1"}
		base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
		cache.set(auth, "ck-1", "turn-token-1", base)
		if got := cache.get(auth, "ck-1", base.Add(managedCodexTurnStateTTL-time.Second)); got != "turn-token-1" {
			t.Fatalf("got %q, want turn-token-1", got)
		}
		if got := cache.get(auth, "ck-1", base.Add(managedCodexTurnStateTTL+time.Second)); got != "" {
			t.Fatalf("expected expired entry to be empty, got %q", got)
		}
	})
}
