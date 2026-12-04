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
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	configaccess "github.com/router-for-me/CLIProxyAPI/v7/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
)

const fixtureSearchItem = `{"type":"web_search_call","id":"ws_fixture","status":"completed","action":{"type":"search","query":"Weather in Paris","sources":[{"type":"url","url":"https://example.test/weather"}]}}`

type codexLocationPayloadRule struct {
	mockModelListInterceptorHost
}

func (codexLocationPayloadRule) InterceptRequestAfterAuth(_ context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	doc := ojson.NewDoc(req.Body)
	_ = doc.Set("request_country", "rule-country")
	req.Headers.Set("X-Forwarded-For", "192.0.2.28")
	req.Headers.Set("X-Codex-Turn-Metadata", `{"turn_id":"rule-turn","nested":[{"request_country":"rule-country","city":"rule-city","sequence":9007199254740993}]}`)
	req.Headers.Set("X-Client-Request-Id", "fixture-request")
	return pluginapi.RequestInterceptResponse{Body: doc.Bytes(), Headers: req.Headers}
}

func TestManagedCodexResponsesHTTPContract(t *testing.T) {
	const model, account, pool = "gpt-6.2-sol", "responses-fixture-workspace", "responses-fixture"
	var sends atomic.Int32
	var retryBody atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-upstream" || r.Header.Get("ChatGPT-Account-ID") != "fixture-scope" {
			t.Error("wrong OAuth workspace or token on upstream request")
		}
		if r.Method == http.MethodGet && r.URL.Path == "/backend-api/wham/usage" {
			_, _ = fmt.Fprintf(w, `{"rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"limit_window_seconds":604800,"used_percent":4,"reset_at":%d}}}`, time.Now().AddDate(0, 0, 6).Unix())
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/backend-api/codex/responses" {
			t.Errorf("unexpected upstream method/path %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		n := sends.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("X-Custom-Fixture") != "fixture-request" || r.Header.Get("X-Copied-Origin") != "" ||
			r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-Ip") != "" || r.Header.Get("Cf-Ipcountry") != "" {
			t.Errorf("unsafe or missing merged headers: %v", r.Header)
		}
		for _, key := range []string{"X-Codex-Turn-Metadata", "X-Copied-Metadata"} {
			meta := ojson.Parse(r.Header.Get(key))
			if meta.Get("turn_id").String() != "rule-turn" || meta.Get("nested.0.sequence").Raw != "9007199254740993" ||
				meta.Get("nested.0.city").Exists() || meta.Get("nested.0.request_country").Exists() {
				t.Errorf("%s did not preserve clean metadata: %s", key, meta.Raw)
			}
		}
		body := ojson.ParseBytes(raw)
		for _, path := range []string{"request_country", "unknown", "prompt_cache_options"} {
			if body.Get(path).Exists() {
				t.Errorf("forwarded %s on attempt %d", path, n)
			}
		}
		for _, path := range []string{"tools.1.user_location", "input.1.tools.1.user_location"} {
			if body.Get(path).Raw != `{"type":"approximate"}` {
				t.Errorf("wrong location shape at %s on attempt %d: %s", path, n, body.Get(path).Raw)
			}
		}
		if body.Get("model").String() != model || body.Get("instructions").String() != "fixture payload rule applied" ||
			body.Get("reasoning.effort").String() != "low" || body.Get("reasoning.summary").Exists() ||
			body.Get("tools.0.name").String() != "lookup" ||
			body.Get("tools.0.parameters.properties.city.type").String() != "string" || body.Get("tools.1.type").String() != "web_search" ||
			body.Get("tools.2.format.type").String() != "text" || body.Get("input.1.tools.0.tools.0.name").String() != "nested" ||
			body.Get("input.0.content").String() != "Use the tool in Paris." || body.Get("input.2.role").String() != "developer" {
			t.Errorf("lost native payload on attempt %d: %s", n, raw)
		}
		if n >= 2 && (body.Get("input.3.call_id").String() != "call_fixture" ||
			body.Get("input.3.arguments").String() != `{"city":"Paris"}` || body.Get("input.4.output").String() != "tool executed") {
			t.Errorf("lost tool execution on attempt %d: %s", n, raw)
		}
		if n >= 3 && (body.Get("input.5.id").String() != "ws_fixture" ||
			body.Get("input.5.action.query").String() != "Weather in Paris" || body.Get("input.5.action.sources.0.url").String() != "https://example.test/weather" ||
			body.Get("input.5.action.user_location").Exists() || body.Get("input.6.content").String() != "Use the result.") {
			t.Errorf("lost search replay on attempt %d: %s", n, raw)
		}
		if n == 3 {
			retryBody.Store(string(raw))
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		if n == 4 && string(raw) != retryBody.Load() {
			t.Errorf("retried request changed: %s", raw)
		}
		item, input, cached, output := `{"type":"function_call","id":"fc_fixture","status":"completed","call_id":"call_fixture","name":"lookup","arguments":"{\"city\":\"Paris\"}"}`, 1000, 100, 20
		switch n {
		case 2:
			item, input, cached, output = fixtureSearchItem, 1200, 200, 30
		case 4:
			item, input, cached, output = `{"type":"message","id":"msg_fixture","role":"assistant","status":"completed","content":[{"type":"output_text","text":"fixture done","annotations":[]}]}`, 1500, 500, 40
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":%s}\n\n", item)
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_fixture_%d\",\"model\":%q,\"status\":\"completed\",\"output\":[%s],\"usage\":{\"input_tokens\":%d,\"output_tokens\":%d,\"total_tokens\":%d,\"input_tokens_details\":{\"cached_tokens\":%d}}}}\n\n", n, model, item, input, output, input+output, cached)
	}))
	t.Cleanup(upstream.Close)
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	fixture := codexChatFixtureTransport{upstream: upstreamURL}
	dir := t.TempDir()
	ledger := filepath.Join(dir, "credits.ndjson")
	cfg := setupCodexResponsesGateway(t, account, pool, ledger, "1")
	cfg.RequestRetry = 1
	cfg.DisableCooling = true
	cfg.Payload.Override = []config.PayloadRule{
		{
			Models: []config.PayloadModelRule{{
				Name: model, Protocol: "codex", NotExist: []string{"request_country", "tools.1.user_location.city"},
			}},
			Params: map[string]any{"instructions": "fixture payload rule applied", "reasoning.effort": "low"},
		},
		{
			Models: []config.PayloadModelRule{{Name: model, Protocol: "codex", Headers: map[string]string{"X-Inject-Fixture": "location"}}},
			Params: map[string]any{"tools.1.user_location.city": "rule-city"},
		},
		{
			Models: []config.PayloadModelRule{{Name: model, Protocol: "codex", Headers: map[string]string{"X-Inject-Fixture": "country"}}},
			Params: map[string]any{"request_country": "config-country"},
		},
		{
			Models: []config.PayloadModelRule{{Name: model, Protocol: "codex", Headers: map[string]string{"X-Inject-Fixture": "choice"}}},
			Params: map[string]any{"tool_choice": true},
		},
	}
	cfg.Payload.Filter = []config.PayloadFilterRule{{
		Models: []config.PayloadModelRule{{Name: model, Protocol: "codex"}},
		Params: []string{"reasoning.summary"},
	}, {
		Models: []config.PayloadModelRule{{Name: model, Protocol: "codex", Headers: map[string]string{"X-Inject-Fixture": "omit-location"}}},
		Params: []string{"tools.1.user_location"},
	}}
	manager := coreauth.NewManager(nil, nil, nil)
	manager.SetConfig(cfg)
	manager.RegisterExecutor(executor.NewCodexExecutor(cfg))
	manager.SetRoundTripperProvider(fixture)
	credential := &coreauth.Auth{
		ID: account, Provider: "codex", Status: coreauth.StatusActive,
		Metadata: map[string]any{"access_token": "fixture-upstream", "account_id": "fixture-scope"},
		Attributes: map[string]string{
			"header:CF-IPCountry":      "override-country",
			"header:X-Real-IP":         "192.0.2.29",
			"header:X-Copied-Origin":   "$X-Forwarded-For",
			"header:X-Copied-Metadata": "$X-Codex-Turn-Metadata",
			"header:X-Custom-Fixture":  "$X-Client-Request-Id",
		},
	}
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", fixture)
	registerCodexResponsesFixture(t, ctx, cfg, manager, credential, model)
	server := NewServer(cfg, manager, sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"))
	server.handlers.SetPluginHost(&codexLocationPayloadRule{})
	gateway := httptest.NewServer(server.Handler())
	t.Cleanup(gateway.Close)
	send := func(payload, key string) (int, string) {
		t.Helper()
		return postCodexResponsesFixture(t, gateway, payload, key)
	}
	build := func(history string) string {
		return fmt.Sprintf(`{"model":%q,"stream":true,"store":false,"request_country":"client-country","unknown":{"anything":true},"prompt_cache_options":{},"reasoning":{"effort":"medium","summary":"auto"},"input":[{"role":"user","content":"Use the tool in Paris."},{"type":"additional_tools","id":"at_fixture","tools":[{"type":"namespace","name":"ns","tools":[{"type":"function","name":"nested","parameters":{}}]},{"type":"web_search","user_location":{"country":"GB","timezone":"Europe/London"}}]},{"role":"developer","content":"Use results."}%s],"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"city":{"type":"string"}}}},{"type":"web_search","user_location":{"city":"London","region":"London"}},{"type":"custom","name":"format","format":{"type":"text"}}]}`, model, history)
	}
	valid := build("")
	if status, out := send(valid, "fixture-unallocated"); status != http.StatusForbidden || ojson.Get(out, "error.code").String() != "quota_allocation_required" {
		t.Fatalf("unallocated native request: HTTP %d %s", status, out)
	}
	for mode, path := range map[string]string{"country": "request_country", "location": "tools[1].user_location", "omit-location": "tools[1].user_location", "choice": "tool_choice"} {
		extra := http.Header{"X-Inject-Fixture": {mode}}
		status, out := postCodexResponsesFixture(t, gateway, valid, "fixture-downstream", extra)
		if status != http.StatusBadRequest || !strings.Contains(out, path) {
			t.Errorf("configured invalid %s: HTTP %d %s", mode, status, out)
		}
	}
	for _, bad := range []struct{ item, path string }{
		{`{"type":"additional_tools","tools":{}}`, "input[3].tools"},
		{`{"type":"additional_tools","tools":[{"type":"namespace","name":"ns","tools":[null]}]}`, "input[3].tools[0].tools[0]"},
		{`{"type":"web_search_call","id":"ws","status":"completed","action":[]}`, "input[3].action"},
		{`{"type":"additional_tools","tools":[{"type":"web_search","user_location":"Paris"}]}`, "input[3].tools[0].user_location"},
		{`{"type":"tool_search_output","tools":[{"type":"web_search"}]}`, "input[3].type"},
		{`{"type":"configuration_update","reasoning":{"effort":"low"}}`, "input[3].type"},
	} {
		if status, out := send(build(","+bad.item), "fixture-downstream"); status != http.StatusBadRequest || !strings.Contains(out, bad.path) {
			t.Errorf("expected bad request for %s: HTTP %d %s", bad.path, status, out)
		}
	}
	if sends.Load() != 0 {
		t.Fatal("rejected native requests dispatched upstream")
	}
	status, out := send(valid, "fixture-downstream")
	if status != http.StatusOK || !strings.Contains(out, `"name":"lookup"`) || !strings.Contains(out, `"total_tokens":1020`) {
		t.Fatalf("function response: HTTP %d %s", status, out)
	}
	history := `,{"type":"function_call","id":"fc_fixture","call_id":"call_fixture","name":"lookup","arguments":"{\"city\":\"Paris\"}"},{"type":"function_call_output","call_id":"call_fixture","output":"tool executed"}`
	status, out = send(build(history), "fixture-downstream")
	if status != http.StatusOK || !strings.Contains(out, fixtureSearchItem) || !strings.Contains(out, `"total_tokens":1230`) {
		t.Fatalf("search response: HTTP %d %s", status, out)
	}
	search := ojson.NewDocString(fixtureSearchItem)
	if err := search.Set("action.user_location", map[string]string{"city": "hidden"}); err != nil {
		t.Fatal(err)
	}
	status, out = send(build(history+","+search.String()+`,{"role":"user","content":"Use the result."}`), "fixture-downstream")
	if status != http.StatusOK || !strings.Contains(out, "fixture done") || !strings.Contains(out, `"total_tokens":1540`) || sends.Load() != 4 {
		t.Fatalf("search continuation: sends=%d HTTP %d %s", sends.Load(), status, out)
	}
	if err := helps.CloseManagedQuotaLedgers(); err != nil {
		t.Fatal(err)
	}
	journal, err := quotameter.Open(ledger)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = journal.Close() }()
	want := map[int64]string{1000: "0.05025", 1200: "0.058", 1500: "0.06125"}
	executions := map[string]struct{}{}
	pending := 0
	for _, attempt := range journal.Snapshots() {
		if attempt.State == "binding" || attempt.State == "codex-cycle" {
			continue
		}
		if attempt.State == "pending" && attempt.Usage == nil && attempt.Charged == 0 {
			pending++
			continue
		}
		if attempt.State != "settled" || attempt.ClientID != "responses-fixture-user" || attempt.AccountID != account ||
			attempt.Provider != "codex" || attempt.PoolID != pool || attempt.Unit != "credits" ||
			attempt.Usage == nil || attempt.Usage.Input == nil || attempt.Reserved != 0 {
			t.Fatalf("unexpected native quota attempt: %+v", attempt)
		}
		input := *attempt.Usage.Input
		charge, exists := want[input]
		expected, _ := quotameter.ParseAmount(charge)
		if !exists || expected != attempt.Charged {
			t.Errorf("input %d, charged %v, expected %s", input, attempt.Charged, charge)
		}
		delete(want, input)
		executions[attempt.ExecutionID] = struct{}{}
	}
	if len(want) != 0 || len(executions) != 3 || pending != 1 {
		t.Fatalf("wrong settled attempts or retry attribution: missing=%v executions=%d pending=%d", want, len(executions), pending)
	}
}

