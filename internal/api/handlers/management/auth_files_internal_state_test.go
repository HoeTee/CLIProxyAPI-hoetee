package management

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func internalStateFixture(t *testing.T) (*Handler, map[string][]byte) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	manager := coreauth.NewManager(nil, nil, nil)
	files := map[string][]byte{
		"codex-real.json":                      []byte(`{"type":"codex","access_token":"fixture-token"}`),
		"custom.json":                          []byte(`{"type":"plugin-fixture","api_key":"fixture-key"}`),
		"preferences.json":                     []byte(`{"theme":"dark"}`),
		"managed-quota/codex-monitor-one.json": []byte(`{"account_id":"fixture","pool_id":"fixture-pool"}`),
	}
	for name, raw := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		var metadata map[string]any
		if err := json.Unmarshal(raw, &metadata); err != nil {
			t.Fatal(err)
		}
		provider, _ := metadata["type"].(string)
		if provider == "" {
			provider = "unknown"
		}
		_, err := manager.Register(context.Background(), &coreauth.Auth{ID: name, FileName: name, Provider: provider,
			Status: coreauth.StatusActive, Metadata: metadata, Attributes: map[string]string{"path": path, "source": path}})
		if err != nil {
			t.Fatal(err)
		}
	}
	return NewHandler(&config.Config{AuthDir: dir}, "fixture-config.yaml", manager), files
}

func internalStateRequest(t *testing.T, handler gin.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	handler(c)
	return w
}

