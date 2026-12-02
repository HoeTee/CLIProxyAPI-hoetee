package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

type arkFixtureTransport func(*http.Request) (*http.Response, error)

func (f arkFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestArkSeedreamGateway(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	t.Setenv("USAGE_BOARD_KEY", "fixture-board")
	t.Setenv("USAGE_BOARD_TENANTS", "studio,elsewhere")
	t.Setenv("ARK_FIXTURE_AK", "fixture-ak")
	t.Setenv("ARK_FIXTURE_SK", "fixture-sk")
	const localPassword = "fixture-admin"
	const provider = "openai-compatible-ark-fixture"
	const publicModel = "design-seedream"

	var calls, catalogs atomic.Int32
	var failNext atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/plan/v3/models":
			catalogs.Add(1)
			http.Error(w, "catalog forbidden", http.StatusUnauthorized)
		case "/api/plan/v3/images/generations":
			calls.Add(1)
			body, _ := io.ReadAll(r.Body)
			if !gjson.ValidBytes(body) || gjson.GetBytes(body, "model").String() != arkplan.Model ||
				gjson.GetBytes(body, "response_format").String() != "url" || gjson.GetBytes(body, "sequential_image_generation").String() != "disabled" ||
				gjson.GetBytes(body, "n").Exists() || gjson.GetBytes(body, "stream").Exists() {
				t.Errorf("invalid upstream payload %s", body)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			switch r.Header.Get("Authorization") {
			case "Bearer fixture-key-1", "Bearer fixture-key-2":
			default:
				t.Error("Ark did not use its configured credential")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if failNext.Swap(false) {
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, `{"error":{"message":"fixture retry"}}`)
				return
			}
			switch gjson.GetBytes(body, "prompt").String() {
			case "invalid":
				fmt.Fprint(w, `{"data":[{"url":"invalid"}]}`)
			case "zero":
				fmt.Fprint(w, `{"data":[],"usage":{"generated_images":0}}`)
			default:
				fmt.Fprint(w, `{"data":[{"url":"https://fixture.invalid/generated.png"}],"usage":{"generated_images":1,"output_tokens":7}}`)
			}
		default:
			t.Errorf("unexpected upstream route %s", r.URL.Path)
			calls.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	initial := fmt.Sprintf(`
auth-dir: %q
routing: {strategy: fill-first}
remote-management: {secret-key: fixture-admin}
clients:
  - {id: designer, api-key: fixture-designer, tenant-id: studio, allowed-providers: [%s]}
  - {id: outsider, api-key: fixture-outsider, tenant-id: elsewhere, allowed-providers: [codex]}
  - {id: race, api-key: fixture-race, tenant-id: studio, allowed-providers: [%s]}
tenants:
  - {id: studio, name: Studio}
  - {id: elsewhere, name: Elsewhere}
`, filepath.ToSlash(filepath.Join(dir, "auths")), provider, provider)
	// The provider must exist before config validates its allowed-providers references.
	entry := fmt.Sprintf(`{"name":"ark-fixture","protocol":"ark-agent-plan","prefix":"design","base-url":%q,
	  "api-key-entries":[{"api-key":"fixture-key-1"},{"api-key":"fixture-key-2"}],
	  "models":[{"name":%q,"alias":"seedream","operations":["image-generation"]}],
	  "ark-plan":{"account-id":"fixture-large","access-key-env":"ARK_FIXTURE_AK","secret-key-env":"ARK_FIXTURE_SK","unknown-quota":"allow",
	    "monthly-allocations":{"designer":"600","race":"60"}}}`, upstream.URL+"/api/plan/v3", arkplan.Model)
	initial += "\nopenai-compatibility:\n  - " + strings.ReplaceAll(entry, "\n", "") + "\n"
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	configaccess.Register(&cfg.SDKConfig)
	manager := coreauth.NewManager(nil, &coreauth.FillFirstSelector{}, nil)
	server := NewServer(cfg, manager, sdkaccess.NewManager(), path, WithLocalManagementPassword(localPassword), WithUsageHistory(filepath.Join(dir, "history.db")))
	t.Cleanup(func() {
		configaccess.Register(nil)
		if err := server.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	entryConfig := cfg.OpenAICompatibility[0]
	credentials, err := synthesizer.NewConfigSynthesizer().Synthesize(&synthesizer.SynthesisContext{
		Config: cfg, Now: time.Now(), AuthDir: cfg.AuthDir, IDGenerator: synthesizer.NewStableIDGenerator(),
	})
	if err != nil || len(credentials) != 2 {
		t.Fatalf("credentials=%d err=%v", len(credentials), err)
	}
	manager.SetConfig(cfg)
	manager.RegisterExecutor(executor.NewOpenAICompatExecutor(provider, cfg))
	for _, credential := range credentials {
		registry.GetGlobalRegistry().RegisterClient(credential.ID, credential.Provider, []*registry.ModelInfo{{ID: publicModel, Type: registry.OpenAIImageModelType, Object: "model"}})
		id := credential.ID
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
		if _, err := manager.Register(context.Background(), credential); err != nil {
			t.Fatal(err)
		}
	}
	manager.RefreshSchedulerAll()
	do := func(method, path, key, payload string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(payload))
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
	has := func(out *httptest.ResponseRecorder, code int, want string) {
		t.Helper()
		if out.Code != code || !strings.Contains(out.Body.String(), want) {
			t.Fatalf("wanted %d and %q, got %d %s", code, want, out.Code, out.Body)
		}
	}
	mgmt := "/v0/management"
	probe := mgmt + "/ark-upstreams/" + provider
	patch := fmt.Sprintf(`{"name":"ark-fixture","value":%s}`, entry)
	has(do(http.MethodPatch, mgmt+"/openai-compatibility", localPassword, patch), 200, "ok")
	has(get(mgmt+"/openai-compatibility", localPassword), 200, `"operations":["image-generation"]`)
	has(get(mgmt+"/provider-overview", localPassword), 200, `"unit":"AFP"`)
	has(post(probe+"/catalog", localPassword, `{"key_index":1}`), 200, `"status":401`)
	has(post(probe+"/image-generation", localPassword, fmt.Sprintf(`{"model":%q,"prompt":"probe","key_index":1}`, arkplan.Model)), 200, `"status":200`)
	if catalogs.Load() != 1 || calls.Load() != 1 {
		t.Fatalf("probe counts: catalog=%d images=%d", catalogs.Load(), calls.Load())
	}
	generate := func(key, prompt string) *httptest.ResponseRecorder {
		return post("/v1/images/generations", key, fmt.Sprintf(`{"model":%q,"prompt":%q,"n":1}`, publicModel, prompt))
	}
	has(post("/v1/chat/completions", "fixture-designer", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hello"}]}`, publicModel)), 400, "model_operation_not_supported")
	has(generate("fixture-outsider", "denied"), 403, "provider_not_allowed")
	has(generate("fixture-designer", "no rate"), 503, "ark_rate_unavailable")
	if calls.Load() != 1 {
		t.Fatalf("denied requests reached upstream: %d", calls.Load())
	}
	rates, err := os.ReadFile(filepath.Join("..", "providerrates", "testdata", "ark-image.md"))
	if err != nil {
		t.Fatal(err)
	}
	var daily, monthly atomic.Int64
	daily.Store(6000)
	monthly.Store(12000)
	client := &http.Client{Transport: arkFixtureTransport(func(r *http.Request) (*http.Response, error) {
		body := string(rates)
		if r.URL.Host == "ark.cn-beijing.volcengineapi.com" {
			input, _ := io.ReadAll(r.Body)
			if !strings.HasPrefix(r.Header.Get("Authorization"), "HMAC-SHA256 Credential=fixture-ak/") || r.Method != http.MethodPost {
				t.Error("expected signed Ark management request")
			}
			now := time.Now().UTC()
			switch r.URL.Query().Get("Action") {
			case "GetPersonalPlan":
				if string(input) != `{"Plan":"AgentPlan"}` {
					t.Error("invalid GetPersonalPlan payload")
				}
				body = fmt.Sprintf(`{"Result":{"PlanType":"Large","Status":"Running","EndTime":%q}}`, now.Add(48*time.Hour).Format(time.RFC3339))
			case "GetAFPUsage":
				if string(input) != `{}` {
					t.Error("invalid GetAFPUsage payload")
				}
				window := func(available int64) string {
					return fmt.Sprintf(`{"Quota":"%d","Used":"0","SubscribeTime":%d,"ResetTime":%d}`, available, now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli())
				}
				body = fmt.Sprintf(`{"Result":{"PlanType":"Large","AFPDaily":%s,"AFPMonthly":%s,"AFPWeekly":%s,"AFPFiveHour":%s}}`, window(daily.Load()), window(monthly.Load()), window(0), window(0))
			default:
				t.Errorf("unexpected management action %s", r.URL)
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	ctx := context.Background()
	refresh := func() {
		t.Helper()
		if err := server.arkRuntime.Refresh(ctx, *entryConfig.ArkPlan, client); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.officialRateStore.Sync(ctx, arkplan.Protocol, client); err != nil {
		t.Fatal(err)
	}
	refresh()
	has(get(probe, localPassword), 200, `"state":"fresh"`)
	before := calls.Load()
	failNext.Store(true)
	has(generate("fixture-designer", "new image"), 200, "https://fixture.invalid/generated.png")
	if calls.Load() != before+2 {
		t.Fatalf("expected fixture retry and success, got %d upstream calls", calls.Load()-before)
	}
	has(get("/v0/usage-board/options?tenant=studio", "fixture-board"), 200, `"unit":"AFP"`)
	query := "?provider=" + provider + "&tenant=studio&unit=AFP&billing_status=settled"
	history := get(mgmt+"/usage-history/requests"+query, localPassword)
	has(history, 200, `"charged":"60"`)
	summary := get("/v0/usage-board/usage-history/summary"+query, "fixture-board")
	has(summary, 200, `"charged_by_unit":{"AFP":"60"}`)
	has(summary, 200, `"client_id":"designer"`)
	has(summary, 200, `"tenant_id":"studio"`)
	has(summary, 200, `"output_tokens":7`)
	if bytes.Count(history.Body.Bytes(), []byte(`"charged":"60"`)) != 1 ||
		!strings.Contains(history.Body.String(), `"provider":"ark-fixture"`) ||
		!strings.Contains(history.Body.String(), `"version":"official-`) {
		t.Fatalf("unexpected billing attribution: %s", history.Body)
	}
	other := get("/v0/usage-board/usage-history/summary"+strings.Replace(query, "studio", "elsewhere", 1), "fixture-board")
	if strings.Contains(other.Body.String(), `"charged":"60"`) {
		t.Fatalf("cross-tenant AFP leaked: %s", other.Body)
	}
	if os.Getenv("ARK_BROWSER_VERIFY") == "1" {
		preview := httptest.NewServer(server.Handler())
		defer preview.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", "test/fixtures/ark_seedream/browser.mjs", preview.URL, upstream.URL, dir)
		cmd.Dir = filepath.Join("..", "..")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("browser acceptance: %v\n%s", err, output)
		}
		t.Logf("browser acceptance:\n%s", output)
	}

	for _, limit := range []struct {
		quota *atomic.Int64
		name  string
	}{{&daily, "daily"}, {&monthly, "monthly"}} {
		prior := limit.quota.Swap(0)
		refresh()
		before = calls.Load()
		has(generate("fixture-designer", "window exhausted"), 429, "Ark "+limit.name+" AFP quota is exhausted")
		if calls.Load() != before {
			t.Fatalf("exhausted %s window reached upstream", limit.name)
		}
		limit.quota.Store(prior)
	}
	refresh()
	has(generate("fixture-designer", "invalid"), 502, "ark_response_invalid")
	has(generate("fixture-designer", "zero"), 502, "ark_response_invalid")
	has(get(mgmt+"/usage-history/requests"+strings.Replace(query, "settled", "pending", 1), localPassword), 200, "ark_output_unobserved")
	has(get(mgmt+"/usage-history/requests"+query, localPassword), 200, `"charged":"0"`)
	t.Setenv("ARK_FIXTURE_SK", "")
	cfg.OpenAICompatibility[0].ArkPlan.UnknownQuota = "deny"
	before = calls.Load()
	has(generate("fixture-designer", "closed without identity"), 503, "ark_quota_unknown")
	if calls.Load() != before {
		t.Fatal("closed protection policy still called upstream")
	}
	cfg.OpenAICompatibility[0].ArkPlan.UnknownQuota = "allow"
	has(generate("fixture-designer", "unknown identity"), 200, "generated.png")
	has(get(mgmt+"/usage-history/requests"+strings.Replace(query, "settled", "pending", 1), localPassword), 200, "ark_plan_unverified")
	t.Setenv("ARK_FIXTURE_SK", "fixture-sk")

	responses := make(chan int, 6)
	var group sync.WaitGroup
	for range cap(responses) {
		group.Go(func() { responses <- generate("fixture-race", "parallel image").Code })
	}
	group.Wait()
	close(responses)
	success := 0
	for code := range responses {
		switch code {
		case http.StatusOK:
			success++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("unexpected concurrent result %d", code)
		}
	}
	if success != 1 {
		t.Fatalf("single allocation allowed %d concurrent successes", success)
	}
	race := get(mgmt+"/usage-history/requests"+query+"&client=race", localPassword)
	has(race, 200, `"charged":"60"`)
	var record struct{ Rows []json.RawMessage }
	if err := json.Unmarshal(race.Body.Bytes(), &record); err != nil || bytes.Count(race.Body.Bytes(), []byte(`"charged":"60"`)) != 1 {
		t.Fatalf("duplicate concurrent billing: %s", race.Body)
	}
}
