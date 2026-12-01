package pluginhost

import (
	"context"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tidwall/gjson"
	"gopkg.in/yaml.v3"
)

func TestManagedQuotaCompatibilityAllowsUnrelatedLegacyQuotaInterception(t *testing.T) {
	var cfg config.Config
	if err := yaml.Unmarshal([]byte(`
openai-compatibility:
  - name: team-deepseek
    base-url: https://api.deepseek.com/v1
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      pricing: {}
    deepseek-key-quota:
      enabled: true
      provider-pools:
        team-deepseek: {}
`), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Plugins.Dir = t.TempDir()
	host := New()
	ctx := context.Background()
	host.ApplyConfig(ctx, &cfg)
	legacyCalls, deepseekCalls := 0, 0
	host.RegisterPluginForTest("codex-key-quota", pluginapi.Plugin{Capabilities: pluginapi.Capabilities{
		RequestInterceptor: requestInterceptorFunc(func(context.Context, pluginapi.RequestInterceptRequest) (pluginapi.RequestInterceptResponse, error) {
			legacyCalls++
			return pluginapi.RequestInterceptResponse{Terminate: true, StatusCode: http.StatusForbidden}, nil
		}),
	}})
	host.RegisterPluginForTest("deepseek-key-quota", pluginapi.Plugin{Capabilities: pluginapi.Capabilities{
		RequestInterceptor: requestInterceptorFunc(func(context.Context, pluginapi.RequestInterceptRequest) (pluginapi.RequestInterceptResponse, error) {
			deepseekCalls++
			return pluginapi.RequestInterceptResponse{}, nil
		}),
	}})

	legacy := host.InterceptRequestAfterAuth(ctx, pluginapi.RequestInterceptRequest{Provider: "codex"})
	if !legacy.Terminate || legacy.StatusCode != http.StatusForbidden || legacyCalls != 1 || deepseekCalls != 0 {
		t.Fatalf("legacy provider interception changed: %#v, codex=%d, deepseek=%d", legacy, legacyCalls, deepseekCalls)
	}
	managed := host.InterceptRequestAfterAuth(ctx, pluginapi.RequestInterceptRequest{Provider: cfg.OpenAICompatibility[0].ProviderKey()})
	if !managed.Terminate || managed.StatusCode != http.StatusServiceUnavailable ||
		gjson.GetBytes(managed.ResponseBody, "error.code").String() != "quota_plugin_incompatible" ||
		legacyCalls != 1 || deepseekCalls != 0 {
		t.Fatalf("managed provider bypassed the contract check: %#v, codex=%d, deepseek=%d", managed, legacyCalls, deepseekCalls)
	}
}
