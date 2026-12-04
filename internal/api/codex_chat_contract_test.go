package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gjson "github.com/MoeForge/moego/ojson"
	configaccess "github.com/router-for-me/CLIProxyAPI/v7/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

type codexChatFixtureTransport struct{ upstream *url.URL }

func (f codexChatFixtureTransport) RoundTripperFor(*coreauth.Auth) http.RoundTripper { return f }

func (f codexChatFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != "chatgpt.com" {
		return nil, fmt.Errorf("unexpected Codex fixture request to %s", req.URL)
	}
	r := req.Clone(req.Context())
	r.URL.Scheme, r.URL.Host = f.upstream.Scheme, f.upstream.Host
	r.Host = f.upstream.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestManagedCodexChatHTTPContract(t *testing.T) {
	t.Run("weekly", func(t *testing.T) { testManagedCodexChatHTTPContract(t, false) })
	t.Run("free without weekly window", func(t *testing.T) { testManagedCodexChatHTTPContract(t, true) })
}

func testManagedCodexChatHTTPContract(t *testing.T, free bool) {
	t.Helper()
	const model = "gpt-6.1-sol"
	account := fmt.Sprintf("codex-http-contract-oauth-free-%t", free)
	const usage = `"usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":3,"cache_write_tokens":2},"output_tokens":8,"output_tokens_details":{"reasoning_tokens":4},"total_tokens":18}`
	var observed sync.Map
	var throttleQuota atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-upstream" || r.Header.Get("ChatGPT-Account-ID") != "fixture-scope" {
			t.Error("wrong OAuth workspace or token on upstream request")
		}
		if r.URL.Path == "/backend-api/wham/usage" && r.Method == http.MethodGet {
			if throttleQuota.Load() {
				w.Header().Set("Retry-After", "120")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, "opaque upstream diagnostic")
				return
			}
			if free {
				_, _ = io.WriteString(w, `{"plan_type":"free","rate_limit":{"allowed":true,"limit_reached":false}}`)
				return
			}
			reset := time.Now().Add(6 * 24 * time.Hour).Unix()
			_, _ = fmt.Fprintf(w, `{"rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"limit_window_seconds":604800,"used_percent":4,"reset_at":%d}}}`, reset)
			return
		}
		if r.URL.Path != "/backend-api/codex/responses" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-Ip") != "" ||
			r.Header.Get("X-Forwarded-Country") != "" || gjson.GetBytes(raw, "request_country").Exists() {
			t.Error("managed Chat forwarded structured location or client origin headers")
		}
		if !gjson.GetBytes(raw, "input").IsArray() || gjson.GetBytes(raw, "messages").Exists() ||
			gjson.GetBytes(raw, "reasoning.effort").Str != "low" {
			t.Error("managed Chat payload rules did not run on the translated Responses input")
		}
		content := gjson.GetBytes(raw, "input.#(role==\"user\").content")
		prompt := content.String()
		if content.IsArray() {
			prompt = content.Get("0.text").String()
			if content.Get("0.type").String() == "input_image" {
				prompt = "read diagram"
			}
		}
		observed.Store(prompt, string(raw))
		w.Header().Set("Content-Type", "text/event-stream")
		terminal := func(event, status, detail, output string) {
			_, _ = fmt.Fprintf(w, "data: {\"type\":%q,\"response\":{\"id\":\"resp-fixture\",\"created_at\":1740000000,\"model\":%q,\"status\":%q,%s\"output\":%s,%s}}\n\n", event, model, status, detail, output, usage)
		}
		switch prompt {
		case "refusal":
			_, _ = io.WriteString(w, "data: {\"type\":\"response.refusal.delta\",\"item_id\":\"m1\",\"output_index\":0,\"content_index\":0,\"delta\":\"Declined\"}\n\n")
			terminal("response.completed", "completed", "", `[{"type":"message","id":"m1","role":"assistant","content":[{"type":"refusal","refusal":"Declined"}]}]`)
		case "filtered":
			terminal("response.incomplete", "incomplete", `"incomplete_details":{"reason":"content_filter"},`, `[]`)
		case "tool":
			terminal("response.completed", "completed", "", `[{"type":"function_call","id":"fc1","call_id":"call-fixture","name":"lookup","arguments":"{}"}]`)
		case "read diagram":
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"output_index\":0,\"content_index\":0,\"delta\":\"blue square\"}\n\n")
			terminal("response.completed", "completed", "", `[{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"blue square"}]}]`)
		case "failure":
			_, _ = io.WriteString(w, "data: {\"type\":\"error\",\"code\":\"invalid_prompt\",\"message\":\"fixture upstream rejected the prompt\"}\n\n")
		case "token-revoked":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"type":"authentication_error","code":"token_revoked","message":"opaque upstream diagnostic"}}`)
		case "partial-then-revoked":
			_, _ = io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp-partial\",\"model\":\"gpt-6.1-sol\"}}\n\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"delta\":\"partial\"}\n\ndata: {\"type\":\"response.failed\",\"response\":{\"error\":{\"type\":\"authentication_error\",\"code\":\"token_revoked\",\"message\":\"opaque upstream diagnostic\"}}}\n\n")
		default:
			terminal("response.incomplete", "incomplete", `"incomplete_details":{"reason":"max_output_tokens"},`, `[{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"first "},{"type":"output_text","text":"second"}]}]`)
		}
	}))
	defer upstream.Close()
	captured := func(t *testing.T, prompt string) string {
		t.Helper()
		request, ok := observed.Load(prompt)
		if !ok {
			t.Fatalf("missing upstream request for %q", prompt)
		}
		return request.(string)
	}
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	fixture := codexChatFixtureTransport{upstream: upstreamURL}
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, "legacy-usd.ndjson")
	if !free {
		history := fmt.Sprintf(`{"time":%q,"request_id":"settled-legacy","client_id":"codex-http-client","model":%q,"input_tokens":1000000,"cache_read_tokens":0,"cache_write_tokens":0,"output_tokens":0,"price":{"input":2,"cached_input":0.1,"cache_write":2.5,"output":10,"coefficient":1},"cost_usd":2}`+"\n", time.Now().Add(-14*24*time.Hour).Format(time.RFC3339Nano), model)
		if err := os.WriteFile(legacyPath, []byte(history), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var cfg config.Config
	doc := fmt.Sprintf(`clients:
  - id: codex-http-client
    api-key: fixture-downstream
    quotas:
      codex: {weekly-credits: '1'}
  - id: codex-http-client-no-quota
    api-key: fixture-unallocated
  - id: codex-http-client-denied
    api-key: fixture-denied
    allowed-providers: [deepseek]
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: %s
      pool-id: codex-http-contract
      weekly-credits: '1'
      ledger-path: '%s'
      storage: {path: '%s'}
      reservation: '0.001'
      account-protection: {stop-used-percent: 90, state-ttl-seconds: 3600}
