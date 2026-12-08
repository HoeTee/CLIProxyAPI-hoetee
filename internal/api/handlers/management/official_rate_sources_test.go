package management

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
)

type officialRateSourcesResponse struct {
	Sources   map[string]string `json:"sources"`
	Defaults  map[string]string `json:"defaults"`
	Effective map[string]string `json:"effective"`
}

func newOfficialRateSourcesFixture(t *testing.T, cfg *config.Config) (*Handler, *gin.Engine, string, *glmrates.Store, *providerrates.Store) {
	t.Helper()
	t.Setenv("DEEPSEEK_EXTRACTOR_URL", "")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if cfg == nil {
		cfg = &config.Config{}
	}
	if err := os.WriteFile(cfgPath, []byte("port: 8317\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	glmStore, err := glmrates.Open(filepath.Join(dir, "glm-rates.json"))
	if err != nil {
		t.Fatal(err)
	}
	officialStore, err := providerrates.Open(filepath.Join(dir, "official-rates.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(cfg, cfgPath, nil)
	h.SetGLMRateStore(glmStore)
	h.SetOfficialRateStore(officialStore)

	router := gin.New()
	router.GET("/v0/management/official-rate-sources", h.GetOfficialRateSources)
	router.PUT("/v0/management/official-rate-sources", h.PutOfficialRateSources)
	router.GET("/v0/management/provider-quota-policies/glm-coding-plan/rates", h.GetGLMRates)
	router.GET("/v0/management/ark-upstreams/:provider", h.GetArkUpstreamStatus)
	return h, router, cfgPath, glmStore, officialStore
}

func TestOfficialRateSourcesGetDefaults(t *testing.T) {
	_, router, _, _, _ := newOfficialRateSourcesFixture(t, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v0/management/official-rate-sources", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET returned %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	var resp officialRateSourcesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	wantDefaults := map[string]string{
		providerrates.CodexPersonal: providerrates.DefaultSourceURL(providerrates.CodexPersonal),
		providerrates.CodexBusiness: providerrates.DefaultSourceURL(providerrates.CodexBusiness),
		providerrates.DeepSeek:      providerrates.DefaultSourceURL(providerrates.DeepSeek),
		glmquota.ProviderName:       glmrates.DocumentURL,
		arkplan.Protocol:            providerrates.DefaultSourceURL(arkplan.Protocol),
		arkplan.EmbeddingProtocol:   providerrates.DefaultSourceURL(arkplan.EmbeddingProtocol),
		"extractor-url":             glmrates.DefaultExtractorURL,
	}
	if len(resp.Sources) != 7 || len(resp.Defaults) != 7 || len(resp.Effective) != 7 {
		t.Fatalf("expected 7 keys in sources/defaults/effective, got %+v", resp)
	}
	for key, want := range wantDefaults {
		if want == "" {
			t.Fatalf("built-in default for %q is unexpectedly empty", key)
		}
		if got := resp.Sources[key]; got != "" {
			t.Fatalf("sources[%q] = %q, want empty", key, got)
		}
		if got := resp.Defaults[key]; got != want {
			t.Fatalf("defaults[%q] = %q, want %q", key, got, want)
		}
		if got := resp.Effective[key]; got != want {
			t.Fatalf("effective[%q] = %q, want %q", key, got, want)
		}
	}

	// Verify DEEPSEEK_EXTRACTOR_URL env fallback surfaces in effective without mutating sources.
	envExtractor := "https://extractor.example.com/v1/chat/completions"
	t.Setenv("DEEPSEEK_EXTRACTOR_URL", envExtractor)
	recEnv := httptest.NewRecorder()
	router.ServeHTTP(recEnv, httptest.NewRequest(http.MethodGet, "/v0/management/official-rate-sources", nil))
	if recEnv.Code != http.StatusOK {
		t.Fatalf("GET with env extractor returned %d: %s", recEnv.Code, recEnv.Body.String())
	}
	var envResp officialRateSourcesResponse
	if err := json.Unmarshal(recEnv.Body.Bytes(), &envResp); err != nil {
		t.Fatal(err)
	}
	if envResp.Sources["extractor-url"] != "" || envResp.Effective["extractor-url"] != envExtractor || envResp.Defaults["extractor-url"] != glmrates.DefaultExtractorURL {
		t.Fatalf("unexpected env extractor payload: %+v", envResp)
	}
}

func TestOfficialRateSourcesPutPartialUpdateResetAndStatusSurface(t *testing.T) {
	arkRuntime := &arkplan.Runtime{}
	cfg := &config.Config{
		ArkRuntime: func() *arkplan.Runtime { return arkRuntime },
		OpenAICompatibility: []config.OpenAICompatibility{{
			Name:       "Ark Plan",
			ProviderID: "ark-plan-1",
			Protocol:   arkplan.Protocol,
			BaseURL:    "https://ark.cn-beijing.volces.com/api/plan/v3",
			ArkPlan:    &arkplan.Settings{AccountID: "acct-plan"},
		}},
	}
	h, router, cfgPath, glmStore, officialStore := newOfficialRateSourcesFixture(t, cfg)

	reloadCalls := 0
	var reloadedSources config.OfficialRateSourcesConfig
	h.SetConfigReloadHook(func(_ context.Context, next *config.Config) {
		reloadCalls++
		reloadedSources = next.OfficialRateSources
		h.SetConfig(next)
	})

	put := func(body string, wantCode int) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/v0/management/official-rate-sources", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		if rec.Code != wantCode {
			t.Fatalf("PUT %s returned %d, want %d: %s", body, rec.Code, wantCode, rec.Body.String())
		}
		return rec
	}

	// Partial update for glm-coding-plan and extractor-url.
	glmOverride := "https://mirror.example.com/glm/overview.md"
	extractorOverride := "http://127.0.0.1:18080/v1/chat/completions"
	rec := put(`{"glm-coding-plan":" `+glmOverride+` ","extractor-url":"`+extractorOverride+`"}`, http.StatusOK)
	var resp officialRateSourcesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Sources[glmquota.ProviderName] != glmOverride || resp.Effective[glmquota.ProviderName] != glmOverride {
		t.Fatalf("unexpected glm source response: %+v", resp)
	}
	if resp.Sources["extractor-url"] != extractorOverride || resp.Effective["extractor-url"] != extractorOverride {
		t.Fatalf("unexpected extractor response: %+v", resp)
	}
	if glmStore.SourceURL() != glmOverride || glmStore.ConfiguredSourceURL() != glmOverride {
		t.Fatalf("glmRateStore source not updated: effective=%q configured=%q", glmStore.SourceURL(), glmStore.ConfiguredSourceURL())
	}
	if glmStore.ExtractorURL() != extractorOverride || officialStore.ExtractorURL() != extractorOverride {
		t.Fatalf("extractor URL not updated in stores: glm=%q official=%q", glmStore.ExtractorURL(), officialStore.ExtractorURL())
	}
	if reloadCalls != 1 || reloadedSources.GLMCodingPlan != glmOverride || reloadedSources.ExtractorURL != extractorOverride {
		t.Fatalf("reload hook not called synchronously with updated sources: calls=%d sources=%+v", reloadCalls, reloadedSources)
	}

	// Verify persistence in config.yaml.
	rawYAML, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawYAML), glmOverride) || !strings.Contains(string(rawYAML), extractorOverride) {
		t.Fatalf("config.yaml missing persisted official-rate-sources:\n%s", string(rawYAML))
	}

	// Second partial update for ark-agent-plan must preserve glm-coding-plan and extractor-url.
	arkOverride := "https://mirror.example.com/ark/plan.md"
	rec2 := put(`{"ark-agent-plan":"`+arkOverride+`"}`, http.StatusOK)
	var resp2 officialRateSourcesResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Sources[glmquota.ProviderName] != glmOverride || resp2.Sources["extractor-url"] != extractorOverride ||
		resp2.Sources[arkplan.Protocol] != arkOverride || resp2.Effective[arkplan.Protocol] != arkOverride {
		t.Fatalf("partial PUT did not preserve existing overrides: %+v", resp2)
	}
	if officialStore.SourceURL(arkplan.Protocol) != arkOverride {
		t.Fatalf("officialRateStore ark-agent-plan = %q, want %q", officialStore.SourceURL(arkplan.Protocol), arkOverride)
	}

	// Verify GLM rates and Ark upstream status surface source, configured_source, and default_source.
	glmRec := httptest.NewRecorder()
	router.ServeHTTP(glmRec, httptest.NewRequest(http.MethodGet, "/v0/management/provider-quota-policies/glm-coding-plan/rates", nil))
	if glmRec.Code != http.StatusOK {
		t.Fatalf("GET GLM rates returned %d: %s", glmRec.Code, glmRec.Body.String())
	}
	var glmBody map[string]any
	if err := json.Unmarshal(glmRec.Body.Bytes(), &glmBody); err != nil {
		t.Fatal(err)
	}
	if glmBody["source"] != glmOverride || glmBody["configured_source"] != glmOverride || glmBody["default_source"] != glmrates.DocumentURL {
		t.Fatalf("unexpected GLM rate source fields: %+v", glmBody)
	}
	glmStatus := glmOfficialRateStatus(glmStore, h.cfg)
	if glmStatus.Source != glmOverride || glmStatus.ConfiguredSource != glmOverride || glmStatus.DefaultSource != glmrates.DocumentURL ||
		glmStatus.Snapshot == nil || glmStatus.Snapshot.Source != glmOverride {
		t.Fatalf("unexpected glmOfficialRateStatus: %+v", glmStatus)
	}

	dsOverride := "https://mirror.example.com/deepseek/pricing"
	put(`{"deepseek":"`+dsOverride+`"}`, http.StatusOK)
	dsStatus := officialRatePolicyStatus(officialStore, h.cfg, nil, "deepseek")
	if dsStatus == nil || dsStatus.Source != dsOverride || dsStatus.ConfiguredSource != dsOverride ||
		dsStatus.DefaultSource != providerrates.DefaultSourceURL(providerrates.DeepSeek) ||
		dsStatus.Snapshot == nil || dsStatus.Snapshot.Source != dsOverride {
		t.Fatalf("unexpected officialRatePolicyStatus for deepseek: %+v", dsStatus)
	}

	arkRec := httptest.NewRecorder()
	router.ServeHTTP(arkRec, httptest.NewRequest(http.MethodGet, "/v0/management/ark-upstreams/ark-plan-1", nil))
	if arkRec.Code != http.StatusOK {
		t.Fatalf("GET Ark status returned %d: %s", arkRec.Code, arkRec.Body.String())
	}
	var arkBody map[string]any
	if err := json.Unmarshal(arkRec.Body.Bytes(), &arkBody); err != nil {
		t.Fatal(err)
	}
	if arkBody["source"] != arkOverride || arkBody["configured_source"] != arkOverride ||
		arkBody["default_source"] != providerrates.DefaultSourceURL(arkplan.Protocol) {
		t.Fatalf("unexpected Ark rate source fields: %+v", arkBody)
	}

	// Reset glm-coding-plan back to built-in default using empty string.
	recReset := put(`{"glm-coding-plan":""}`, http.StatusOK)
	var resetResp officialRateSourcesResponse
	if err := json.Unmarshal(recReset.Body.Bytes(), &resetResp); err != nil {
		t.Fatal(err)
	}
	if resetResp.Sources[glmquota.ProviderName] != "" || resetResp.Effective[glmquota.ProviderName] != glmrates.DocumentURL {
		t.Fatalf("resetting glm-coding-plan failed: %+v", resetResp)
	}
	if resetResp.Sources[arkplan.Protocol] != arkOverride || resetResp.Sources["extractor-url"] != extractorOverride {
		t.Fatalf("resetting glm-coding-plan disturbed unrelated overrides: %+v", resetResp)
	}
	if glmStore.SourceURL() != glmrates.DocumentURL || glmStore.ConfiguredSourceURL() != "" {
		t.Fatalf("glmRateStore was not reset to default: effective=%q configured=%q", glmStore.SourceURL(), glmStore.ConfiguredSourceURL())
	}

	// Verify configured_source is omitted once reset.
	glmRecAfter := httptest.NewRecorder()
	router.ServeHTTP(glmRecAfter, httptest.NewRequest(http.MethodGet, "/v0/management/provider-quota-policies/glm-coding-plan/rates", nil))
	var glmBodyAfter map[string]any
	if err := json.Unmarshal(glmRecAfter.Body.Bytes(), &glmBodyAfter); err != nil {
		t.Fatal(err)
	}
	if _, exists := glmBodyAfter["configured_source"]; exists {
		t.Fatalf("configured_source should be omitted after reset, got %+v", glmBodyAfter["configured_source"])
	}
	if glmBodyAfter["source"] != glmrates.DocumentURL {
		t.Fatalf("GLM source after reset = %v, want %q", glmBodyAfter["source"], glmrates.DocumentURL)
	}
}

