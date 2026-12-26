package api

import (
	"bufio"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreusage "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"github.com/tidwall/gjson"
)

const (
	acceptanceModel      = "gpt-6.1-sol"
	acceptancePlanToken  = "synthetic-plan-access"
	acceptanceOAuthToken = "synthetic-oauth-access"
	acceptanceChat       = "/v1/chat/completions"
	acceptanceResponses  = "/v1/responses"
	acceptanceImage      = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR+kAAAAASUVORK5CYII="
)

type acceptanceRequest struct {
	host   string
	header http.Header
	body   string
}

type acceptanceTransport struct {
	mu           sync.Mutex
	generations  []acceptanceRequest
	planIdentity http.RoundTripper
	retry        bool
	history      chan coreusage.HistoryResult
}

func (f *acceptanceTransport) RecordRequest(result coreusage.HistoryResult)   { f.history <- result }
func (*acceptanceTransport) RecordTokens(string, time.Time, coreusage.Record) {}

func (f *acceptanceTransport) RoundTripperFor(*coreauth.Auth) http.RoundTripper { return f }

func (f *acceptanceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	reply := func(status int, media, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Request: req, Header: http.Header{"Content-Type": {media}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	reset := time.Now().UTC().Add(6 * 24 * time.Hour).Unix()
	switch req.Method + " " + req.URL.String() {
	case "POST " + codexauth.PlanTokenURL, "GET " + codexauth.PlanJWKSURL:
		return f.planIdentity.RoundTrip(req)
	case "GET " + codexauth.PlanResource + "/models":
		if req.Header.Get("Authorization") != "Bearer "+acceptancePlanToken {
			return nil, fmt.Errorf("wrong synthetic Plan credential")
		}
		resp, err := reply(http.StatusOK, "application/json", fmt.Sprintf(`{"models":[{"slug":%q,"visibility":"list"}]}`, acceptanceModel))
		resp.Header.Set("X-Codex-Primary-Window-Minutes", "10080")
		resp.Header.Set("X-Codex-Primary-Used-Percent", "4")
		resp.Header.Set("X-Codex-Primary-Reset-At", fmt.Sprint(reset))
		return resp, err
	case "GET https://chatgpt.com/backend-api/wham/usage":
		return reply(http.StatusOK, "application/json", fmt.Sprintf(`{"rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"limit_window_seconds":604800,"used_percent":4,"reset_at":%d}}}`, reset))
	case "POST https://chatgpt.com/backend-api/codex/responses", "POST " + codexauth.PlanResource + "/responses":
		raw, errRead := io.ReadAll(req.Body)
		if errRead != nil {
			return nil, errRead
		}
		f.mu.Lock()
		f.generations = append(f.generations, acceptanceRequest{req.URL.Host, req.Header.Clone(), string(raw)})
		turn := len(f.generations)
		f.mu.Unlock()
		if f.retry && req.URL.Host == "chatgpt.com" {
			return nil, io.ErrUnexpectedEOF
		}
		usage := `"input_tokens":1000,"input_tokens_details":{"cached_tokens":400},"output_tokens":100,"total_tokens":1100`
		if gjson.GetBytes(raw, "instructions").String() == "fixture missing billing" {
			usage = `"input_tokens":1000`
		}
		created := fmt.Sprintf(`{"type":"response.created","response":{"id":"resp_fixture_%d","model":%q}}`, turn, acceptanceModel)
		delta := `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"fixture reply"}`
		terminal := fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_fixture_%d","model":%q,"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"fixture reply"}]}],"usage":{%s}}}`, turn, acceptanceModel, usage)
		return reply(http.StatusOK, "text/event-stream", "data: "+created+"\n\ndata: "+delta+"\n\nevent: response.completed\ndata: "+terminal+"\n\nevent: response.completed\ndata: "+terminal+"\n\n")
	default:
		return nil, fmt.Errorf("unexpected destination in controlled Codex fixture")
	}
}

func (f *acceptanceTransport) capture() []acceptanceRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]acceptanceRequest(nil), f.generations...)
}

type acceptanceRoundTrip func(*http.Request) (*http.Response, error)

func (f acceptanceRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func acceptancePlanCredential(t *testing.T, transport *acceptanceTransport, account, id string) *coreauth.Auth {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var nonce string
	transport.planIdentity = acceptanceRoundTrip(func(req *http.Request) (*http.Response, error) {
		var body any
		if req.URL.String() == codexauth.PlanJWKSURL {
			body = map[string]any{"keys": []any{map[string]string{
				"kty": "RSA", "kid": "fixture", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB",
			}}}
		} else {
			now := time.Now()
			claims, _ := json.Marshal(map[string]any{
				"iss": codexauth.PlanIssuer, "aud": "oaiapp_acceptance_fixture", "sub": account,
				"nonce": nonce, "exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
			})
			header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"fixture"}`))
			unsigned := header + "." + base64.RawURLEncoding.EncodeToString(claims)
			hash := sha256.Sum256([]byte(unsigned))
			signature, errSign := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
			if errSign != nil {
				return nil, errSign
			}
			body = map[string]any{
				"id_token":     unsigned + "." + base64.RawURLEncoding.EncodeToString(signature),
				"access_token": acceptancePlanToken, "refresh_token": "fixture-refresh",
				"token_type": "Bearer", "expires_in": 3600,
				"scope": "openid profile email offline_access resource.invoke " + codexauth.PlanDirectScope,
			}
		}
		raw, errMarshal := json.Marshal(body)
		if errMarshal != nil {
			return nil, errMarshal
		}
		return &http.Response{Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	ctx := context.Background()
	service := codexauth.NewPlanServiceWithHTTPClient(t.TempDir(), &http.Client{Transport: transport})
	authorize, state, err := service.Begin(ctx, "http://127.0.0.1:1455/auth/callback", "")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(authorize)
	if err != nil {
		t.Fatal(err)
	}
	nonce = parsed.Query().Get("nonce")
	status, err := service.Complete(ctx, url.Values{"state": {state}, "code": {"fixture-code"}, "client_id": {"oaiapp_acceptance_fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, errConfirm := service.ConfirmDeploymentEvidence(ctx, status.RegistrationID, true, "controlled acceptance fixture"); errConfirm != nil {
		t.Fatal(errConfirm)
	}
	session, err := service.Session(ctx, status.RegistrationID)
	if err != nil {
		t.Fatal(err)
	}
	return &coreauth.Auth{ID: id, Provider: "codex", Status: coreauth.StatusActive, Runtime: session, Attributes: map[string]string{
		"connection_type": codexauth.PlanConnectionType, "quota_account_id": account,
	}}
}

func acceptanceGateway(t *testing.T, official, oauth bool, rename ...string) (*httptest.Server, *acceptanceTransport, string) {
	t.Helper()
	dir := t.TempDir()
	ledger := filepath.Join(dir, "credits.ndjson")
	const account, pool = "codex-acceptance-fixture", "codex-acceptance-fixture"
	cfg := setupCodexResponsesGateway(t, account, pool, ledger, "10")
	cfg.DisableCooling = true
	cfg.RequestRetry = 1
	cfg.MaxRetryCredentials = 2
	cfg.Payload.Override = []config.PayloadRule{
		{Models: []config.PayloadModelRule{{Name: acceptanceModel, Protocol: "codex", Exist: []string{"input"}, NotExist: []string{"request_country"}, Headers: map[string]string{"X-Fixture-Rule": "observe"}}}, Params: map[string]any{"reasoning.effort": "low"}},
		{Models: []config.PayloadModelRule{{Name: acceptanceModel, Protocol: "codex", Headers: map[string]string{"X-Fixture-Rule": "moderation"}}}, Params: map[string]any{"moderation.policy.input.mode": "block"}},
		{Models: []config.PayloadModelRule{{Name: acceptanceModel, Protocol: "codex", Headers: map[string]string{"X-Fixture-Rule": "location"}}}, Params: map[string]any{"request_country": "synthetic-location"}},
		{Models: []config.PayloadModelRule{{Name: acceptanceModel, Protocol: "codex", Headers: map[string]string{"X-Fixture-Rule": "media"}}}, Params: map[string]any{"input.2.output.1.image_url": "invalid-fixture-url"}},
	}
	transport := &acceptanceTransport{retry: official && oauth}
	manager := coreauth.NewManager(nil, &coreauth.FillFirstSelector{}, nil)
	manager.SetConfig(cfg)
	manager.RegisterExecutor(executor.NewCodexExecutor(cfg))
	manager.SetRoundTripperProvider(transport)
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", transport)
	if oauth {
		credential := &coreauth.Auth{ID: "a-acceptance-oauth", Provider: "codex", Status: coreauth.StatusActive,
			Metadata:   map[string]any{"access_token": acceptanceOAuthToken, "account_id": "fixture-workspace"},
			Attributes: map[string]string{"quota_account_id": account, "header:X-Real-IP": "192.0.2.11", "header:X-Copied-Origin": "$X-Forwarded-For"},
		}
		publicID := acceptanceModel
		if len(rename) > 0 {
			credential.Prefix = "team"
			coreauth.SetOAuthModelAliasesAttribute(credential, []config.OAuthModelAlias{{Name: acceptanceModel, Alias: rename[0]}})
			publicID = config.PublicModelName(credential.Prefix, rename[0])
		}
		registerCodexResponsesFixture(t, ctx, cfg, manager, credential, publicID)
		manager.RefreshSchedulerEntry(credential.ID)
	}
	if official {
		credential := acceptancePlanCredential(t, transport, account, "z-acceptance-plan")
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, codexauth.PlanResource+"/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+acceptancePlanToken)
		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if err := helps.ObserveManagedUpstreamHeaders(cfg, "codex", credential, resp.Header, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := manager.Register(ctx, credential); err != nil {
			t.Fatal(err)
		}
		registry.GetGlobalRegistry().RegisterClient(credential.ID, "codex", []*registry.ModelInfo{{ID: acceptanceModel, Object: "model"}})
		manager.RefreshSchedulerEntry(credential.ID)
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
	}
	server := NewServer(cfg, manager, sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"))
	if len(rename) > 0 {
		transport.history = make(chan coreusage.HistoryResult, 1)
		server.handlers.SetUsageHistoryRecorder(transport)
	}
	gateway := httptest.NewServer(server.Handler())
	t.Cleanup(gateway.Close)
	return gateway, transport, ledger
}

func acceptancePost(t *testing.T, gateway *httptest.Server, path, body, rule string) (int, string, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, gateway.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fixture-downstream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Fixture-Rule", rule)
	req.Header.Set("X-Forwarded-For", "192.0.2.12")
	resp, err := gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return resp.StatusCode, media, string(raw)
}

func acceptanceLedger(t *testing.T, path string) []quotameter.AttemptSnapshot {
	t.Helper()
	if err := helps.CloseManagedQuotaLedgers(); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	var events []quotameter.AttemptSnapshot
	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		var event quotameter.AttemptSnapshot
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		if event.State != "binding" && event.State != "codex-cycle" {
			events = append(events, event)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

func TestManagedCodexCompatibilityAcceptance(t *testing.T) {
	pdf, err := os.ReadFile("../../test/fixtures/native_codex_responses/acceptance.pdf")
	if err != nil {
		t.Fatal(err)
	}
	fileData := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(pdf)
	chat := func(options string, stream bool) string {
		return fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"fixture request"}]%s}`, acceptanceModel, stream, options)
	}
	native := func(input, options string) string {
		return fmt.Sprintf(`{"model":%q,"stream":true,"store":false,"input":%s%s}`, acceptanceModel, input, options)
	}
	const user = `[{"role":"user","content":"fixture request"}]`
	const call = `{"type":"function_call","id":"fc_fixture","call_id":"call_fixture","name":"lookup","arguments":"{}"}`
	imageOutput := fmt.Sprintf(`[{"type":"input_text","text":"fixture tool results"},{"type":"input_image","image_url":%q,"detail":"high"}]`, acceptanceImage)
	toolInput := func(kind, parts string) string {
		callRecord := call
		if kind == "custom_tool_call_output" {
			callRecord = `{"type":"custom_tool_call","id":"ct_fixture","call_id":"call_fixture","name":"lookup","input":"fixture argument"}`
		}
		return fmt.Sprintf(`[{"role":"user","content":"fixture request"},%s,{"type":%q,"id":"out_fixture","call_id":"call_fixture","output":%s},{"role":"user","content":"fixture follow-up"}]`, callRecord, kind, parts)
	}
	type rejection struct{ name, path, body, rule, field string }
	rejections := []rejection{
		{"chat-json-moderation", acceptanceChat, chat(`,"moderation":{"policy":{"input":{"mode":"block"}}}`, false), "", "moderation"},
		{"chat-sse-moderation", acceptanceChat, chat(`,"moderation":{"policy":{"input":{"mode":"block"}}}`, true), "", "moderation"},
		{"native-moderation", acceptanceResponses, native(user, `,"moderation":{"policy":{"output":{"mode":"block"}}}`), "", "moderation"},
		{"native-conversation-id", acceptanceResponses, native(user, `,"conversation":{"id":"fixture-only"}`), "", "conversation.id"},
		{"native-conversation-string", acceptanceResponses, native(user, `,"conversation":"fixture-only"`), "", "conversation"},
		{"native-compaction", acceptanceResponses, native(user, `,"context_management":[{"type":"compaction","compact_threshold":1000}]`), "", "context_management"},
		{"native-image-compression", acceptanceResponses, native(user, `,"image":{"context_compression":"disabled"}`), "", "image.context_compression"},
		{"native-sse-obfuscation", acceptanceResponses, native(user, `,"stream_options":{"include_obfuscation":false}`), "", "stream_options.include_obfuscation"},
		{"native-cache-options", acceptanceResponses, native(user, `,"prompt_cache_options":{"enabled":true}`), "", "prompt_cache_options"},
		{"native-file-search", acceptanceResponses, native(user, `,"tools":[{"type":"file_search","vector_store_ids":["vs_fixture"]}]`), "", "tools[0]"},
		{"chat-rule-moderation", acceptanceChat, chat("", false), "moderation", "moderation"},
		{"native-rule-moderation", acceptanceResponses, native(user, ""), "moderation", "moderation"},
		{"native-rule-location", acceptanceResponses, native(user, ""), "location", "request_country"},
		{"chat-inline-pdf-unverified", acceptanceChat, fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":[{"type":"file","file":{"file_data":%q,"filename":"acceptance.pdf"}}]}]}`, acceptanceModel, fileData), "", "messages[0].content[0]"},
		{"native-inline-pdf-unverified", acceptanceResponses, native(fmt.Sprintf(`[{"role":"user","content":[{"type":"input_file","file_data":%q,"filename":"acceptance.pdf"}]}]`, fileData), ""), "", "input[0].content[0]"},
		{"native-tool-pdf-unverified", acceptanceResponses, native(toolInput("function_call_output", fmt.Sprintf(`[{"type":"input_file","file_data":%q,"filename":"acceptance.pdf"}]`, fileData)), ""), "", "input[2].output[0]"},
		{"native-function-image-file-id", acceptanceResponses, native(toolInput("function_call_output", `[{"type":"input_image","file_id":"file_fixture"}]`), ""), "", "input[2].output[0].file_id"},
		{"native-custom-image-bad-url", acceptanceResponses, native(toolInput("custom_tool_call_output", `[{"type":"input_image","image_url":"invalid-fixture-url"}]`), ""), "", "input[2].output[0].image_url"},
		{"native-rule-tool-media", acceptanceResponses, native(toolInput("function_call_output", imageOutput), ""), "media", "input[2].output[1].image_url"},
	}
	for _, route := range []struct {
		name, host, token string
		official          bool
	}{
		{"official-plan", "api.openai.com", acceptancePlanToken, true},
		{"monitored-oauth", "chatgpt.com", acceptanceOAuthToken, false},
	} {
		t.Run(route.name, func(t *testing.T) {
			gateway, upstream, ledger := acceptanceGateway(t, route.official, !route.official)
			cases := append([]rejection(nil), rejections...)
			if route.official {
				cases = append(cases,
					rejection{"chat-max-output", acceptanceChat, chat(`,"max_completion_tokens":220`, false), "", "max_output_tokens"},
					rejection{"chat-top-logprobs", acceptanceChat, chat(`,"logprobs":true,"top_logprobs":2`, true), "", "top_logprobs"},
					rejection{"native-max-output", acceptanceResponses, native(user, `,"max_output_tokens":220`), "", "max_output_tokens"},
					rejection{"native-top-logprobs", acceptanceResponses, native(user, `,"top_logprobs":2`), "", "top_logprobs"},
				)
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					beforeSends, beforeEvents := len(upstream.capture()), len(acceptanceLedger(t, ledger))
					status, _, body := acceptancePost(t, gateway, tc.path, tc.body, tc.rule)
					if status != http.StatusBadRequest || gjson.Get(body, "error.type").String() != "invalid_request_error" ||
						!strings.Contains(gjson.Get(body, "error.message").String(), tc.field) {
						t.Errorf("HTTP %d, expected invalid_request_error for %s (error type %q, message %.100q)", status, tc.field, gjson.Get(body, "error.type").String(), gjson.Get(body, "error.message").String())
					}
					if sends, events := len(upstream.capture())-beforeSends, len(acceptanceLedger(t, ledger))-beforeEvents; sends != 0 || events != 0 {
						t.Errorf("rejected request generated %d upstream POSTs and %d attempt records", sends, events)
					}
				})
			}
			for _, tc := range []struct {
				name, path, body, media, reply string
				pending                        bool
				outbound                       map[string]string
				absent                         []string
			}{
				{"chat-json", acceptanceChat, chat(`,"request_country":"FR","moderation":null,"future_option":[[{}]]`, false), "application/json", "fixture reply", false, map[string]string{"input.0.role": "user"}, []string{"request_country", "moderation", "future_option"}},
				{"chat-sse-image-after-tool", acceptanceChat, fmt.Sprintf(`{"model":%q,"stream":true,"stream_options":{"include_usage":true,"include_obfuscation":false},"messages":[{"role":"assistant","tool_calls":[{"id":"call_fixture","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_fixture","content":"attachment ready"},{"role":"user","content":[{"type":"text","text":"fixture image"},{"type":"image_url","image_url":{"url":%q,"detail":"high"}}]}]}`, acceptanceModel, acceptanceImage), "text/event-stream", "data: [DONE]", false, map[string]string{"input.0.type": "function_call", "input.1.call_id": "call_fixture", "input.2.content.0.type": "input_text", "input.2.content.1.type": "input_image", "input.2.content.1.image_url": acceptanceImage, "input.2.content.1.detail": "high"}, []string{"stream_options"}},
				{"native-tool-replay", acceptanceResponses, native(toolInput("function_call_output", imageOutput), `,"request_country":"FR","conversation":null,"previous_response_id":"resp_old","prompt_cache_options":{}`), "text/event-stream", "event: response.completed", false, map[string]string{"input.1.call_id": "call_fixture", "input.2.type": "function_call_output", "input.2.call_id": "call_fixture", "input.2.id": "out_fixture", "input.2.output.0.type": "input_text", "input.2.output.1.image_url": acceptanceImage, "input.3.role": "user"}, []string{"request_country", "conversation", "previous_response_id", "prompt_cache_options"}},
				{"native-custom-tool-replay", acceptanceResponses, native(toolInput("custom_tool_call_output", imageOutput), ""), "text/event-stream", "event: response.completed", false, map[string]string{"input.1.type": "custom_tool_call", "input.2.type": "custom_tool_call_output", "input.2.call_id": "call_fixture", "input.2.output.0.type": "input_text", "input.2.output.1.image_url": acceptanceImage}, nil},
				{"native-incomplete-billing", acceptanceResponses, native(user, `,"instructions":"fixture missing billing"`), "text/event-stream", "event: response.completed", true, nil, nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					beforeSends, beforeEvents := len(upstream.capture()), len(acceptanceLedger(t, ledger))
					status, media, body := acceptancePost(t, gateway, tc.path, tc.body, "observe")
					if status != http.StatusOK || media != tc.media || strings.Count(body, tc.reply) != 1 {
						t.Errorf("HTTP %d %s, expected one %q (message %.100q)", status, media, tc.reply, gjson.Get(body, "error.message").String())
					}
					if tc.name == "chat-sse-image-after-tool" && (strings.Count(body, `"prompt_tokens":1000`) != 1 || strings.Contains(body, `"obfuscation"`)) {
						t.Error("Chat stream lost its requested usage or included obfuscation")
					}
					requests := upstream.capture()[beforeSends:]
					if len(requests) != 1 {
						t.Fatalf("expected one generation POST, got %d", len(requests))
					}
					sent := requests[0]
					if sent.host != route.host || sent.header.Get("Authorization") != "Bearer "+route.token {
						t.Error("request went through the wrong synthetic credential")
					}
					for _, header := range []string{"X-Real-IP", "X-Forwarded-For", "X-Copied-Origin"} {
						if sent.header.Get(header) != "" {
							t.Errorf("origin header %s survived egress", header)
						}
					}
					tc.outbound = cloneAcceptanceFields(tc.outbound)
					tc.outbound["reasoning.effort"] = "low"
					tc.outbound["model"] = acceptanceModel
					for field, want := range tc.outbound {
						if gjson.Get(sent.body, field).String() != want {
							t.Errorf("outbound field %s changed", field)
						}
					}
					for _, field := range tc.absent {
						if gjson.Get(sent.body, field).Exists() {
							t.Errorf("unexpected outbound field %s", field)
						}
					}
					assertAcceptanceBilling(t, acceptanceLedger(t, ledger)[beforeEvents:], tc.pending)
				})
			}
		})
	}
}

