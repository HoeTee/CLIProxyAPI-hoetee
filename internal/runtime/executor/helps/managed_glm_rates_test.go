package helps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func managedGLMRateFixture(t *testing.T) (*config.Config, *cliproxyauth.Auth, cliproxyexecutor.Options) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	anchor := now.Add(-time.Hour)
	raw := fmt.Sprintf(`auth-dir: %q
clients:
  - id: fixture-client
    api-key: fixture-only-key
    quotas:
      glm: {five-hour-points: "100", weekly-points: "100"}
plugins:
  enabled: true
  configs:
    glm-key-quota:
      enabled: true
      five-hour-points: "100"
      weekly-points: "100"
      allowed-models: [glm-5.3, glm-5.4]
      account-id: fixture-account
      pool-id: fixture-pool
      ledger-path: %q
      reservation: "1"
      weekly-anchor: %q
      account-protection: {state-ttl-seconds: 3600}
`, filepath.ToSlash(filepath.Join(dir, "auth")), filepath.ToSlash(filepath.Join(dir, "financial.ndjson")), anchor.Format(time.RFC3339))
	cfg, err := config.ParseConfigBytes([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return overcommitQuotaContract{} })
	t.Cleanup(func() {
		SetManagedQuotaPluginLookup(nil)
		InvalidateManagedUpstreamState("glm-coding-plan", "fixture-account", "fixture-pool")
		if errClose := CloseManagedQuotaLedgers(); errClose != nil {
			t.Error(errClose)
		}
	})
	if err := ObserveManagedUpstreamState(ManagedUpstreamState{Provider: "glm-coding-plan", AccountID: "fixture-account", PoolID: "fixture-pool",
		Source: "test-only", ObservedAt: now, WeeklyReset: anchor.Add(7 * 24 * time.Hour), Allowed: true}); err != nil {
		t.Fatal(err)
	}
	return cfg, &cliproxyauth.Auth{ID: "fixture-account"}, cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.ClientIDMetadataKey: "fixture-client"}}
}

func TestManagedGLMUsesRuntimeRateSnapshot(t *testing.T) {
	for _, multiplier := range []string{"1", "0.5"} {
		t.Run(multiplier, func(t *testing.T) {
			cfg, auth, opts := managedGLMRateFixture(t)
			calls := 0
			cfg.GLMRateSource = func(at time.Time) (quotameter.Rates, error) {
				calls++
				return quotameter.Rates{Provider: "glm-coding-plan", Version: "verified-document-fixture", Source: "official-document-fixture", DispatchAt: at,
					Catalog:   map[string]quotameter.Price{"glm-5.4:standard": {Input: "4.6", Cached: "1.1", Output: "16", Divisor: 10000, Multiplier: multiplier}},
					ToolRates: map[string]string{"mcp_search": "1.2", "mcp_read": "1.2", "mcp_repo": "1.2"}}, nil
			}
			attempt, err := BeginManagedAttempt(context.Background(), cfg, "glm-coding-plan", auth, opts, "glm-5.4")
			if err != nil {
				t.Fatal("synchronized model was denied", err)
			}
			defer attempt.Finish()
			if calls != 1 || attempt.snapshot.Policy.Rates.Version != "verified-document-fixture" {
				t.Fatal("admission did not freeze one runtime rate snapshot")
			}
			input, cached, output := int64(10000), int64(0), int64(0)
			usage := quotameter.Usage{Input: &input, Cached: &cached, Output: &output, Model: "glm-5.4", Speed: "standard", Complete: true, ToolsComplete: true}
			charged, errCharge := attempt.snapshot.Policy.Rates.Charge(usage)
			want := quotameter.Amount(4_600_000_000)
			if multiplier == "0.5" {
				want /= 2
			}
			if errCharge != nil || charged != want {
				t.Fatalf("document price changed: got=%d want=%d err=%v", charged, want, errCharge)
			}
			cfg.GLMRateSource = func(time.Time) (quotameter.Rates, error) {
				return quotameter.Rates{}, errors.New("later synchronization failed")
			}
			chargedAgain, errAgain := attempt.snapshot.Policy.Rates.Charge(usage)
			if errAgain != nil || chargedAgain != charged {
				t.Fatal("later source failure rewrote an admitted request's tariff")
			}
		})
	}
}

func TestManagedGLMRejectsUnknownRateBeforeLedgerAdmission(t *testing.T) {
	cfg, auth, opts := managedGLMRateFixture(t)
	cfg.GLMRateSource = func(at time.Time) (quotameter.Rates, error) {
		r := quotameter.Rates{Provider: "glm-coding-plan", Version: quotameter.CurrentRateVersion, DispatchAt: at}
		return r, r.Freeze()
	}
	attempt, err := BeginManagedAttempt(context.Background(), cfg, "glm-coding-plan", auth, opts, "glm-5.4")
	if err == nil || attempt != nil || !strings.Contains(err.Error(), "rate catalog") {
		t.Fatalf("new model without verified rate admitted: attempt=%v err=%v", attempt, err)
	}
	p, errPolicy := cfg.QuotaPolicy("glm-coding-plan")
	if errPolicy != nil {
		t.Fatal(errPolicy)
	}
	if _, errStat := os.Stat(p.LedgerPath); !os.IsNotExist(errStat) {
		t.Fatalf("rejected model touched the financial journal: %v", errStat)
	}
	old, errOld := BeginManagedAttempt(context.Background(), cfg, "glm-coding-plan", auth, opts, "glm-5.3")
	if errOld != nil {
		t.Fatal("old verified model stopped working", errOld)
	}
	old.Finish()
}
