package helps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func codexMonitorFixture(t *testing.T) (*config.Config, config.ProviderQuotaPolicy, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	raw := fmt.Sprintf(`auth-dir: %q
clients:
  - id: fixture-client
    api-key: fixture-only
    quotas:
      codex: {weekly-credits: "3"}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-protection: {stop-used-percent: 90, state-ttl-seconds: 60}
      weekly-credits: "10"
      reservation: "1"
      account-id: fixture-account
      pool-id: fixture-pool
      ledger-path: %q
`, filepath.ToSlash(dir), filepath.ToSlash(filepath.Join(dir, "financial.ndjson")))
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := cfg.QuotaPolicy("codex")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	return cfg, p, path
}

func TestCodexMonitorAllowsOnlyExpiredSettledLegacyCharges(t *testing.T) {
	SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return overcommitQuotaContract{} })
	t.Cleanup(func() { SetManagedQuotaPluginLookup(nil) })
	at := time.Now().UTC().Truncate(time.Second)
	start := at.Add(-time.Hour)
	charge := func(when time.Time) string {
		return fmt.Sprintf(`{"time":%q,"request_id":"old-request","client_id":"fixture-client","model":"gpt-6.1-sol","input_tokens":303,"cache_read_tokens":0,"cache_write_tokens":0,"output_tokens":13,"price":{"input":2,"cached_input":0.1,"cache_write":2.5,"output":10,"coefficient":1},"cost_usd":0.000736}`, when.Format(time.RFC3339Nano))
	}
	old := charge(start.Add(-time.Second))
	for _, tt := range []struct {
		name, source, ledger string
		allowed              bool
	}{
		{"historical charge", codexOAuthUsageURL, old, true},
		{"no verified upstream source", "fixture", old, false},
		{"current cycle", codexOAuthUsageURL, charge(start), false},
		{"duplicate requests", codexOAuthUsageURL, old + "\n" + old, false},
		{"pending entry", codexOAuthUsageURL, old + "\n" + `{"state":"pending"}`, false},
		{"mixed invalid entries", codexOAuthUsageURL, old + "\n{", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, p, _ := codexMonitorFixture(t)
			t.Chdir(cfg.AuthDir)
			path, err := cfg.LegacyQuotaLedgerPath("codex")
			if err != nil {
				t.Fatal(err)
			}
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			original := tt.ledger + "\n"
			if err = os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			if err = ensureManagedLedgerBinding(cfg, "codex", p); err == nil {
				t.Fatal("nonempty history was accepted before observing a verified weekly window")
			}
			s := ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID, QuotaScope: "workspace",
				Source: tt.source, WeeklyWindowSeconds: 604800, WeeklyReset: start.Add(7 * 24 * time.Hour), ObservedAt: at, Allowed: true}
			err = observeCodexMonitor(cfg, p, s)
			if (err == nil) != tt.allowed {
				t.Fatalf("observeCodexMonitor = %v, want admitted history: %t", err, tt.allowed)
			}
			if tt.allowed {
				if err = CloseManagedQuotaLedgers(); err != nil {
					t.Fatal(err)
				}
				if err = ensureManagedLedgerBinding(cfg, "codex", p); err != nil {
					t.Fatalf("cannot use confirmed weekly window after reopening: %v", err)
				}
			} else if _, err = os.Stat(p.LedgerPath); !os.IsNotExist(err) {
				t.Fatalf("rejected history initialized the Credits ledger: %v", err)
			}
			if after, errRead := os.ReadFile(path); errRead != nil || string(after) != original {
				t.Fatalf("the legacy ledger changed: %v", errRead)
			}
		})
	}
}

