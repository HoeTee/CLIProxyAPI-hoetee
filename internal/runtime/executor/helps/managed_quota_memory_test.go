package helps

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type sequenceTrackingRecorder struct {
	seq        uint64
	incomplete bool
	recorded   []quotameter.AttemptSnapshot
}

func (r *sequenceTrackingRecorder) RecordBilling(a quotameter.AttemptSnapshot) error {
	r.recorded = append(r.recorded, a)
	if a.Sequence > r.seq {
		r.seq = a.Sequence
	}
	return nil
}

func (r *sequenceTrackingRecorder) BillingSequence() uint64 { return r.seq }
func (r *sequenceTrackingRecorder) BillingIncomplete() bool { return r.incomplete }

func TestObserveJSONStripsAttributionPayload(t *testing.T) {
	attempt, path := observedCodexAttempt(t)
	bigAttr := `{"items":[{"text":"` + strings.Repeat("z", 200*1024) + `"}]}`
	payload := []byte(fmt.Sprintf(
		`{"type":"response.completed","response":{"model":"gpt-6.1-sol","usage":{"input_tokens":19,"input_tokens_details":{"cached_tokens":0,"extra":"drop"},"output_tokens":5,"attribution":%s}}}`,
		bigAttr,
	))
	if err := attempt.ObserveJSON(payload, true); err != nil {
		t.Fatalf("ObserveJSON with attribution failed: %v", err)
	}
	row := attempt.journal.Snapshots()[0]
	if row.State != "settled" || row.Reserved != 0 || row.Charged.String() != "0.0022" {
		t.Fatalf("unexpected settlement with attribution payload: %+v", row)
	}
	if strings.Contains(string(row.Usage.Raw), "attribution") || strings.Contains(string(row.Observation.Raw), "attribution") {
		t.Fatalf("attribution leaked into memory: usage=%s obs=%s", row.Usage.Raw, row.Observation.Raw)
	}
	for id, comp := range row.Components {
		if strings.Contains(string(comp.Raw), "attribution") {
			t.Fatalf("attribution leaked into component %s: %s", id, comp.Raw)
		}
	}
	rawDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawDisk), "attribution") {
		t.Fatal("attribution payload was persisted to NDJSON journal")
	}
}

