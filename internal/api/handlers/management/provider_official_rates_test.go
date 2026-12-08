package management

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
)

func TestOfficialRateSyncUsesExistingSetupWithoutSavingQuota(t *testing.T) {
	h, router, _ := codexSetupFixture(t, true)
	codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "123"}}, http.StatusOK)
	before, err := os.ReadFile(h.configFilePath)
	if err != nil {
		t.Fatal(err)
	}
	revision := policyRevision(t, router, "codex")

	response := policyCall(t, router, http.MethodPost, "/policies/codex/setup", `{"operation":"sync-official-rates"}`, http.StatusServiceUnavailable)
	if got := string(response["code"]); got != `"quota.rate_catalog_unavailable"` {
		t.Fatalf("official sync should use the rate store, got %s", got)
	}
	policyCall(t, router, http.MethodPost, "/policies/codex/setup", `{"operation":"sync-official-rates","limits":{"weekly-credits":"99"}}`, http.StatusBadRequest)
	policyCall(t, router, http.MethodPost, "/policies/codex/setup", `{"operation":"unknown"}`, http.StatusBadRequest)
	policyCall(t, router, http.MethodPost, "/policies/codex/preview", `{"operation":"sync-official-rates","connection_id":"setup-codex"}`, http.StatusBadRequest)
	policyCall(t, router, http.MethodPost, "/policies/glm-coding-plan/setup", `{"operation":"sync-official-rates"}`, http.StatusServiceUnavailable)

	after, err := os.ReadFile(h.configFilePath)
	if err != nil || string(after) != string(before) || policyRevision(t, router, "codex") != revision {
		t.Fatal("official fee synchronization modified saved quota configuration")
	}
}

