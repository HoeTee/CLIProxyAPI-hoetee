package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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

func TestArkEmbeddingsGateway(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	t.Setenv("USAGE_BOARD_KEY", "test-embedding-board")
	t.Setenv("USAGE_BOARD_TENANTS", "embedding,unrelated")
	const (
		admin        = "test-embedding-admin"
		board        = "test-embedding-board"
		user         = "test-embedding-user"
		provider     = "openai-compatible-vector-payg"
		planProvider = "openai-compatible-vector-plan"
		management   = "/v0/management"
		settings     = management + "/ark-upstreams/" + provider
		textRoute    = "/v1/embeddings"
		jointRoute   = textRoute + "/multimodal"
	)
	var calls, planCalls, retried atomic.Int32
	rejectedKey := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/embeddings/multimodal" || r.Header.Get("Authorization") == "Bearer fixture-plan-key" {
			planCalls.Add(1)
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		switch r.Header.Get("Authorization") {
		case "Bearer fixture-payg-one", "Bearer fixture-payg-two":
		default:
			t.Error("upstream did not receive a saved Ark PAYG credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		input := gjson.GetBytes(body, "input").Array()
		dimensions := int(gjson.GetBytes(body, "dimensions").Int())
		if len(input) == 0 || gjson.GetBytes(body, "model").String() != arkplan.EmbeddingModel ||
			gjson.GetBytes(body, "encoding_format").String() != "float" || (dimensions != 1024 && dimensions != 2048) {
			t.Error("vector input, upstream model, dimensions, or encoding did not match the contract")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var text, image int64
		var first string
		for _, part := range input {
			switch part.Get("type").String() {
			case "text":
				first = part.Get("text").String()
				switch first {
				case "beta":
					text += 11
				case "joint":
					text += 4
				case "zero":
				default:
					text += 7
				}
			case "image_url":
				imageURL := part.Get("image_url.url").String()
				if imageURL != "https://fixture.invalid/image.png" && imageURL != "data:image/png;base64,iVBORw0KGgo=" {
					t.Error("image content was not preserved")
				}
				image += 90
				if first == "joint" {
					image += 10
				}
			default:
				t.Error("input item type was not preserved")
			}
		}
		if first == "joint" && (len(input) != 2 || input[0].Get("type").String() != "text" || gjson.GetBytes(body, "instructions").String() != "joint fixture") {
			t.Error("joint content order or instructions changed")
		}
		switch {
		case first == "retry":
			if retried.Add(1) == 1 {
				rejectedKey <- r.Header.Get("Authorization")
				http.Error(w, "private fixture error", http.StatusUnauthorized)
				return
			}
			select {
			case key := <-rejectedKey:
				if key == r.Header.Get("Authorization") {
					t.Error("retry reused the rejected PAYG credential")
				}
			default:
				t.Error("unexpected additional retry")
			}
		case first == "reject":
			http.Error(w, "private fixture error", http.StatusBadRequest)
			return
		case first == "all-auth-reject":
			http.Error(w, "private fixture error", http.StatusUnauthorized)
			return
		case first == "uncertain":
			http.Error(w, "private fixture error", http.StatusServiceUnavailable)
			return
		}
		usage := fmt.Sprintf(`{"prompt_tokens":%d,"total_tokens":%d,"prompt_tokens_details":{"text_tokens":%d,"image_tokens":%d}}`, text+image, text+image, text, image)
		if first == "unknown-usage" {
			usage = `{"prompt_tokens":97,"total_tokens":97}`
		}
		if first == "malformed-vector" {
			dimensions = 1
		}
		value := "0.25"
		if first == "beta" {
			value = "-0.5"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"fixture-upstream","object":"list","created":42,"model":%q,"data":{"object":"embedding","embedding":[%s]},"usage":%s}`,
			arkplan.EmbeddingModel, value+strings.Repeat(",0", dimensions-1), usage)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	initial := fmt.Sprintf(`
auth-dir: %q
routing: {strategy: fill-first}
request-retry: 2
remote-management: {secret-key: test-embedding-admin}
clients:
  - {id: vector-user, api-key: test-embedding-user, tenant-id: embedding, allowed-providers: [%s, %s]}
  - {id: vector-unallocated, api-key: test-embedding-unallocated, tenant-id: embedding, allowed-providers: [%s]}
  - {id: vector-plan-only, api-key: test-embedding-plan-only, tenant-id: unrelated, allowed-providers: [%s]}
tenants:
  - {id: embedding, name: Embedding}
  - {id: unrelated, name: Unrelated}
usage-board:
  providers: {%s: true}
openai-compatibility:
  - name: vector-payg
    protocol: ark-payg
    prefix: vector
    base-url: %q
    api-key-entries: [{api-key: fixture-payg-one}, {api-key: fixture-payg-two}]
    ark-payg: {account-id: fixture-account}
  - name: vector-plan
    protocol: ark-agent-plan
    prefix: plan
    base-url: %q
    api-key-entries: [{api-key: fixture-plan-key}]
    models: [{name: %s, alias: image, operations: [image-generation]}]
    ark-plan: {account-id: fixture-account}
`, filepath.ToSlash(filepath.Join(dir, "auths")), provider, planProvider, provider, planProvider, provider,
		upstream.URL+"/api/v3", upstream.URL+"/api/plan/v3", arkplan.Model)
	if err := os.WriteFile(path, []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	configaccess.Register(&cfg.SDKConfig)
	t.Cleanup(func() { configaccess.Register(nil) })
	manager := coreauth.NewManager(nil, &coreauth.FillFirstSelector{}, nil)
	var server *Server
	registered := map[string]bool{}
	modelsPublished := make(chan struct{}, 1)
	apply := func(current *config.Config) {
		manager.SetConfig(current)
		credentials, synthErr := synthesizer.NewConfigSynthesizer().Synthesize(&synthesizer.SynthesisContext{
			Config: current, Now: time.Now(), AuthDir: current.AuthDir, IDGenerator: synthesizer.NewStableIDGenerator(),
		})
		if synthErr != nil {
			t.Error(synthErr)
			return
		}
		for _, credential := range credentials {
			index := slices.IndexFunc(current.OpenAICompatibility, func(entry config.OpenAICompatibility) bool {
				return entry.ProviderKey() == credential.Provider
			})
			if index < 0 {
				continue
			}
			entry := current.OpenAICompatibility[index]
			manager.RegisterExecutor(executor.NewOpenAICompatExecutor(credential.Provider, current))
			var models []*registry.ModelInfo
			for _, model := range entry.Models {
				modelType := "openai"
				if model.SupportsImages() {
					modelType = registry.OpenAIImageModelType
				}
				models = append(models, &registry.ModelInfo{ID: config.PublicModelName(entry.Prefix, model.Alias), Type: modelType, Object: "model"})
			}
			registry.GetGlobalRegistry().RegisterClient(credential.ID, credential.Provider, models)
			if !registered[credential.ID] {
				id := credential.ID
				t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
				registered[id] = true
			}
			if _, err := manager.Register(context.Background(), credential); err != nil {
				t.Error(err)
			}
		}
		manager.RefreshSchedulerAll()
	}
	server = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithLocalManagementPassword(admin), WithUsageHistory(filepath.Join(dir, "usage.sqlite")),
		WithConfigReloadHook(func(_ context.Context, next *config.Config) {
			server.UpdateClients(next)
			apply(next)
			for _, entry := range next.OpenAICompatibility {
				if entry.ProviderKey() == provider && len(entry.Models) == 2 {
					select {
					case modelsPublished <- struct{}{}:
					default:
					}
				}
			}
		}))
	t.Cleanup(func() {
		if err := server.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	apply(cfg)
	// A fresh store serves the built-in verified PAYG tariff. The fixture withdraws it to exercise the admission failure.
	var embeddingRateMissing atomic.Bool
	bootstrapEmbeddingRate := server.arkRuntime.EmbeddingRateAt
	server.arkRuntime.EmbeddingRateAt = func(at time.Time) (arkplan.EmbeddingRate, bool) {
		if embeddingRateMissing.Load() || bootstrapEmbeddingRate == nil {
			return arkplan.EmbeddingRate{}, false
		}
		return bootstrapEmbeddingRate(at)
	}
	rates, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "ark_embeddings", "pricing.md"))
	if err != nil {
		t.Fatal(err)
	}
	var malformedRate bool
	do := func(method, path, key, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:12345"
		if strings.HasSuffix(path, "/sync-official-rates") {
			req = req.WithContext(context.WithValue(req.Context(), "cliproxy.roundtripper", arkFixtureTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://ark.volcengine.com/region:cn-beijing/docs/model-pricing.md" {
					t.Error("PAYG rate sync used the wrong source")
				}
				doc := rates
				if malformedRate {
					doc = []byte("# 知识库\n|doubao-embedding-vision |0.01 |0.02 |\n")
				}
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(doc))}, nil
			})))
		}
		res := httptest.NewRecorder()
		server.Handler().ServeHTTP(res, req)
		return res
	}
	has := func(res *httptest.ResponseRecorder, code int, expected string) gjson.Result {
		t.Helper()
		if res.Code != code || !strings.Contains(res.Body.String(), expected) {
			t.Fatalf("wanted HTTP %d containing %q, got %d %s", code, expected, res.Code, res.Body)
		}
		return gjson.ParseBytes(res.Body.Bytes())
	}
	post := func(path, key, body string) *httptest.ResponseRecorder { return do(http.MethodPost, path, key, body) }
	get := func(path, key string) *httptest.ResponseRecorder { return do(http.MethodGet, path, key, "") }
	patch := func(path, body string) *httptest.ResponseRecorder { return do(http.MethodPatch, path, admin, body) }
	models := fmt.Sprintf(`[{"name":%q,"alias":"text","operations":["embeddings"]},{"name":%q,"alias":"joint","operations":["multimodal-embeddings"]}]`, arkplan.EmbeddingModel, arkplan.EmbeddingModel)
	has(patch(management+"/openai-compatibility", fmt.Sprintf(`{"provider_id":%q,"expected_models":[],"value":{"models":%s}}`, provider, models)), 200, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	select {
	case <-modelsPublished:
	case <-ctx.Done():
		t.Fatal("saved embedding models were not published")
	}
	has(patch(management+"/openai-compatibility", fmt.Sprintf(`{"provider_id":%q,"value":{"protocol":"ark-agent-plan","ark-payg":null}}`, provider)), 409, "cannot switch Ark billing modes")
	has(patch(management+"/openai-compatibility", fmt.Sprintf(`{"provider_id":%q,"value":{"api-key-entries":[{"api-key":"fixture-plan-key"}]}}`, provider)), 400, "shares a credential")
	has(get(management+"/openai-compatibility", admin), 200, `"operations":["multimodal-embeddings"]`)
	has(get(settings, admin), 200, `"unit":"CNY"`)
	has(get(management+"/ark-upstreams/"+planProvider, admin), 200, `"unit":"AFP"`)
	has(get(management+"/provider-overview", admin), 200, `"unit":"CNY"`)
	// The built-in tariff is published before any sync, so a new PAYG connection never waits for a rate catalog.
	has(get(settings, admin), 200, `"model":"`+arkplan.EmbeddingModel+`","cny_per_million_text_tokens":"0.7","cny_per_million_image_tokens":"1.8"`)
	has(get(settings, admin), 200, `"version":"bootstrap-`)
	inventory := get("/v1/models", user)
	has(inventory, 200, `"id":"vector-text"`)
	has(inventory, 200, `"id":"vector-joint"`)
	planInventory := get("/v1/models", "test-embedding-plan-only")
	has(planInventory, 200, `"id":"plan-image"`)
	if strings.Contains(planInventory.Body.String(), "vector-text") || strings.Contains(planInventory.Body.String(), "vector-joint") {
		t.Fatal("the Plan-only user received PAYG aliases")
	}

	text := func(key, input string) *httptest.ResponseRecorder {
		return post(textRoute, key, `{"model":"vector-text","dimensions":1024,"input":`+input+`}`)
	}
	joint := func(content string) *httptest.ResponseRecorder {
		return post(jointRoute, user, `{"model":"vector-joint","instructions":"joint fixture","input":`+content+`}`)
	}
	allocation := settings + "/allocations/vector-user"
	has(text(user, `"alpha"`), 403, "ark_allocation_missing")
	has(patch(allocation, `{"expected_allocation":null,"allocation":"0"}`), 200, `"allocation":"0"`)
	embeddingRateMissing.Store(true)
	has(text(user, `"alpha"`), 503, "ark_rate_unavailable")
	embeddingRateMissing.Store(false)
	has(post(settings+"/sync-official-rates", admin, "{}"), 200, `"synced":true`)
	malformedRate = true
	has(post(settings+"/sync-official-rates", admin, "{}"), 200, `"synced":false`)
	has(get(settings, admin), 200, `"cny_per_million_image_tokens":"1.8"`)
	has(text(user, `"alpha"`), 429, "Client monthly CNY allocation is exhausted")
	has(patch(allocation, `{"expected_allocation":"0","allocation":"2"}`), 200, `"allocation":"2"`)
	has(get(settings, admin), 200, `"vector-user":"2"`)
	has(text("test-embedding-unallocated", `"alpha"`), 403, "ark_allocation_missing")
	has(text("test-embedding-plan-only", `"alpha"`), 403, "provider_not_allowed")
	has(post(textRoute, user, `{"model":"vector-joint","input":"alpha"}`), 400, "model_operation_not_supported")
	has(post(jointRoute, user, `{"model":"vector-text","input":[{"type":"text","text":"alpha"}]}`), 400, "model_operation_not_supported")
	has(post(textRoute, user, `{"model":"plan-image","input":"alpha"}`), 400, "")
	// An Agent Plan connection passes the connection check and is then validated against its own saved model operation.
	has(post(management+"/ark-upstreams/"+planProvider+"/embeddings", admin, `{"model":"x","input":"alpha"}`), 400, "select a saved model operation")
	has(post("/v1/chat/completions", user, `{"model":"vector-text","messages":[{"role":"user","content":"alpha"}]}`), 400, "model_operation_not_supported")
	has(post(textRoute, user, `{"model":"vector-text","dimensions":768,"input":"alpha"}`), 400, "dimensions")
	has(post(textRoute, user, `{"model":"vector-text","encoding_format":"null","input":"alpha"}`), 400, "encoding_format")
	has(text(user, `[1,2]`), 400, "array of strings")
	has(joint(`[{"type":"text","image_url":{"url":"https://fixture.invalid/image.png"}}]`), 400, "matching its type")
	if calls.Load() != 0 || planCalls.Load() != 0 {
		t.Fatalf("denied request reached upstream, PAYG %d and Plan %d", calls.Load(), planCalls.Load())
	}
	probe := fmt.Sprintf(`{"model":%q,"key_index":0,"dimensions":1024,"input":"alpha"}`, arkplan.EmbeddingModel)
	has(post(settings+"/embeddings", admin, probe), 200, `"dimensions":1024`)
	batchRes := text(user, `["beta","alpha"]`)
	batch := has(batchRes, 200, `"model":"vector-text"`)
	if batch.Get("data.#").Int() != 2 || !batch.Get("data.0.index").Exists() || batch.Get("data.0.index").Int() != 0 ||
		batch.Get("data.1.index").Int() != 1 || batch.Get("data.0.embedding.#").Int() != 1024 ||
		batch.Get("data.0.embedding.0").Float() != -0.5 || batch.Get("data.1.embedding.0").Float() != 0.25 || batch.Get("usage.total_tokens").Int() != 18 {
		t.Fatal("batch order, index, dimensions, embedding, or usage did not match")
	}
	base64Result := has(post(textRoute, user, `{"model":"vector-text","input":"alpha","encoding_format":"base64"}`), 200, `"model":"vector-text"`)
	vector, err := base64.StdEncoding.DecodeString(base64Result.Get("data.0.embedding").String())
	if err != nil || len(vector) != 4*2048 || binary.LittleEndian.Uint32(vector) != math.Float32bits(0.25) {
		t.Fatal("base64 response is not an OpenAI-compatible float32 vector")
	}
	image := `{"type":"image_url","image_url":{"url":"https://fixture.invalid/image.png"}}`
	pureImage := has(joint("["+image+"]"), 200, `"image_tokens":90`)
	if pureImage.Get("data.embedding.#").Int() != 2048 || pureImage.Get("data.index").Exists() {
		t.Fatal("multimodal response did not contain exactly one joint vector")
	}
	jointRes := joint(`[{"type":"text","text":"joint"},` + image + "]")
	has(jointRes, 200, `"image_tokens":100`)
	has(joint(`[{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}]`), 200, `"image_tokens":90`)
	has(joint(`[{"type":"text","text":"alpha"}]`), 200, `"text_tokens":7`)
	has(text(user, `"zero"`), 200, `"total_tokens":0`)
	before := calls.Load()
	has(text(user, `["alpha","reject","beta"]`), 400, "ark_upstream_rejected")
	if calls.Load() != before+2 {
		t.Fatal("partially completed batch was repeated or executed past rejection")
	}
	unknown := joint(`[{"type":"text","text":"unknown-usage"},` + image + "]")
	has(unknown, 502, "ark_embedding_usage_unobserved")
	if strings.Contains(unknown.Body.String(), "fixture-upstream") {
		t.Fatal("upstream response leaked through unknown usage error")
	}
	before = calls.Load()
	has(text(user, `"uncertain"`), 502, "ark_embedding_usage_unobserved")
	if calls.Load() != before+1 {
		t.Fatal("ambiguous upstream outcome was retried")
	}
	has(text(user, `"malformed-vector"`), 502, "ark_embedding_response_invalid")
	before = calls.Load()
	has(text(user, `"retry"`), 200, `"total_tokens":7`)
	if calls.Load() != before+2 || retried.Load() != 2 || planCalls.Load() != 0 {
		t.Fatalf("retry crossed billing mode or did not stay on PAYG credentials: PAYG %d, Plan %d, rejected PAYG %d", calls.Load()-before, planCalls.Load(), retried.Load())
	}
	has(text(user, `"all-auth-reject"`), 401, "ark_upstream_auth")
	if planCalls.Load() != 0 {
		t.Fatal("exhausting Ark PAYG credentials attempted a Plan call")
	}
	query := "?provider=" + provider + "&tenant=embedding&unit=CNY&billing_status="
	history := get(management+"/usage-history/requests"+query+"settled", admin)
	has(history, 200, `"charged":"0.0001828"`)
	for _, entry := range []struct {
		charge string
		count  int
	}{{"0.0000126", 1}, {"0.0001828", 1}, {"0.000162", 2}, {"0.0000049", 5}, {"0", 1}} {
		if got := strings.Count(history.Body.String(), `"charged":"`+entry.charge+`"`); got != entry.count {
			t.Fatalf("charge %s count %d, wanted %d: %s", entry.charge, got, entry.count, history.Body)
		}
	}
	has(history, 200, `"version":"official-`)
	has(history, 200, `"image_input_tokens":100`)
	pending := get(management+"/usage-history/requests"+query+"pending", admin)
	has(pending, 200, "ark_embedding_usage_unobserved")
	if strings.Count(pending.Body.String(), `"reason":"ark_embedding_usage_unobserved"`) != 2 {
		t.Fatalf("missing or duplicate pending reservations: %s", pending.Body)
	}
	options := get("/v0/usage-board/options?tenant=embedding", board)
	has(options, 200, `"unit":"CNY"`)
	summary := get("/v0/usage-board/usage-history/summary"+query+"settled", board)
	has(summary, 200, `"charged_by_unit":{"CNY":"0.0005439"}`)
	has(summary, 200, `"client_id":"vector-user"`)
	has(summary, 200, `"tenant_id":"embedding"`)
	other := get("/v0/usage-board/usage-history/summary"+strings.Replace(query, "tenant=embedding", "tenant=unrelated", 1)+"settled", board)
	if strings.Contains(other.Body.String(), "0.0005439") {
		t.Fatal("cross-tenant CNY leaked")
	}
	if evidence := os.Getenv("ARK_EMBEDDINGS_EVIDENCE_DIR"); evidence != "" {
		for name, sample := range map[string]*httptest.ResponseRecorder{
			"batch": batchRes, "joint": jointRes, "pending": pending, "history": history, "board": summary,
			"provider-denied": text("test-embedding-plan-only", `"alpha"`),
		} {
			if err := os.WriteFile(filepath.Join(evidence, name+".json"), sample.Body.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if os.Getenv("ARK_EMBEDDINGS_BROWSER") == "1" {
		preview := httptest.NewServer(server.Handler())
		defer preview.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		root := filepath.Join("..", "..")
		cmd := exec.CommandContext(ctx, "node", "test/fixtures/ark_embeddings/browser.mjs", preview.URL, dir, upstream.URL+"/api/v3")
		cmd.Dir = root
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("embedding browser acceptance: %v\n%s", err, output)
		}
		t.Logf("embedding browser acceptance:\n%s", output)
	}
}
