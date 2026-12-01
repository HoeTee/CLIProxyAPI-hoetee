package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	management "github.com/router-for-me/CLIProxyAPI/v7/internal/api/handlers/management"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreusage "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"github.com/router-for-me/CLIProxyAPI/v7/static"
	"gopkg.in/yaml.v3"
)

// TestTenantBrowserAcceptanceServer is opt-in and never reads production config.
func TestTenantBrowserAcceptanceServer(t *testing.T) {
	if os.Getenv("CLI_PROXY_TENANT_BROWSER") != "1" {
		t.Skip("set CLI_PROXY_TENANT_BROWSER=1 for the isolated browser fixture")
	}
	dir := os.Getenv("TENANT_BROWSER_RUNTIME")
	if !filepath.IsAbs(dir) {
		t.Fatal("TENANT_BROWSER_RUNTIME must be an absolute disposable directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	runDir, err := os.MkdirTemp(dir, "run-")
	if err != nil {
		t.Fatal(err)
	}
	dir = runDir
	staticDir := filepath.Join(dir, "static")
	if err := os.MkdirAll(staticDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "management.html"), static.ManagementHTML, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANAGEMENT_PASSWORD", "tenant-browser-fixture")
	t.Setenv("MANAGEMENT_STATIC_PATH", staticDir)
	path := filepath.Join(dir, "config.yaml")
	cfg := &config.Config{SDKConfig: config.SDKConfig{Tenants: []config.TenantConfig{{ID: "engineering", Name: "研发团队"}, {ID: "operations", Name: "运营团队"}}}}
	cfg.AuthDir = filepath.Join(dir, "auths")
	emptyGLM := os.Getenv("TENANT_BROWSER_EMPTY_GLM") == "1"
	userCount := 50
	if os.Getenv("TENANT_BROWSER_USERS") == "500" {
		userCount = 500
	}
	for i := 0; i < userCount; i++ {
		id, name := fmt.Sprintf("user-%03d", i+1), fmt.Sprintf("演示用户 %02d", i+1)
		if i == 0 {
			id, name = "alice", "上海研发中心人工智能平台与多模型路由联合验证用户——王小明（长期测试账号）"
		} else if i == 1 {
			id, name = "bob", "Bob"
		}
		tenant := []string{"engineering", "operations", "default"}[i%3]
		five, weekly := quotameter.Amount(1000_000_000_000), quotameter.Amount(5000_000_000_000)
		cfg.Clients = append(cfg.Clients, config.ClientConfig{ID: id, DisplayName: name, TenantID: tenant, Note: "Isolated acceptance fixture",
			APIKeySHA256: config.ClientKeyDigest("tenant-fixture-" + id), Quotas: config.ClientQuotas{
				GLM:      &config.GLMClientQuota{FiveHourPoints: &five, WeeklyPoints: &weekly},
				Codex:    &config.CodexClientQuota{WeeklyCredits: quotameter.Amount(1000_000_000_000)},
				DeepSeek: &config.DeepSeekClientQuota{LimitCNY: 100},
			}})
		if emptyGLM {
			cfg.Clients[len(cfg.Clients)-1].Quotas.GLM = nil
		}
	}
	var policies strings.Builder
	policies.WriteString("plugins:\n  enabled: true\n  configs:\n")
	for _, plugin := range []string{"glm-key-quota", "codex-key-quota", "deepseek-key-quota"} {
		if emptyGLM && plugin == "glm-key-quota" {
			continue
		}
		fmt.Fprintf(&policies, "    %s:\n      enabled: true\n      five-hour-points: '1000000'\n      weekly-points: '5000000'\n      weekly-credits: '1000000'\n      allowed-models: [tenant-browser-model]\n      account-id: browser-fixture\n      pool-id: %s-browser-fixture\n      ledger-path: '%s'\n      reservation: '0.01'\n      account-protection: {stop-used-percent: 95, state-ttl-seconds: 3600}\n", plugin, plugin, filepath.ToSlash(filepath.Join(dir, plugin+".ndjson")))
	}
	if err := yaml.Unmarshal([]byte(policies.String()), cfg); err != nil {
		t.Fatal(err)
	}
	const businessID = "codex-pool-browser-business"
	var business config.ProviderQuotaPolicy
	if os.Getenv("TENANT_BROWSER_NAMED_POOL") == "1" {
		var err error
		business, err = cfg.QuotaPolicy("codex")
		if err != nil {
			t.Fatal(err)
		}
		business.AccountID, business.PoolID = "browser-business", "browser-business-usage"
		business.LedgerPath = filepath.Join(dir, "codex-business.ndjson")
		if err := cfg.SetCodexPools(map[string]config.CodexQuotaPool{
			businessID: {Name: "Fixture Business", ProviderQuotaPolicy: business},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	initial, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	manager := auth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(&usageHistoryTestExecutor{})
	if business.PoolID != "" {
		const fileName = "quota-browser-business.json"
		path := filepath.Join(cfg.AuthDir, fileName)
		if err := os.MkdirAll(cfg.AuthDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"type":"codex","email":"business@example.invalid"}`), 0600); err != nil {
			t.Fatal(err)
		}
		credential := &auth.Auth{ID: fileName, FileName: fileName, Provider: "codex", Label: "Fixture Business", Status: auth.StatusActive, Prefix: "fixture-business",
			Attributes: map[string]string{"path": path, "quota_account_id": business.AccountID},
			Metadata:   map[string]any{"email": "business@example.invalid"}}
		if _, err := manager.Register(context.Background(), credential); err != nil {
			t.Fatal(err)
		}
		registry.GetGlobalRegistry().RegisterClient(credential.ID, "codex", []*registry.ModelInfo{
			{ID: "fixture-business-luna", MetadataModelID: "luna", DisplayName: "Fixture Luna"},
			{ID: "fixture-business-sol", MetadataModelID: "sol", DisplayName: "Fixture Sol"},
		})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
	}
	for _, provider := range []string{"codex", "deepseek", "glm-coding-plan"} {
		credential := &auth.Auth{ID: "quota-browser-" + provider, Provider: provider, Label: provider + " · 演示连接", Status: auth.StatusActive,
			Attributes: map[string]string{auth.AttributeAPIKey: "local-fixture-only", "quota_account_id": "browser-fixture"}}
		if _, err := manager.Register(context.Background(), credential); err != nil {
			t.Fatal(err)
		}
		models := []*registry.ModelInfo{{ID: "tenant-browser-model"}}
		if provider == "glm-coding-plan" {
			models = []*registry.ModelInfo{{ID: "glm-5.3"}, {ID: "glm-5.3-flash"}}
		}
		registry.GetGlobalRegistry().RegisterClient(credential.ID, provider, models)
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
		if provider == "codex" && os.Getenv("TENANT_BROWSER_CODEX_UNKNOWN") == "1" {
			continue
		}
		helps.RegisterManagedUpstreamRefresher(provider, func(_ context.Context, _ *config.Config, selected *auth.Auth, policy config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
			if selected == nil || !strings.HasPrefix(selected.ID, "quota-browser-") {
				return helps.ManagedUpstreamState{}, fmt.Errorf("credential is outside the isolated fixture")
			}
			five := quotameter.Amount(1_000_000_000_000_000)
			week := quotameter.Amount(5_000_000_000_000_000)
			balance := quotameter.Amount(1_000_000_000_000_000)
			state := helps.ManagedUpstreamState{Provider: provider, AccountID: policy.AccountID, PoolID: policy.PoolID,
				ObservedAt: time.Now().UTC(), Source: "isolated-browser-fixture", Allowed: true, Remaining: &balance,
				WeeklyReset: time.Now().UTC().Truncate(24 * time.Hour).Add(72 * time.Hour)}
			if provider == "glm-coding-plan" {
				state.FiveHourCapacity, state.WeeklyCapacity = &five, &week
			} else if provider == "codex" {
				state.WeeklyCapacity = &balance
			}
			return state, nil
		})
		t.Cleanup(func() { helps.RegisterManagedUpstreamRefresher(provider, nil) })
	}
	for _, disabled := range []bool{false, true} {
		id, label := "quota-browser-glm-backup", "GLM · 备用演示连接"
		if disabled {
			id, label = "quota-browser-glm-disabled", "GLM · 已停用连接"
		}
		credential := &auth.Auth{ID: id, Provider: "glm-coding-plan", Label: label, Disabled: disabled, Status: auth.StatusActive,
			Attributes: map[string]string{auth.AttributeAPIKey: "local-fixture-only", "quota_account_id": id}}
		if _, err := manager.Register(context.Background(), credential); err != nil {
			t.Fatal(err)
		}
		registry.GetGlobalRegistry().RegisterClient(credential.ID, "glm-coding-plan", []*registry.ModelInfo{{ID: "glm-5.3"}, {ID: "glm-5.3-flash"}})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
	}
	var s *Server
	s = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithUsageHistory(filepath.Join(dir, "usage.sqlite")), WithConfigReloadHook(func(_ context.Context, next *config.Config) {
		s.UpdateClients(next)
	}))
	t.Cleanup(func() { _ = s.Stop(context.Background()) })
	s.mgmt.SetQuotaPolicyState(func(_ context.Context, _ string, _ *config.Config) (management.QuotaRuntimeState, error) {
		return management.QuotaRuntimeState{Applied: true, Active: false, Reason: "upstream status is unverified (isolated browser fixture; no financial upstream connected)", Clients: map[string]any{}}, nil
	})
	now := time.Now().UTC()
	for _, provider := range []string{"glm", "codex", "deepseek"} {
		billingProvider := provider
		if provider == "glm" {
			billingProvider = "glm-coding-plan"
		}
		policy, errPolicy := cfg.QuotaPolicy(billingProvider)
		for i, client := range cfg.Clients {
			for j := 0; j < 3+i%9; j++ {
				at := now.Add(-time.Duration(j%4)*24*time.Hour - time.Duration(i+j)*time.Minute)
				id := fmt.Sprintf("browser-%s-%s-%d", provider, client.ID, j)
				r := coreusage.HistoryResult{ID: id, ClientID: client.ID, At: at, Provider: provider, Model: "tenant-browser-model", Outcome: "succeeded", StatusCode: 200}
				s.usageHistory.RecordRequestStart(coreusage.HistoryStart{Result: r, Identity: &coreusage.RequestIdentity{TenantID: client.TenantID, TenantName: cfg.TenantName(client.TenantID), UserName: client.DisplayName}})
				s.usageHistory.RecordRequest(r)
				s.usageHistory.RecordTokens(id, at, coreusage.Record{Provider: provider, Detail: coreusage.Detail{InputTokens: int64(3000 + i*100), OutputTokens: 400, CacheReadTokens: 700}})
				if j == 0 && errPolicy == nil {
					billing := coreusage.BillingSnapshot{
						ContractVersion: quotameter.ContractVersion, Sequence: 1,
						AttemptID: id, ExecutionID: id, ClientID: client.ID,
						Provider: billingProvider, AccountID: policy.AccountID, PoolID: policy.PoolID,
						Unit: quotameter.BillingUnit(billingProvider), Charged: quotameter.Amount(1250000000),
						State: "settled", AdmittedAt: at, BillingAt: at, UpdatedAt: at,
					}
					if err := s.usageHistory.RecordBilling(billing); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		unknown := coreusage.HistoryResult{ID: "browser-unknown-" + provider, ClientID: "alice", Provider: provider, At: now.Add(-time.Hour), Model: "tenant-browser-model", Outcome: "succeeded", StatusCode: 200}
		s.usageHistory.RecordRequest(unknown)
	}
	if business.PoolID != "" {
		for index, calls := range []int{7, 3} {
			client := cfg.Clients[index]
			for number := range calls {
				id := fmt.Sprintf("browser-business-%s-%d", client.ID, number)
				at := now.Add(-time.Minute)
				row := coreusage.HistoryResult{ID: id, ClientID: client.ID, At: at, Provider: "codex", Model: "tenant-browser-model", Outcome: "succeeded", StatusCode: 200}
				identity := &coreusage.RequestIdentity{TenantID: client.TenantID, TenantName: cfg.TenantName(client.TenantID), UserName: client.DisplayName}
				s.usageHistory.RecordRequestStart(coreusage.HistoryStart{Result: row, Identity: identity})
				s.usageHistory.RecordRequest(row)
				s.usageHistory.RecordTokens(id, at, coreusage.Record{Provider: "codex", Detail: coreusage.Detail{InputTokens: 200, OutputTokens: 10}})
				if err := s.usageHistory.RecordBilling(coreusage.BillingSnapshot{
					ContractVersion: quotameter.ContractVersion, Sequence: 1, AttemptID: id, ExecutionID: id, ClientID: client.ID,
					Provider: "codex", AccountID: business.AccountID, PoolID: business.PoolID, Unit: "credits",
					Charged: quotameter.Amount(quotameter.Scale), State: "settled", AdmittedAt: at, BillingAt: at, UpdatedAt: at,
				}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	port := os.Getenv("TENANT_BROWSER_PORT")
	if port == "" {
		port = "8937"
	}
	addr := net.JoinHostPort("127.0.0.1", port)
	t.Logf("isolated management browser fixture listening on http://%s/management.html", addr)
	if err := http.ListenAndServe(addr, s.Handler()); err != nil {
		t.Fatal(err)
	}
}
