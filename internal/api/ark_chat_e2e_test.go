package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	configaccess "github.com/router-for-me/CLIProxyAPI/v7/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/watcher/synthesizer"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/tidwall/gjson"
)

// TestArkChatGateway drives an API-key-only Agent Plan connection through every
// modality that needs no IAM credential, then adds direct IAM AK/SK for quota refresh.
func TestArkChatGateway(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	t.Setenv("USAGE_BOARD_KEY", "chat-fixture-board")
	t.Setenv("USAGE_BOARD_TENANTS", "studio")
	const (
		localPassword = "fixture-admin"
		provider      = "openai-compatible-ark-chat"
		chatModel     = "doubao-seed-2.1-pro"
		flashModel    = "doubao-seedream-5.0-flash"
		proModel      = "doubao-seedream-5.0-pro"
		vectorModel   = "doubao-embedding-vision"
	)
	var calls, managementCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/plan/v3/chat/completions" && r.URL.Path != "/api/plan/v3/images/generations" &&
			r.URL.Path != "/api/plan/v3/embeddings/multimodal" && r.URL.Path != "/api/plan/v3/models" {
			t.Errorf("unexpected upstream route %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/api/plan/v3/models" {
			// Agent Plan inference keys usually cannot read the model catalog.
			http.Error(w, "catalog forbidden", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") != "Bearer fixture-chat-key" {
			t.Errorf("unexpected inference credential for %s", r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/plan/v3/chat/completions":
			if model := gjson.GetBytes(body, "model").String(); model != chatModel {
				t.Errorf("chat model %q was not the configured upstream ID", model)
			}
			promptTokens, completionTokens, reply := 2000, 1000, "fixture reply"
			if gjson.GetBytes(body, "messages.0.content").String() == "probe" {
				promptTokens, completionTokens, reply = 12, 5, "probe reply"
			}
			if gjson.GetBytes(body, "stream").Bool() {
				if !gjson.GetBytes(body, "stream_options.include_usage").Bool() {
					t.Error("streaming chat did not request terminal usage")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"s1\",\"choices\":[{\"delta\":{\"content\":\"fixture \"}}]}\n\n"+
					"data: {\"id\":\"s1\",\"choices\":[{\"delta\":{\"content\":\"reply\"},\"finish_reason\":\"stop\"}]}\n\n"+
					"data: {\"id\":\"s1\",\"choices\":[],\"usage\":{\"prompt_tokens\":1000,\"completion_tokens\":400,\"total_tokens\":1400}}\n\n"+
					"data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":"c1","model":%q,"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`,
				chatModel, reply, promptTokens, completionTokens, promptTokens+completionTokens)
		case "/api/plan/v3/images/generations":
			model := gjson.GetBytes(body, "model").String()
			if gjson.GetBytes(body, "response_format").String() != "url" || gjson.GetBytes(body, "n").Exists() {
				t.Errorf("image payload %s does not match the Ark contract", body)
			}
			fmt.Fprintf(w, `{"data":[{"url":"https://fixture.invalid/%s.png"}],"usage":{"generated_images":1}}`, model)
		default:
			model, dimensions := gjson.GetBytes(body, "model").String(), int(gjson.GetBytes(body, "dimensions").Int())
			if model != vectorModel || dimensions != 1024 {
				t.Errorf("plan embedding payload %s did not send the configured model and dimensions", body)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			tokens := int64(7)
			if gjson.GetBytes(body, "input.0.text").String() == "beta" {
				tokens = 11
			}
			vector := "[0.25" + strings.Repeat(",0", dimensions-1) + "]"
			fmt.Fprintf(w, `{"id":"e1","object":"list","created":42,"model":%q,"data":{"object":"embedding","embedding":%s},"usage":{"prompt_tokens":%d,"total_tokens":%d,"prompt_tokens_details":{"text_tokens":%d,"image_tokens":0}}}`,
				model, vector, tokens, tokens, tokens)
		}
	}))
	defer upstream.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	// The connection carries an inference key and allocations only: no IAM credential by value or environment.
	initial := fmt.Sprintf(`
auth-dir: %q
routing: {strategy: fill-first}
remote-management: {secret-key: fixture-admin}
clients:
  - {id: designer, api-key: fixture-designer, tenant-id: studio, allowed-providers: [%s]}
  - {id: reader, api-key: fixture-reader, tenant-id: studio, allowed-providers: [%s]}
  - {id: outsider, api-key: fixture-outsider, tenant-id: elsewhere, allowed-providers: [codex]}
tenants:
  - {id: studio, name: Studio}
  - {id: elsewhere, name: Elsewhere}
openai-compatibility:
  - name: ark-chat
    protocol: ark-agent-plan
    base-url: %q
    api-key-entries: [{api-key: fixture-chat-key}]
    models:
      - {name: %s, alias: seed, operations: [chat]}
      - {name: %s, alias: flash, operations: [image-generation]}
      - {name: %s, alias: pro, operations: [image-generation]}
      - {name: %s, alias: vector, operations: [embeddings]}
      - {name: %s, alias: joint, operations: [multimodal-embeddings]}
    ark-plan: {account-id: fixture-chat, monthly-allocations: {designer: "600"}}
`, filepath.ToSlash(filepath.Join(dir, "auths")), provider, provider, upstream.URL+"/api/plan/v3",
		chatModel, flashModel, proModel, vectorModel, vectorModel)
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	configaccess.Register(&cfg.SDKConfig)
	manager := coreauth.NewManager(nil, &coreauth.FillFirstSelector{}, nil)
	var server *Server
	registered := map[string]bool{}
	apply := func(current *config.Config) {
		t.Helper()
		manager.SetConfig(current)
		credentials, err := synthesizer.NewConfigSynthesizer().Synthesize(&synthesizer.SynthesisContext{
			Config: current, Now: time.Now(), AuthDir: current.AuthDir, IDGenerator: synthesizer.NewStableIDGenerator(),
		})
		if err != nil {
			t.Errorf("could not synthesize fixture credentials: %v", err)
			return
		}
		for _, credential := range credentials {
			idx := slices.IndexFunc(current.OpenAICompatibility, func(item config.OpenAICompatibility) bool {
				return item.ProviderKey() == credential.Provider
			})
			if idx < 0 {
				continue
			}
			entry := current.OpenAICompatibility[idx]
			manager.RegisterExecutor(executor.NewOpenAICompatExecutor(credential.Provider, current))
			var models []*registry.ModelInfo
			for _, model := range entry.Models {
				name := model.Alias
				if name == "" {
					name = model.Name
				}
				modelType := "openai"
				if model.SupportsImages() {
					modelType = registry.OpenAIImageModelType
				}
				models = append(models, &registry.ModelInfo{ID: config.PublicModelName(entry.Prefix, name), Type: modelType, Object: "model"})
			}
			registry.GetGlobalRegistry().RegisterClient(credential.ID, credential.Provider, models)
			if !registered[credential.ID] {
				id := credential.ID
				t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
				registered[id] = true
			}
			if _, err := manager.Register(context.Background(), credential); err != nil {
				t.Errorf("could not register fixture credential: %v", err)
				return
			}
		}
		manager.RefreshSchedulerAll()
	}
	server = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithLocalManagementPassword(localPassword), WithUsageHistory(filepath.Join(dir, "history.db")),
		WithConfigReloadHook(func(_ context.Context, next *config.Config) {
			server.UpdateClients(next)
			apply(next)
		}))
	t.Cleanup(func() {
		configaccess.Register(nil)
		if err := server.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	// The fixture withdraws built-in rates to exercise the admission failure without a clock.
	var chatRateMissing, imageRateMissing atomic.Bool
	bootstrapChatRate, bootstrapImageRate := server.arkRuntime.ChatRateAt, server.arkRuntime.ImageRateAt
	server.arkRuntime.ChatRateAt = func(model string, at time.Time) (arkplan.ChatRate, bool) {
		if chatRateMissing.Load() {
			return arkplan.ChatRate{}, false
		}
		return bootstrapChatRate(model, at)
	}
	server.arkRuntime.ImageRateAt = func(model string, at time.Time) (arkplan.Rate, bool) {
		if imageRateMissing.Load() {
			return arkplan.Rate{}, false
		}
		return bootstrapImageRate(model, at)
	}
	apply(cfg)

	var tier atomic.Value
	tier.Store("Large")
	quota := &http.Client{Transport: arkFixtureTransport(func(r *http.Request) (*http.Response, error) {
		managementCalls.Add(1)
		if r.Method != http.MethodPost || r.URL.Host != "ark.cn-beijing.volcengineapi.com" ||
			!strings.HasPrefix(r.Header.Get("Authorization"), "HMAC-SHA256 Credential=fixture-direct-ak/") {
			t.Error("expected a signed Ark management request that uses the saved direct access key")
			return nil, fmt.Errorf("unsigned or misrouted Ark management request")
		}
		now := time.Now().UTC()
		window := func() string {
			return fmt.Sprintf(`{"Quota":"6000","Used":"0","SubscribeTime":%d,"ResetTime":%d}`, now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli())
		}
		var body string
		switch r.URL.Query().Get("Action") {
		case "GetPersonalPlan":
			body = fmt.Sprintf(`{"Result":{"PlanType":%q,"Status":"Running","EndTime":%q}}`, tier.Load(), now.Add(48*time.Hour).Format(time.RFC3339))
		case "GetAFPUsage":
			body = fmt.Sprintf(`{"Result":{"PlanType":%q,"AFPDaily":%s,"AFPMonthly":%s}}`, tier.Load(), window(), window())
		default:
			t.Errorf("unexpected Ark management action %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	do := func(method, path, key, payload string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(payload))
		if strings.HasSuffix(path, "/refresh-quota") {
			request = request.WithContext(context.WithValue(request.Context(), "cliproxy.roundtripper", quota.Transport))
		}
		request.RemoteAddr = "127.0.0.1:12345"
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, request)
		return out
	}
	get := func(path, key string) *httptest.ResponseRecorder { return do(http.MethodGet, path, key, "") }
	post := func(path, key, payload string) *httptest.ResponseRecorder {
		return do(http.MethodPost, path, key, payload)
	}
	mgmt := "/v0/management"
	probe := mgmt + "/ark-upstreams/" + provider
	compat := mgmt + "/openai-compatibility"
	patch := func(payload string) *httptest.ResponseRecorder {
		return do(http.MethodPatch, compat, localPassword, payload)
	}
	has := func(out *httptest.ResponseRecorder, code int, want string) {
		t.Helper()
		if out.Code != code || !strings.Contains(out.Body.String(), want) {
			t.Fatalf("wanted %d and %q, got %d %s", code, want, out.Code, out.Body)
		}
	}
	chat := func(key, prompt string, stream bool) *httptest.ResponseRecorder {
		t.Helper()
		streamFlag := ""
		if stream {
			streamFlag = `,"stream":true`
		}
		return post("/v1/chat/completions", key, fmt.Sprintf(`{"model":"seed","messages":[{"role":"user","content":%q}]%s}`, prompt, streamFlag))
	}
	generate := func(key, alias string) *httptest.ResponseRecorder {
		t.Helper()
		return post("/v1/images/generations", key, fmt.Sprintf(`{"model":%q,"prompt":"fixture","n":1}`, alias))
	}
	history := func() *httptest.ResponseRecorder {
		return get(mgmt+"/usage-history/requests?provider="+provider+"&tenant=studio&unit=AFP&billing_status=settled", localPassword)
	}

	// Built-in rates and the allow policy make an API-key-only connection usable before any sync or quota read.
	status := get(probe, localPassword)
	has(status, 200, `"management_credentials_configured":false`)
	has(status, 200, `"unknown_quota":"allow"`)
	has(status, 200, `"state":"unknown"`)
	has(status, 200, `"chat_rates":{"`+vectorModel+`":{"model":"`+vectorModel+`","input_afp_per_10k":"0.5","output_afp_per_10k":"0.5","version":"bootstrap-`)
	has(status, 200, `"`+chatModel+`":{"model":"`+chatModel+`","input_afp_per_10k":"2.5","output_afp_per_10k":"2.5","version":"bootstrap-`)
	has(status, 200, `"image_rates":{"`+flashModel+`":{"version":"bootstrap-`)
	has(status, 200, `"`+proModel+`":{"version":"bootstrap-`)
	listed := get(compat, localPassword)
	has(listed, 200, `"monthly-allocations":{"designer":"600"}`)
	if strings.Contains(listed.Body.String(), "ark-management-key-saved") || strings.Contains(listed.Body.String(), "ark-access-key-preview") {
		t.Fatalf("a connection without IAM credentials reported a saved key: %s", listed.Body)
	}
	has(get("/v1/models", "fixture-designer"), 200, `"id":"seed"`)
	has(get("/v1/models", "fixture-designer"), 200, `"id":"flash"`)
	has(get("/v1/models", "fixture-designer"), 200, `"id":"vector"`)
	has(chat("fixture-outsider", "hello", false), 403, "provider_not_allowed")
	has(chat("fixture-reader", "hello", false), 403, "ark_allocation_missing")
	before := calls.Load()
	chatRateMissing.Store(true)
	has(chat("fixture-designer", "hello", false), 503, "ark_rate_unavailable")
	has(post("/v1/embeddings", "fixture-designer", `{"model":"vector","input":"alpha","dimensions":1024}`), 503, "ark_rate_unavailable")
	imageRateMissing.Store(true)
	has(generate("fixture-designer", "flash"), 503, "ark_rate_unavailable")
	chatRateMissing.Store(false)
	imageRateMissing.Store(false)
	if calls.Load() != before {
		t.Fatalf("requests without a verified rate reached upstream: %d", calls.Load()-before)
	}

	has(chat("fixture-designer", "hello", false), 200, "fixture reply")
	streamed := chat("fixture-designer", "hello", true)
	has(streamed, 200, `"content":"fixture "`)
	has(streamed, 200, `"content":"reply"`)
	has(streamed, 200, "data: [DONE]")
	has(generate("fixture-designer", "flash"), 200, "https://fixture.invalid/"+flashModel+".png")
	has(generate("fixture-designer", "pro"), 200, "https://fixture.invalid/"+proModel+".png")
	vector := post("/v1/embeddings", "fixture-designer", `{"model":"vector","input":"alpha","dimensions":1024}`)
	has(vector, 200, `"model":"vector"`)
	if gjson.Get(vector.Body.String(), "data.0.embedding.#").Int() != 1024 || gjson.Get(vector.Body.String(), "usage.total_tokens").Int() != 7 {
		t.Fatalf("plan text embedding response %s did not preserve the vector contract", vector.Body)
	}
	joint := post("/v1/embeddings/multimodal", "fixture-designer", `{"model":"joint","dimensions":1024,"input":[{"type":"text","text":"beta"}]}`)
	has(joint, 200, `"usage":{"prompt_tokens":11,"prompt_tokens_details":{"text_tokens":11,"image_tokens":0},"total_tokens":11}`)
	// Every modality settles its exact built-in coefficient in AFP through the SQLite ledger.
	settled := history()
	for charge, count := range map[string]int{"0.75": 1, "0.35": 1, "60": 1, "150": 1, "0.00035": 1, "0.00055": 1} {
		if got := strings.Count(settled.Body.String(), `"charged":"`+charge+`"`); settled.Code != 200 || got != count {
			t.Fatalf("charge %s appears %d times, want %d: %s", charge, got, count, settled.Body)
		}
	}
	// Each settled chat charge also carries the upstream token counts and outcome in the request
	// history, so a [DONE]-terminated SSE stream publishes its usage and not only its AFP settlement.
	for charge, tokens := range map[string][2]int64{"0.35": {1000, 400}, "0.75": {2000, 1000}} {
		var row gjson.Result
		gjson.Get(settled.Body.String(), "rows").ForEach(func(_, candidate gjson.Result) bool {
			for _, entry := range candidate.Get("billing").Array() {
				if entry.Get("charged").String() == charge {
					row = candidate
				}
			}
			return true
		})
		if !row.Exists() || row.Get("outcome").String() != "succeeded" ||
			row.Get("input_tokens").Int() != tokens[0] || row.Get("output_tokens").Int() != tokens[1] {
			t.Fatalf("chat charge %s did not record a succeeded outcome with input/output tokens %v: %s", charge, tokens, settled.Body)
		}
	}
	has(settled, 200, `"version":"bootstrap-`)
	has(get("/v0/usage-board/usage-history/summary?provider="+provider+"&tenant=studio&unit=AFP&billing_status=settled", "chat-fixture-board"),
		200, `"charged_by_unit":{"AFP":"211.1009"}`)
	pending := get(mgmt+"/usage-history/requests?provider="+provider+"&tenant=studio&unit=AFP&billing_status=pending", localPassword)
	// Without management credentials an unverified plan keeps local-allocation-only settlement out of the pending ledger.
	if pending.Code != 200 || strings.Contains(pending.Body.String(), "ark_plan_unverified") ||
		strings.Contains(pending.Body.String(), "ark_chat_usage_unobserved") || strings.Contains(pending.Body.String(), "ark_embedding_usage_unobserved") {
		t.Fatalf("an API-key-only attempt was held pending: %d %s", pending.Code, pending.Body)
	}

	// The management chat probe posts a minimal non-streaming completion with the saved credential.
	probeChat := `{"model":"` + chatModel + `","key_index":0,"prompt":"probe"}`
	has(post(probe+"/chat", localPassword, probeChat), 200, `"state":"available"`)
	has(post(probe+"/chat", localPassword, probeChat), 200, `"reply":"probe reply"`)
	has(post(probe+"/chat", localPassword, probeChat), 200, `"usage":{"completion_tokens":5,"prompt_tokens":12,"total_tokens":17}`)
	has(post(probe+"/chat", localPassword, `{"model":"`+chatModel+`","key_index":0,"prompt":""}`), 400, "test prompt")
	has(post(probe+"/chat", localPassword, `{"model":"glm-5.4","key_index":0,"prompt":"probe"}`), 400, "model operation is not configured")
	has(post(probe+"/embeddings", localPassword, `{"model":"`+vectorModel+`","key_index":0,"input":"alpha","dimensions":1024}`), 200, `"dimensions":1024`)
	has(post(probe+"/catalog", localPassword, `{"key_index":0}`), 200, `"state":"authentication_error"`)
	if managementCalls.Load() != 0 {
		t.Fatal("a connection without IAM credentials contacted Ark management")
	}

	// Direct IAM AK/SK are saved through the workbench patch, never echoed, and serve quota refresh for every personal tier.
	has(patch(fmt.Sprintf(`{"provider_id":%q,"value":{"ark-plan":{"access-key":"only-ak"}}}`, provider)), 400, "require both access-key and secret-key")
	has(patch(fmt.Sprintf(`{"provider_id":%q,"value":{"ark-plan":{"access-key":"fixture-direct-ak","secret-key":"fixture-direct-sk"}}}`, provider)), 200, "ok")
	// An unchanged allocation save synchronously applies the complete current configuration to the data plane.
	applyNow := func() {
		has(do(http.MethodPatch, probe+"/allocations/designer", localPassword, `{"expected_allocation":"600","allocation":"600"}`), 200, `"allocation":"600"`)
	}
	applyNow()
	masked := get(compat, localPassword)
	has(masked, 200, `"ark-management-key-saved":true`)
	has(masked, 200, `"ark-access-key-preview":"****t-ak"`)
	has(masked, 200, `"monthly-allocations":{"designer":"600"}`)
	if strings.Contains(masked.Body.String(), "fixture-direct-sk") || strings.Contains(masked.Body.String(), "fixture-direct-ak") ||
		strings.Contains(masked.Body.String(), "secret-key") {
		t.Fatalf("management GET disclosed IAM credentials: %s", masked.Body)
	}
	has(get(probe, localPassword), 200, `"management_credentials_configured":true`)
	has(get(probe, localPassword), 200, `"unknown_quota":"deny"`)
	for _, personal := range []string{"Small", "Medium", "Large", "Max"} {
		tier.Store(personal)
		latest := post(probe+"/refresh-quota", localPassword, `{}`)
		has(latest, 200, `"refresh":{"state":"succeeded"`)
		has(latest, 200, `"state":"fresh"`)
		has(latest, 200, `"tier":"`+personal+`"`)
		has(latest, 200, `"unknown_quota":"deny"`)
		has(chat("fixture-designer", "hello", false), 200, "fixture reply")
	}
	if managementCalls.Load() != 8 {
		t.Fatalf("expected two signed management reads per tier, got %d", managementCalls.Load())
	}
	tier.Store("Enterprise")
	has(post(probe+"/refresh-quota", localPassword, `{}`), 200, `"state":"inactive"`)
	has(chat("fixture-designer", "hello", false), 503, "ark_plan_inactive")

	// Clearing the pair returns the connection to local-allocation-only mode.
	has(patch(fmt.Sprintf(`{"provider_id":%q,"value":{"ark-plan":{"clear-management-keys":true}}}`, provider)), 200, "ok")
	applyNow()
	if strings.Contains(get(compat, localPassword).Body.String(), "ark-management-key-saved") {
		t.Fatal("a cleared connection still reports saved IAM credentials")
	}
	status = get(probe, localPassword)
	has(status, 200, `"management_credentials_configured":false`)
	has(status, 200, `"unknown_quota":"allow"`)
	has(status, 200, `"allocations":{"designer":"600"}`)
	managementCalls.Store(0)
	has(post(probe+"/refresh-quota", localPassword, `{}`), 200, `"refresh":{"state":"failed"`)
	if managementCalls.Load() != 0 {
		t.Fatal("a refresh without IAM credentials reached Ark management")
	}
	has(chat("fixture-designer", "hello", false), 200, "fixture reply")
}
