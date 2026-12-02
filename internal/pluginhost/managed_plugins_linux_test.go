//go:build linux && cgo

package pluginhost

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"gopkg.in/yaml.v3"
)

// This gate exercises the actual shared-library ABI rather than a mock loader.
// Build the three example .so files and point the explicit test environment at
// that isolated directory. No upstream or existing ledger is accessed.
func TestManagedQuotaDynamicLibrariesNegotiateNewContract(t *testing.T) {
	dir := os.Getenv("CLIPROXY_QUOTA_PLUGIN_TEST_DIR")
	if dir == "" {
		t.Skip("set CLIPROXY_QUOTA_PLUGIN_TEST_DIR to the isolated built .so directory")
	}
	var cfg config.Config
	raw := fmt.Sprintf(`plugins:
  enabled: true
  dir: %q
  configs:
    glm-key-quota:
      enabled: true
      ledger-path: %q
      account-id: test-glm
      pool-id: test-glm
      reservation: '1'
      five-hour-points: '100'
      weekly-points: '1000'
      allowed-models: [glm-5.3]
    codex-key-quota:
      enabled: true
      ledger-path: %q
      account-id: test-codex
      pool-id: test-codex
      reservation: '1'
      weekly-credits: '1000'
      account-protection:
        stop-used-percent: 90
    deepseek-key-quota:
      enabled: true
      ledger-path: %q
      account-id: test-deepseek
      pool-id: test-deepseek
      reservation: '0.01'
`, dir, filepath.Join(t.TempDir(), "glm.ndjson"), filepath.Join(t.TempDir(), "codex.ndjson"), filepath.Join(t.TempDir(), "deepseek.ndjson"))
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	host := New()
	t.Cleanup(func() { host.ShutdownAllContext(context.Background()) })
	host.ApplyConfig(context.Background(), &cfg)
	for _, id := range []string{"glm-key-quota", "codex-key-quota", "deepseek-key-quota"} {
		plugin := host.ClientQuotaPlugin(id)
		version, ok := plugin.(interface{ QuotaContractVersion() int })
		if !ok || version.QuotaContractVersion() != quotameter.ContractVersion {
			t.Fatalf("%s did not negotiate the new financial contract: %#v", id, plugin)
		}
	}
	if host.HasRequestInterceptors() || host.HasStreamInterceptors() {
		t.Fatal("managed v2 libraries registered legacy financial interceptors")
	}
}
