package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	configaccess "github.com/router-for-me/CLIProxyAPI/v7/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/pluginhost"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"github.com/tidwall/gjson"
)

type compatibilityQuotaInterceptor struct {
	calls *atomic.Int32
	code  string
}

type legacyCompatibilityQuotaContract struct{ apiNativeQuotaContract }

func (legacyCompatibilityQuotaContract) QuotaContractVersion() int { return 0 }

func (i compatibilityQuotaInterceptor) InterceptRequestBeforeAuth(context.Context, pluginapi.RequestInterceptRequest) (pluginapi.RequestInterceptResponse, error) {
	if i.code == "codex_quota_unconfigured" {
		i.calls.Add(1)
	}
	return pluginapi.RequestInterceptResponse{}, nil
}

func (i compatibilityQuotaInterceptor) InterceptRequestAfterAuth(context.Context, pluginapi.RequestInterceptRequest) (pluginapi.RequestInterceptResponse, error) {
	i.calls.Add(1)
	return pluginapi.RequestInterceptResponse{
		Terminate:       true,
		StatusCode:      http.StatusForbidden,
		ResponseHeaders: http.Header{"Content-Type": {"application/json"}},
		ResponseBody:    []byte(fmt.Sprintf(`{"error":{"code":%q,"type":"permission_error","message":"fixture interceptor"}}`, i.code)),
	}, nil
}

func TestManagedQuotaPluginCompatibilityBeforeHTTPInterceptors(t *testing.T) {
	for _, provider := range []string{"codex", "glm-coding-plan", "deepseek"} {
		t.Run(provider, func(t *testing.T) {
			host, server, model, upstreamCalls := quotaPluginCompatibilityHTTPFixture(t, provider)
			id := quotameter.QuotaPluginID(provider)
			var legacyCalls, unrelatedCalls atomic.Int32
			legacy := compatibilityQuotaInterceptor{calls: &legacyCalls, code: "codex_quota_unconfigured"}
			unrelated := compatibilityQuotaInterceptor{calls: &unrelatedCalls, code: "fixture_interceptor"}
			request := func(stream bool, code int, reason string) {
				t.Helper()
				body := fmt.Sprintf(`{"model":%q,"stream":%t,"messages":[{"role":"user","content":"test"}]}`, model, stream)
				r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
				r.Header.Set("Authorization", "Bearer quota-compat-fixture-downstream")
				r.Header.Set("Content-Type", "application/json")
				resp := httptest.NewRecorder()
				server.Handler().ServeHTTP(resp, r)
				if resp.Code != code || gjson.GetBytes(resp.Body.Bytes(), "error.code").String() != reason {
					t.Errorf("stream=%t: want HTTP %d %s, got HTTP %d %s", stream, code, reason, resp.Code, resp.Body)
				}
			}
			for _, stream := range []bool{false, true} {
				request(stream, http.StatusServiceUnavailable, "quota_plugin_unavailable")
			}

			capabilities := pluginapi.Capabilities{RequestInterceptor: legacy}
			if provider != "deepseek" {
				capabilities.ClientQuota = legacyCompatibilityQuotaContract{}
			}
			host.RegisterPluginForTest(id, pluginapi.Plugin{Capabilities: capabilities})
			for _, stream := range []bool{false, true} {
				request(stream, http.StatusServiceUnavailable, "quota_plugin_incompatible")
			}
			if legacyCalls.Load() != 0 {
				t.Fatal("legacy quota interceptor ran for a provider with managed accounting")
			}

			host.ApplyConfig(context.Background(), server.cfg)
			host.RegisterPluginForTest(id, pluginapi.Plugin{Capabilities: pluginapi.Capabilities{
				ClientQuota: apiNativeQuotaContract{}, RequestInterceptor: legacy,
			}})
			host.RegisterPluginForTest("fixture-third-party", pluginapi.Plugin{Capabilities: pluginapi.Capabilities{RequestInterceptor: unrelated}})
			for _, stream := range []bool{false, true} {
				request(stream, http.StatusForbidden, "fixture_interceptor")
			}
			if legacyCalls.Load() != 0 || unrelatedCalls.Load() != 2 || upstreamCalls.Load() != 0 {
				t.Fatalf("legacy hooks=%d, third-party hooks=%d, upstream sends=%d", legacyCalls.Load(), unrelatedCalls.Load(), upstreamCalls.Load())
			}
		})
	}
}