func TestInternalStateAuthListsExcludeNonCredentials(t *testing.T) {
	h, _ := internalStateFixture(t)
	for _, query := range []string{"", "?page=1&page_size=50", "?name=preferences.json", "?name=managed-quota/codex-monitor-one.json"} {
		w := internalStateRequest(t, h.ListAuthFiles, http.MethodGet, "/auth-files"+query, "")
		if w.Code != 200 {
			t.Fatalf("list: %d %s", w.Code, w.Body.String())
		}
		var result struct {
			Files []map[string]any `json:"files"`
			Total int              `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		want := 2
		if strings.Contains(query, "name=") {
			want = 0
		}
		if len(result.Files) != want {
			t.Errorf("query %s: expected %d credentials, got %d: %s", query, want, len(result.Files), w.Body.String())
		}
		if strings.Contains(query, "page=") && result.Total != want {
			t.Errorf("expected total %d, got %d", want, result.Total)
		}
	}
	models := registry.GetGlobalRegistry()
	models.RegisterClient("custom.json", "plugin-fixture", []*registry.ModelInfo{{ID: "published-alias", MetadataModelID: "upstream-model"}})
	t.Cleanup(func() { models.UnregisterClient("custom.json") })
	w := internalStateRequest(t, h.GetProviderOverview, http.MethodGet, "/provider-overview", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `"id":"unknown"`) {
		t.Errorf("non-credential provider leaked: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `plugin-fixture`) {
		t.Errorf("custom provider missing: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"model_routes":[{"upstream":"upstream-model","public":"published-alias"}]`) {
		t.Errorf("custom model mapping missing: %s", w.Body.String())
	}
	h.authManager = nil
	w = internalStateRequest(t, h.ListAuthFiles, http.MethodGet, "/auth-files?page=1&page_size=50", "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "preferences.json") || !strings.Contains(w.Body.String(), "custom.json") {
		t.Errorf("disk list misclassified JSON: %d %s", w.Code, w.Body.String())
	}
}

func TestInternalStateAuthManagementCannotMutateNonCredentials(t *testing.T) {
	for _, op := range []string{"status", "fields", "models", "delete", "download"} {
		for _, name := range []string{"managed-quota/codex-monitor-one.json", "preferences.json"} {
			t.Run(op+"/"+name, func(t *testing.T) {
				h, original := internalStateFixture(t)
				var w *httptest.ResponseRecorder
				switch op {
				case "status":
					w = internalStateRequest(t, h.PatchAuthFileStatus, http.MethodPatch, "/auth-files/status", `{"name":"`+name+`","disabled":true}`)
				case "fields":
					w = internalStateRequest(t, h.PatchAuthFileFields, http.MethodPatch, "/auth-files/fields", `{"name":"`+name+`","note":"changed"}`)
				case "models":
					w = internalStateRequest(t, h.GetAuthFileModels, http.MethodGet, "/auth-files/models?name="+name, "")
				case "delete":
					w = internalStateRequest(t, h.DeleteAuthFile, http.MethodDelete, "/auth-files?name="+filepath.Base(name), "")
				case "download":
					w = internalStateRequest(t, h.DownloadAuthFile, http.MethodGet, "/auth-files/download?name="+name, "")
				}
				if w.Code == 200 {
					t.Errorf("%s accepted non-credential: %s", op, w.Body.String())
				}
				data, err := os.ReadFile(filepath.Join(h.cfg.AuthDir, filepath.FromSlash(name)))
				if err != nil || !bytes.Equal(data, original[name]) {
					t.Errorf("non-credential bytes changed: %v", err)
				}
				auth, _ := h.authManager.GetByID(name)
				if auth != nil && (auth.Disabled || auth.Metadata["note"] != nil) {
					t.Error("non-credential runtime record mutated")
				}
			})
		}
	}
}

func TestInternalStateAuthUploadAndBulkDeletePreserveOrdinaryJSON(t *testing.T) {
	h, original := internalStateFixture(t)
	w := internalStateRequest(t, h.UploadAuthFile, http.MethodPost, "/auth-files?name=uploaded.json", `{"theme":"light"}`)
	if w.Code == 200 {
		t.Error("ordinary JSON accepted as credential")
	}
	if _, err := os.Stat(filepath.Join(h.cfg.AuthDir, "uploaded.json")); !os.IsNotExist(err) {
		t.Errorf("ordinary JSON written: %v", err)
	}
	w = internalStateRequest(t, h.DeleteAuthFile, http.MethodDelete, "/auth-files?all=true", "")
	if w.Code != 200 {
		t.Fatalf("bulk delete: %d %s", w.Code, w.Body.String())
	}
	for _, name := range []string{"preferences.json", "managed-quota/codex-monitor-one.json"} {
		raw, err := os.ReadFile(filepath.Join(h.cfg.AuthDir, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(raw, original[name]) {
			t.Errorf("bulk delete changed non-credential %s: %v", name, err)
		}
	}
}

func TestInternalStateAuthAliasesCannotBeUsedAsCredentials(t *testing.T) {
	for _, op := range []string{"download", "upload", "multipart", "register", "bulk-delete"} {
		t.Run(op, func(t *testing.T) {
			h, original := internalStateFixture(t)
			target := filepath.Join(h.cfg.AuthDir, "managed-quota", "codex-monitor-one.json")
			alias := filepath.Join(h.cfg.AuthDir, "monitor-alias.json")
			if err := os.Symlink(target, alias); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
			credential := []byte(`{"type":"codex","access_token":"fixture"}`)
			var w *httptest.ResponseRecorder
			switch op {
			case "download":
				w = internalStateRequest(t, h.DownloadAuthFile, http.MethodGet, "/auth-files/download?name=monitor-alias.json", "")
			case "upload":
				w = internalStateRequest(t, h.UploadAuthFile, http.MethodPost, "/auth-files?name=monitor-alias.json", string(credential))
			case "register":
				if err := h.registerAuthFromFile(context.Background(), alias, credential); err == nil {
					t.Error("state alias registered as credential")
				}
			case "multipart":
				var body bytes.Buffer
				writer := multipart.NewWriter(&body)
				file, err := writer.CreateFormFile("file", "monitor-alias.json")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = file.Write(credential); err != nil {
					t.Fatal(err)
				}
				if err = writer.Close(); err != nil {
					t.Fatal(err)
				}
				w = httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/auth-files", &body)
				c.Request.Header.Set("Content-Type", writer.FormDataContentType())
				h.UploadAuthFile(c)
			case "bulk-delete":
				w = internalStateRequest(t, h.DeleteAuthFile, http.MethodDelete, "/auth-files?all=true", "")
			}
			if op != "bulk-delete" && w != nil && w.Code != http.StatusForbidden {
				t.Errorf("alias access: %d %s", w.Code, w.Body.String())
			}
			data, err := os.ReadFile(target)
			if err != nil || !bytes.Equal(data, original["managed-quota/codex-monitor-one.json"]) {
				t.Errorf("state alias changed target: %v", err)
			}
			if _, err = os.Lstat(alias); err != nil {
				t.Errorf("state alias removed: %v", err)
			}
		})
	}
}

func TestInternalStateAuthDisguisedRecordsAreFilteredBySource(t *testing.T) {
	for _, key := range []string{coreauth.AttributePath, coreauth.AttributeSource, coreauth.AttributeVirtualSource} {
		t.Run(key, func(t *testing.T) {
			h, _ := internalStateFixture(t)
			_, err := h.authManager.Register(context.Background(), &coreauth.Auth{ID: "disguised.json", FileName: "disguised.json", Provider: "codex", Status: coreauth.StatusActive,
				Metadata: map[string]any{"type": "codex"}, Attributes: map[string]string{key: filepath.Join(h.cfg.AuthDir, "managed-quota", "codex-monitor-one.json")}})
			if err != nil {
				t.Fatal(err)
			}
			w := internalStateRequest(t, h.ListAuthFiles, http.MethodGet, "/auth-files?page=1&page_size=50", "")
			if strings.Contains(w.Body.String(), "disguised.json") {
				t.Errorf("disguised state listed: %s", w.Body.String())
			}
			w = internalStateRequest(t, h.PatchAuthFileStatus, http.MethodPatch, "/auth-files/status", `{"name":"disguised.json","disabled":true}`)
			if w.Code != 404 {
				t.Errorf("disguised state status: %d %s", w.Code, w.Body.String())
			}
		})
	}
}