func TestOfficialRateSourcesPutRejectsInvalidInputWithoutMutation(t *testing.T) {
	h, router, cfgPath, glmStore, officialStore := newOfficialRateSourcesFixture(t, nil)

	// Seed a valid override first (without reload hook to also verify nil hook safety).
	seedURL := "https://mirror.example.com/deepseek/pricing"
	recSeed := httptest.NewRecorder()
	router.ServeHTTP(recSeed, httptest.NewRequest(http.MethodPut, "/v0/management/official-rate-sources", strings.NewReader(`{"deepseek":"`+seedURL+`"}`)))
	if recSeed.Code != http.StatusOK {
		t.Fatalf("seed PUT failed: %d %s", recSeed.Code, recSeed.Body.String())
	}
	beforeYAML, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	invalidPayloads := []struct {
		name string
		body string
	}{
		{"non-loopback http", `{"deepseek":"http://example.com/pricing"}`},
		{"embedded credentials", `{"codex-personal":"https://user:pass@example.com/pricing.md"}`},
		{"url fragment", `{"glm-coding-plan":"https://example.com/overview.md#section"}`},
		{"unknown field", `{"unknown-provider":"https://example.com/rates.md"}`},
		{"null body", `null`},
		{"trailing json", `{"deepseek":""}{}`},
	}

	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/v0/management/official-rate-sources", strings.NewReader(tc.body))
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("PUT %s returned %d, want 400: %s", tc.name, rec.Code, rec.Body.String())
			}
			if h.cfg.OfficialRateSources.DeepSeek != seedURL {
				t.Fatalf("invalid PUT mutated config: %+v", h.cfg.OfficialRateSources)
			}
			if officialStore.SourceURL(providerrates.DeepSeek) != seedURL {
				t.Fatalf("invalid PUT mutated officialRateStore: %q", officialStore.SourceURL(providerrates.DeepSeek))
			}
			if glmStore.SourceURL() != glmrates.DocumentURL {
				t.Fatalf("invalid PUT mutated glmRateStore: %q", glmStore.SourceURL())
			}
			afterYAML, errRead := os.ReadFile(cfgPath)
			if errRead != nil || string(afterYAML) != string(beforeYAML) {
				t.Fatalf("invalid PUT modified config.yaml")
			}
		})
	}
}

func TestOfficialRateSourcesPutRejectsHomeManagedConfig(t *testing.T) {
	cfg := &config.Config{}
	cfg.Home.Enabled = true
	h, router, cfgPath, glmStore, officialStore := newOfficialRateSourcesFixture(t, cfg)
	beforeYAML, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/v0/management/official-rate-sources", strings.NewReader(`{"glm-coding-plan":"https://mirror.example.com/glm.md"}`))
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("PUT with Home.Enabled returned %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "configuration is managed by Home") {
		t.Fatalf("unexpected 409 body: %s", rec.Body.String())
	}
	if h.cfg.OfficialRateSources.GLMCodingPlan != "" || glmStore.ConfiguredSourceURL() != "" || len(officialStore.ConfiguredSources()) != 0 {
		t.Fatalf("Home-managed PUT mutated config or stores")
	}
	afterYAML, err := os.ReadFile(cfgPath)
	if err != nil || string(afterYAML) != string(beforeYAML) {
		t.Fatalf("Home-managed PUT modified config.yaml")
	}
}
