package management

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type glmRateDoerFunc func(*http.Request) (*http.Response, error)

func (f glmRateDoerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func glmModelIntentFixture(t *testing.T) *config.Config {
	t.Helper()
	cfg := &config.Config{}
	cfg.OpenAICompatibility = []config.OpenAICompatibility{{Name: glmquota.ProviderName, BaseURL: glmquota.CodingURL,
		Models:        []config.OpenAICompatibilityModel{{Name: "glm-5.3", Alias: "team-glm"}, {Name: "glm-5.3-flash"}},
		APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "fixture-key"}}}}
	p := config.ProviderQuotaPolicy{Enabled: true, AccountID: "fixture-account", PoolID: "fixture-pool", LedgerPath: filepath.Join(t.TempDir(), "ledger.ndjson"),
		FiveHourPoints: quotameter.Amount(100 * quotameter.Scale), WeeklyPoints: quotameter.Amount(500 * quotameter.Scale), Reservation: quotameter.Amount(quotameter.Scale),
		WeeklyAnchor: time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC), AllowedModels: []string{"glm-5.3"}}
	if err := quotaSetupSetPolicy(cfg, "glm-key-quota", p); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestGLMModelInventorySavePreservesRestrictionsAndMoney(t *testing.T) {
	cfg := glmModelIntentFixture(t)
	oldPolicy, _ := cfg.QuotaPolicy("glm-coding-plan")
	next := cfg.CloneForRuntime()
	next.OpenAICompatibility[0].Models = append(next.OpenAICompatibility[0].Models, config.OpenAICompatibilityModel{Name: "glm-5.4", Alias: "next-glm"})
	if err := reconcileGLMModelIntent(cfg, next); err != nil {
		t.Fatal(err)
	}
	p, _ := next.QuotaPolicy("glm-coding-plan")
	if !reflect.DeepEqual(p.AllowedModels, []string{"glm-5.3", "glm-5.3-flash", "glm-5.4"}) {
		t.Fatalf("intent=%v", p.AllowedModels)
	}
	p.AllowedModels = oldPolicy.AllowedModels
	if !reflect.DeepEqual(p, oldPolicy) {
		t.Fatal("model inventory save changed account, budgets or ledger identity")
	}
	unchanged := next.CloneForRuntime()
	unchanged.OpenAICompatibility = append(unchanged.OpenAICompatibility, config.OpenAICompatibility{Name: "unrelated", BaseURL: "https://example.invalid/v1"})
	before, _ := json.Marshal(next.Plugins)
	if err := reconcileGLMModelIntent(next, unchanged); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(unchanged.Plugins)
	if !bytes.Equal(before, after) {
		t.Fatal("non-GLM save rewrote existing policy")
	}
	removed := next.CloneForRuntime()
	removed.OpenAICompatibility[0].Models = removed.OpenAICompatibility[0].Models[1:]
	if err := reconcileGLMModelIntent(next, removed); err != nil {
		t.Fatal(err)
	}
	p, _ = removed.QuotaPolicy("glm-coding-plan")
	if !reflect.DeepEqual(p.AllowedModels, []string{"glm-5.3-flash", "glm-5.4"}) {
		t.Fatalf("removed model remained enabled: %v", p.AllowedModels)
	}
}

func TestGLMRateSyncPublishesOnlyVerifiedRatesAndRetainsLastGood(t *testing.T) {
	cfg := glmModelIntentFixture(t)
	cfg.OpenAICompatibility[0].Models = append(cfg.OpenAICompatibility[0].Models, config.OpenAICompatibilityModel{Name: "glm-5.4"}, config.OpenAICompatibilityModel{Name: "glm-5.5"})
	catalogPath := filepath.Join(t.TempDir(), "rates.json")
	store, err := glmrates.Open(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(cfg, "", nil)
	h.SetGLMRateStore(store)
	router := gin.New()
	router.GET("/rates", h.GetGLMRates)
	router.POST("/rates/sync", h.SyncGLMRates)
	call := func(method, path string) map[string]json.RawMessage {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(`{"url":"https://untrusted.invalid","header":{"Authorization":"fixture-secret"}}`))
		req.Header.Set("Authorization", "Bearer management-fixture")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	assertPriced := func(out map[string]json.RawMessage, model string, want bool) {
		t.Helper()
		var rows []struct {
			Name   string `json:"name"`
			Priced bool   `json:"priced"`
		}
		if err := json.Unmarshal(out["models"], &rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.Name == model {
				if row.Priced != want {
					t.Fatalf("%s priced=%v", model, row.Priced)
				}
				return
			}
		}
		t.Fatalf("missing model %s", model)
	}
	assertPriced(call(http.MethodGet, "/rates"), "glm-5.4", false)
	document, err := os.ReadFile(filepath.Join("..", "..", "..", "glmrates", "testdata", "official-overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	h.glmRateHTTPClient = glmRateDoerFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != glmrates.DocumentURL || req.Header.Get("Authorization") != "" {
			t.Fatalf("untrusted request or leaked credential: %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(document)), Header: make(http.Header)}, nil
	})
	revision := quotaConfigRevision(cfg)
	success := call(http.MethodPost, "/rates/sync")
	if string(success["synced"]) != "true" {
		t.Fatalf("sync failed: %s", success["error"])
	}
	assertPriced(success, "glm-5.4", true)
	assertPriced(success, "glm-5.5", false)
	before, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	h.glmRateHTTPClient = glmRateDoerFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("fixture outage") })
	failed := call(http.MethodPost, "/rates/sync")
	if string(failed["synced"]) != "false" {
		t.Fatal("outage claimed sync success")
	}
	assertPriced(failed, "glm-5.4", true)
	assertPriced(failed, "glm-5.5", false)
	after, _ := os.ReadFile(catalogPath)
	if !bytes.Equal(before, after) {
		t.Fatal("failed sync changed durable rates")
	}
	if revision != quotaConfigRevision(cfg) {
		t.Fatal("rate sync changed permissions, budgets or configuration")
	}
}

func TestGLMExplicitEmptyModelIntentSurvivesPackageSave(t *testing.T) {
	h, router, _, _ := quotaSetupFixture(t)
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)
	p, err := h.cfg.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	p.AllowedModels = []string{}
	if err := quotaSetupSetPolicy(h.cfg, "glm-key-quota", p); err != nil {
		t.Fatal(err)
	}
	h.SetConfigReloadHook(func(_ context.Context, next *config.Config) { h.SetConfig(next) })
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)
	p, err = h.cfg.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	if p.AllowedModels == nil || len(p.AllowedModels) != 0 {
		t.Fatalf("package save re-enabled explicitly disabled models: %v", p.AllowedModels)
	}
}