`, account, filepath.ToSlash(filepath.Join(dir, "credits.ndjson")), filepath.ToSlash(legacyPath))
	if err := yaml.Unmarshal([]byte(doc), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = filepath.Join(dir, "auths")
	cfg.Payload.Override = []config.PayloadRule{{
		Models: []config.PayloadModelRule{{Name: model, Protocol: "codex", FromProtocol: "openai", Exist: []string{"input"}}},
		Params: map[string]any{"reasoning.effort": "low"},
	}}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	configaccess.Register(&cfg.SDKConfig)
	manager := coreauth.NewManager(nil, nil, nil)
	manager.SetConfig(&cfg)
	manager.RegisterExecutor(executor.NewCodexExecutor(&cfg))
	manager.SetRoundTripperProvider(fixture)
	auth := &coreauth.Auth{ID: account, Provider: "codex", Status: coreauth.StatusActive, Metadata: map[string]any{
		"access_token": "fixture-upstream", "account_id": "fixture-scope",
	}, Attributes: map[string]string{"header:X-Real-IP": "192.0.2.15"}}
	if free {
		auth.Attributes["plan_type"] = "free"
	}
	if _, err := manager.Register(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(account, "codex", []*registry.ModelInfo{{ID: model, Object: "model"}})
	helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return apiNativeQuotaContract{} })
	t.Cleanup(func() {
		registry.GetGlobalRegistry().UnregisterClient(account)
		helps.InvalidateManagedUpstreamState("codex", account, "codex-http-contract")
		configaccess.Register(nil)
		helps.SetManagedQuotaPluginLookup(nil)
		if err := helps.CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", fixture)
	if err := helps.RefreshManagedUpstreamState(ctx, &cfg, "codex", auth); err != nil {
		t.Fatal(err)
	}
	server := NewServer(&cfg, manager, sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"))
	proxy := httptest.NewServer(server.Handler())
	defer proxy.Close()
	exchange := func(t *testing.T, key, body string) (int, string, http.Header) {
		t.Helper()
		r, err := http.NewRequest(http.MethodPost, proxy.URL+"/v1/chat/completions", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Forwarded-For", "192.0.2.14")
		r.Header.Set("X-Forwarded-Country", "FR")
		res, err := proxy.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(data), res.Header
	}
	sendAs := func(t *testing.T, key, body string) (int, string) {
		status, response, _ := exchange(t, key, body)
		return status, response
	}
	send := func(t *testing.T, body string) (int, string) { return sendAs(t, "fixture-downstream", body) }
	t.Run("admission_errors", func(t *testing.T) {
		for _, stream := range []bool{false, true} {
			for _, failure := range []struct {
				key, model, code string
				status           int
			}{
				{"fixture-unallocated", model, "quota_allocation_required", http.StatusForbidden},
				{"fixture-denied", model, "provider_not_allowed", http.StatusForbidden},
				{"fixture-downstream", "unregistered-codex-model-fixture", "model_not_found", http.StatusBadRequest},
			} {
				status, body := sendAs(t, failure.key, fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"blocked"}]}`, failure.model, stream))
				if status != failure.status || gjson.Get(body, "error.code").String() != failure.code {
					t.Errorf("stream=%t, %s: HTTP %d %s", stream, failure.code, status, body)
				}
			}
		}
		if _, dispatched := observed.Load("blocked"); dispatched {
			t.Fatal("rejected request reached upstream")
		}
	})
	t.Run("nonstream", func(t *testing.T) {
		status, out := send(t, `{"model":"gpt-6.1-sol","request_country":"FR","messages":[{"role":"developer","content":"Use the requested format"},{"role":"user","content":"hello"}],"max_tokens":24,"max_completion_tokens":41,"response_format":{"type":"json_schema","json_schema":{"name":"answer","strict":true,"schema":{"type":"object","properties":{},"additionalProperties":false}}}}`)
		if status != http.StatusOK {
			t.Fatalf("HTTP %d: %s", status, out)
		}
		observed := captured(t, "hello")
		if gjson.Get(observed, "max_output_tokens").Int() != 41 || gjson.Get(observed, "input.0.role").String() != "developer" ||
			gjson.Get(observed, "text.format.name").String() != "answer" || !gjson.Get(observed, "text.format.strict").Bool() {
			t.Errorf("request semantics were lost upstream: %s", observed)
		}
		if gjson.Get(out, "choices.0.message.content").String() != "first second" || gjson.Get(out, "choices.0.finish_reason").String() != "length" ||
			gjson.Get(out, "usage.completion_tokens_details.reasoning_tokens").Int() != 4 || gjson.Get(out, "usage.prompt_tokens_details.cache_write_tokens").Int() != 2 {
			t.Errorf("response semantics were lost downstream: %s", out)
		}
	})
	t.Run("image_input", func(t *testing.T) {
		const imageURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR+kAAAAASUVORK5CYII="
		for _, stream := range []bool{false, true} {
			streamOptions, detail := "", `,"detail":"high"`
			toolHistory := ""
			textPart := `{"type":"text","text":"read diagram","client_metadata":{"nested":[1]}},`
			if stream {
				streamOptions, detail = `,"stream_options":{"include_usage":true}`, ""
				toolHistory = `{"role":"assistant","tool_calls":[{"id":"read1","type":"function","function":{"name":"read","arguments":"{}"},"extensions":[{}]}]},
					{"role":"tool","tool_call_id":"read1","content":"Read diagram.png"},`
				textPart = ""
			}
			status, out := send(t, fmt.Sprintf(`{"model":%q,"stream":%t%s,"messages":[%s{
				"role":"user","client_metadata":[[{"irrelevant":true}]],"content":[%s
					{"type":"image_url","image_url":{"url":%q%s,"metadata":[{"ignored":true}]},"extensions":{"array":[{}]}}
				]}]}`, model, stream, streamOptions, toolHistory, textPart, imageURL, detail))
			if status != http.StatusOK || !strings.Contains(out, "blue square") || !strings.Contains(out, `"prompt_tokens":10`) {
				t.Fatalf("stream=%t, image request returned HTTP %d: %s", stream, status, out)
			}
			sent := gjson.Parse(captured(t, "read diagram"))
			message := sent.Get(`input.#(role=="user")`)
			content := message.Get("content")
			parts := content.Array()
			if stream {
				if len(parts) != 1 || sent.Get("input.0.type").String() != "function_call" ||
					sent.Get("input.0.extensions").Exists() || sent.Get("input.1.call_id").String() != "read1" ||
					sent.Get("input.2.role").String() != "user" {
					t.Fatalf("OpenCode tool and image sequence changed: %s", sent.Raw)
				}
			} else if len(parts) != 2 || content.Get("0.type").String() != "input_text" || content.Get("0.client_metadata").Exists() {
				t.Fatalf("text and image order changed or an unknown field reached upstream: %s", sent.Raw)
			}
			image := parts[len(parts)-1]
			if image.Get("type").String() != "input_image" || image.Get("image_url").String() != imageURL {
				t.Fatalf("image request lost its input or leaked an unknown field: %s", sent.Raw)
			}
			if stream && (image.Get("detail").Exists() || len(image.Map()) != 2) ||
				!stream && (image.Get("detail").String() != "high" || len(image.Map()) != 3) {
				t.Fatalf("stream=%t, unexpected image details or unknown fields: %s", stream, image.Raw)
			}
			if message.Get("client_metadata").Exists() {
				t.Fatalf("unknown nested fields reached the upstream: %s", sent.Raw)
			}
		}
	})
	t.Run("stream_refusal", func(t *testing.T) {
		for _, include := range []bool{false, true} {
			status, out := send(t, fmt.Sprintf(`{"model":"%s","messages":[{"role":"user","content":"refusal"}],"stream":true,"stream_options":{"include_usage":%t,"include_obfuscation":false}}`, model, include))
			if status != http.StatusOK || strings.Count(out, `"refusal":"Declined"`) != 1 || strings.Count(out, "data: [DONE]") != 1 || strings.Contains(out, `"obfuscation"`) {
				t.Fatalf("unexpected refusal stream: HTTP %d: %s", status, out)
			}
			var usageFrames int
			for _, line := range strings.Split(out, "\n") {
				chunk := gjson.Parse(strings.TrimPrefix(line, "data: "))
				if chunk.Get("usage").IsObject() {
					usageFrames++
					if !chunk.Get("choices").IsArray() || len(chunk.Get("choices").Array()) != 0 || chunk.Get("usage.total_tokens").Int() != 18 {
						t.Errorf("malformed usage chunk: %s", line)
					}
				}
			}
			if (include && usageFrames != 1) || (!include && usageFrames != 0) || !strings.HasSuffix(out, "data: [DONE]\n\n") {
				t.Errorf("wrong usage or terminal framing: %s", out)
			}
		}
	})
	t.Run("content_filter", func(t *testing.T) {
		for _, stream := range []bool{false, true} {
			status, out := send(t, fmt.Sprintf(`{"model":"%s","messages":[{"role":"user","content":"filtered"}],"stream":%t}`, model, stream))
			if status != http.StatusOK || !strings.Contains(out, `"finish_reason":"content_filter"`) || strings.Contains(out, `"error":`) || stream && !strings.Contains(out, "[DONE]") {
				t.Errorf("content_filter was not a normal terminal response: HTTP %d: %s", status, out)
			}
		}
	})
	t.Run("tool_round_trip", func(t *testing.T) {
		status, out := send(t, `{"model":"gpt-6.1-sol","messages":[{"role":"user","content":"tool"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"},"strict":false}}]}`)
		message := gjson.Get(out, "choices.0.message")
		if status != http.StatusOK || message.Get("tool_calls.0.id").String() != "call-fixture" {
			t.Fatalf("tool did not reach Chat client: HTTP %d: %s", status, out)
		}
		status, out = send(t, fmt.Sprintf(`{"model":"%s","messages":[{"role":"user","content":"tool followup"},%s,{"role":"tool","tool_call_id":"call-fixture","content":[{"type":"text","text":"found"}]}]}`, model, message.Raw))
		if status != http.StatusOK {
			t.Fatalf("tool followup returned HTTP %d: %s", status, out)
		}
		observed := captured(t, "tool followup")
		input := gjson.Get(observed, "input")
		if input.Get("1.call_id").String() != "call-fixture" || input.Get("2.call_id").String() != "call-fixture" ||
			input.Get("2.output.0.text").String() != "found" || !strings.Contains(out, "second") {
			t.Fatalf("tool roundtrip failed: HTTP %d: %s, upstream %s", status, out, observed)
		}
	})
	t.Run("unsupported_known_field", func(t *testing.T) {
		status, out := send(t, `{"model":"gpt-6.1-sol","messages":[{"role":"user","content":"unsupported"}],"n":2}`)
		if status != http.StatusBadRequest || !strings.Contains(gjson.Get(out, "error.message").String(), "n") {
			t.Errorf("unexpected validation response: HTTP %d: %s", status, out)
		}
		if _, sent := observed.Load("unsupported"); sent {
			t.Error("unsupported request reached Codex")
		}
	})
	t.Run("upstream_error", func(t *testing.T) {
		for _, stream := range []bool{false, true} {
			status, out := send(t, fmt.Sprintf(`{"model":"%s","messages":[{"role":"user","content":"failure"}],"stream":%t}`, model, stream))
			if status != http.StatusBadGateway || gjson.Get(out, "error.code").String() != "invalid_prompt" ||
				gjson.Get(out, "error.message").String() != "fixture upstream rejected the prompt" {
				t.Errorf("upstream error lost: HTTP %d: %s", status, out)
			}
		}
	})
	t.Run("upstream_oauth_rejection", func(t *testing.T) {
		for _, stream := range []bool{false, true} {
			for attempt := 0; attempt < 2; attempt++ {
				status, body := send(t, fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"token-revoked"}],"stream":%t}`, model, stream))
				if status != http.StatusServiceUnavailable || gjson.Get(body, "error.code").String() != "upstream_authentication_required" || strings.Contains(body, "opaque upstream diagnostic") {
					t.Errorf("stream=%t, attempt=%d: HTTP %d %s", stream, attempt, status, body)
				}
			}
			if _, _, err := manager.ResetQuota(ctx, auth.ID); err != nil {
				t.Fatal(err)
			}
			if err := helps.RefreshManagedUpstreamState(ctx, &cfg, "codex", auth); err != nil {
				t.Fatal(err)
			}
		}
		status, out := send(t, fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"partial-then-revoked"}],"stream":true}`, model))
		if status != http.StatusOK || !strings.Contains(out, `"content":"partial"`) || !strings.Contains(out, `"code":"upstream_authentication_required"`) || strings.Contains(out, "opaque upstream diagnostic") || strings.Contains(out, "[DONE]") {
			t.Errorf("committed SSE error lost its classification: HTTP %d %s", status, out)
		}
		if _, _, err := manager.ResetQuota(ctx, auth.ID); err != nil {
			t.Fatal(err)
		}
	})
	if !free {
		t.Run("quota_verification_rate_limit", func(t *testing.T) {
			throttleQuota.Store(true)
			helps.InvalidateManagedUpstreamState("codex", account, "codex-http-contract")
			for i, stream := range []bool{false, true} {
				wantStatus, wantCode := http.StatusTooManyRequests, "upstream_rate_limit_exceeded"
				if i > 0 {
					wantStatus, wantCode = http.StatusServiceUnavailable, "upstream_quota_verification_pending"
				}
				status, body, header := exchange(t, "fixture-downstream", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"no quota verification"}],"stream":%t}`, model, stream))
				if status != wantStatus || gjson.Get(body, "error.code").String() != wantCode || header.Get("Retry-After") == "" || strings.Contains(body, "opaque upstream diagnostic") {
					t.Errorf("stream=%t: HTTP %d %s, headers=%v", stream, status, body, header)
				}
			}
			if _, sent := observed.Load("no quota verification"); sent {
				t.Fatal("request reached generation while quota verification was blocked")
			}
		})
	}
}
