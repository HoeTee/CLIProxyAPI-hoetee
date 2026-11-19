package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/usagehistory"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

type clientPolicyExecutor struct {
	codexSearchCaptureExecutor
	provider string
	calls    int
}

func TestTenantManagementAppliesToRequestStartHistory(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "tenant-test-management")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	raw := "tenants:\n  - {id: a, name: Team A}\n  - {id: b, name: Team B}\nclients:\n  - {id: alice, api-key: tenant-test-client, display-name: Alice, tenant-id: a}\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = dir
	manager := auth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(&usageHistoryTestExecutor{})
	credential := &auth.Auth{ID: "tenant-history-credential", Provider: "codex", Status: auth.StatusActive, Attributes: map[string]string{auth.AttributeAPIKey: "fixture-only"}}
	if _, err := manager.Register(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(credential.ID, "codex", []*registry.ModelInfo{{ID: "tenant-test-model"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
	var s *Server
	skipReload := false
	s = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithUsageHistory(filepath.Join(dir, "usage.sqlite")), WithConfigReloadHook(func(_ context.Context, next *config.Config) {
		if !skipReload {
			s.UpdateClients(next)
		}
	}))
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	call := func(method, target, body string, management bool, status int) []byte {
		t.Helper()
		key := "tenant-test-client"
		if management {
			key = "tenant-test-management"
		}
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Tenant-ID", "b")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s returned %d, want %d", method, target, rec.Code, status)
		}
		return rec.Body.Bytes()
	}
	revision := func() string {
		var result struct{ Revision string }
		if err := json.Unmarshal(call("GET", "/v0/management/clients", "", true, 200), &result); err != nil || result.Revision == "" {
			t.Fatal("missing runtime configuration revision")
		}
		return result.Revision
	}
	mutate := func(target string, fields map[string]any, status int) []byte {
		fields["expected_revision"] = revision()
		encoded, _ := json.Marshal(fields)
		return call("PATCH", target, string(encoded), true, status)
	}
	post := func(target string, fields map[string]any, status int) []byte {
		fields["expected_revision"] = revision()
		encoded, _ := json.Marshal(fields)
		return call("POST", target, string(encoded), true, status)
	}
	post("/v0/management/tenants", map[string]any{"id": "c", "name": "Team C"}, 201)
	post("/v0/management/tenants", map[string]any{"id": "c", "name": "Duplicate"}, 409)
	post("/v0/management/tenants", map[string]any{"id": "default", "name": "Reserved"}, 400)
	post("/v0/management/tenants", map[string]any{"id": "d", "name": nil}, 400)
	post("/v0/management/clients", map[string]any{"id": "new-user", "display_name": "New user"}, 201)
	if list := string(call("GET", "/v0/management/clients", "", true, 200)); !strings.Contains(list, `"tenant_id":"default"`) || !strings.Contains(list, `"quotas":{}`) || strings.Contains(list, "api_key_sha256") {
		t.Fatal("new identity did not preserve unallocated/default behavior")
	}
	chat := `{"model":"tenant-test-model","tenant_id":"b","messages":[{"role":"user","content":"hello"}]}`
	call("POST", "/v1/chat/completions?tenant=b", chat, false, 200)
	mutate("/v0/management/clients/alice", map[string]any{"tenant_id": "b", "display_name": "Renamed", "note": "Updated"}, 200)
	call("POST", "/v1/chat/completions", chat, false, 200)
	var rows usagehistory.Requests
	// Keep both requests strictly inside the millisecond-precision exclusive end.
	historyEnd := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	if err := json.Unmarshal(call("GET", "/v0/management/usage-history/requests?client=alice&to="+historyEnd, "", true, 200), &rows); err != nil || len(rows.Rows) != 2 {
		t.Fatalf("missing real proxy history after migration: rows=%d err=%v", len(rows.Rows), err)
	}
	seen := map[string]int{}
	for _, row := range rows.Rows {
		if row.TenantID == nil || row.Attribution != "captured" {
			t.Fatal("request-start attribution was not captured")
		}
		seen[*row.TenantID]++
	}
	if seen["a"] != 1 || seen["b"] != 1 {
		t.Fatalf("migration rewrote history or trusted request tenant: %v", seen)
	}
	mutate("/v0/management/clients/alice", map[string]any{"tenant_id": nil}, 400)
	mutate("/v0/management/clients/alice", map[string]any{"tenant_id": "missing"}, 400)
	mutate("/v0/management/clients/alice", map[string]any{"quotas": map[string]any{}}, 200)
	call("POST", "/v0/management/clients/alice/rotate", `{"expected_revision":"stale","tenant_id":"a"}`, true, 400)
	call("PATCH", "/v0/management/clients/alice", `{"expected_revision":"stale","note":"stale"}`, true, 409)
	if result := mutate("/v0/management/tenants/a", map[string]any{"name": "Renamed Team"}, 200); !strings.Contains(string(result), "Renamed Team") {
		t.Fatal("tenant rename did not become observable")
	}
	var scope usagehistory.ClientScope
	if err := json.Unmarshal(call("GET", "/v0/management/usage-history/clients?tenant=a&client=not-alice&q=Renamed&selected_client=alice&offset=1", "", true, 200), &scope); err != nil || scope.SelectedInScope == nil || !*scope.SelectedInScope || scope.Selected == nil || scope.Selected.UserName != "Renamed" || len(scope.Rows) != 0 {
		t.Fatal("historical scope used current membership, client self-filter, or paginated selection")
	}
	call("GET", "/v0/management/usage-history/summary?tenant=default&attribution=unknown", "", true, 400)
	call("GET", "/v0/management/tenants", "", false, 401)
	skipReload = true
	mutate("/v0/management/tenants/a", map[string]any{"name": "Not applied"}, 503)
}

