package api

import (
	"context"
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

func TestArkVideoGateway(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	t.Setenv("USAGE_BOARD_KEY", "video-fixture-board")
	t.Setenv("USAGE_BOARD_TENANTS", "studio,elsewhere")
	t.Setenv("VIDEO_FIXTURE_AK", "fixture-ak")
	t.Setenv("VIDEO_FIXTURE_SK", "fixture-sk")
	const (
		provider     = "openai-compatible-video-fixture"
		model        = "doubao-seedance-2.0"
		alias        = "studio-render"
		upstreamPath = "/api/plan/v3" + arkplan.VideoPath
		route        = "/v1/video/tasks"
		admin        = "fixture-admin"
		mgmt         = "/v0/management"
		ark          = mgmt + "/ark-upstreams/" + provider
		owner        = "fixture-owner"
	)
	var requests atomic.Int32
	var terminalPolls atomic.Int32
	var lock sync.Mutex
	type upstreamTask struct {
		status, key, safety string
		created             int64
	}
	tasks := map[string]upstreamTask{}
	started, unblock := make(chan struct{}), make(chan struct{})
	allPolling := make(chan struct{})
	var unblockOnce sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Authorization")
		if key != "Bearer video-fixture-upstream" && key != "Bearer video-fixture-secondary" {
			t.Error("upstream received an unexpected credential")
			w.WriteHeader(401)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == upstreamPath {
			n := requests.Add(1)
			raw, _ := io.ReadAll(r.Body)
			if gjson.GetBytes(raw, "model").String() != model || gjson.GetBytes(raw, "resolution").String() != "480p" {
				t.Error("wrong upstream model or resolution")
			}
			prompt := gjson.GetBytes(raw, "content.0.text").String()
			if prompt == "reject" {
				w.WriteHeader(400)
				return
			}
			id := fmt.Sprintf("cgt-%d", n)
			status := "queued"
			switch prompt {
			case "failed":
				status = "failed"
			case "running":
				status = "running"
			case "expire":
				status = "expired"
			case "missing-usage":
				status = "succeeded"
			}
			lock.Lock()
			tasks[id] = upstreamTask{status, key, gjson.GetBytes(raw, "safety_identifier").String(), time.Now().Unix()}
			lock.Unlock()
			switch prompt {
			case "parallel":
				close(started)
				<-unblock
			case "lost":
				panic(http.ErrAbortHandler)
			}
			fmt.Fprintf(w, `{"id":%q}`, id)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, upstreamPath+"/")
		list := r.URL.Path == upstreamPath
		if list {
			id = r.URL.Query().Get("filter.task_ids")
		}
		lock.Lock()
		task, ok := tasks[id]
		if !ok {
			lock.Unlock()
			w.WriteHeader(404)
			return
		}
		if task.key != key {
			lock.Unlock()
			t.Error("follow-up changed the credential that created the task")
			w.WriteHeader(403)
			return
		}
		if r.Method == http.MethodDelete {
			defer lock.Unlock()
			switch task.status {
			case "queued":
				task.status = "cancelled"
				tasks[id] = task
			case "succeeded", "failed", "expired":
				delete(tasks, id)
			default:
				w.WriteHeader(409)
				return
			}
			fmt.Fprint(w, "{}")
			return
		}
		lock.Unlock()
		if id == "cgt-2" && task.status == "succeeded" {
			if terminalPolls.Add(1) == 16 {
				close(allPolling)
			}
			select {
			case <-allPolling:
			case <-r.Context().Done():
				return
			}
		}
		if list {
			fmt.Fprint(w, `{"items":[`)
		}
		fmt.Fprintf(w, `{"id":%q,"model":"doubao-seedance-2-0-260128","status":%q,"safety_identifier":%q,"created_at":%d,"updated_at":%d`,
			id, task.status, task.safety, task.created, task.created)
		if task.status == "succeeded" {
			fmt.Fprint(w, `,"resolution":"1080p","content":{"video_url":"https://fixture.invalid/video.mp4"}`)
			if id != "cgt-8" {
				fmt.Fprint(w, `,"usage":{"completion_tokens":200000,"total_tokens":200000}`)
			}
		}
		fmt.Fprint(w, "}")
		if list {
			fmt.Fprint(w, "]}")
		}
	}))
	defer upstream.Close()
	defer unblockOnce.Do(func() { close(unblock) })

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf(`
auth-dir: %q
routing: {strategy: fill-first}
remote-management: {secret-key: fixture-admin}
tenants: [{id: studio, name: Studio}, {id: elsewhere, name: Elsewhere}]
clients:
  - {id: owner, api-key: fixture-owner, tenant-id: studio, allowed-providers: [%s]}
  - {id: neighbor, api-key: fixture-neighbor, tenant-id: studio, allowed-providers: [%s]}
  - {id: other, api-key: fixture-other, tenant-id: elsewhere, allowed-providers: [%s]}
  - {id: denied, api-key: fixture-denied, tenant-id: studio, allowed-providers: [codex]}
  - {id: no-alloc, api-key: fixture-no-alloc, tenant-id: studio, allowed-providers: [%s]}
  - {id: zero, api-key: fixture-zero, tenant-id: studio, allowed-providers: [%s]}
usage-board:
  providers: {%s: true}
openai-compatibility:
  - name: video-fixture
    provider-id: %s
    protocol: ark-agent-plan
    prefix: studio
    base-url: %q
    api-key-entries: [{api-key: video-fixture-upstream}, {api-key: video-fixture-secondary}]
    ark-plan:
      account-id: fixture-video-account
      access-key-env: VIDEO_FIXTURE_AK
      secret-key-env: VIDEO_FIXTURE_SK
      monthly-allocations: {owner: "20000", zero: "0"}
`, filepath.ToSlash(filepath.Join(dir, "auths")), provider, provider, provider, provider, provider, provider, provider, upstream.URL+"/api/plan/v3")
	if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	imageRates, err := os.ReadFile("../providerrates/testdata/ark-image.md")
	if err != nil {
		t.Fatal(err)
	}
	rateDocument := string(imageRates) + `
### 视频生成模型
> AFP 计算公式 = 消耗的 token / 10,000 × 抵扣系数
|模型名称|输出条件|输入条件|抵扣系数|
|---|---|---|---|
|doubao-seedance-2.0|输出视频分辨率为 480p，720p|输入包含视频|140|
|^^|输出视频分辨率为 480p，720p|输入不含视频|230|
|^^|输出视频分辨率为 1080p|输入包含视频|155|
|^^|输出视频分辨率为 1080p|输入不含视频|255|
### Next
`
	var videoRateSource atomic.Value
	videoRateSource.Store(rateDocument)
	// A fresh store serves the built-in video tariff. The fixture withdraws it to exercise the admission failure.
	var videoRateMissing atomic.Bool
	quota := &arkQuotaTransport{}
	transport := arkFixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ark.volcengine.com" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(videoRateSource.Load().(string)))}, nil
		}
		return quota.RoundTrip(r)
	})

	start := func() (*Server, *httptest.Server, <-chan struct{}) {
		t.Helper()
		cfg, err := config.LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		configaccess.Register(&cfg.SDKConfig)
		manager := coreauth.NewManager(nil, &coreauth.FillFirstSelector{}, nil)
		var server *Server
		applied := make(chan struct{}, 4)
		registered := map[string]bool{}
		apply := func(next *config.Config) {
			manager.SetConfig(next)
			credentials, err := synthesizer.NewConfigSynthesizer().Synthesize(&synthesizer.SynthesisContext{
				Config: next, Now: time.Now(), AuthDir: next.AuthDir, IDGenerator: synthesizer.NewStableIDGenerator()})
			if err != nil {
				t.Error(err)
				return
			}
			manager.RegisterExecutor(executor.NewOpenAICompatExecutor(provider, next))
			for _, credential := range credentials {
				var models []*registry.ModelInfo
				for _, configured := range next.OpenAICompatibility[0].Models {
					models = append(models, &registry.ModelInfo{ID: config.PublicModelName("studio", configured.Alias), Type: "openai", Object: "model"})
				}
				registry.GetGlobalRegistry().RegisterClient(credential.ID, provider, models)
				if !registered[credential.ID] {
					id := credential.ID
					t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
					registered[id] = true
				}
				if _, err = manager.Register(context.Background(), credential); err != nil {
					t.Error(err)
				}
			}
			manager.RefreshSchedulerAll()
		}
		server = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithLocalManagementPassword(admin),
			WithUsageHistory(filepath.Join(dir, "usage.db")), WithConfigReloadHook(func(_ context.Context, next *config.Config) {
				server.UpdateClients(next)
				apply(next)
				applied <- struct{}{}
			}))
		bootstrapVideoRates := server.arkRuntime.VideoRateAt
		server.arkRuntime.VideoRateAt = func(at time.Time) (arkplan.VideoRates, bool) {
			if videoRateMissing.Load() || bootstrapVideoRates == nil {
				return arkplan.VideoRates{}, false
			}
			return bootstrapVideoRates(at)
		}
		apply(cfg)
		// Only upstream rate and quota reads use the controlled transport.
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/refresh-quota") || strings.HasSuffix(r.URL.Path, "/sync-official-rates") {
				r = r.WithContext(context.WithValue(r.Context(), "cliproxy.roundtripper", transport))
			}
			server.Handler().ServeHTTP(w, r)
		}))
		gateway.Client().Timeout = 15 * time.Second
		return server, gateway, applied
	}
	defer configaccess.Register(nil)
	server, gateway, applied := start()
	defer func() { gateway.Close(); _ = server.Stop(context.Background()) }()
	do := func(method, route, key, idem, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, gateway.URL+route, strings.NewReader(body))
		if err != nil {
			t.Error(err)
			return 0, ""
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		if idem != "" {
			req.Header.Set("Idempotency-Key", idem)
		}
		resp, err := gateway.Client().Do(req)
		if err != nil {
			t.Error(err)
			return 0, ""
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	expect := func(method, route, key, idem, body string, code int, want string) string {
		t.Helper()
		status, raw := do(method, route, key, idem, body)
		if status != code || !strings.Contains(raw, want) {
			t.Fatalf("%s %s returned %d %s, want %d containing %q", method, route, status, raw, code, want)
		}
		return raw
	}
	expect("GET", "/healthz", "", "", "", 200, "ok")
	// The adapter branch carries its route wiring as a replayable integration patch.
	if status, _ := do("GET", route, owner, "", ""); status == http.StatusNotFound {
		t.Skip("apply test/fixtures/ark_video/integration.patch to exercise the integrated video routes")
	}
	expect("PATCH", mgmt+"/openai-compatibility", admin, "", fmt.Sprintf(
		`{"provider_id":%q,"expected_models":[],"value":{"models":[{"name":%q,"alias":"render","operations":["video-generation"]}]}}`, provider, model), 200, "")
	select {
	case <-applied:
	case <-time.After(10 * time.Second):
		t.Fatal("saved video configuration did not reach the runtime")
	}
	expect("POST", ark+"/refresh-quota", admin, "", "{}", 200, `"state":"fresh"`)
	expect("POST", ark+"/video-generation", admin, "", fmt.Sprintf(`{"model":%q,"prompt":"probe","key_index":1}`, model), 200, `"task_id":"cgt-1"`)
	expect("POST", ark+"/video-generation", admin, "", fmt.Sprintf(`{"model":%q,"task_id":"cgt-1","key_index":1}`, model), 200, `"task_status":"queued"`)
	expect("GET", "/management.html", "", "", "", 200, "ArkVideoProbe")
	payload := func(prompt string, video bool) string {
		media := ""
		if video {
			media = `,{"type":"video_url","video_url":{"url":"https://fixture.invalid/in.mp4"},"role":"reference_video"}`
		}
		return fmt.Sprintf(`{"model":%q,"resolution":"480p","duration":4,"content":[{"type":"text","text":%q}%s]}`, alias, prompt, media)
	}
	// The built-in tariff is published before any sync; withdrawing it proves admission still fails closed.
	expect("GET", ark, admin, "", "", 200, `"version":"bootstrap-`)
	videoRateMissing.Store(true)
	expect("POST", route, owner, "unquoted", payload("unquoted", false), 503, "ark_rate_unavailable")
	videoRateMissing.Store(false)
	expect("POST", ark+"/sync-official-rates", admin, "", "{}", 200, "")
	expect("GET", ark, admin, "", "", 200, "official-video-")
	expect("POST", route, owner, "", payload("bad key", false), 400, "ark_video_idempotency_key_required")
	expect("POST", route, "fixture-denied", "denied", payload("denied", false), 403, "provider_not_allowed")
	expect("POST", route, "fixture-no-alloc", "missing", payload("missing", false), 403, "ark_allocation_missing")
	expect("POST", route, "fixture-zero", "zero", payload("zero", false), 429, "ark_allocation_exhausted")
	if requests.Load() != 1 {
		t.Fatal("rejected admissions reached Ark")
	}

	type reply struct {
		status int
		body   string
	}
	first := make(chan reply, 1)
	go func() {
		status, body := do("POST", route, owner, "parallel", payload("parallel", true))
		first <- reply{status, body}
	}()
	select {
	case <-started:
	case result := <-first:
		t.Fatalf("expected POST to reach Ark, got %d %s", result.status, result.body)
	case <-time.After(10 * time.Second):
		t.Fatal("Ark fixture did not receive the create")
	}
	unknown := expect("POST", route, owner, "parallel", payload("parallel", true), 202, "creation_unknown")
	id := gjson.Get(unknown, "id").String()
	expect("POST", route, owner, "parallel", payload("changed", true), 409, "ark_video_idempotency_conflict")
	expect("GET", route+"/"+id, "fixture-neighbor", "", "", 404, "not_found")
	expect("DELETE", route+"/"+id, "fixture-other", "", "", 404, "not_found")
	expect("GET", route, "fixture-other", "", "", 200, `"items":[]`)
	unblockOnce.Do(func() { close(unblock) })
	if result := <-first; result.status != 202 || gjson.Get(result.body, "id").String() != id {
		t.Fatalf("first and concurrent requests returned different tasks: %v", result)
	}
	if requests.Load() != 2 {
		t.Fatal("more than one create reached Ark for the same request")
	}

	lost := expect("POST", route, owner, "lost", payload("lost", false), 202, "creation_unknown")
	lostID := gjson.Get(lost, "id").String()
	expect("POST", route, owner, "lost", payload("lost", false), 202, lostID)
	expect("POST", mgmt+"/ark-video/tasks/"+lostID+"/reconcile", owner, "", `{"upstream_id":"cgt-3"}`, 401, "")
	firstStart := time.Now()
	gateway.Close()
	if err := server.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	server, gateway, _ = start()
	t.Logf("isolated loopback gateway reopened SQLite at %s", firstStart.Format(time.RFC3339))
	expect("HEAD", "/healthz", "", "", "", 200, "")
	expect("POST", ark+"/refresh-quota", admin, "", "{}", 200, `"state":"fresh"`)
	videoRateSource.Store(strings.Replace(rateDocument, "|155|", "|170|", 1))
	expect("POST", ark+"/sync-official-rates", admin, "", "{}", 200, "")
	expect("POST", mgmt+"/ark-video/tasks/"+lostID+"/reconcile", admin, "", `{"upstream_id":"cgt-2"}`, 409, "conflict")
	expect("POST", mgmt+"/ark-video/tasks/"+lostID+"/reconcile", admin, "", `{"upstream_id":"cgt-3"}`, 200, "queued")
	expect("DELETE", route+"/"+lostID, owner, "", "", 200, "cancelled")
	expect("GET", route+"?limit=1", owner, "", "", 200, `"next_before":"`+lostID)

	lock.Lock()
	task := tasks["cgt-2"]
	task.status = "succeeded"
	tasks["cgt-2"] = task
	lock.Unlock()
	var polls sync.WaitGroup
	for range 16 {
		polls.Go(func() {
			code, body := do("GET", route+"/"+id, owner, "", "")
			if code != 200 || !strings.Contains(body, `"settlement_status":"settled"`) || !strings.Contains(body, "fixture.invalid/video.mp4") {
				t.Errorf("parallel poll returned %d %s", code, body)
			}
		})
	}
	polls.Wait()
	if terminalPolls.Load() != 16 {
		t.Fatalf("expected 16 concurrent upstream observations, got %d", terminalPolls.Load())
	}
	query := "?provider=" + provider + "&tenant=studio&unit=AFP&billing_status=settled"
	history := expect("GET", mgmt+"/usage-history/requests"+query, admin, "", "", 200, `"charged":"3100"`)
	if strings.Count(history, `"charged":"3100"`) != 1 || !strings.Contains(history, `"output_tokens":200000`) || !strings.Contains(history, `"charged":"0"`) {
		t.Fatalf("unexpected terminal billing history %s", history)
	}
	expect("GET", "/v0/usage-board/usage-history/summary"+query, "video-fixture-board", "", "", 200, `"charged_by_unit":{"AFP":"3100"}`)
	expect("DELETE", route+"/"+id, owner, "", "", 204, "")
	expect("DELETE", route+"/"+id, owner, "", "", 204, "")
	expect("GET", route+"/"+id, owner, "", "", 404, "not_found")
	expect("POST", route, owner, "parallel", payload("parallel", true), 202, "deleted")
	expect("POST", route, owner, "reject", payload("reject", false), 400, "ark_video_create_rejected")
	expect("POST", route, owner, "reject", payload("reject", false), 400, "ark_video_create_rejected")
	running := expect("POST", route, owner, "running", payload("running", false), 202, "queued")
	expect("DELETE", route+"/"+gjson.Get(running, "id").String(), owner, "", "", 409, "ark_video_delete_unavailable")
	failed := expect("POST", route, owner, "failed", payload("failed", false), 202, "queued")
	expect("GET", route+"/"+gjson.Get(failed, "id").String(), owner, "", "", 200, `"settlement_status":"settled"`)
	expired := expect("POST", route, owner, "expire", payload("expire", false), 202, "queued")
	expiredID := gjson.Get(expired, "id").String()
	stopPolling := server.startArkVideoPolling()
	defer stopPolling()
	deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		code, body := do("GET", mgmt+"/usage-history/requests"+query+"&request_id="+expiredID, admin, "", "")
		if code == http.StatusOK && strings.Contains(body, `"charged":"0"`) {
			break
		}
		select {
		case <-deadline.Done():
			t.Fatalf("background poll did not settle the expired task: %d %s", code, body)
		case <-ticker.C:
		}
	}
	missing := expect("POST", route, owner, "missing-usage", payload("missing-usage", false), 202, "queued")
	missingID := gjson.Get(missing, "id").String()
	expect("GET", route+"/"+missingID, owner, "", "", 200, `"settlement_status":"pending"`)
	expect("DELETE", route+"/"+missingID, owner, "", "", 409, "ark_video_settlement_pending")
	if requests.Load() != 8 {
		t.Fatalf("expected 8 fixture creates including a privileged probe, got %d", requests.Load())
	}
	if os.Getenv("ARK_VIDEO_BROWSER_VERIFY") == "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", "test/fixtures/ark_video/browser.mjs", gateway.URL, dir)
		cmd.Dir = filepath.Join("..", "..")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("video browser fixture: %v\n%s", err, output)
		}
		t.Logf("%s", output)
	}
}
