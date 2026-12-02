package management

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestRejectedNativePrefixSavePreservesDiskAndRuntimeConfiguration(t *testing.T) {
	cfg := &config.Config{OpenAICompatibility: []config.OpenAICompatibility{{Name: "Existing provider", BaseURL: "https://example.test/v1", Prefix: "team", Models: []config.OpenAICompatibilityModel{{Name: "original"}}}}}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("auth-dir: ''\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveConfigPreserveComments(path, cfg); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(cfg, path, nil)
	router := gin.New()
	router.PUT("/codex-api-key", h.PutCodexKeys)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/codex-api-key", strings.NewReader(`[{"api-key":"fixture","base-url":"https://example.test/v1","prefix":"team","models":[{"name":"different-model"}]}]`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Existing provider") {
		t.Fatalf("conflict lost its owner: %d %s", rec.Code, rec.Body.String())
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || len(h.cfg.CodexKey) != 0 || len(cfg.CodexKey) != 0 {
		t.Fatal("rejected save changed disk or live config")
	}
}

func TestLegacyCompatibilityPUTRenameKeepsPermissionsAcrossJSONRoundTrip(t *testing.T) {
	cfg := &config.Config{SDKConfig: config.SDKConfig{Clients: []config.ClientConfig{{ID: "member", APIKey: "fixture-client", AllowedProviders: []string{"openai-compatible-original"}}}}, OpenAICompatibility: []config.OpenAICompatibility{{Name: "Original", BaseURL: "https://example.test/v1", Prefix: "team", APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "fixture-upstream"}}, Models: []config.OpenAICompatibilityModel{{Name: "model"}}}}}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("auth-dir: ''\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveConfigPreserveComments(path, cfg); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(cfg, path, nil)
	router := gin.New()
	router.PUT("/compat", h.PutOpenAICompat)
	response := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/compat", strings.NewReader(`[{"name":"Renamed","base-url":"https://example.test/v1","prefix":"renamed","api-key-entries":[{"api-key":"fixture-upstream"}],"models":[{"name":"model"}]}]`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("legacy rename failed: %d %s", response.Code, response.Body.String())
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.OpenAICompatibility[0].ProviderKey() != "openai-compatible-original" || loaded.Clients[0].AllowedProviders[0] != "openai-compatible-original" || loaded.OpenAICompatibility[0].Name != "Renamed" {
		t.Fatal("legacy JSON PUT rename changed stable permissions")
	}
}