func TestIncrementalStartupBillingReplaySkipsPersistedSequences(t *testing.T) {
	t.Cleanup(func() {
		SetManagedBillingRecorder(nil)
		if err := CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "incremental.ndjson")
	j, err := quotameter.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	day1 := time.Date(2026, 11, 16, 1, 0, 0, 0, time.UTC)
	rates := quotameter.Rates{Provider: "codex", Version: quotameter.CurrentRateVersion, DispatchAt: day1}
	if err := rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	policy := quotameter.Policy{
		Provider: "codex", AccountID: "acc", PoolID: "pool", Unit: "credits",
		Weekly: quotameter.Amount(1000 * quotameter.Scale), ClientWeekly: quotameter.Amount(1000 * quotameter.Scale),
		Reserve: quotameter.Amount(quotameter.Scale), CycleStart: day1, Rates: rates,
	}
	outCount := int64(1000)
	zero := int64(0)
	// Old attempt (will fold when day4 arrives).
	if err := j.Admit(quotameter.AttemptSnapshot{AttemptID: "old-1", ExecutionID: "exec-1", ClientID: "alice", Policy: policy}, day1); err != nil {
		t.Fatal(err)
	}
	if err := j.Settle("old-1", quotameter.Usage{Input: &zero, Cached: &zero, Output: &outCount, Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "old-1:usage", Revision: 1}, day1); err != nil {
		t.Fatal(err)
	}
	seqAfterOld := j.Sequence()

	// Recent attempt (day 4).
	day4 := day1.Add(72 * time.Hour)
	if err := j.Admit(quotameter.AttemptSnapshot{AttemptID: "recent-1", ExecutionID: "exec-2", ClientID: "alice", Policy: policy}, day4); err != nil {
		t.Fatal(err)
	}
	if err := j.Settle("recent-1", quotameter.Usage{Input: &zero, Cached: &zero, Output: &outCount, Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "recent-1:usage", Revision: 1}, day4); err != nil {
		t.Fatal(err)
	}
	latestSeq := j.Sequence()
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	// Case 1: Recorder already at latestSeq and complete -> replays nothing.
	recUpToDate := &sequenceTrackingRecorder{seq: latestSeq}
	SetManagedBillingRecorder(recUpToDate)
	if _, err := managedJournal(path); err != nil {
		t.Fatal(err)
	}
	if len(recUpToDate.recorded) != 0 {
		t.Fatalf("up-to-date recorder replayed %d snapshots, want 0", len(recUpToDate.recorded))
	}

	// Case 2: Recorder at seqAfterOld -> replays only recent-1 (Sequence > seqAfterOld).
	recMid := &sequenceTrackingRecorder{seq: seqAfterOld}
	SetManagedBillingRecorder(recMid)
	if len(recMid.recorded) != 1 || recMid.recorded[0].AttemptID != "recent-1" {
		t.Fatalf("incremental replay from mid sequence = %+v, want only recent-1", recMid.recorded)
	}

	// Case 3: Recorder marked incomplete -> replays full history including folded old-1 from disk.
	recIncomplete := &sequenceTrackingRecorder{seq: latestSeq, incomplete: true}
	SetManagedBillingRecorder(recIncomplete)
	seen := map[string]bool{}
	for _, a := range recIncomplete.recorded {
		seen[a.AttemptID] = true
	}
	if !seen["old-1"] || !seen["recent-1"] {
		t.Fatalf("incomplete recorder did not replay folded + active attempts: seen=%v", seen)
	}
}

func TestReadManagedQuotaStateAccountsForFoldedTerminalAttempts(t *testing.T) {
	t.Cleanup(func() {
		SetManagedQuotaPluginLookup(nil)
		SetManagedBillingRecorder(nil)
		if err := CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	ledgerPath := filepath.Join(dir, "codex.ndjson")
	now := time.Now().UTC().Truncate(time.Second)
	cycleStart := now.Add(-72 * time.Hour)
	oldAt := cycleStart.Add(time.Hour) // >24h before now, same 7-day cycle

	j, err := quotameter.Open(ledgerPath)
	if err != nil {
		t.Fatal(err)
	}
	rates := quotameter.Rates{Provider: "codex", Version: quotameter.CurrentRateVersion, DispatchAt: oldAt}
	if err := rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	policy := quotameter.Policy{
		Provider: "codex", AccountID: "acct-view", PoolID: "pool-view", Unit: "credits",
		Weekly: quotameter.Amount(100 * quotameter.Scale), ClientWeekly: quotameter.Amount(50 * quotameter.Scale),
		Reserve: quotameter.Amount(quotameter.Scale), CycleStart: cycleStart, Rates: rates,
	}
	zero := int64(0)
	outFourK := int64(4000) // 1 credit
	// Two old settled attempts (2 credits total) that will fold once recent attempt arrives.
	for i := range 2 {
		id := fmt.Sprintf("old-%d", i)
		if err := j.Admit(quotameter.AttemptSnapshot{AttemptID: id, ExecutionID: id, ClientID: "alice", Policy: policy}, oldAt.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := j.Settle(id, quotameter.Usage{Input: &zero, Cached: &zero, Output: &outFourK, Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: id + ":usage", Revision: 1}, oldAt.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// One recent settled attempt (1 credit) and one pending attempt (1 credit reserve).
	if err := j.Admit(quotameter.AttemptSnapshot{AttemptID: "recent", ExecutionID: "recent", ClientID: "alice", Policy: policy}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := j.Settle("recent", quotameter.Usage{Input: &zero, Cached: &zero, Output: &outFourK, Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "recent:usage", Revision: 1}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := j.Admit(quotameter.AttemptSnapshot{AttemptID: "pending-att", ExecutionID: "pending-att", ClientID: "alice", Policy: policy}, now); err != nil {
		t.Fatal(err)
	}
	if err := j.Pending("pending-att", "upstream attempt ended without complete billable usage", now); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return overcommitQuotaContract{} })
	if err := ObserveManagedUpstreamState(ManagedUpstreamState{
		Provider: "codex", AccountID: "acct-view", PoolID: "pool-view",
		Source: "fixture", ObservedAt: now, WeeklyReset: cycleStart.Add(7 * 24 * time.Hour),
		Allowed: true, UsedPercent: 10,
	}); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := fmt.Sprintf(`auth-dir: %q
clients:
  - id: alice
    api-key: sk-alice-view-test
    quotas:
      codex: {weekly-credits: "50"}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-protection: {stop-used-percent: 95, state-ttl-seconds: 60}
      weekly-credits: "100"
      reservation: "1"
      weekly-anchor: %q
      local-weekly-window: true
      account-id: acct-view
      pool-id: pool-view
      ledger-path: %q
`, filepath.ToSlash(dir), cycleStart.Format(time.RFC3339), filepath.ToSlash(ledgerPath))
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	view, err := ReadManagedQuotaState("codex", cfg)
	if err != nil {
		t.Fatalf("ReadManagedQuotaState failed: %v", err)
	}
	summary, ok := view.Summary.(map[string]QuotaWindowView)
	if !ok {
		t.Fatalf("unexpected summary type: %T", view.Summary)
	}
	got := summary["weekly-credits"]
	wantUsed := quotameter.Amount(3 * quotameter.Scale)
	wantReserve := quotameter.Amount(quotameter.Scale)
	wantRemaining := quotameter.Amount(96 * quotameter.Scale)
	if got.Used != wantUsed || got.Reserved != wantReserve || got.Pending != wantReserve || got.PendingAttempts != 1 || got.Remaining != wantRemaining {
		t.Fatalf("global weekly view mismatch across folded attempts: %+v", got)
	}
	aliceWindows, ok := view.Clients["alice"].(map[string]QuotaWindowView)
	if !ok {
		t.Fatalf("missing alice view: %+v", view.Clients)
	}
	alice := aliceWindows["weekly-credits"]
	wantAliceRemaining := quotameter.Amount(46 * quotameter.Scale)
	if alice.Used != wantUsed || alice.Reserved != wantReserve || alice.PendingAttempts != 1 || alice.Remaining != wantAliceRemaining {
		t.Fatalf("alice weekly view mismatch across folded attempts: %+v", alice)
	}
}
