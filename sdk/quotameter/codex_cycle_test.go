package quotameter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCodexCyclePreservesBaselineLiabilityAndSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	at := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
	p := testPolicy(t, at)
	p.Provider, p.Unit, p.FiveHour, p.ClientFiveHour = "codex", "credits", 0, 0
	p.Rates.Provider = "codex"
	p.Weekly, p.ClientWeekly, p.Reserve = amount(t, "3"), amount(t, "3"), amount(t, "1")
	admit(t, j, "pending", p, at)
	if err := j.Pending("pending", missingUsageReason, at); err != nil {
		t.Fatal(err)
	}
	admit(t, j, "settled", p, at)
	if err := j.Settle("settled", Usage{Input: count(0), Cached: count(0), Output: count(2500), Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "bill", Revision: 1}, at); err != nil {
		t.Fatal(err)
	}
	before := j.Snapshots()
	oldID := j.attempts["settled"].CycleID
	if j.attempts["settled"].Charged <= 0 {
		t.Fatal("baseline did not contain a real charge")
	}
	start := at.Add(-24 * time.Hour)
	baseline, err := j.ConfirmCodexCycle("account", "pool", "workspace", start, start.Add(7*24*time.Hour), at, p.CycleStart)
	if err != nil || baseline.ID != oldID {
		t.Fatalf("initial adoption forgave existing period: %+v %v", baseline, err)
	}
	shift := at.Add(time.Minute)
	cycle, err := j.ConfirmCodexCycle("account", "pool", "workspace", shift, shift.Add(7*24*time.Hour), shift, time.Time{})
	if err != nil || cycle.ID == oldID {
		t.Fatalf("early reset not committed: %+v %v", cycle, err)
	}
	seq := j.Sequence()
	if _, err := j.ConfirmCodexCycle("account", "pool", "workspace", shift.Add(time.Second), shift.Add(7*24*time.Hour+time.Second), shift.Add(time.Second), time.Time{}); err != nil {
		t.Fatal(err)
	}
	if j.Sequence() != seq {
		t.Fatal("timestamp jitter appended another cycle")
	}
	for _, saved := range before {
		if saved.State != "binding" && j.attempts[saved.AttemptID].Sequence != saved.Sequence {
			t.Fatal("cycle rewrote a financial attempt")
		}
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := j.CodexCycle("account", "pool")
	if !ok || got.ID != cycle.ID {
		t.Fatalf("cycle not restored: %+v", got)
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "new", ExecutionID: "new-e", ClientID: "client", Policy: p}, shift.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if j.attempts["new"].CycleID != cycle.ID {
		t.Fatal("admission used stale policy anchor")
	}
	if j.attempts["pending"].Reserved != p.Reserve {
		t.Fatal("old pending reserve was cleared")
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "new-2", ExecutionID: "new-e", ClientID: "client", Policy: p}, shift.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "over", ExecutionID: "new-e", ClientID: "client", Policy: p}, shift.Add(time.Second)); err == nil {
		t.Fatal("old pending reserve escaped new period capacity")
	}
	late := Usage{Input: count(0), Cached: count(0), Output: count(2500), Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "late-bill", Revision: 1}
	if err := j.Settle("pending", late, shift.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	settledSequence := j.Sequence()
	if err := j.Settle("pending", late, shift.Add(3*time.Second)); err != nil || j.Sequence() != settledSequence {
		t.Fatalf("late settlement was not idempotent: %v", err)
	}
	if j.attempts["pending"].CycleID != oldID || j.attempts["pending"].Reserved != 0 {
		t.Fatal("late settlement moved into the new period or kept its reserve")
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "after-late-settlement", ExecutionID: "new-e", ClientID: "client", Policy: p}, shift.Add(4*time.Second)); err != nil {
		t.Fatalf("old-period charge consumed new-period capacity: %v", err)
	}
	if p.Weekly != amount(t, "3") || p.ClientWeekly != amount(t, "3") {
		t.Fatal("budget mutated")
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "expired", ExecutionID: "new-e", ClientID: "client", Policy: p}, shift.Add(8*24*time.Hour)); err == nil {
		t.Fatal("wall clock invented a later upstream period")
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range splitJournalLines(raw) {
		var record AttemptSnapshot
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if record.CodexCycle != nil && record.ContractVersion != codexCycleRecordVersion {
			t.Fatal("old reader would accept automatic cycle record")
		}
	}
}

