package helps

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func namedCodexRuntimeFixture(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	raw := fmt.Sprintf(`auth-dir: %q
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: personal-auth
      pool-id: personal
      weekly-credits: "10"
      reservation: "1"
      ledger-path: %q
      account-protection: {stop-used-percent: 90}
      pools:
        codex-pool-business:
          name: Business
          enabled: true
          account-id: business-auth
          pool-id: business
          weekly-credits: "20"
          reservation: "1"
          ledger-path: %q
          account-protection: {stop-used-percent: 90}
`, filepath.ToSlash(dir), filepath.ToSlash(filepath.Join(dir, "personal.ndjson")), filepath.ToSlash(filepath.Join(dir, "business.ndjson")))
	cfg, err := config.ParseConfigBytes([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestNamedCodexAdmissionSettlesAndReservesOnlySelectedPool(t *testing.T) {
	cfg := namedCodexRuntimeFixture(t)
	cfg.Clients = []config.ClientConfig{{ID: "member", APIKey: "fixture-key", Quotas: config.ClientQuotas{Codex: &config.CodexClientQuota{WeeklyCredits: quotameter.Amount(quotameter.Scale)}, CodexPools: map[string]*config.CodexClientQuota{"codex-pool-business": {WeeklyCredits: quotameter.Amount(2 * quotameter.Scale)}}}}}
	SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return overcommitQuotaContract{} })
	t.Cleanup(func() { SetManagedQuotaPluginLookup(nil); _ = CloseManagedQuotaLedgers() })
	now := time.Now().UTC()
	for _, account := range []string{"personal-auth", "business-auth"} {
		_, p, _ := cfg.CodexPolicyForAccount(account)
		if err := ObserveManagedUpstreamState(ManagedUpstreamState{Provider: "codex", AccountID: account, PoolID: p.PoolID, Source: "fixture", ObservedAt: now, WeeklyReset: now.Add(6 * 24 * time.Hour), Allowed: true}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { InvalidateManagedUpstreamState("codex", account, p.PoolID) })
	}
	opts := coreexecutor.Options{Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "member"}}
	personal, err := BeginManagedAttempt(context.Background(), cfg, "codex", &coreauth.Auth{ID: "personal-auth", Provider: "codex"}, opts, "gpt-6.2-sol")
	if err != nil {
		t.Fatal(err)
	}
	if err := personal.Dispatch(); err != nil {
		t.Fatal(err)
	}
	personal.Finish()
	if _, err := BeginManagedAttempt(context.Background(), cfg, "codex", &coreauth.Auth{ID: "personal-auth", Provider: "codex"}, opts, "gpt-6.2-sol"); err == nil {
		t.Fatal("personal reservation escaped its client limit")
	}
	business, err := BeginManagedAttempt(context.Background(), cfg, "codex", &coreauth.Auth{ID: "business-auth", Provider: "codex"}, opts, "gpt-6.2-sol")
	if err != nil {
		t.Fatalf("personal reservation blocked Business pool: %v", err)
	}
	if err := business.Dispatch(); err != nil {
		t.Fatal(err)
	}
	if err := business.ObserveJSON([]byte(`{"model":"gpt-6.2-sol","usage":{"input_tokens":19,"input_tokens_details":{"cached_tokens":0},"output_tokens":5}}`), true); err != nil {
		t.Fatal(err)
	}
	business.Finish()
	if business.snapshot.AccountID != "business-auth" || business.snapshot.Policy.ClientWeekly.String() != "2" {
		t.Fatal("wrong selected account or client allocation")
	}
	view, err := cfg.ProjectCodexPool("codex-pool-business")
	if err != nil {
		t.Fatal(err)
	}
	state, err := ReadManagedQuotaState("codex", view)
	if err != nil {
		t.Fatal(err)
	}
	bw := state.Summary.(map[string]QuotaWindowView)["weekly-credits"]
	state, err = ReadManagedQuotaState("codex", cfg)
	if err != nil {
		t.Fatal(err)
	}
	pw := state.Summary.(map[string]QuotaWindowView)["weekly-credits"]
	if bw.Used <= 0 || bw.Reserved != 0 || pw.Used != 0 || pw.Reserved != quotameter.Amount(quotameter.Scale) {
		t.Fatalf("cross-pool accounting: personal=%+v business=%+v", pw, bw)
	}
}

func TestNamedCodexPoolsResolveSelectedCredential(t *testing.T) {
	cfg := namedCodexRuntimeFixture(t)
	auth := &coreauth.Auth{ID: "business-auth", Provider: "codex"}
	p, err := managedBoundPolicy(cfg, "codex", auth)
	if err != nil {
		t.Fatalf("second OAuth credential must resolve its own policy: %v", err)
	}
	if p.AccountID != "business-auth" || p.WeeklyCredits.String() != "20" {
		t.Fatalf("wrong pool: %+v", p)
	}
}

func TestNamedCodexMonitorPollsEveryPoolAndKeepsIndependentCycles(t *testing.T) {
	cfg := namedCodexRuntimeFixture(t)
	t.Cleanup(func() { _ = CloseManagedQuotaLedgers() })
	observed := map[string]int{}
	at := time.Now().UTC().Truncate(time.Second)
	RegisterManagedUpstreamRefresher("codex", func(_ context.Context, _ *config.Config, auth *coreauth.Auth, p config.ProviderQuotaPolicy) (ManagedUpstreamState, error) {
		observed[auth.ID]++
		reset := at.Add(6 * 24 * time.Hour)
		if auth.ID == "business-auth" {
			reset = reset.Add(-time.Hour)
		}
		return ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID, QuotaScope: auth.ID, Source: "test-upstream", ObservedAt: at, WeeklyReset: reset, WeeklyWindowSeconds: 604800, Allowed: true}, nil
	})
	t.Cleanup(func() { RegisterManagedUpstreamRefresher("codex", nil) })
	ctx, cancel := context.WithCancel(context.Background())
	auths := []*coreauth.Auth{{ID: "personal-auth", Provider: "codex"}, {ID: "business-auth", Provider: "codex"}}
	runCodexQuotaMonitor(ctx, func() (*config.Config, []*coreauth.Auth) { return cfg, auths }, func() time.Time { return at }, func(time.Duration) <-chan time.Time { cancel(); return make(chan time.Time) })
	if observed["personal-auth"] != 1 || observed["business-auth"] != 1 {
		t.Fatalf("not every pool polled: %v", observed)
	}
	_, personal, _ := cfg.CodexPolicyForAccount("personal-auth")
	_, business, _ := cfg.CodexPolicyForAccount("business-auth")
	if managedBindingPath(cfg, personal) == managedBindingPath(cfg, business) {
		t.Fatal("pools share one binding watermark")
	}
	pc, pok := currentCodexCycle(personal)
	bc, bok := currentCodexCycle(business)
	if !pok || !bok || pc.Scope == bc.Scope || pc.Start.Equal(bc.Start) {
		t.Fatalf("account cycles were conflated: %+v %+v", pc, bc)
	}
	if personal.WeeklyCredits.String() != "10" || business.WeeklyCredits.String() != "20" {
		t.Fatal("monitor rewrote budgets")
	}
}