func TestCodexMonitorConfirmsEarlyResetWithoutChangingBudgets(t *testing.T) {
	cfg, p, path := codexMonitorFixture(t)
	before, _ := os.ReadFile(path)
	clientsBefore, _ := json.Marshal(cfg.Clients)
	at := time.Now().UTC().Truncate(time.Second)
	start := at.Add(-time.Hour)
	s := ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID, QuotaScope: "workspace", Source: "fixture", WeeklyWindowSeconds: 604800, WeeklyReset: start.Add(7 * 24 * time.Hour), ObservedAt: at, Allowed: true}
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatal(err)
	}
	j, _ := managedJournal(p.LedgerPath)
	first, _ := j.CodexCycle(p.AccountID, p.PoolID)
	s.WeeklyReset = at.Add(7 * 24 * time.Hour)
	s.ObservedAt = at.Add(time.Second)
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatal(err)
	}
	if got, _ := j.CodexCycle(p.AccountID, p.PoolID); got.ID != first.ID {
		t.Fatal("one observation reset accounting")
	}
	// Reload the sidecar to prove a restart retains the candidate confirmation.
	entry, _ := codexMonitorFor(cfg, p)
	codexMonitors.Lock()
	delete(codexMonitors.entries, entry.path)
	codexMonitors.Unlock()
	s.ObservedAt = at.Add(11 * time.Second)
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatal(err)
	}
	got, _ := j.CodexCycle(p.AccountID, p.PoolID)
	if !got.Start.Equal(at) || got.ID == first.ID {
		t.Fatalf("confirmed upstream start not accepted: %+v", got)
	}
	sequence := j.Sequence()
	s.ObservedAt = at.Add(21 * time.Second)
	s.WeeklyReset = s.WeeklyReset.Add(time.Second)
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatal(err)
	}
	if sequence != j.Sequence() {
		t.Fatal("unchanged window reset accounting twice")
	}
	s.QuotaScope = "another-workspace"
	s.ObservedAt = at.Add(31 * time.Second)
	if err := observeCodexMonitor(cfg, p, s); err == nil {
		t.Fatal("cross-account observation accepted")
	}
	s.QuotaScope = "workspace"
	s.WeeklyReset = start.Add(7 * 24 * time.Hour)
	if err := observeCodexMonitor(cfg, p, s); err == nil {
		t.Fatal("backward window accepted")
	}
	after, _ := os.ReadFile(path)
	clientsAfter, _ := json.Marshal(cfg.Clients)
	policyAfter, _ := cfg.QuotaPolicy("codex")
	if string(before) != string(after) || string(clientsBefore) != string(clientsAfter) || policyAfter.WeeklyCredits != p.WeeklyCredits {
		t.Fatal("monitor changed configuration or allocations")
	}
}

func TestCodexOAuthUsageReadsWeeklyFieldsAndRetryAfter(t *testing.T) {
	at := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
	a := &coreauth.Auth{Provider: "codex", Metadata: map[string]any{"access_token": "fixture-token", "account_id": "workspace", "email": "fixture@example.com"}}
	status := 200
	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.String() != "https://chatgpt.com/backend-api/wham/usage" || r.Header.Get("ChatGPT-Account-ID") != "workspace" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Fatal("wrong quota request")
		}
		body := fmt.Sprintf(`{"rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"used_percent":12.25,"limit_window_seconds":604800,"reset_at":%d},"secondary_window":{"used_percent":100,"limit_window_seconds":18000}}}`, at.Add(6*24*time.Hour).Unix())
		return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": []string{"120"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	s, err := readCodexOAuthWeeklyQuota(context.Background(), a, client, func() time.Time { return at })
	if err != nil || s.WeeklyUsedPercent != "12.25" || s.WeeklyWindowSeconds != 604800 || s.QuotaScope != "workspace" || s.Allowed || !s.WeeklyReset.Equal(at.Add(6*24*time.Hour)) {
		t.Fatalf("incorrect account snapshot: %+v %v", s, err)
	}
	status = 429
	_, err = readCodexOAuthWeeklyQuota(context.Background(), a, client, func() time.Time { return at })
	var failure *codexQuotaReadError
	if !errors.As(err, &failure) || !failure.retryAt.Equal(at.Add(120*time.Second)) {
		t.Fatalf("lost Retry-After: %v", err)
	}
	a.Metadata = map[string]any{}
	if _, err = readCodexOAuthWeeklyQuota(context.Background(), a, client, func() time.Time { return at }); err == nil || calls != 2 {
		t.Fatal("unsupported Plan credential reached OAuth quota endpoint")
	}
}

