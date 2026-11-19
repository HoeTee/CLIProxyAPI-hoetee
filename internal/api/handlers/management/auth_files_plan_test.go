package management

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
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
