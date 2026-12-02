package management

import (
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

func TestPlanManagementSeparatesLegacyCredentialsAndRequiresAdmin(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "fixture-management-secret")
	dir := t.TempDir()
	planDir := filepath.Join(dir, "codex-plan-v1")
	if err := os.MkdirAll(planDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(planDir, "legacy.json"), []byte(`{"type":"codex","access_token":"fixture-sensitive-token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(&config.Config{AuthDir: dir}, filepath.Join(dir, "config.yaml"), nil)
	router := gin.New()
	admin := router.Group("/plan", h.Middleware())
	admin.GET("/status", h.GetPlanConnections)
	admin.POST("/start", h.StartPlanSignIn)
	admin.POST("/callback", h.CompletePlanSignIn)
	admin.POST("/:id/confirmation", h.ConfirmPlanDeployment)
	request := func(method, path, key, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s = %d want %d: %s", method, path, rec.Code, status, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "fixture-sensitive-token") || strings.Contains(rec.Body.String(), "access_token") {
			t.Fatal("credentials exposed by management")
		}
		return rec.Body.String()
	}
	request(http.MethodGet, "/plan/status", "fixture-client-secret", "", http.StatusUnauthorized)
	body := request(http.MethodGet, "/plan/status", "fixture-management-secret", "", http.StatusOK)
	if !strings.Contains(body, `"identity_verified":false`) || !strings.Contains(body, `"plan_authorized":false`) {
		t.Fatal("legacy credentials upgraded without verification")
	}
	request(http.MethodPost, "/plan/start", "fixture-management-secret", `{}`, http.StatusBadRequest)
	start := request(http.MethodPost, "/plan/start", "fixture-management-secret", `{"manual_callback":true}`, http.StatusOK)
	var flow struct {
		State string `json:"state"`
	}
	if json.Unmarshal([]byte(start), &flow) != nil || flow.State == "" {
		t.Fatal("remote sign-in did not return a pending flow")
	}
	request(http.MethodPost, "/plan/callback", "fixture-client-secret",
		`{"state":"untrusted","redirect_url":"http://127.0.0.1:1455/auth/callback?state=untrusted&code=test"}`, http.StatusUnauthorized)
	request(http.MethodPost, "/plan/callback", "fixture-management-secret",
		`{"state":"untrusted","redirect_url":"http://127.0.0.1:1455/auth/callback?state=untrusted&code=test"}`, http.StatusBadRequest)
	request(http.MethodPost, "/plan/legacy/confirmation", "fixture-management-secret", `{"confirmed":true,"evidence":""}`, http.StatusBadRequest)
}
