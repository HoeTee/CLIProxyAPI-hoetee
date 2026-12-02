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
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func quotaPolicyFixture(t *testing.T) (*Handler, *gin.Engine, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	raw := `clients:
  - id: alice
    api-key: fixture-client-secret
    quotas:
      codex: {weekly-credits: "4"}
      glm: {five-hour-points: "4", weekly-points: "4"}
      deepseek: {limit-cny: "0.10"}
  - id: disabled
    api-key: fixture-disabled-secret
    disabled: true
    quotas:
      codex: {weekly-credits: "6"}
      glm: {five-hour-points: "6", weekly-points: "6"}
  - id: zero
    api-key: fixture-zero-secret
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      weekly-credits: "10"
      account-protection: {stop-used-percent: 90}
    glm-key-quota:
      enabled: true
      five-hour-points: "10"
      weekly-points: "10"
      allowed-models: [glm-5.3]
`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(cfg, path, nil)
	h.SetConfigReloadHook(func(_ context.Context, next *config.Config) { h.SetConfig(next) })
	h.SetQuotaPolicyState(func(_ context.Context, _ string, _ *config.Config) (QuotaRuntimeState, error) {
		return QuotaRuntimeState{Applied: true, Active: true}, nil
	})
	router := gin.New()
	router.GET("/policies/:provider", h.GetProviderQuotaPolicy)
	router.PATCH("/policies/:provider", h.PatchProviderQuotaPolicy)
	router.GET("/quotas", h.GetDeepSeekClientQuotas)
	router.PATCH("/quotas", h.PatchDeepSeekClientQuota)
	return h, router, path
}

func policyCall(t *testing.T, router *gin.Engine, method, path, body string, status int) map[string]json.RawMessage {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s %s: %d, want %d: %s", method, path, rec.Code, status, rec.Body.String())
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func policyRevision(t *testing.T, router *gin.Engine, provider string) string {
	t.Helper()
	out := policyCall(t, router, http.MethodGet, "/policies/"+provider, "", http.StatusOK)
	var revision string
	if err := json.Unmarshal(out["revision"], &revision); err != nil || revision == "" {
		t.Fatal("missing revision")
	}
	return revision
}

func TestDeepSeekClientQuotaDashboard(t *testing.T) {
	h, router, path := quotaPolicyFixture(t)
	revision := policyRevision(t, router, "deepseek")
	out := policyCall(t, router, http.MethodGet, "/quotas", "", http.StatusOK)
	var rows []providerPolicyClient
	if json.Unmarshal(out["clients"], &rows) != nil || len(rows) != 3 {
		t.Fatal("zero and disabled clients must remain visible")
	}
	for _, row := range rows {
		if strings.Contains(string(row.Policy), "fixture-") {
			t.Fatal("credential leaked")
		}
	}
	ledgerPath := filepath.Join(filepath.Dir(path), "usage.ndjson")
	const ledger = "{\"client_id\":\"alice\",\"cost_cny\":0.09}\n"
	if err := os.WriteFile(ledgerPath, []byte(ledger), 0600); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"alice","expected_revision":"` + revision + `","policy":{"limit-cny":"0"}}`
	policyCall(t, router, http.MethodPatch, "/quotas", body, http.StatusOK)
	disk, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	amount, errAmount := disk.Clients[0].Quotas.DeepSeek.Amount()
	if errAmount != nil || amount != 0 {
		t.Fatal("zero quota must save as disabled allowance")
	}
	if got, err := os.ReadFile(ledgerPath); err != nil || string(got) != ledger {
		t.Fatal("quota edit altered historical liability")
	}
	policyCall(t, router, http.MethodPatch, "/quotas", body, http.StatusConflict)
	h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
		return QuotaRuntimeState{Reason: "ledger pending"}, nil
	})
	out = policyCall(t, router, http.MethodGet, "/quotas", "", http.StatusOK)
	if string(out["applied_revision"]) != `""` || string(out["active"]) != "false" {
		t.Fatal("saved configuration falsely reported as applied")
	}
}

func TestProviderQuotaAtomicTotalsIncludeDisabled(t *testing.T) {
	_, router, path := quotaPolicyFixture(t)
	revision := policyRevision(t, router, "codex")
	out := policyCall(t, router, http.MethodPatch, "/policies/codex", `{"expected_revision":"`+revision+`","clients":[{"id":"alice","policy":{"weekly-credits":"5"}}]}`, http.StatusOK)
	assessment := decodeQuotaAssessment(t, out)
	if len(assessment.Warnings) != 1 || assessment.Warnings[0].Code != "quota.allocations_exceed_local" ||
		assessment.Warnings[0].Excess.String() != "1" || assessment.Dimensions[0].Allocated.String() != "11" {
		t.Fatalf("disabled client allocation absent from warning: %+v", assessment)
	}
	if string(out["saved_revision"]) != string(out["applied_revision"]) {
		t.Fatal("accepted runtime revision missing")
	}
	disk, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if disk.Clients[0].Quotas.Codex.WeeklyCredits.String() != "5" || disk.Clients[1].Quotas.Codex.WeeklyCredits.String() != "6" {
		t.Fatal("atomic allocation did not preserve disabled user")
	}
	revision = policyRevision(t, router, "codex")
	out = policyCall(t, router, http.MethodPatch, "/policies/codex", `{"expected_revision":"`+revision+`","policy":{"weekly-credits":"11"}}`, http.StatusOK)
	if len(decodeQuotaAssessment(t, out).Warnings) != 0 {
		t.Fatal("allocations exactly equal to the local ceiling should not warn")
	}
	revision = policyRevision(t, router, "glm-coding-plan")
	policyCall(t, router, http.MethodPatch, "/policies/glm-coding-plan", `{"expected_revision":"`+revision+`","clients":[{"id":"alice","policy":{"five-hour-points":"4.0000000001","weekly-points":"4"}}]}`, http.StatusBadRequest)
	out = policyCall(t, router, http.MethodPatch, "/policies/glm-coding-plan", `{"expected_revision":"`+revision+`","clients":[{"id":"alice","policy":{"five-hour-points":"4.000000001","weekly-points":"4"}}]}`, http.StatusOK)
	warnings := decodeQuotaAssessment(t, out).Warnings
	if len(warnings) != 1 || warnings[0].Excess.String() != "0.000000001" || warnings[0].Dimension != "five-hour-points" {
		t.Fatalf("fractional overcommit warning lost precision: %+v", warnings)
	}
}