func TestCodexFreeUsageWithoutWeeklyWindow(t *testing.T) {
	for _, tc := range []struct {
		name, plan, response string
		allowed, fails       bool
		used                 int
	}{
		{name: "allowed without windows", plan: "free", response: `{"plan_type":"free","rate_limit":{"allowed":true,"limit_reached":false,"primary_window":null}}`, allowed: true},
		{name: "no timed usage reported", plan: "free", response: `{"rate_limit":{"allowed":true,"primary_window":{"limit_window_seconds":0,"used_percent":null}}}`, allowed: true},
		{name: "short window uses actual usage", plan: "free", response: `{"rate_limit":{"allowed":true,"primary_window":{"used_percent":90.1,"limit_window_seconds":18000}}}`, allowed: true, used: 91},
		{name: "limit overrides permission", plan: "free", response: `{"rate_limit":{"allowed":true,"limit_reached":true}}`},
		{name: "exhausted without reset", plan: "free", response: `{"rate_limit":{"allowed":true,"primary_window":{"used_percent":100,"limit_window_seconds":0}}}`, used: 100},
		{name: "missing permission", plan: "free", response: `{"rate_limit":{"limit_reached":false}}`, fails: true},
		{name: "malformed permission", plan: "free", response: `{"rate_limit":{"allowed":"true"}}`, fails: true},
		{name: "paid workspace must supply weekly", plan: "plus", response: `{"rate_limit":{"allowed":true}}`, fails: true},
		{name: "personal pro must supply weekly", plan: "pro", response: `{"rate_limit":{"allowed":true}}`, fails: true},
		{name: "business workspace must supply weekly", plan: "team", response: `{"rate_limit":{"allowed":true}}`, fails: true},
		{name: "business seat label must supply weekly", plan: "self_serve_business_prolite", response: `{"rate_limit":{"allowed":true}}`, fails: true},
		{name: "mismatched upstream plan", plan: "free", response: `{"plan_type":"plus","rate_limit":{"allowed":true}}`, fails: true},
		{name: "broken weekly window does not fall back", plan: "free", response: `{"rate_limit":{"allowed":true,"primary_window":{"limit_window_seconds":604800,"used_percent":1}}}`, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := &coreauth.Auth{Provider: "codex", Attributes: map[string]string{"plan_type": tc.plan}, Metadata: map[string]any{"access_token": "fixture-token", "account_id": "workspace", "email": "fixture@example.com"}}
			client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.response))}, nil
			})}
			state, err := readCodexOAuthWeeklyQuota(context.Background(), auth, client, time.Now)
			if tc.fails {
				if err == nil {
					t.Fatalf("unverified usage was accepted: %+v", state)
				}
				return
			}
			if err != nil || !state.CodexNoWeeklyWindow || !state.WeeklyReset.IsZero() || state.Allowed != tc.allowed || state.UsedPercent != tc.used {
				t.Fatalf("Free usage: %+v, error %v", state, err)
			}
		})
	}
}

