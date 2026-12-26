package management

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestProtectedPlanCredentialsCannotUseLegacyManagementAPIs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	secret := []byte(`{"type":"chatgpt-plan-v1","ext_agent_host_id":"fixture-host","access_token":"PLAN_SECRET_NEVER_RETURN","refresh_token":"PLAN_REFRESH_NEVER_RETURN"}`)
	if err := os.WriteFile(filepath.Join(dir, "copied.json"), secret, 0600); err != nil {
		t.Fatal(err)
	}
	manager := coreauth.NewManager(nil, nil, nil)
	if _, err := manager.Register(context.Background(), &coreauth.Auth{ID: "verified-plan", Provider: "codex", Status: coreauth.StatusActive, Metadata: map[string]any{"type": "chatgpt-plan-v1"}, Attributes: map[string]string{"connection_type": "chatgpt-plan-v1"}}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(&config.Config{AuthDir: dir}, "fixture-config.yaml", manager)
	router := gin.New()
	router.GET("/auth-files", h.ListAuthFiles)
	router.GET("/download", h.DownloadAuthFile)
	router.PATCH("/fields", h.PatchAuthFileFields)
	for _, test := range []struct {
		method, url, body string
		status            int
	}{{"GET", "/download?name=copied.json", "", 403}, {"PATCH", "/fields", `{"name":"verified-plan","note":"should reject"}`, 404}} {
		request := httptest.NewRequest(test.method, test.url, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request)
		if w.Code != test.status || strings.Contains(w.Body.String(), "PLAN_SECRET") {
			t.Fatalf("legacy management exposed protected credentials: %d %s", w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/auth-files", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "verified-plan") || strings.Contains(w.Body.String(), "PLAN_SECRET") {
		t.Fatalf("protected registration appeared in legacy list: %s", w.Body.String())
	}
	if err := h.writeAuthFile(context.Background(), "uploaded.json", secret); err == nil {
		t.Fatal("legacy upload imported protected credentials")
	}
	if _, status, err := h.deleteAuthFileByName(context.Background(), "copied.json"); err == nil || status != 403 {
		t.Fatal("legacy delete removed protected credentials")
	}
	if _, err := os.Stat(filepath.Join(dir, "copied.json")); err != nil {
		t.Fatal("protected credential was removed")
	}
}

func TestPlanAuthFileRecordCanBeRenamedDisabledAndRemoved(t *testing.T) {
	dir := t.TempDir()
	planDir := filepath.Join(dir, "codex-plan-v1")
	if err := os.MkdirAll(planDir, 0700); err != nil {
		t.Fatal(err)
	}
	const clientID, subject = "fixture-plan-client", "fixture-plan-subject"
	registrationID := fmt.Sprintf("%x", sha256.Sum256([]byte(clientID+"\x00"+subject)))
	authID := planAuthID(registrationID)
	planPath := filepath.Join(planDir, registrationID+".json")
	for path, data := range map[string]string{
		filepath.Join(planDir, "host.json"):       `{"ext_agent_host_id":"fixture-host"}`,
		planPath:                                  `{"type":"chatgpt-plan-v1","ext_agent_host_id":"fixture-host","client_id":"` + clientID + `","subject":"` + subject + `","access_token":"PLAN_SECRET","refresh_token":"PLAN_REFRESH","id_token":"PLAN_ID_TOKEN"}`,
		filepath.Join(dir, "codex-personal.json"): `{"type":"codex","email":"personal@example.test","access_token":"PERSONAL_SECRET"}`,
		filepath.Join(dir, "codex.ndjson"):        "existing ledger",
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	manager := coreauth.NewManager(nil, nil, nil)
	if _, err := manager.Register(context.Background(), &coreauth.Auth{ID: "codex-personal.json", FileName: "codex-personal.json", Provider: "codex", Attributes: map[string]string{"path": filepath.Join(dir, "codex-personal.json")}, Metadata: map[string]any{"email": "personal@example.test"}}); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(&config.Config{AuthDir: dir}, "fixture-config.yaml", manager)
	h.SetPlanConnectionHook(func(_ context.Context, service *codex.PlanService, id string) error {
		status, err := service.StoredStatus(id)
		if os.IsNotExist(err) || status.Disabled {
			registry.GetGlobalRegistry().UnregisterClient(planAuthID(id))
		}
		return nil
	})
	registry.GetGlobalRegistry().RegisterClient(authID, "codex", []*registry.ModelInfo{{ID: "gpt-6.2-sol"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(authID) })
	router := gin.New()
	router.GET("/auth-files", h.ListAuthFiles)
	router.GET("/auth-files/models", h.GetAuthFileModels)
	router.PATCH("/plan/:id", h.UpdatePlanConnection)
	router.DELETE("/plan/:id", h.RemovePlanConnection)

	request := func(method, path, body string, want int) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, req)
		got := recorder.Body.String()
		if recorder.Code != want || strings.Contains(got, "PLAN_SECRET") || strings.Contains(got, "PLAN_REFRESH") || strings.Contains(got, "PLAN_ID_TOKEN") {
			t.Fatalf("%s %s: %d %s", method, path, recorder.Code, got)
		}
		return got
	}
	page := request(http.MethodGet, "/auth-files?page=2&page_size=1", "", http.StatusOK)
	var listed struct {
		Files []map[string]any `json:"files"`
	}
	if err := json.Unmarshal([]byte(page), &listed); err != nil || len(listed.Files) != 1 {
		t.Fatalf("Plan record did not participate in pagination: %s", page)
	}
	entry := listed.Files[0]
	if entry["id"] != authID || entry["protected"] != true || entry["provider_setup_required"] != true || entry["status"] != "verification_required" {
		t.Fatalf("unexpected legacy Plan row: %+v", entry)
	}
	models := request(http.MethodGet, "/auth-files/models?name="+authID, "", http.StatusOK)
	if !strings.Contains(models, "gpt-6.2-sol") {
		t.Fatalf("Plan models were not available from the list: %s", models)
	}
	response := request(http.MethodPatch, "/plan/"+registrationID, `{"provider_name":"Managed Plan","model_prefix":"managed","model_aliases":[{"name":"gpt-6.2-sol","alias":"writer"}],"disabled":true}`, http.StatusOK)
	if !strings.Contains(response, `"alias":"writer"`) || !strings.Contains(response, `"disabled":true`) || !strings.Contains(response, `"provider_name":"Managed Plan"`) {
		t.Fatalf("Plan settings were not saved: %s", response)
	}
	if len(registry.GetGlobalRegistry().GetModelsForClient(authID)) != 0 {
		t.Fatal("Plan disable did not unpublish models")
	}
	request(http.MethodDelete, "/plan/"+registrationID, "", http.StatusOK)
	request(http.MethodDelete, "/plan/"+registrationID, "", http.StatusOK)
	remaining := request(http.MethodGet, "/auth-files", "", http.StatusOK)
	if strings.Contains(remaining, registrationID) || !strings.Contains(remaining, "codex-personal.json") {
		t.Fatalf("remove affected the wrong connection: %s", remaining)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "codex.ndjson")); err != nil || string(data) != "existing ledger" {
		t.Fatalf("remove changed ledger: %q, %v", data, err)
	}
}

func TestPlanAliasProspectiveNamespace(t *testing.T) {
	status := codex.PlanStatus{RegistrationID: "alias-fixture", PlanProfile: codex.PlanProfile{ProviderName: "Plan", ModelPrefix: "prev"}}
	reg := registry.GetGlobalRegistry()
	id := planAuthID(status.RegistrationID)
	reg.RegisterClient(id, "codex", []*registry.ModelInfo{{ID: "prev-old", RouteModelID: "old", MetadataModelID: "raw"}})
	t.Cleanup(func() { reg.UnregisterClient(id) })
	h := &Handler{cfg: &config.Config{OpenAICompatibility: []config.OpenAICompatibility{{Name: "Owner", Models: []config.OpenAICompatibilityModel{{Name: "TEAM-WRITER"}}}}}}
	profile := codex.PlanProfile{ProviderName: "Plan", ModelPrefix: "team", ModelAliases: []config.OAuthModelAlias{{Name: "raw", Alias: "writer"}}}
	if err := h.validatePlanProfile(status, profile, true); err == nil || !strings.Contains(err.Error(), "Owner") {
		t.Fatalf("conflict: %v", err)
	}
	profile.ModelAliases = nil
	if err := h.validatePlanProfile(status, profile, true); err != nil {
		t.Fatal(err)
	}
}