func TestGLMRateStatusAndSyncUseCommonQuotaEndpoint(t *testing.T) {
	h, router, path, _ := quotaSetupFixture(t)
	h.SetConfig(glmModelIntentFixture(t))
	store, err := glmrates.Open(filepath.Join(t.TempDir(), "glm-rates.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.SetGLMRateStore(store)
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "glmrates", "testdata", "official-overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	downloads := 0
	h.glmRateHTTPClient = glmRateDoerFunc(func(req *http.Request) (*http.Response, error) {
		downloads++
		if req.URL.String() != glmrates.DocumentURL {
			t.Fatalf("unexpected GLM rate URL %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(doc)), Header: make(http.Header)}, nil
	})
	const endpoint = "/policies/glm-coding-plan"
	var status officialRateStatus
	read := func() officialRateStatus {
		t.Helper()
		var result officialRateStatus
		response := policyCall(t, router, http.MethodGet, endpoint, "", http.StatusOK)
		if err := json.Unmarshal(response["official_rates"], &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	status = read()
	if downloads != 0 || status.Profile != "glm-coding-plan" || !status.CanSync || !status.Bootstrap ||
		status.Snapshot == nil || len(status.Models) != 2 || !status.Models[0].Callable {
		t.Fatalf("quota read did not show cached GLM rates and model readiness: %+v, downloads=%d", status, downloads)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	response := policyCall(t, router, http.MethodPost, endpoint+"/setup", `{"operation":"sync-official-rates"}`, http.StatusOK)
	if string(response["synced"]) != "true" || downloads != 1 {
		t.Fatalf("common quota action did not synchronize GLM rates, downloads=%d: %s", downloads, response["error"])
	}
	var snapshot providerrates.Snapshot
	if err := json.Unmarshal(response["snapshot"], &snapshot); err != nil {
		t.Fatal(err)
	}
	status = read()
	if status.Bootstrap || status.Snapshot == nil || status.Snapshot.Version != snapshot.Version ||
		snapshot.Version == "" || snapshot.LastSuccessAt.IsZero() || downloads != 1 {
		t.Fatalf("common quota action and read disagree: sync=%+v status=%+v", snapshot, status)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("official GLM synchronization modified quota configuration")
	}
}

func TestOfficialRatePolicyReportsBoundProfileAndUnavailableModels(t *testing.T) {
	h, router, _ := codexSetupFixture(t, true)
	store, err := providerrates.Open(filepath.Join(t.TempDir(), "official-rates.json"))
	if err != nil {
		t.Fatal(err)
	}
	h.SetOfficialRateStore(store)
	policyCall(t, router, http.MethodPost, "/policies/codex/setup", `{"operation":"sync-official-rates"}`, http.StatusConflict)
	credential, ok := h.authManager.GetByID("setup-codex")
	if !ok {
		t.Fatal("missing fixture connection")
	}
	credential.Attributes = map[string]string{"plan_type": "self_serve_business_prolite"}
	if _, err = h.authManager.Update(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	models := registry.GetGlobalRegistry()
	models.RegisterClient(credential.ID, "codex", []*registry.ModelInfo{{ID: "gpt-6-luna"}, {ID: "gpt-missing-rate-fixture"}})
	t.Cleanup(func() { models.UnregisterClient(credential.ID) })
	codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "123"}}, http.StatusOK)
	response := policyCall(t, router, http.MethodGet, "/policies/codex", "", http.StatusOK)
	var status officialRateStatus
	if err = json.Unmarshal(response["official_rates"], &status); err != nil {
		t.Fatal(err)
	}
	if status.Profile != providerrates.CodexBusiness || !status.CanSync || status.Snapshot == nil {
		t.Fatalf("expected the bound business rate card, got %+v", status)
	}
	if len(status.MissingRates) != 1 || status.MissingRates[0] != "gpt-missing-rate-fixture" {
		t.Fatalf("expected only the model with no verified rate to be listed, got %v", status.MissingRates)
	}
}

type officialRateRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn officialRateRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestOfficialRateStatusRulesForCodexDeepSeekAndGLM(t *testing.T) {
	t.Run("codex fallback and synced rules", func(t *testing.T) {
		h, router, _ := codexSetupFixture(t, true)
		store, err := providerrates.Open(filepath.Join(t.TempDir(), "codex-rates.json"))
		if err != nil {
			t.Fatal(err)
		}
		h.SetOfficialRateStore(store)
		codexSetupCall(t, router, "setup", map[string]any{"limits": map[string]string{"weekly-credits": "123"}}, http.StatusOK)

		readRules := func() []officialRateRule {
			t.Helper()
			response := policyCall(t, router, http.MethodGet, "/policies/codex", "", http.StatusOK)
			var status officialRateStatus
			if err := json.Unmarshal(response["official_rates"], &status); err != nil {
				t.Fatal(err)
			}
			return status.Rules
		}

		rules := readRules()
		if len(rules) != 3 {
			t.Fatalf("expected 3 built-in Codex rules, got %+v", rules)
		}
		if rules[0].Model != "gpt-6-luna" || rules[0].Unit != "Credits" || rules[0].Basis != "per_1m_tokens" ||
			rules[0].Input != "2.5" || rules[0].CachedInput != "0.25" || rules[0].Output != "12.5" || rules[0].Note != "fast: 2x" {
			t.Fatalf("unexpected Codex fallback rule[0]: %+v", rules[0])
		}
		if rules[1].Model != "gpt-6.1-sol" || rules[2].Model != "gpt-6.2-sol" {
			t.Fatalf("expected Codex rules sorted by model, got %+v", rules)
		}

		codexDoc := `## Token rates
| Model | Input tokens (Credits / 1M) | Cached input tokens (Credits / 1M) | Output tokens (Credits / 1M) |
| --- | --- | --- | --- |
| GPT-6.2 Sol | 60 | 3 | 300 |
| GPT-6.1 Sol | 55 | 2.75 | 275 |
| GPT-6 Luna | 3 | 0.3 | 15 |

## Speed multipliers

Fast
| Model | API | Credits / PAYG |
| --- | --- | --- |
| GPT-6.2 Sol / GPT-6.1 Sol / GPT-6 Luna | 2x | 2x |

Ultrafast
`
		client := &http.Client{Transport: officialRateRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(codexDoc)), Header: make(http.Header)}, nil
		})}
		if _, err := store.Sync(context.Background(), providerrates.CodexPersonal, client); err != nil {
			t.Fatalf("sync codex personal rates: %v", err)
		}
		synced := readRules()
		if len(synced) != 3 || synced[0].Model != "gpt-6-luna" || synced[0].Input != "3" || synced[0].Output != "15" ||
			synced[2].Model != "gpt-6.2-sol" || synced[2].Input != "60" || synced[2].Output != "300" || synced[2].Note != "fast: 2x" {
			t.Fatalf("expected synced Codex rules from store.RatePrices, got %+v", synced)
		}
	})

	t.Run("deepseek fallback and synced standard plus peak rules", func(t *testing.T) {
		h, router, _, _ := quotaSetupFixture(t)
		store, err := providerrates.Open(filepath.Join(t.TempDir(), "deepseek-rates.json"))
		if err != nil {
			t.Fatal(err)
		}
		h.SetOfficialRateStore(store)

		readRules := func() []officialRateRule {
			t.Helper()
			response := policyCall(t, router, http.MethodGet, "/policies/deepseek", "", http.StatusOK)
			var status officialRateStatus
			if err := json.Unmarshal(response["official_rates"], &status); err != nil {
				t.Fatal(err)
			}
			return status.Rules
		}

		rules := readRules()
		if len(rules) != 2 {
			t.Fatalf("expected 2 built-in DeepSeek rules, got %+v", rules)
		}
		if rules[0].Model != "deepseek-flash" || rules[0].Unit != "CNY" || rules[0].Basis != "per_1m_tokens" ||
			rules[0].Input != "1" || rules[0].CachedInput != "0.02" || rules[0].Output != "4" ||
			rules[0].PeakInput != "2" || rules[0].PeakCached != "0.04" || rules[0].PeakOutput != "8" {
			t.Fatalf("unexpected DeepSeek fallback rule[0]: %+v", rules[0])
		}
		if rules[1].Model != "deepseek-v4-pro" || rules[1].Input != "4.5" || rules[1].PeakInput != "9" || rules[1].PeakOutput != "27" {
			t.Fatalf("unexpected DeepSeek fallback rule[1]: %+v", rules[1])
		}

		deepSeekHTML := `<html><body>
<p>高峰时段为北京时间周一至周五 9:00-12:00、14:00-18:00（中国法定节假日除外）。</p>
<table>
  <tr><th>模型</th><th>deepseek-flash</th><th>deepseek-v4-pro</th></tr>
  <tr><td>百万tokens输入（缓存命中）</td><td>空闲时段</td><td>0.03元</td><td>0.20元</td></tr>
  <tr><td>高峰时段</td><td>0.06元</td><td>0.40元</td></tr>
  <tr><td>百万tokens输入（缓存未命中）</td><td>空闲时段</td><td>1.2元</td><td>5元</td></tr>
  <tr><td>高峰时段</td><td>2.4元</td><td>10元</td></tr>
  <tr><td>百万tokens输出</td><td>空闲时段</td><td>4.5元</td><td>15元</td></tr>
  <tr><td>高峰时段</td><td>9元</td><td>30元</td></tr>
</table>
</body></html>`
		client := &http.Client{Transport: officialRateRoundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(deepSeekHTML)), Header: make(http.Header)}, nil
		})}
		if _, err := store.Sync(context.Background(), providerrates.DeepSeek, client); err != nil {
			t.Fatalf("sync deepseek rates: %v", err)
		}
		synced := readRules()
		if len(synced) != 2 || synced[0].Model != "deepseek-flash" || synced[0].Input != "1.2" || synced[0].PeakInput != "2.4" ||
			synced[1].Model != "deepseek-v4-pro" || synced[1].CachedInput != "0.20" || synced[1].PeakCached != "0.40" || synced[1].PeakOutput != "30" {
			t.Fatalf("expected synced DeepSeek rules with peak rates, got %+v", synced)
		}
	})

	t.Run("glm rules from catalog", func(t *testing.T) {
		h, router, _, _ := quotaSetupFixture(t)
		h.SetConfig(glmModelIntentFixture(t))
		store, err := glmrates.Open(filepath.Join(t.TempDir(), "glm-rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		h.SetGLMRateStore(store)
		doc, err := os.ReadFile(filepath.Join("..", "..", "..", "glmrates", "testdata", "official-overview.md"))
		if err != nil {
			t.Fatal(err)
		}
		h.glmRateHTTPClient = glmRateDoerFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(doc)), Header: make(http.Header)}, nil
		})

		policyCall(t, router, http.MethodPost, "/policies/glm-coding-plan/setup", `{"operation":"sync-official-rates"}`, http.StatusOK)
		response := policyCall(t, router, http.MethodGet, "/policies/glm-coding-plan", "", http.StatusOK)
		var status officialRateStatus
		if err := json.Unmarshal(response["official_rates"], &status); err != nil {
			t.Fatal(err)
		}
		if len(status.Rules) != 3 {
			t.Fatalf("expected 3 GLM rules after sync, got %+v", status.Rules)
		}
		if status.Rules[0].Model != "glm-5.3" || status.Rules[0].Unit != "points" || status.Rules[0].Basis != "per_10k_tokens" ||
			status.Rules[0].Input != "6.9" || status.Rules[0].CachedInput != "1.7" || status.Rules[0].Output != "24" || status.Rules[0].Note != "off-peak: 0.5x" {
			t.Fatalf("unexpected GLM rule[0]: %+v", status.Rules[0])
		}
		if status.Rules[1].Model != "glm-5.3-flash" || status.Rules[2].Model != "glm-5.4" || status.Rules[2].Input != "4.6" || status.Rules[2].Output != "16" {
			t.Fatalf("unexpected sorted GLM rules: %+v", status.Rules)
		}
	})
}