func splitJournalLines(data []byte) [][]byte {
	var lines [][]byte
	start := 0
	for i, b := range data {
		if b == '\n' {
			if i > start {
				lines = append(lines, data[start:i])
			}
			start = i + 1
		}
	}
	return lines
}

func TestCodexCycleInitialAdoptionKeepsCurrentButNotExpiredCharges(t *testing.T) {
	for _, age := range []time.Duration{0, 21 * 24 * time.Hour} {
		t.Run(age.String(), func(t *testing.T) {
			j, err := Open(filepath.Join(t.TempDir(), "ledger"))
			if err != nil {
				t.Fatal(err)
			}
			defer j.Close()
			at := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
			oldAt := at.Add(-age)
			p := testPolicy(t, oldAt)
			p.Provider, p.Rates.Provider, p.Unit = "codex", "codex", "credits"
			p.FiveHour, p.ClientFiveHour = 0, 0
			p.Weekly, p.ClientWeekly, p.Reserve = amount(t, "0.625"), amount(t, "0.625"), amount(t, "0.001")
			admit(t, j, "spent", p, oldAt)
			if err := j.Settle("spent", Usage{Input: count(0), Cached: count(0), Output: count(2500), Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "bill", Revision: 1}, oldAt); err != nil {
				t.Fatal(err)
			}
			start := at.Add(-time.Hour)
			if _, err := j.ConfirmCodexCycle("account", "pool", "workspace", start, start.Add(7*24*time.Hour), at, time.Time{}); err != nil {
				t.Fatal(err)
			}
			err = j.Admit(AttemptSnapshot{AttemptID: "after-adoption", ExecutionID: "after-e", ClientID: "client", Policy: p}, at)
			if age == 0 && err == nil {
				t.Fatal("initial monitoring erased current-period charges")
			}
			if age != 0 && err != nil {
				t.Fatalf("expired historical charges exhausted the adopted period: %v", err)
			}
		})
	}
}