func TestCodexQuotaPollerRunsWithoutModelRequestsAndCancels(t *testing.T) {
	cfg, p, _ := codexMonitorFixture(t)
	at := time.Now().UTC().Truncate(time.Second)
	tick := make(chan time.Time)
	waiting := make(chan struct{}, 1)
	queried := make(chan struct{}, 2)
	RegisterManagedUpstreamRefresher("codex", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (ManagedUpstreamState, error) {
		queried <- struct{}{}
		return ManagedUpstreamState{Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID, QuotaScope: "workspace", Source: "fixture", WeeklyWindowSeconds: 604800, WeeklyReset: at.Add(6 * 24 * time.Hour), ObservedAt: at, Allowed: true}, nil
	})
	t.Cleanup(func() { RegisterManagedUpstreamRefresher("codex", nil) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runCodexQuotaMonitor(ctx, func() (*config.Config, []*coreauth.Auth) {
			return cfg, []*coreauth.Auth{{ID: p.AccountID, Provider: "codex"}}
		}, func() time.Time { return at }, func(d time.Duration) <-chan time.Time {
			if d != 10*time.Second {
				t.Errorf("poll interval %v", d)
			}
			waiting <- struct{}{}
			return tick
		})
	}()
	<-queried
	<-waiting
	at = at.Add(10 * time.Second)
	tick <- at
	<-queried
	<-waiting
	cancel()
	<-done
}

func TestCodexQuotaRequestRefreshHonorsBackgroundBackoff(t *testing.T) {
	retryAt := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	for _, test := range []struct {
		name    string
		failure error
	}{
		{name: "rate limited", failure: &codexQuotaReadError{status: 429, retryAt: retryAt}},
		{name: "unsupported connection", failure: errors.New("official Codex OAuth usage is unavailable for this connection")},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, p, _ := codexMonitorFixture(t)
			calls := 0
			RegisterManagedUpstreamRefresher("codex", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (ManagedUpstreamState, error) {
				calls++
				return ManagedUpstreamState{}, test.failure
			})
			t.Cleanup(func() { RegisterManagedUpstreamRefresher("codex", nil) })
			a := &coreauth.Auth{ID: p.AccountID, Provider: "codex"}
			if err := RefreshManagedUpstreamState(context.Background(), cfg, "codex", a); err == nil || err.Error() != test.failure.Error() {
				t.Fatalf("initial upstream failure changed: %v", err)
			}
			entry, err := codexMonitorFor(cfg, p)
			if err != nil {
				t.Fatal(err)
			}
			entry.mu.Lock()
			if test.name == "rate limited" && !entry.state.NextPoll.Equal(retryAt) {
				t.Errorf("Retry-After lost: %v", entry.state.NextPoll)
			}
			entry.state.NextPoll = retryAt
			entry.mu.Unlock()
			err = RefreshManagedUpstreamState(context.Background(), cfg, "codex", a)
			if err == nil || !strings.Contains(err.Error(), test.failure.Error()) || !strings.Contains(err.Error(), retryAt.Format(time.RFC3339Nano)) {
				t.Fatalf("retry response lost the original failure or retry time: %v", err)
			}
			if calls != 1 {
				t.Fatal("request bypassed the retry window")
			}
		})
	}
}

func TestCodexQuotaRequestRefreshBackoffWithoutPreviousFailure(t *testing.T) {
	cfg, p, _ := codexMonitorFixture(t)
	entry, err := codexMonitorFor(cfg, p)
	if err != nil {
		t.Fatal(err)
	}
	retryAt := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	entry.mu.Lock()
	entry.state.Failures, entry.state.NextPoll, entry.state.LastError = 1, retryAt, ""
	entry.mu.Unlock()
	RegisterManagedUpstreamRefresher("codex", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (ManagedUpstreamState, error) {
		t.Fatal("backoff without a recorded message reached upstream")
		return ManagedUpstreamState{}, nil
	})
	t.Cleanup(func() { RegisterManagedUpstreamRefresher("codex", nil) })
	err = RefreshManagedUpstreamState(context.Background(), cfg, "codex", &coreauth.Auth{ID: p.AccountID, Provider: "codex"})
	if err == nil || !strings.Contains(err.Error(), "previous Codex quota query failed") || !strings.Contains(err.Error(), retryAt.Format(time.RFC3339Nano)) {
		t.Fatalf("missing failure did not produce useful retry diagnostics: %v", err)
	}
}