func TestArkModalityRatesAtAndEndpointStatus(t *testing.T) {
	store, err := providerrates.Open(filepath.Join(t.TempDir(), "ark-rates.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	modalities := store.ArkModalityRatesAt(now)
	if len(modalities.Chat) != 14 {
		t.Fatalf("expected 14 Ark chat rules, got %d", len(modalities.Chat))
	}
	for _, rule := range modalities.Chat {
		if arkplan.SupportsEmbeddingModel(arkplan.Protocol, rule.Model) {
			t.Fatalf("embedding model %q must not appear in chat modality rules", rule.Model)
		}
	}
	if !slices.IsSortedFunc(modalities.Chat, func(a, b providerrates.ArkChatModalityRule) int {
		if a.Model < b.Model {
			return -1
		}
		if a.Model > b.Model {
			return 1
		}
		return 0
	}) {
		t.Fatalf("expected Ark chat rules to be sorted by model: %+v", modalities.Chat)
	}
	if len(modalities.Embedding) == 0 || modalities.Embedding[0].Model != arkplan.PlanEmbeddingModel ||
		modalities.Embedding[0].Input != "0.5" || modalities.Embedding[0].Output != "0.5" {
		t.Fatalf("unexpected Ark plan embedding rules: %+v", modalities.Embedding)
	}
	if len(modalities.Image) != 3 || modalities.Image[0].Model != arkplan.Model || modalities.Image[0].PerOutput != "60" ||
		modalities.Image[1].Model != "doubao-seedream-5.0-pro" || modalities.Image[1].PerOutput != "150" ||
		modalities.Image[2].Model != "doubao-seedream-5.5" || modalities.Image[2].PerOutput != "65" {
		t.Fatalf("unexpected Ark image rules: %+v", modalities.Image)
	}
	if len(modalities.Audio) != 2 ||
		modalities.Audio[0].Model != arkplan.ASRModel || modalities.Audio[0].Coefficient != "450" || modalities.Audio[0].Basis != "per_hour" ||
		modalities.Audio[1].Model != arkplan.SpeechModel || modalities.Audio[1].Coefficient != "1350" || modalities.Audio[1].Basis != "per_10k_chars" {
		t.Fatalf("unexpected Ark audio rules: %+v", modalities.Audio)
	}
	if len(modalities.Video) != 13 {
		t.Fatalf("expected 13 Ark video rules, got %d: %+v", len(modalities.Video), modalities.Video)
	}

	// Verify GET /ark-upstreams/:provider attaches modality_rates for both ark-agent-plan and ark-payg.
	runtime := &arkplan.Runtime{
		RateAt:          store.ArkRateAt,
		ImageRateAt:     store.ArkImageRateAt,
		ChatRateAt:      store.ArkChatRateAt,
		EmbeddingRateAt: store.ArkEmbeddingRateAt,
		VideoRateAt:     store.ArkVideoRateAt,
		AudioRateAt:     store.ArkAudioRateAt,
	}
	cfg := &config.Config{
		ArkRuntime: func() *arkplan.Runtime { return runtime },
		OpenAICompatibility: []config.OpenAICompatibility{
			{
				Name:       "Ark Plan",
				ProviderID: "ark-plan-1",
				Protocol:   arkplan.Protocol,
				BaseURL:    "https://ark.cn-beijing.volces.com/api/v3",
				ArkPlan:    &arkplan.Settings{AccountID: "acct-plan"},
			},
			{
				Name:       "Ark PAYG",
				ProviderID: "ark-payg-1",
				Protocol:   arkplan.EmbeddingProtocol,
				BaseURL:    "https://ark.cn-beijing.volces.com/api/v3",
				ArkPAYG:    &arkplan.EmbeddingPAYGSettings{AccountID: "acct-payg"},
			},
		},
	}
	h := NewHandler(cfg, "", nil)
	h.SetOfficialRateStore(store)
	router := gin.New()
	router.GET("/ark-upstreams/:provider", h.GetArkUpstreamStatus)

	getStatus := func(providerID string) map[string]json.RawMessage {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/ark-upstreams/"+providerID, nil)
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /ark-upstreams/%s returned %d: %s", providerID, rec.Code, rec.Body.String())
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	planResp := getStatus("ark-plan-1")
	var planModalities providerrates.ArkModalityRates
	if err := json.Unmarshal(planResp["modality_rates"], &planModalities); err != nil {
		t.Fatalf("decode plan modality_rates: %v", err)
	}
	if len(planModalities.Chat) != 14 || len(planModalities.Embedding) == 0 ||
		len(planModalities.Image) != 3 || len(planModalities.Audio) != 2 || len(planModalities.Video) != 13 {
		t.Fatalf("expected all 5 modalities in ark-agent-plan status, got %+v", planModalities)
	}
	if len(planResp["rate"]) == 0 || len(planResp["video_rate"]) == 0 || len(planResp["audio_rates"]) == 0 {
		t.Fatalf("expected existing ark-agent-plan rate fields to remain intact")
	}

	paygResp := getStatus("ark-payg-1")
	var paygModalities providerrates.ArkModalityRates
	if err := json.Unmarshal(paygResp["modality_rates"], &paygModalities); err != nil {
		t.Fatalf("decode payg modality_rates: %v", err)
	}
	if len(paygModalities.Embedding) != 1 || paygModalities.Embedding[0].Model != arkplan.EmbeddingModel ||
		paygModalities.Embedding[0].TextPerMillion != "0.7" || paygModalities.Embedding[0].ImagePerMillion != "1.8" ||
		paygModalities.Embedding[0].Unit != arkplan.EmbeddingUnit {
		t.Fatalf("unexpected ark-payg modality_rates: %+v", paygModalities)
	}
	if len(paygResp["rate"]) == 0 {
		t.Fatalf("expected existing ark-payg rate field to remain intact")
	}
}