func TestCodexCycleAdmissionAndTransitionHaveOneDurableOrder(t *testing.T) {
	j, err := Open(filepath.Join(t.TempDir(), "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	at := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
	start := at.Add(-time.Hour)
	if _, err := j.ConfirmCodexCycle("account", "pool", "workspace", start, start.Add(7*24*time.Hour), at, time.Time{}); err != nil {
		t.Fatal(err)
	}
	p := testPolicy(t, at)
	p.Provider, p.Unit, p.FiveHour, p.ClientFiveHour = "codex", "credits", 0, 0
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := j.ConfirmCodexCycle("account", "pool", "workspace", at, at.Add(7*24*time.Hour), at.Add(time.Second), time.Time{}); err != nil {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := j.Admit(AttemptSnapshot{AttemptID: "race", ExecutionID: "race-e", ClientID: "client", Policy: p}, at.Add(time.Second)); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	var transition, attempt AttemptSnapshot
	for _, a := range j.Snapshots() {
		if a.CodexCycle != nil {
			transition = a
		}
		if a.AttemptID == "race" {
			attempt = a
		}
	}
	expected := start.Format(time.RFC3339)
	if attempt.Sequence > transition.Sequence {
		expected = at.Format(time.RFC3339)
	}
	if attempt.CycleID != expected {
		t.Fatalf("admission raced cycle selection: %s want %s", attempt.CycleID, expected)
	}
}

func TestCodexCycleProvisionalRolloverAnchorsInPlaceWithoutForgivingUse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })

	oldStart := time.Date(2026, 12, 3, 8, 20, 26, 0, time.UTC)
	oldEnd := oldStart.Add(7 * 24 * time.Hour)
	if _, err := j.ConfirmCodexCycle("account", "pool", "workspace", oldStart, oldEnd, oldStart.Add(time.Minute), time.Time{}); err != nil {
		t.Fatal(err)
	}
	p := testPolicy(t, oldEnd.Add(time.Minute))
	p.Provider, p.Unit, p.FiveHour, p.ClientFiveHour = "codex", "credits", 0, 0
	p.Rates.Provider = "codex"
	p.Weekly, p.ClientWeekly, p.Reserve = amount(t, "0.625"), amount(t, "0.625"), amount(t, "0.001")

	// Before provisional confirmation, admission past oldEnd is blocked.
	if err := j.Admit(AttemptSnapshot{AttemptID: "blocked", ExecutionID: "b", ClientID: "client", Policy: p}, oldEnd.Add(time.Minute)); err == nil {
		t.Fatal("expired cycle admitted request before provisional confirmation")
	}

	// Post-expiry floating window opens a provisional cycle and immediately unblocks admission.
	provStart := oldEnd.Add(time.Minute)
	prov, err := j.ConfirmCodexCycleWithState("account", "pool", "workspace", provStart, provStart.Add(7*24*time.Hour), provStart, time.Time{}, true)
	if err != nil || !prov.Provisional || prov.ID == oldStart.Format(time.RFC3339) {
		t.Fatalf("provisional cycle = %+v err=%v", prov, err)
	}
	seqAfterProv := j.Sequence()

	// Another floating observation while still idle inside the provisional cycle must not churn the ledger.
	idleAt := provStart.Add(10 * time.Second)
	idle, err := j.ConfirmCodexCycleWithState("account", "pool", "workspace", idleAt, idleAt.Add(7*24*time.Hour), idleAt, time.Time{}, true)
	if err != nil || idle.ID != prov.ID || j.Sequence() != seqAfterProv {
		t.Fatalf("idle floating poll churned provisional cycle: %+v seq=%d want=%d err=%v", idle, j.Sequence(), seqAfterProv, err)
	}

	// First request runs inside the provisional cycle and consumes the full 0.625 weekly limit.
	firstAt := provStart.Add(15 * time.Minute)
	p.Rates.DispatchAt = firstAt
	if err := p.Rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	admit(t, j, "first-call", p, firstAt)
	if err := j.Settle("first-call", Usage{Input: count(0), Cached: count(0), Output: count(2500), Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "bill", Revision: 1}, firstAt); err != nil {
		t.Fatal(err)
	}

	// OpenAI anchors its real 7-day window to firstAt; anchoring must update Start/End while keeping Cycle.ID.
	anchored, err := j.ConfirmCodexCycleWithState("account", "pool", "workspace", firstAt, firstAt.Add(7*24*time.Hour), firstAt.Add(20*time.Second), time.Time{}, false)
	if err != nil || anchored.Provisional || anchored.ID != prov.ID || !anchored.Start.Equal(firstAt) || !anchored.End.Equal(firstAt.Add(7*24*time.Hour)) {
		t.Fatalf("anchored cycle = %+v err=%v", anchored, err)
	}

	// Reopen ledger and verify first-call liability is still enforced in the anchored cycle.
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := j.CodexCycle("account", "pool")
	if !ok || got.Provisional || got.ID != prov.ID || !got.End.Equal(firstAt.Add(7*24*time.Hour)) {
		t.Fatalf("reopened anchored cycle = %+v ok=%v", got, ok)
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "second-call", ExecutionID: "s", ClientID: "client", Policy: p}, firstAt.Add(30*time.Second)); err == nil {
		t.Fatal("anchoring provisional cycle forgave first-call weekly usage")
	}

	// An unexpired anchored cycle must reject a provisional replacement.
	if _, err := j.ConfirmCodexCycleWithState("account", "pool", "workspace", firstAt.Add(time.Hour), firstAt.Add(7*24*time.Hour+time.Hour), firstAt.Add(time.Hour), time.Time{}, true); err == nil {
		t.Fatal("provisional cycle replaced an active anchored cycle")
	}
}

func TestCodexCycleProvisionalAnchoringPreservesIDWhenConfirmedAfterOldEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })

	provStart := time.Date(2026, 12, 10, 8, 20, 30, 0, time.UTC)
	provEnd := provStart.Add(7 * 24 * time.Hour)
	prov, err := j.ConfirmCodexCycleWithState("account", "pool", "workspace", provStart, provEnd, provStart, time.Time{}, true)
	if err != nil || !prov.Provisional {
		t.Fatalf("provisional init = %+v err=%v", prov, err)
	}

	// Survive restart while provisional.
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, ok := j.CodexCycle("account", "pool")
	if !ok || !reloaded.Provisional || reloaded.ID != prov.ID {
		t.Fatalf("provisional state lost across restart: %+v ok=%v", reloaded, ok)
	}

	// Request admitted 2s before provEnd; confirmation lands 10s later (after provEnd).
	lateReq := provEnd.Add(-2 * time.Second)
	anchored, err := j.ConfirmCodexCycleWithState("account", "pool", "workspace", lateReq, lateReq.Add(7*24*time.Hour), provEnd.Add(10*time.Second), time.Time{}, false)
	if err != nil || anchored.Provisional || anchored.ID != prov.ID || !anchored.Start.Equal(lateReq) {
		t.Fatalf("anchoring after old.End dropped provisional ID: got %+v want ID=%s err=%v", anchored, prov.ID, err)
	}
}
