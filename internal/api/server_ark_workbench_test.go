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
	"slices"
	"sync"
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
      - {api-key: workbench-last, weight: 1}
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
	var server *Server
	server = NewServer(cfg, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), path,
		WithLocalManagementPassword("workbench-admin"),
		WithConfigReloadHook(func(_ context.Context, cfg *config.Config) { server.UpdateClients(cfg) }))
	t.Cleanup(func() { _ = server.Stop(context.Background()) })
	write := func(method, route string, status int, body any) {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal("marshal test request")
		}
		r := httptest.NewRequest(method, "/v0/management"+route, bytes.NewReader(data))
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
		write(http.MethodPatch, "/openai-compatibility", http.StatusOK, map[string]any{"provider_id": id, "value": value})
	}
	patch(previous.ProviderKey(), map[string]any{"name": "renamed"})
	models := []config.OpenAICompatibilityModel{{Name: arkplan.Model, Alias: "workbench-image",
		Operations: []config.ModelOperation{config.OperationImageGeneration}}}
	write(http.MethodPatch, "/openai-compatibility", http.StatusOK, map[string]any{
		"provider_id": previous.ProviderKey(), "expected_models": []config.OpenAICompatibilityModel{},
		"value": map[string]any{"models": models},
	})
	current := load().OpenAICompatibility[0]
	if !reflect.DeepEqual(current.APIKeyEntries, previous.APIKeyEntries) ||
		!reflect.DeepEqual(current.ArkPlan, previous.ArkPlan) || !reflect.DeepEqual(current.Models, models) {
		t.Fatal("name or model save changed credentials, Ark settings, or model fields")
	}
	disabled := slices.Clone(models)
	disabled[0].Disabled = true
	updateModels := func(expected, next []config.OpenAICompatibilityModel, status int) {
		t.Helper()
		write(http.MethodPatch, "/openai-compatibility", status, map[string]any{
			"provider_id": previous.ProviderKey(), "expected_models": expected, "value": map[string]any{"models": next},
		})
	}
	updateModels(models, disabled, http.StatusOK)
	updateModels(models, nil, http.StatusConflict)
	if saved := load().OpenAICompatibility[0]; saved.Disabled || !reflect.DeepEqual(saved.Models, disabled) {
		t.Fatal("disabling one model did not preserve the provider and model configuration")
	}
	updateModels(disabled, models, http.StatusOK)
	if saved := load().OpenAICompatibility[0]; !reflect.DeepEqual(saved.Models, models) {
		t.Fatal("re-enabling the model did not persist")
	}

	patch(previous.ProviderKey(), map[string]any{"primary-api-key": "workbench-replacement"})
	restarted := load()
	current = restarted.OpenAICompatibility[0]
	wantKeys := slices.Clone(previous.APIKeyEntries)
	wantKeys[0].APIKey = "workbench-replacement"
	if current.ProviderKey() != previous.ProviderKey() || !reflect.DeepEqual(current.APIKeyEntries, wantKeys) ||
		!reflect.DeepEqual(current.ArkPlan, previous.ArkPlan) || !restarted.UsageBoard.Providers[previous.ProviderKey()] {
		t.Fatal("key replacement changed provider identity, credential metadata, quota, or monitoring")
	}

	create := config.OpenAICompatibility{Name: "vector", Protocol: arkplan.EmbeddingProtocol,
		BaseURL: "http://127.0.0.1:1/api/v3", APIKeyEntries: []config.OpenAICompatibilityAPIKey{{APIKey: "workbench-vector"}}}
	write(http.MethodPost, "/openai-compatibility", http.StatusOK, create)
	payg := load().OpenAICompatibility[1]
	if payg.ArkPAYG == nil || payg.ArkPAYG.AccountID == "" || payg.ArkPlan != nil {
		t.Fatal("new PAYG connection lacks a stable billing binding")
	}
	create.Name = "duplicate-vector"
	write(http.MethodPost, "/openai-compatibility", http.StatusConflict, create)
	create.Name, create.Protocol, create.BaseURL = "cross-plan", arkplan.Protocol, "http://127.0.0.1:1/api/plan/v3"
	write(http.MethodPost, "/openai-compatibility", http.StatusBadRequest, create)
	patch(payg.ProviderKey(), map[string]any{"primary-api-key": "workbench-vector-replacement"})
	if after := load().OpenAICompatibility[1]; after.ArkPAYG.AccountID != payg.ArkPAYG.AccountID {
		t.Fatal("PAYG key replacement changed the account binding")
	}
	allocationRoute := "/ark-upstreams/" + payg.ProviderKey() + "/allocations/studio"
	write(http.MethodPatch, allocationRoute, http.StatusOK, map[string]any{"expected_allocation": nil, "allocation": "2"})
	var saves sync.WaitGroup
	saves.Go(func() {
		write(http.MethodPatch, allocationRoute, http.StatusOK, map[string]any{"expected_allocation": "2", "allocation": "3"})
	})
	saves.Go(func() {
		patch(payg.ProviderKey(), map[string]any{"name": "vector-renamed"})
	})
	saves.Wait()
	after := load().OpenAICompatibility[1]
	if after.Name != "vector-renamed" || after.ProviderKey() != payg.ProviderKey() ||
		after.ArkPAYG.AccountID != payg.ArkPAYG.AccountID || after.ArkPAYG.Allocations["studio"].String() != "3" {
		t.Fatal("concurrent saves lost the rename, changed the binding, or lost the new PAYG allocation")
	}
}