func cloneAcceptanceFields(fields map[string]string) map[string]string {
	cloned := make(map[string]string, len(fields)+2)
	for field, value := range fields {
		cloned[field] = value
	}
	return cloned
}

func assertAcceptanceBilling(t *testing.T, events []quotameter.AttemptSnapshot, pending bool) {
	t.Helper()
	if len(events) == 0 {
		t.Fatal("no attempt recorded in the Credits ledger")
	}
	last := events[len(events)-1]
	var reserves, settlements int
	for _, event := range events {
		if event.AttemptID != last.AttemptID {
			t.Fatal("one generation produced multiple attempt IDs")
		}
		switch event.State {
		case "reserved":
			reserves++
		case "settled":
			settlements++
		}
	}
	if reserves != 1 || last.DispatchAt.IsZero() || last.Unit != "credits" || last.ClientID != "responses-fixture-user" || last.AccountID != "codex-acceptance-fixture" {
		t.Errorf("Credits admission: reserved=%d dispatched=%t unit=%s client=%s account=%s", reserves, !last.DispatchAt.IsZero(), last.Unit, last.ClientID, last.AccountID)
	}
	if pending {
		if settlements != 0 || last.State != "pending" || last.Charged != 0 || last.Reserved <= 0 {
			t.Errorf("incomplete usage must retain its reservation: state=%s settled=%d", last.State, settlements)
		}
		return
	}
	want, err := quotameter.ParseAmount("0.056")
	if err != nil {
		t.Fatal(err)
	}
	if settlements != 1 || last.State != "settled" || last.Charged != want || last.Reserved != 0 {
		t.Errorf("Credits settlement: state=%s transitions=%d charged=%v reserved=%v", last.State, settlements, last.Charged, last.Reserved)
	}
	usage := last.Usage
	if usage == nil || usage.Input == nil || *usage.Input != 1000 || usage.Cached == nil || *usage.Cached != 400 || usage.Output == nil || *usage.Output != 100 {
		t.Error("Credits ledger lost billed input, cached input, or output tokens")
	}
}