func quotaPluginCompatibilityHTTPFixture(t *testing.T, provider string) (*pluginhost.Host, *Server, string, *atomic.Int32) {
	t.Helper()
	dir := t.TempDir()
	const clientID = "quota-plugin-compat-client"
	account := "quota-plugin-compat-" + provider
	model, providerKey := "quota-plugin-compat-"+provider+"-model", "openai-compatible-"+provider
	path := filepath.ToSlash(filepath.Join(dir, "usage.ndjson"))
	binding := fmt.Sprintf("account-id: %q\npool-id: quota-plugin-compat-pool\nledger-path: %q\nreservation: '0.01'\n", account, path)
	clientQuota, policy := "deepseek: {limit-cny: '1'}", binding
	switch provider {
	case "codex":
		const pool = "codex-pool-0123456789abcdef"
		model, providerKey = "rewardee-quota-plugin-compat-model", "codex"
		clientQuota = "codex-pools: {" + pool + ": {weekly-credits: '1'}}"
		poolPolicy := binding + "name: fixture-codex\nenabled: true\nweekly-credits: '1'\naccount-protection: {stop-used-percent: 90}\n"
		policy = "pools:\n  " + pool + ":\n" + indentQuotaCompatibilityYAML(poolPolicy, "    ")
	case "glm-coding-plan":
		clientQuota = "glm: {five-hour-points: '1', weekly-points: '1'}"
		policy += "five-hour-points: '1'\nweekly-points: '1'\n"
	}
	raw := fmt.Sprintf(`clients:
  - id: %s
    api-key: quota-compat-fixture-downstream
    quotas:
      %s
plugins:
  enabled: true
  dir: %q
  configs:
    %s:
      enabled: true
%s`, clientID, clientQuota, filepath.ToSlash(dir), quotameter.QuotaPluginID(provider), indentQuotaCompatibilityYAML(policy, "      "))
	cfg, err := config.ParseConfigBytes([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = dir
	configaccess.Register(&cfg.SDKConfig)
	t.Cleanup(func() { configaccess.Register(nil) })

	upstreamCalls := new(atomic.Int32)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		http.Error(w, "the fixture must stop before dispatch", http.StatusBadGateway)
	}))
	t.Cleanup(upstream.Close)
	host := pluginhost.New()
	host.ApplyConfig(context.Background(), cfg)
	manager := coreauth.NewManager(nil, nil, nil)
	manager.SetConfig(cfg)
	auth := &coreauth.Auth{ID: account, Provider: providerKey, Status: coreauth.StatusActive,
		Attributes: map[string]string{"api_key": "quota-compat-fixture-upstream", "base_url": upstream.URL}}
	if provider == "codex" {
		auth.Prefix = "rewardee"
		manager.RegisterExecutor(executor.NewCodexExecutor(cfg))
	} else {
		manager.RegisterExecutor(executor.NewOpenAICompatExecutor(providerKey, cfg))
	}
	if _, err := manager.Register(context.Background(), auth); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(account, providerKey, []*registry.ModelInfo{{ID: model, Object: "model"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(account) })
	server := NewServer(cfg, manager, sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"), WithPluginHost(host))
	t.Cleanup(func() {
		if err := server.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return host, server, model, upstreamCalls
}

func indentQuotaCompatibilityYAML(raw, indent string) string {
	return indent + strings.ReplaceAll(strings.TrimSuffix(raw, "\n"), "\n", "\n"+indent) + "\n"
}