func setupCodexResponsesGateway(t *testing.T, account, pool, ledger, budget string) *config.Config {
	t.Helper()
	var cfg config.Config
	doc := fmt.Sprintf(`clients:
  - id: responses-fixture-user
    api-key: fixture-downstream
    quotas:
      codex: {weekly-credits: %q}
  - id: responses-fixture-unallocated
    api-key: fixture-unallocated
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: %s
      pool-id: %s
      weekly-credits: %q
      ledger-path: '%s'
      reservation: '0.001'
      account-protection: {stop-used-percent: 90, state-ttl-seconds: 3600}
`, budget, account, pool, budget, filepath.ToSlash(ledger))
	if err := yaml.Unmarshal([]byte(doc), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = filepath.Join(filepath.Dir(ledger), "auths")
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	configaccess.Register(&cfg.SDKConfig)
	helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return apiNativeQuotaContract{} })
	t.Cleanup(func() {
		helps.InvalidateManagedUpstreamState("codex", account, pool)
		configaccess.Register(nil)
		helps.SetManagedQuotaPluginLookup(nil)
		if err := helps.CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	return &cfg
}

func registerCodexResponsesFixture(t *testing.T, ctx context.Context, cfg *config.Config, manager *coreauth.Manager, credential *coreauth.Auth, model string) {
	t.Helper()
	if _, err := manager.Register(ctx, credential); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(credential.ID, "codex", []*registry.ModelInfo{{ID: model, Object: "model"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
	if err := helps.RefreshManagedUpstreamState(ctx, cfg, "codex", credential); err != nil {
		t.Fatal(err)
	}
}

func postCodexResponsesFixture(t *testing.T, gateway *httptest.Server, payload, key string, extra ...http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, gateway.URL+"/v1/responses", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Forwarded", "for=192.0.2.27")
	for _, headers := range extra {
		for key, values := range headers {
			req.Header[key] = values
		}
	}
	res, err := gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(out)
}

func TestManagedCodexResponsesBusinessProbe(t *testing.T) {
	path := os.Getenv("CPA_CODEX_RESPONSES_PROBE_AUTH")
	if path == "" {
		t.Skip("requires an isolated Codex Business access-only credential copy")
	}
	const account, pool, model = "responses-business-probe", "responses-business-probe", "gpt-6.2-sol"
	const alias = "business-" + model
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("read isolated probe credential")
	}
	var secrets struct {
		Access  string `json:"access_token"`
		Account string `json:"account_id"`
		Refresh string `json:"refresh_token"`
	}
	if json.Unmarshal(raw, &secrets) != nil || secrets.Access == "" || secrets.Account == "" || secrets.Refresh != "" {
		t.Fatal("expected an access-only credential with a Business workspace ID")
	}
	logger := log.StandardLogger()
	output := logger.Out
	logger.SetOutput(io.Discard)
	t.Cleanup(func() { logger.SetOutput(output) })
	dir := t.TempDir()
	cfg := setupCodexResponsesGateway(t, account, pool, filepath.Join(dir, "credits.ndjson"), "1")
	manager := coreauth.NewManager(nil, nil, nil)
	manager.SetConfig(cfg)
	manager.RegisterExecutor(executor.NewCodexExecutor(cfg))
	credential := &coreauth.Auth{
		ID: account, Provider: "codex", Status: coreauth.StatusActive, Prefix: "business",
		Attributes: map[string]string{"plan_type": "business"},
		Metadata:   map[string]any{"access_token": secrets.Access, "account_id": secrets.Account},
	}
	if _, err := manager.Register(context.Background(), credential); err != nil {
		t.Fatal("register isolated Business credential")
	}
	registry.GetGlobalRegistry().RegisterClient(account, "codex", []*registry.ModelInfo{{ID: alias, Object: "model"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(account) })
	t.Logf("upstream POST https://chatgpt.com/backend-api/codex/responses, downstream model %s, upstream model %s", alias, model)
	if err := helps.RefreshManagedUpstreamState(context.Background(), cfg, "codex", credential); err != nil {
		t.Logf("upstream GET /backend-api/wham/usage blocked generation (HTTP %d)", probeStatus(err))
		t.FailNow()
	}
	t.Log("upstream GET /backend-api/wham/usage accepted")
	server := NewServer(cfg, manager, sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"))
	gateway := httptest.NewServer(server.Handler())
	t.Cleanup(gateway.Close)
	probe := func(label, tools, input, choice string, lite bool) ojson.Result {
		t.Helper()
		payload := fmt.Sprintf(`{"model":%q,"instructions":"Follow the user instructions and reply briefly.","store":false,"stream":true,"input":%s}`, alias, input)
		if !lite {
			payload = strings.TrimSuffix(payload, "}") + fmt.Sprintf(`,"tools":%s,"tool_choice":%s}`, tools, choice)
		} else {
			payload = fmt.Sprintf(`{"model":%q,"store":false,"stream":true,"input":%s,"reasoning":{"context":"all_turns"},"tool_choice":"auto","parallel_tool_calls":false}`, alias, input)
		}
		req, err := http.NewRequest(http.MethodPost, gateway.URL+"/v1/responses", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer fixture-downstream")
		req.Header.Set("Content-Type", "application/json")
		if lite {
			req.Header.Set("X-OpenAI-Internal-Codex-Responses-Lite", "true")
		}
		resp, err := gateway.Client().Do(req)
		if err != nil {
			t.Fatalf("%s: gateway request failed", label)
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("%s: gateway response read failed", label)
		}
		var result ojson.Result
		for _, line := range strings.Split(string(data), "\n") {
			value, ok := strings.CutPrefix(line, "data: ")
			if ok {
				event := ojson.Parse(value)
				if event.Get("type").String() == "response.completed" {
					result = event.Get("response")
				}
			}
		}
		var items []string
		for _, item := range result.Get("output").Array() {
			items = append(items, item.Get("type").String())
		}
		t.Logf("%s: HTTP %d, completed=%t, output=%v, tokens=%d", label, resp.StatusCode, result.Exists(), items, result.Get("usage.total_tokens").Int())
		if !result.Exists() {
			for _, field := range []string{"error.code", "error.type", "error.param"} {
				if value := ojson.GetBytes(data, field).String(); value != "" && len(value) < 100 && strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.[]-") == "" {
					t.Logf("%s: %s=%s", label, field, value)
				}
			}
			t.Error("capability probe did not complete")
		}
		return result
	}
	probe("Responses Lite additional_tools namespace", "", `[{"type":"additional_tools","id":"at_fixture","role":"developer","tools":[{"type":"namespace","name":"fixture","description":"","tools":[{"type":"function","name":"fixture_lookup","parameters":{"type":"object","properties":{},"additionalProperties":false},"strict":true}]}]},{"role":"user","content":"Reply with OK."}]`, "", true)
	const function = `[{"type":"function","name":"fixture_lookup","description":"Returns a fixture fact","parameters":{"type":"object","properties":{},"additionalProperties":false},"strict":true}]`
	const first = `{"role":"user","content":"Call fixture_lookup exactly once."}`
	toolResult := probe("first-turn function", function, "["+first+"]", `{"type":"function","name":"fixture_lookup"}`, false)
	var call ojson.Result
	for _, item := range toolResult.Get("output").Array() {
		if item.Get("type").String() == "function_call" {
			call = item
			break
		}
	}
	base := first
	if call.Exists() {
		base += "," + call.Raw + fmt.Sprintf(`,{"type":"function_call_output","call_id":%q,"output":"The tool ran."}`, call.Get("call_id").String())
	} else {
		t.Error("Business upstream produced no function call")
	}
	const search = `[{"type":"web_search","user_location":{"type":"approximate","city":"Paris","country":"FR"}}]`
	history := base + `,{"role":"user","content":"Use web search to find the public home page for the Go programming language."}`
	searchResult := probe("web search with type-only location", search, "["+history+"]", `{"type":"web_search"}`, false)
	var searchCall ojson.Result
	for _, item := range searchResult.Get("output").Array() {
		if item.Get("type").String() == "web_search_call" {
			searchCall = item
			break
		}
	}
	if searchCall.Exists() {
		probe("web search continuation", search, "["+history+","+searchCall.Raw+`,{"role":"user","content":"State its name only."}]`, `"auto"`, false)
	} else {
		t.Error("Business upstream produced no search record to resume")
	}
}

func probeStatus(err error) int {
	type statusCoder interface{ StatusCode() int }
	if status, ok := err.(statusCoder); ok {
		return status.StatusCode()
	}
	return 0
}