func TestCodexMonitorUnblocksFloatingPostExpiryWindowAndAnchorsAfterFirstRequest(t *testing.T) {
	cfg, p, _ := codexMonitorFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	oldEnd := now.Add(-5 * time.Minute)
	oldStart := oldEnd.Add(-7 * 24 * time.Hour)

	// Seed an expired anchored cycle from 7 days ago.
	j, err := managedJournal(p.LedgerPath)
	if err != nil {
		t.Fatal(err)
	}
	oldCycle, err := j.ConfirmCodexCycle(p.AccountID, p.PoolID, "workspace", oldStart, oldEnd, oldStart.Add(time.Minute), time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	// Poll 1: old cycle expired, OpenAI returns floating "Resets in 7d 0h" (used_percent == 0, weekly_reset == now + 7d).
	t1 := now.Add(-40 * time.Second)
	s := ManagedUpstreamState{
		Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID, QuotaScope: "workspace",
		Source: codexOAuthUsageURL, WeeklyWindowSeconds: 604800,
		WeeklyReset: t1.Add(7 * 24 * time.Hour), ObservedAt: t1, Allowed: true, UsedPercent: 0, WeeklyUsedPercent: "0",
	}
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatalf("post-expiry floating poll 1 failed: %v", err)
	}
	prov, ok := j.CodexCycle(p.AccountID, p.PoolID)
	if !ok || !prov.Provisional || prov.ID == oldCycle.ID || !prov.Start.Equal(t1) {
		t.Fatalf("expected immediate provisional cycle after expiry, got %+v ok=%v", prov, ok)
	}
	seqAfterProv := j.Sequence()

	// Poll 2 (+10s): still idle, OpenAI slides weekly_reset forward by +10s. Must not deadlock or churn ledger.
	t2 := t1.Add(10 * time.Second)
	s.ObservedAt, s.WeeklyReset = t2, t2.Add(7*24*time.Hour)
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatalf("idle floating poll 2 failed: %v", err)
	}
	if j.Sequence() != seqAfterProv {
		t.Fatalf("idle floating poll churned ledger: seq=%d want=%d", j.Sequence(), seqAfterProv)
	}

	// First Codex request activates and freezes OpenAI's real window at tActivate.
	tActivate := t2.Add(5 * time.Second)
	fixedReset := tActivate.Add(7 * 24 * time.Hour)
	s.ObservedAt, s.WeeklyReset, s.UsedPercent, s.WeeklyUsedPercent = tActivate.Add(2*time.Second), fixedReset, 1, "1"
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatalf("first fixed poll failed: %v", err)
	}
	stillProv, _ := j.CodexCycle(p.AccountID, p.PoolID)
	if !stillProv.Provisional {
		t.Fatal("single observation anchored provisional cycle before 10s confirmation")
	}

	// +10s later, same fixed weekly_reset confirms and anchors in place while preserving prov.ID.
	s.ObservedAt = tActivate.Add(13 * time.Second)
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatalf("confirming fixed poll failed: %v", err)
	}
	anchored, _ := j.CodexCycle(p.AccountID, p.PoolID)
	if anchored.Provisional || anchored.ID != prov.ID || !anchored.Start.Equal(tActivate) || !anchored.End.Equal(fixedReset) {
		t.Fatalf("anchored cycle mismatch: got %+v, want ID=%s Start=%s End=%s Provisional=false", anchored, prov.ID, tActivate, fixedReset)
	}
}

