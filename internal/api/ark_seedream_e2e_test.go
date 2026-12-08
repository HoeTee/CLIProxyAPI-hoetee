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
	"slices"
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
	const second = "openai-compatible-other-ark"
	publicModel := "design-seedream"

	var calls, catalogs atomic.Int32
	var failNext atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/plan/v3/models":
			catalogs.Add(1)
			http.Error(w, "catalog forbidden", http.StatusUnauthorized)
		case "/compat/v1/chat/completions":
			if r.Header.Get("Authorization") != "Bearer fixture-compat" {
				t.Error("compatibility chat did not use its own credential")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"fixture chat"},"finish_reason":"stop"}]}`)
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
  - {id: neighbor, api-key: fixture-neighbor, tenant-id: elsewhere, allowed-providers: [%s]}
  - {id: race, api-key: fixture-race, tenant-id: studio, allowed-providers: [%s]}
  - {id: ordinary, api-key: fixture-ordinary, tenant-id: elsewhere, allowed-providers: [openai-compatible-ordinary-fixture]}
tenants:
  - {id: studio, name: Studio}
  - {id: elsewhere, name: Elsewhere}
usage-board:
  providers: {%s: true}
`, filepath.ToSlash(filepath.Join(dir, "auths")), provider, second, provider, provider)
	// The provider must exist before config validates its allowed-providers references.
	entry := fmt.Sprintf(`{"name":"ark-fixture","protocol":"ark-agent-plan","prefix":"design","base-url":%q,
	  "api-key-entries":[{"api-key":"fixture-key-1"},{"api-key":"fixture-key-2"}],
	  "models":[{"name":%q,"alias":"seedream","operations":["image-generation"]}],
	  "ark-plan":{"account-id":"fixture-large","access-key-env":"ARK_FIXTURE_AK","secret-key-env":"ARK_FIXTURE_SK","unknown-quota":"allow",
	    "monthly-allocations":{"designer":"600","race":"60"}}}`, upstream.URL+"/api/plan/v3", arkplan.Model)
	initial += "\nopenai-compatibility:\n  - " + strings.ReplaceAll(entry, "\n", "") + "\n"
	otherEntry := strings.NewReplacer("ark-fixture", "other-ark", "\"design\"", "\"other\"", "fixture-large", "other-large").Replace(entry)
	initial += "  - " + strings.ReplaceAll(otherEntry, "\n", "") + "\n"
	initial += fmt.Sprintf(`  - name: ordinary-fixture
    base-url: %q
    api-key-entries: [{api-key: fixture-compat}]
    models: [{name: fixture-chat, alias: ordinary-chat}]
`, upstream.URL+"/compat/v1")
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
				if entry.Prefix != "" {
					name = entry.Prefix + "-" + name
				}
				modelType := "openai"
				if model.SupportsImages() {
					modelType = registry.OpenAIImageModelType
				}
				models = append(models, &registry.ModelInfo{ID: name, Type: modelType, Object: "model"})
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
	entryConfig := cfg.OpenAICompatibility[0]
	// A fresh store serves the built-in verified Seedream rate. The fixture withdraws it to exercise the admission failure.
	var imageRateMissing atomic.Bool
	bootstrapImageRate := server.arkRuntime.ImageRateAt
	server.arkRuntime.ImageRateAt = func(model string, at time.Time) (arkplan.Rate, bool) {
		if imageRateMissing.Load() || bootstrapImageRate == nil {
			return arkplan.Rate{}, false
		}
		return bootstrapImageRate(model, at)
	}
	apply(cfg)
	var managementUnavailable atomic.Bool
	var fixtureTransport *http.Client
	do := func(method, path, key, payload string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(payload))
		if fixtureTransport != nil && strings.HasSuffix(path, "/refresh-quota") {
			request = request.WithContext(context.WithValue(request.Context(), "cliproxy.roundtripper", fixtureTransport.Transport))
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
	has := func(out *httptest.ResponseRecorder, code int, want string) {
		t.Helper()
		if out.Code != code || !strings.Contains(out.Body.String(), want) {
			t.Fatalf("wanted %d and %q, got %d %s", code, want, out.Code, out.Body)
		}
	}
	mgmt := "/v0/management"
	probe := mgmt + "/ark-upstreams/" + provider
	alloc := probe + "/allocations/designer"
	change := func(url, key, payload string) *httptest.ResponseRecorder {
		return do(http.MethodPatch, url, key, payload)
	}
	patch := fmt.Sprintf(`{"name":"ark-fixture","value":%s}`, entry)
	has(get(mgmt+"/openai-compatibility", localPassword), 200, `"operations":["image-generation"]`)
	has(get(mgmt+"/provider-overview", localPassword), 200, `"unit":"AFP"`)
	has(post("/v1/chat/completions", "fixture-designer", `{"model":"ordinary-chat","messages":[{"role":"user","content":"hello"}]}`),
		403, "provider_not_allowed")
	has(post("/v1/chat/completions", "fixture-ordinary", `{"model":"ordinary-chat","messages":[{"role":"user","content":"hello"}]}`),
		200, "fixture chat")
	has(post(probe+"/speech", localPassword, `{}`), 400, "select a saved Ark credential")
	has(post("/v1/embeddings", "fixture-designer", `{}`), 400, "ark_embedding_request_invalid")
	has(post("/v1/video/tasks", "fixture-designer", `{}`), 400, "ark_video_idempotency_key_required")
	has(post("/v1/audio/speech", "fixture-designer", `{}`), 400, "ark_audio_request_invalid")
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
	// The built-in rate is published before any sync, so an API-key-only connection never waits for a rate catalog.
	has(get(probe, localPassword), 200, `"version":"bootstrap-`)
	imageRateMissing.Store(true)
	has(generate("fixture-designer", "no rate"), 503, "ark_rate_unavailable")
	imageRateMissing.Store(false)
	if calls.Load() != 1 {
		t.Fatalf("denied requests reached upstream: %d calls", calls.Load())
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
			if managementUnavailable.Load() {
				return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("fixture confidential body"))}, nil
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
	fixtureTransport = client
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
	has(get(probe, "fixture-designer"), 401, "management key")
	has(change(alloc, "fixture-board", `{"expected_allocation":"600","allocation":"0"}`), 403, "usage board credential")
	has(change(alloc, localPassword, `{"expected_allocation":"600","allocation":"0"}`), 200, `"allocation":"0"`)
	staleConfig := get(mgmt+"/config.yaml", localPassword).Body.String()
	has(generate("fixture-designer", "zero allocation"), 429, "ark_allocation_exhausted")
	has(change(alloc, localPassword, `{"expected_allocation":"600","allocation":null}`), 409, "allocation changed")
	has(change(alloc, localPassword, `{"expected_allocation":"0","allocation":null}`), 200, `"allocation":null`)
	has(generate("fixture-designer", "unset allocation"), 403, "ark_allocation_missing")
	has(change(alloc, localPassword, `{"expected_allocation":null,"allocation":"0.0000000001"}`), 400, "up to nine fractional digits")
	has(change(alloc, localPassword, `{"expected_allocation":null,"allocation":"60.000000001"}`), 200, `"allocation":"60.000000001"`)
	has(change(mgmt+"/openai-compatibility", localPassword, patch), 200, "ok")
	has(change(mgmt+"/openai-compatibility", localPassword,
		fmt.Sprintf(`{"provider_id":%q,"expected_models":[],"value":{"models":[]}}`, provider)), 409, "models changed")
	has(change(mgmt+"/openai-compatibility", localPassword,
		fmt.Sprintf(`{"provider_id":%q,"value":{"base-url":""}}`, provider)), 400, "Ark requires a base URL")
	has(change(mgmt+"/openai-compatibility", localPassword,
		fmt.Sprintf(`{"provider_id":%q,"value":{"models":[{"name":%q,"operations":["embeddings"]}]}}`, provider, arkplan.Model)), 400, "unsupported operation")
	has(get(probe, localPassword), 200, `"designer":"60.000000001"`)
	has(get(mgmt+"/ark-upstreams/"+second, localPassword), 200, `"designer":"600"`)
	has(generate("fixture-neighbor", "provider deny"), 403, "provider_not_allowed")
	if calls.Load() != 1 {
		t.Fatalf("allocation and provider denials reached inference: %d calls", calls.Load())
	}
	// A direct raw Config save from an old editor cannot bring an old allocation back.
	has(do(http.MethodPut, mgmt+"/config.yaml", localPassword, staleConfig), 200, `"ok":true`)
	has(get(probe, localPassword), 200, `"designer":"60.000000001"`)
	latest := post(probe+"/refresh-quota", localPassword, `{}`)
	has(latest, 200, `"refresh":{"state":"succeeded"`)
	captured := gjson.Get(latest.Body.String(), "observation.collected_at").String()
	managementUnavailable.Store(true)
	latest = post(probe+"/refresh-quota", localPassword, `{}`)
	has(latest, 200, `"refresh":{"state":"failed"`)
	has(latest, 200, "authentication failed (HTTP 401)")
	has(latest, 200, `"state":"fresh"`)
	if strings.Contains(latest.Body.String(), "fixture confidential body") || strings.Contains(latest.Body.String(), "fixture-ak") ||
		gjson.Get(latest.Body.String(), "observation.collected_at").String() != captured {
		t.Fatal("failed refresh changed the snapshot or disclosed a credential or raw response")
	}
	managementUnavailable.Store(false)
	has(change(alloc, localPassword, `{"expected_allocation":"60.000000001","allocation":"600"}`), 200, `"allocation":"600"`)
	var concurrent [3]*httptest.ResponseRecorder
	var edits sync.WaitGroup
	edits.Go(func() {
		concurrent[0] = change(alloc, localPassword, `{"expected_allocation":"600","allocation":"601"}`)
	})
	edits.Go(func() {
		concurrent[1] = change(probe+"/allocations/race", localPassword, `{"expected_allocation":"60","allocation":"60.000000001"}`)
	})
	edits.Go(func() { concurrent[2] = change(mgmt+"/openai-compatibility", localPassword, patch) })
	edits.Wait()
	for _, response := range concurrent {
		has(response, 200, "")
	}
	has(get(probe, localPassword), 200, `"designer":"601","race":"60.000000001"`)
	has(change(alloc, localPassword, `{"expected_allocation":"601","allocation":"600"}`), 200, `"allocation":"600"`)

	before := calls.Load()
	browser := os.Getenv("ARK_BROWSER_VERIFY") == "1"
	if browser {
		preview := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method == http.MethodPost && req.URL.Path == "/ark-fixture/management-failure" {
				managementUnavailable.Store(req.URL.Query().Get("enabled") == "1")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if strings.HasSuffix(req.URL.Path, "/refresh-quota") || strings.HasSuffix(req.URL.Path, "/sync-official-rates") {
				req = req.WithContext(context.WithValue(req.Context(), "cliproxy.roundtripper", client.Transport))
			}
			server.Handler().ServeHTTP(w, req)
		}))
		defer preview.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", "test/fixtures/ark_seedream/browser.mjs", preview.URL, dir)
		cmd.Dir = filepath.Join("..", "..")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("browser acceptance: %v\n%s", err, output)
		}
		t.Logf("browser acceptance:\n%s", output)
		publicModel = "design-browser-seedream"
	} else {
		failNext.Store(true)
		has(generate("fixture-designer", "new image"), 200, "https://fixture.invalid/generated.png")
		if calls.Load() != before+2 {
			t.Fatalf("expected fixture retry and success, got %d upstream calls", calls.Load()-before)
		}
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
	policy := func(value string) {
		payload := fmt.Sprintf(`{"provider_id":%q,"value":%s}`, provider, strings.ReplaceAll(entry, `"unknown-quota":"allow"`, `"unknown-quota":"`+value+`"`))
		if browser {
			payload = strings.ReplaceAll(payload, `"alias":"seedream"`, `"alias":"browser-seedream"`)
		}
		has(change(mgmt+"/openai-compatibility", localPassword, payload), 200, "ok")
		// An unchanged allocation save synchronously applies the complete current configuration.
		current := gjson.Get(get(probe, localPassword).Body.String(), "allocations.designer").String()
		has(change(alloc, localPassword, fmt.Sprintf(`{"expected_allocation":%q,"allocation":%q}`, current, current)), 200, "allocation")
	}
	policy("deny")
	before = calls.Load()
	has(generate("fixture-designer", "closed without identity"), 503, "ark_quota_unknown")
	if calls.Load() != before {
		t.Fatal("closed protection policy still called upstream")
	}
	policy("allow")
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

	has(change(alloc, localPassword, fmt.Sprintf(`{"expected_allocation":%q,"allocation":"0"}`, gjson.Get(get(probe, localPassword).Body.String(), "allocations.designer").String())), 200, "allocation")
	if err := server.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	restarted, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	manager = coreauth.NewManager(nil, &coreauth.FillFirstSelector{}, nil)
	server = NewServer(restarted, manager, sdkaccess.NewManager(), path, WithLocalManagementPassword(localPassword), WithUsageHistory(filepath.Join(dir, "history.db")))
	apply(restarted)
	has(get(probe, localPassword), 200, `"designer":"0"`)
	has(get(probe, localPassword), 200, `"race":"60.000000001"`)
	refresh()
	has(generate("fixture-designer", "allocation after restart"), 429, "ark_allocation_exhausted")
}
