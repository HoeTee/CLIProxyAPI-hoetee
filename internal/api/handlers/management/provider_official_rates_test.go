package management

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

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