func TestCodexMonitorProvisionalNearBoundaryAnchorsInsteadOfMintingNewID(t *testing.T) {
	cfg, p, _ := codexMonitorFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	provEnd := now.Add(-30 * time.Second)
	provStart := provEnd.Add(-7 * 24 * time.Hour)

	j, err := managedJournal(p.LedgerPath)
	if err != nil {
		t.Fatal(err)
	}
	prov, err := j.ConfirmCodexCycleWithState(p.AccountID, p.PoolID, "workspace", provStart, provEnd, provStart, time.Time{}, true)
	if err != nil || !prov.Provisional {
		t.Fatalf("seed provisional = %+v err=%v", prov, err)
	}

	// Request admitted 2s before provEnd freezes start=provEnd-2s while used_percent is still 0.
	// Poll at provEnd+1s looks floating (|start - obs| = 3s <= 5s) and must NOT mint a new provisional ID.
	reqAt := provEnd.Add(-2 * time.Second)
	s := ManagedUpstreamState{
		Provider: "codex", AccountID: p.AccountID, PoolID: p.PoolID, QuotaScope: "workspace",
		Source: codexOAuthUsageURL, WeeklyWindowSeconds: 604800,
		WeeklyReset: reqAt.Add(7 * 24 * time.Hour), ObservedAt: provEnd.Add(time.Second), Allowed: true, UsedPercent: 0, WeeklyUsedPercent: "0",
	}
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatal(err)
	}
	afterNear, _ := j.CodexCycle(p.AccountID, p.PoolID)
	if afterNear.ID != prov.ID || !afterNear.Provisional {
		t.Fatalf("near-boundary poll prematurely rolled provisional cycle: %+v", afterNear)
	}

	// Next two polls (10s apart) see the frozen start=reqAt (>5s behind ObservedAt) and anchor in place with prov.ID.
	s.ObservedAt = provEnd.Add(11 * time.Second)
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatal(err)
	}
	s.ObservedAt = provEnd.Add(22 * time.Second)
	if err := observeCodexMonitor(cfg, p, s); err != nil {
		t.Fatal(err)
	}
	anchored, _ := j.CodexCycle(p.AccountID, p.PoolID)
	if anchored.Provisional || anchored.ID != prov.ID || !anchored.Start.Equal(reqAt) {
		t.Fatalf("near-boundary fixed window did not anchor in place: %+v want ID=%s Start=%s", anchored, prov.ID, reqAt)
	}
}

func TestCodexRotationOnlyClearsAuthenticationBackoff(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			cfg, p, _ := codexMonitorFixture(t)
			now := time.Now().UTC().Truncate(time.Second)
			retry := now.Add(time.Hour)
			a := &coreauth.Auth{ID: p.AccountID, Provider: "codex", Metadata: map[string]any{"access_token": "fresh"}}
			recordCodexMonitorFailure(cfg, p, &codexQuotaReadError{status: status, retryAt: retry}, now)
			ObserveManagedUpstreamFailure(cfg, "codex", a, status, now)
			defer InvalidateManagedUpstreamState("codex", p.AccountID, p.PoolID)
			entry, err := codexMonitorFor(cfg, p)
			if err != nil {
				t.Fatal(err)
			}
			other := a.Clone()
			other.ID = "another-account"
			NotifyManagedCredentialRotated(cfg, other)
			if entry.state.Failures != 1 {
				t.Fatal("unrelated credential cleared backoff")
			}
			NotifyManagedCredentialRotated(cfg, a)
			var saved codexMonitorSnapshot
			data, err := os.ReadFile(entry.path)
			if err != nil || json.Unmarshal(data, &saved) != nil {
				t.Fatal("missing persisted monitor")
			}
			managedMeters.Lock()
			_, cached := managedMeters.states["codex:"+p.AccountID+":"+p.PoolID]
			managedMeters.Unlock()
			if status == 401 || status == 403 {
				if !saved.NextPoll.IsZero() || saved.Failures != 0 || saved.LastError != "" || cached {
					t.Fatal("authentication failure retained")
				}
			} else if !saved.NextPoll.Equal(retry) || saved.Failures != 1 || status == 429 && !cached {
				t.Fatal("non-authentication backoff changed")
			}
		})
	}
}

func TestManagedQuotaRefreshable401Classification(t *testing.T) {
	for _, failure := range []*codexQuotaReadError{{status: 401}, {status: 401, permanent: true}, {status: 403}, {status: 429}} {
		var marker RefreshableOAuthRejection
		err := managedUpstreamVerificationError("codex", failure)
		if errors.As(err, &marker) != (failure.status == 401 && !failure.permanent) {
			t.Fatalf("unexpected classification of %+v: %v", failure, err)
		}
	}
}
