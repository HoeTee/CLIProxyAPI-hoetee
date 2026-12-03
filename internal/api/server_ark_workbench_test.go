package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestArkWorkbenchPreservesConnectionSettings(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(`
remote-management: {secret-key: workbench-admin}
clients: [{id: studio, api-key: workbench-studio}]
usage-board:
  providers: {openai-compatible-existing: true}
openai-compatibility:
  - name: existing
    protocol: ark-agent-plan
    base-url: http://127.0.0.1:1/api/plan/v3
    api-key-entries:
      - {api-key: workbench-primary, weight: 3, proxy-url: direct}
      - {api-key: workbench-extra, weight: 0, proxy-url: direct}
    ark-plan:
      account-id: established-account
      access-key-env: WORKBENCH_TEST_AK
      secret-key-env: WORKBENCH_TEST_SK
      unknown-quota: allow
      snapshot-ttl-seconds: 777
      monthly-allocations: {studio: "60"}
`), 0600); err != nil {
		t.Fatal(err)
	}
	load := func() *config.Config {
		t.Helper()
		cfg, err := config.LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		cfg.AuthDir = dir
		return cfg
	}
	cfg := load()
	previous := cfg.OpenAICompatibility[0]
	server := NewServer(cfg, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), path,
		WithLocalManagementPassword("workbench-admin"))
	t.Cleanup(func() { _ = server.Stop(context.Background()) })
	write := func(method string, status int, body any) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal("marshal test request")
		}
		r := httptest.NewRequest(method, "/v0/management/openai-compatibility", bytes.NewReader(data))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Authorization", "Bearer workbench-admin")
		r.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, r)
		if out.Code != status {
			t.Fatalf("%s returned %d, want %d", method, out.Code, status)
		}
	}
	patch := func(id string, value map[string]any) {
		t.Helper()
		write(http.MethodPatch, http.StatusOK, map[string]any{"provider_id": id, "value": value})
	}
	patch(previous.ProviderKey(), map[string]any{"name": "renamed"})
	models := []config.OpenAICompatibilityModel{{Name: arkplan.Model, Alias: "workbench-image",
		Operations: []config.ModelOperation{config.OperationImageGeneration}}}
	write(http.MethodPatch, http.StatusOK, map[string]any{
		"provider_id": previous.ProviderKey(), "expected_models": []config.OpenAICompatibilityModel{},
		"value": map[string]any{"models": models},
	})
	current := load().OpenAICompatibility[0]
	if !reflect.DeepEqual(current.APIKeyEntries, previous.APIKeyEntries) ||
		!reflect.DeepEqual(current.ArkPlan, previous.ArkPlan) || !reflect.DeepEqual(current.Models, models) {
		t.Fatal("name or model save changed credentials, Ark settings, or model fields")
	}

	patch(previous.ProviderKey(), map[string]any{"primary-api-key": "workbench-replacement"})
	restarted := load()
	current = restarted.OpenAICompatibility[0]
	wantKeys := previous.APIKeyEntries
	wantKeys[0].APIKey = "workbench-replacement"
	if current.ProviderKey() != previous.ProviderKey() || !reflect.DeepEqual(current.APIKeyEntries, wantKeys) ||
		!reflect.DeepEqual(current.ArkPlan, previous.ArkPlan) || !restarted.UsageBoard.Providers[previous.ProviderKey()] {
		t.Fatal("key replacement changed provider identity, credential metadata, quota, or monitoring")
	}

	create := config.OpenAICompatibility{Name: "vector", Protocol: arkplan.EmbeddingProtocol,
		BaseURL: "http://127.0.0.1:1/api/v3", APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "workbench-vector"}}}
	write(http.MethodPost, http.StatusOK, create)
	payg := load().OpenAICompatibility[1]
	if payg.ArkPAYG == nil || payg.ArkPAYG.AccountID == "" || payg.ArkPlan != nil {
		t.Fatal("new PAYG connection lacks a stable billing binding")
	}
	create.Name = "duplicate-vector"
	write(http.MethodPost, http.StatusConflict, create)
	create.Name, create.Protocol, create.BaseURL = "cross-plan", arkplan.Protocol, "http://127.0.0.1:1/api/plan/v3"
	write(http.MethodPost, http.StatusBadRequest, create)
	patch(payg.ProviderKey(), map[string]any{"primary-api-key": "workbench-vector-replacement"})
	if after := load().OpenAICompatibility[1]; after.ArkPAYG.AccountID != payg.ArkPAYG.AccountID {
		t.Fatal("PAYG key replacement changed the account binding")
	}
}