func (e *clientPolicyExecutor) Identifier() string { return e.provider }

func (e *clientPolicyExecutor) Execute(context.Context, *auth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	e.calls++
	return coreexecutor.Response{Payload: []byte(`{"id":"fixture","choices":[]}`)}, nil
}

func TestClientManagementAppliesToLiveRequests(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "fixture-management-secret")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := "# Keep this comment\napi-keys: [fixture-legacy-secret]\n"
	if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = dir
	manager := auth.NewManager(nil, nil, nil)
	var server *Server
	skipReload := false
	server = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithConfigReloadHook(func(_ context.Context, _ *config.Config) {
		if skipReload {
			return
		}
		disk, errLoad := config.LoadConfig(path)
		if errLoad != nil {
			t.Fatal(errLoad)
		}
		disk.AuthDir = dir
		server.UpdateClients(disk)
	}))
	executors := map[string]*clientPolicyExecutor{}
	for model, provider := range map[string]string{"fixture-codex-model": "codex", "fixture-deepseek-model": "openai-compatible-deepseek"} {
		id := model + "-credential"
		exec := &clientPolicyExecutor{provider: provider}
		executors[provider] = exec
		manager.RegisterExecutor(exec)
		if _, errRegister := manager.Register(context.Background(), &auth.Auth{ID: id, Provider: provider}); errRegister != nil {
			t.Fatal(errRegister)
		}
		registry.GetGlobalRegistry().RegisterClient(id, provider, []*registry.ModelInfo{{ID: model, Object: "model"}})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
	}
	call := func(method, path, key, body string, status int) string {
		t.Helper()
		if key == "fixture-management-secret" && (method == http.MethodPost || method == http.MethodPatch) && strings.HasPrefix(path, "/v0/management/clients") {
			read := httptest.NewRequest(http.MethodGet, "/v0/management/clients", nil)
			read.Header.Set("Authorization", "Bearer "+key)
			readResponse := httptest.NewRecorder()
			server.engine.ServeHTTP(readResponse, read)
			var inventory struct {
				Revision string `json:"revision"`
			}
			if readResponse.Code != http.StatusOK || json.Unmarshal(readResponse.Body.Bytes(), &inventory) != nil || inventory.Revision == "" {
				t.Fatal("missing configuration revision")
			}
			change := map[string]any{}
			if body != "" && json.Unmarshal([]byte(body), &change) != nil {
				t.Fatal("invalid fixture JSON")
			}
			change["expected_revision"] = inventory.Revision
			encoded, errEncode := json.Marshal(change)
			if errEncode != nil {
				t.Fatal(errEncode)
			}
			body = string(encoded)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: status %d, want %d", method, path, rec.Code, status)
		}
		return rec.Body.String()
	}
	const clients = "/v0/management/clients"
	const chat = "/v1/chat/completions"
	const management = "fixture-management-secret"
	const legacy = "fixture-legacy-secret"
	keyFrom := func(response string) string {
		t.Helper()
		var body struct {
			Key string `json:"api_key"`
		}
		if json.Unmarshal([]byte(response), &body) != nil || !strings.HasPrefix(body.Key, "cpa_") {
			t.Fatal("issue endpoint did not return a generated key")
		}
		return body.Key
	}
	policy := `{"id":"alice","allowed_providers":["deepseek"],"quotas":{"deepseek":{"limit-cny":"5"}}}`
	call(http.MethodPost, clients, legacy, policy, http.StatusUnauthorized)
	key := keyFrom(call(http.MethodPost, clients, management, policy, http.StatusCreated))
	call(http.MethodPost, clients, management, policy, http.StatusConflict)
	models := call(http.MethodGet, "/v1/models", key, "", http.StatusOK)
	if !strings.Contains(models, "fixture-deepseek-model") || strings.Contains(models, "fixture-codex-model") {
		t.Fatal("provider-restricted model catalog did not match access policy")
	}
	call(http.MethodPost, chat, key, `{"model":"fixture-codex-model","messages":[{"role":"user","content":"hi"}]}`, http.StatusForbidden)
	call(http.MethodPost, chat, key, `{"model":"fixture-codex-model","stream":true,"messages":[{"role":"user","content":"hi"}]}`, http.StatusForbidden)
	call(http.MethodPost, "/v1/live", key, `{}`, http.StatusForbidden)
	call(http.MethodPost, chat, key, `{"model":"fixture-deepseek-model","messages":[{"role":"user","content":"hi"}]}`, http.StatusServiceUnavailable)
	if executors["codex"].calls != 0 || executors["openai-compatible-deepseek"].calls != 0 {
		t.Fatal("managed request bypassed its accounting executor boundary")
	}
	list := call(http.MethodGet, clients, management, "", http.StatusOK)
	disk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(list, key) || strings.Contains(string(disk), key) || !strings.Contains(string(disk), "# Keep this comment") {
		t.Fatal("generated key leaked or config comment was lost")
	}
	if got := call(http.MethodGet, "/v0/management/deepseek-client-quotas", management, "", http.StatusOK); !strings.Contains(got, `"limit-cny":"5"`) {
		t.Fatal("quota did not reload into the provider-specific management path")
	}
	call(http.MethodPatch, clients+"/alice", management, `{"quotas":{},"allowed_providers":[]}`, http.StatusOK)
	if got := call(http.MethodGet, clients, management, "", http.StatusOK); !strings.Contains(got, `"quotas":{}`) {
		t.Fatal("old quota remained after clearing the policy")
	}
	if got := call(http.MethodGet, "/v1/models", key, "", http.StatusOK); !strings.Contains(got, "fixture-codex-model") {
		t.Fatal("clearing the provider restriction did not restore model access")
	}
	var secret struct{ Value string }
	if err := json.Unmarshal([]byte(call(http.MethodPost, "/v1/realtime/client_secrets", key, `{"session":{"type":"realtime","model":"gpt-realtime"}}`, http.StatusOK)), &secret); err != nil || secret.Value == "" {
		t.Fatal("unable to issue realtime client secret")
	}
	rotated := keyFrom(call(http.MethodPost, clients+"/alice/rotate", management, "", http.StatusOK))
	call(http.MethodGet, "/v1/models", key, "", http.StatusUnauthorized)
	call(http.MethodGet, "/v1/realtime?model=gpt-realtime", secret.Value, "", http.StatusUnauthorized)
	call(http.MethodGet, "/v1/models", rotated, "", http.StatusOK)
	call(http.MethodPatch, clients+"/alice", management, `{"disabled":true}`, http.StatusOK)
	call(http.MethodGet, "/v1/models", rotated, "", http.StatusUnauthorized)
	call(http.MethodGet, "/v1/models", legacy, "", http.StatusOK)
	call(http.MethodPatch, clients+"/alice", management, `{"disabled":false}`, http.StatusOK)
	call(http.MethodGet, "/v1/models", rotated, "", http.StatusOK)
	skipReload = true
	call(http.MethodPatch, clients+"/alice", management, `{"disabled":true}`, http.StatusServiceUnavailable)
	call(http.MethodGet, "/v1/models", rotated, "", http.StatusOK)
	if got := call(http.MethodGet, clients, management, "", http.StatusOK); !strings.Contains(got, `"disabled":false`) {
		t.Fatal("client inventory reported unapplied settings as active")
	}
}
