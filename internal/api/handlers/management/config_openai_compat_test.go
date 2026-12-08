package management

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestGetOpenAICompatIncludesDisableCooling(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")

	requestRetry := 0
	disableCooling := true
	h := NewHandlerWithoutConfigFilePath(&config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{
			{
				Name:    "Mimo CN",
				BaseURL: "https://token-plan-cn.xiaomimimo.com/v1",
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{
					{APIKey: "test-key"},
				},
				Models: []config.OpenAICompatibilityModel{
					{Name: "mimo-v2.5", Alias: ""},
				},
				SupportPromptCacheKey: true,
				DisableCooling:        &disableCooling,
				RequestRetry:          &requestRetry,
			},
		},
	}, nil)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v0/management/openai-compatibility", nil)
	h.GetOpenAICompat(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d with body %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var body struct {
		OpenAICompatibility []struct {
			SupportPromptCacheKey *bool `json:"support-prompt-cache-key"`
			DisableCooling        *bool `json:"disable-cooling"`
			RequestRetry          *int  `json:"request-retry"`
		} `json:"openai-compatibility"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(body.OpenAICompatibility) != 1 {
		t.Fatalf("expected 1 openai-compatibility entry, got %d", len(body.OpenAICompatibility))
	}
	if body.OpenAICompatibility[0].SupportPromptCacheKey == nil || !*body.OpenAICompatibility[0].SupportPromptCacheKey {
		t.Fatalf("expected support-prompt-cache-key to be present and true, got %#v", body.OpenAICompatibility[0].SupportPromptCacheKey)
	}
	if body.OpenAICompatibility[0].DisableCooling == nil || !*body.OpenAICompatibility[0].DisableCooling {
		t.Fatalf("expected disable-cooling to be present and true, got %#v", body.OpenAICompatibility[0].DisableCooling)
	}
	if body.OpenAICompatibility[0].RequestRetry == nil || *body.OpenAICompatibility[0].RequestRetry != 0 {
		t.Fatalf("expected request-retry to be present and 0, got %#v", body.OpenAICompatibility[0].RequestRetry)
	}
}

func TestReferencedOpenAICompatibilityProviderSurvivesRejectedRemoval(t *testing.T) {
	const fixture = `openai-compatibility:
  - {name: 'Demo Proxy', base-url: 'https://example.test/v1'}
  - {name: 'Other Proxy', base-url: 'https://example.test/v1'}
clients:
  - {id: alice, api-key: fixture-key, allowed-providers: ['openai-compatible-demo proxy']}
`
	path := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(path, []byte(fixture), 0600); errWrite != nil {
		t.Fatal(errWrite)
	}
	cfg, errLoad := config.LoadConfig(path)
	if errLoad != nil {
		t.Fatal(errLoad)
	}
	h := NewHandler(cfg, path, nil)
	router := gin.New()
	router.GET("/openai-compatibility", h.GetOpenAICompat)
	router.PUT("/openai-compatibility", h.PutOpenAICompat)
	router.PATCH("/openai-compatibility", h.PatchOpenAICompat)
	router.DELETE("/openai-compatibility", h.DeleteOpenAICompat)
	request := func(method, target, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		res := httptest.NewRecorder()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, target, res.Code, status, res.Body.String())
		}
		return res
	}
	for _, attempt := range []struct{ method, target, body string }{
		{http.MethodDelete, "/openai-compatibility?index=0", ""},
		{http.MethodDelete, "/openai-compatibility?name=Demo%20Proxy", ""},
		{http.MethodPut, "/openai-compatibility", `[]`},
		{http.MethodPatch, "/openai-compatibility", `{"index":0,"value":{"base-url":""}}`},
	} {
		request(attempt.method, attempt.target, attempt.body, http.StatusBadRequest)
		loaded := request(http.MethodGet, "/openai-compatibility", "", http.StatusOK)
		var providers struct {
			Entries []struct{ Name string } `json:"openai-compatibility"`
		}
		if errDecode := json.Unmarshal(loaded.Body.Bytes(), &providers); errDecode != nil {
			t.Fatal(errDecode)
		}
		if len(providers.Entries) != 2 || providers.Entries[0].Name != "Demo Proxy" || providers.Entries[1].Name != "Other Proxy" {
			t.Fatalf("rejected mutation left changed providers: %s", loaded.Body.String())
		}
	}
	request(http.MethodPatch, "/openai-compatibility", `{"index":0,"value":{"name":"Renamed Proxy"}}`, http.StatusOK)
	request(http.MethodPatch, "/openai-compatibility", `{"index":0,"value":{"disabled":true}}`, http.StatusOK)
	updated, errLoad := config.LoadConfig(path)
	if errLoad != nil {
		t.Fatal(errLoad)
	}
	if updated.OpenAICompatibility[0].Name != "Renamed Proxy" || updated.OpenAICompatibility[0].ProviderKey() != "openai-compatible-demo proxy" || !updated.OpenAICompatibility[0].Disabled || !slices.Equal(updated.Clients[0].AllowedProviders, []string{"openai-compatible-demo proxy"}) {
		t.Fatal("disabling a referenced provider must preserve the client's allowlist")
	}
}

func TestOpenAICompatMutationsReloadSynchronouslyBeforeHTTP200(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(path, []byte("openai-compatibility: []\n"), 0600); errWrite != nil {
		t.Fatal(errWrite)
	}
	cfg, errLoad := config.LoadConfig(path)
	if errLoad != nil {
		t.Fatal(errLoad)
	}
	h := NewHandler(cfg, path, nil)

	var reloadCount atomic.Int32
	var lastModelCount atomic.Int32
	var lastEntryCount atomic.Int32
	hookFinishedBeforeReturn := false

	h.SetConfigReloadHook(func(_ context.Context, next *config.Config) {
		// Calling SetConfig acquires h.mu; if the handler held h.mu during reload this would deadlock.
		h.SetConfig(next)
		reloadCount.Add(1)
		lastEntryCount.Store(int32(len(next.OpenAICompatibility)))
		if len(next.OpenAICompatibility) > 0 {
			lastModelCount.Store(int32(len(next.OpenAICompatibility[0].Models)))
		} else {
			lastModelCount.Store(0)
		}
		hookFinishedBeforeReturn = true
	})

	router := gin.New()
	router.POST("/openai-compatibility", h.PostOpenAICompat)
	router.PUT("/openai-compatibility", h.PutOpenAICompat)
	router.PATCH("/openai-compatibility", h.PatchOpenAICompat)
	router.DELETE("/openai-compatibility", h.DeleteOpenAICompat)

	call := func(method, target, body string, wantReloads, wantEntries, wantModels int32) {
		t.Helper()
		hookFinishedBeforeReturn = false
		res := httptest.NewRecorder()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s %s returned %d, want 200: %s", method, target, res.Code, res.Body.String())
		}
		if !hookFinishedBeforeReturn {
			t.Fatalf("%s %s returned HTTP 200 before configReloadHook finished", method, target)
		}
		if got := reloadCount.Load(); got != wantReloads {
			t.Fatalf("%s %s reloadCount = %d, want %d", method, target, got, wantReloads)
		}
		if got := lastEntryCount.Load(); got != wantEntries {
			t.Fatalf("%s %s reloaded entries = %d, want %d", method, target, got, wantEntries)
		}
		if got := lastModelCount.Load(); got != wantModels {
			t.Fatalf("%s %s reloaded models = %d, want %d", method, target, got, wantModels)
		}
	}

	call(http.MethodPost, "/openai-compatibility", `{
		"name": "GLM Coding Plan",
		"base-url": "https://open.bigmodel.cn/api/coding/paas/v4",
		"api-key-entries": [{"api-key": "glm-key"}],
		"models": [{"name": "glm-5.3"}]
	}`, 1, 1, 1)

	call(http.MethodPatch, "/openai-compatibility", `{
		"index": 0,
		"value": {
			"models": [{"name": "glm-5.3"}, {"name": "glm-5.3-flash"}, {"name": "glm-5.4"}]
		}
	}`, 2, 1, 3)

	call(http.MethodPut, "/openai-compatibility", `[{
		"name": "DeepSeek",
		"base-url": "https://api.deepseek.com/v1",
		"api-key-entries": [{"api-key": "ds-key"}],
		"models": [{"name": "deepseek-chat"}, {"name": "deepseek-reasoner"}]
	}]`, 3, 1, 2)

	call(http.MethodDelete, "/openai-compatibility?index=0", "", 4, 0, 0)

	// Without a reload hook, mutations must still return HTTP 200 cleanly.
	h.SetConfigReloadHook(nil)
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/openai-compatibility", strings.NewReader(`{
		"name": "No Hook Provider",
		"base-url": "https://example.invalid/v1",
		"api-key-entries": [{"api-key": "k"}],
		"models": [{"name": "m1"}]
	}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("POST without reload hook returned %d, want 200: %s", res.Code, res.Body.String())
	}
}