func TestManagedCodexCompatibilityRetryRechecksSelectedRoute(t *testing.T) {
	for _, limit := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit-limit=%t", limit), func(t *testing.T) {
			gateway, upstream, ledger := acceptanceGateway(t, true, true)
			options := ""
			if limit {
				options = `,"max_completion_tokens":220`
			}
			payload := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"fixture retry"}]%s}`, acceptanceModel, options)
			status, _, reply := acceptancePost(t, gateway, acceptanceChat, payload, "")
			requests := upstream.capture()
			if len(requests) == 0 || requests[0].host != "chatgpt.com" {
				t.Fatal("retry fixture did not start with monitored OAuth")
			}
			if limit {
				if status != http.StatusBadRequest || !strings.Contains(reply, "max_output_tokens") || len(requests) != 1 ||
					gjson.Get(requests[0].body, "max_output_tokens").Int() != 220 {
					t.Errorf("Plan retry should reject the limit sent by OAuth: status=%d generations=%d message=%.100q", status, len(requests), gjson.Get(reply, "error.message").String())
				}
			} else if status != http.StatusOK || len(requests) != 2 || requests[1].host != "api.openai.com" {
				t.Errorf("Plan retry should dispatch a valid request: status=%d generations=%d message=%.100q", status, len(requests), gjson.Get(reply, "error.message").String())
			}
			reserved := 0
			for _, event := range acceptanceLedger(t, ledger) {
				if event.State == "reserved" {
					reserved++
				}
			}
			want := 2
			if limit {
				want = 1
			}
			if reserved != want {
				t.Errorf("retry wrote %d reservation records, want %d", reserved, want)
			}
		})
	}
}

func TestManagedCodexAliasHTTP(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{acceptanceChat, `{"model":"team-writer(high)","messages":[{"role":"user","content":"fixture request"}]}`},
		{acceptanceResponses, `{"model":"team-writer(high)","stream":true,"store":false,"input":[{"role":"user","content":"fixture request"}]}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			gateway, transport, ledger := acceptanceGateway(t, false, true, "writer")
			status, _, reply := acceptancePost(t, gateway, tc.path, tc.body, "")
			if status != 200 || !strings.Contains(reply, "team-writer") || strings.Contains(reply, acceptanceModel) {
				t.Fatalf("status %d response %s", status, reply)
			}
			sent := transport.capture()
			if len(sent) != 1 || gjson.Get(sent[0].body, "model").String() != acceptanceModel || gjson.Get(sent[0].body, "reasoning.effort").String() != "high" {
				t.Fatalf("wrong request %+v", sent)
			}
			assertAcceptanceBilling(t, acceptanceLedger(t, ledger), false)
			registry.GetGlobalRegistry().RegisterClient("a-acceptance-oauth", "codex", []*registry.ModelInfo{{ID: "team-editor", MetadataModelID: acceptanceModel}})
			select {
			case result := <-transport.history:
				if result.Model != "team-writer(high)" {
					t.Fatalf("history lost the requested ID: %q", result.Model)
				}
			default:
				t.Fatal("history missing")
			}
		})
	}
}
