package cliproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/api"
	internalconfig "github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"golang.org/x/crypto/bcrypt"
)

func TestManagementSetupAppliesPoolSavedDuringPriorReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	secret, err := bcrypt.GenerateFromPassword([]byte("reload-fixture-secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	raw := "auth-dir: " + filepath.ToSlash(dir) + "/auths\nremote-management:\n  allow-remote: true\n  secret-key: '" + string(secret) + "'\nclients:\n  - id: fixture-user\n    api-key: fixture-user-secret\nplugins:\n  enabled: false\n  configs: {}\n"
	if err = os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := internalconfig.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewBuilder().WithConfig(cfg).WithConfigPath(path).Build()
	if err != nil {
		t.Fatal(err)
	}
	claims, _ := json.Marshal(map[string]any{"sub": "fixture-member", "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "fixture-workspace", "chatgpt_user_id": "fixture-member", "chatgpt_plan_type": "pro"}})
	auth := &coreauth.Auth{ID: "management-reload-oauth", Provider: "codex", Prefix: "fixture", Status: coreauth.StatusActive, Attributes: map[string]string{"plan_type": "pro"}, Metadata: map[string]any{"access_token": "fixture-access-token", "account_id": "fixture-workspace", "id_token": "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".fixture"}}
	if _, err = s.coreManager.Register(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	s.ensureExecutorsForAuth(auth)
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(auth.ID) })
	reset := time.Now().UTC().Truncate(time.Second).Add(72 * time.Hour)
	helps.RegisterManagedUpstreamRefresher("codex", func(_ context.Context, _ *internalconfig.Config, _ *coreauth.Auth, policy internalconfig.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
		return helps.ManagedUpstreamState{Provider: "codex", AccountID: policy.AccountID, PoolID: policy.PoolID, QuotaScope: "fixture-workspace", WeeklyWindowSeconds: 604800, WeeklyReset: reset, Source: "management-reload-fixture", ObservedAt: time.Now().UTC(), Allowed: true, WeeklyUsedPercent: "12"}, nil
	})
	t.Cleanup(func() {
		helps.RegisterManagedUpstreamRefresher("codex", nil)
		if errClose := helps.CloseManagedQuotaLedgers(); errClose != nil {
			t.Error(errClose)
		}
	})
	var pending []byte
	injected := false
	watch, err := defaultWatcherFactory(path, cfg.AuthDir, func(next *internalconfig.Config) {
		s.applyWatcherConfigUpdate(next)
		pools, errPools := next.CodexPools()
		if errPools != nil {
			t.Fatal(errPools)
		}
		if injected || len(pools) != 1 {
			return
		}
		future := next.CloneForRuntime()
		for id, pool := range pools {
			if pool.Enabled {
				return
			}
			pool.Enabled, pool.WeeklyCredits, pool.ProviderName = true, quotameter.Amount(20*quotameter.Scale), pool.Name
			pools[id] = pool
		}
		future.Plugins.Enabled = true
		if errSet := future.SetCodexPools(pools); errSet != nil {
			t.Fatal(errSet)
		}
		if errSave := internalconfig.SaveConfigPreserveComments(path, future); errSave != nil {
			t.Fatal(errSave)
		}
		pending, err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		injected = true
	})
	if err != nil {
		t.Fatal(err)
	}
	s.watcher = watch
	s.watcherReady.Store(true)
	t.Cleanup(func() { _ = watch.Stop() })
	s.server = api.NewServer(s.cfg, s.coreManager, s.accessManager, path, s.serverOptions...)
	request := func(method, route string, body any) map[string]json.RawMessage {
		t.Helper()
		payload, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "/v0/management/"+route, bytes.NewReader(payload))
		r.Header.Set("Authorization", "Bearer reload-fixture-secret")
		r.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		s.server.Handler().ServeHTTP(response, r)
		if response.Code != 200 {
			t.Fatalf("%s %s returned %d: %s", method, route, response.Code, response.Body.String())
		}
		var result map[string]json.RawMessage
		if errJSON := json.Unmarshal(response.Body.Bytes(), &result); errJSON != nil {
			t.Fatal(errJSON)
		}
		return result
	}
	revision := func() string {
		var rev string
		_ = json.Unmarshal(request(http.MethodGet, "codex-oauth-providers", nil)["revision"], &rev)
		return rev
	}
	created := request(http.MethodPost, "codex-oauth-providers", map[string]any{"name": "Reload fixture", "connection_id": auth.ID, "expected_revision": revision()})
	var provider struct {
		ID string `json:"id"`
	}
	if err = json.Unmarshal(created["provider"], &provider); err != nil || provider.ID == "" || !injected {
		t.Fatalf("provider creation did not trigger the real watcher callback: %s, %v", created["provider"], err)
	}
	request(http.MethodPost, "provider-quota-policies/"+provider.ID+"/preview", map[string]any{"connection_id": auth.ID, "expected_revision": revision()})
	request(http.MethodPost, "provider-quota-policies/"+provider.ID+"/setup", map[string]any{"connection_id": auth.ID, "expected_revision": revision(), "limits": map[string]string{"weekly-credits": "20"}})
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(pending, saved) {
		t.Fatalf("the deterministic intervening save differed from the setup save: %v\npending=%s\nsaved=%s", err, pending, saved)
	}
	savedCfg, err := internalconfig.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !helps.MonitoredCodexOAuth(savedCfg, auth) {
		t.Fatal("fixture failed to establish the saved pool's verified upstream cycle")
	}
	selected, _ := s.coreManager.Executor("codex")
	current, ok := selected.(*executor.CodexAutoExecutor)
	if !ok || !current.UsesConfig(s.cfg) || !helps.MonitoredCodexOAuth(s.cfg, auth) {
		t.Fatal("successful management setup left the selected Codex executor using a disabled pool")
	}
}
