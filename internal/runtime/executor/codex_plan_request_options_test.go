package executor

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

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
