package quotameter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func largeAttributionPayload(size int) string {
	return `{"items":[{"chunk":"` + strings.Repeat("a", size) + `"}]}`
}

func TestSanitizeRawUsageStripsAttributionAndPreservesEvidence(t *testing.T) {
	blob := largeAttributionPayload(200 * 1024)
	codexRaw := json.RawMessage(`{"input_tokens":1200,"output_tokens":300,"input_tokens_details":{"cached_tokens":400,"extra":"drop"},"attribution":` + blob + `,"unknown_key":123}`)
	sanitized := SanitizeRawUsage(codexRaw)
	if len(sanitized) > 256 {
		t.Fatalf("sanitized raw_usage remained large: %d bytes", len(sanitized))
	}
	if strings.Contains(string(sanitized), "attribution") || strings.Contains(string(sanitized), "unknown_key") || strings.Contains(string(sanitized), "extra") {
		t.Fatalf("unrecognized keys leaked into sanitized raw_usage: %s", sanitized)
	}
	if !bytes.Equal(sanitized, SanitizeRawUsage(sanitized)) {
		t.Fatalf("SanitizeRawUsage is not idempotent: %s vs %s", sanitized, SanitizeRawUsage(sanitized))
	}
	var parsed map[string]any
	if err := json.Unmarshal(sanitized, &parsed); err != nil {
		t.Fatalf("sanitized raw_usage is not valid JSON: %v", err)
	}
	if parsed["input_tokens"] != float64(1200) || parsed["output_tokens"] != float64(300) {
		t.Fatalf("sanitized raw_usage lost token counts: %s", sanitized)
	}
	details, ok := parsed["input_tokens_details"].(map[string]any)
	if !ok || details["cached_tokens"] != float64(400) || len(details) != 1 {
		t.Fatalf("sanitized input_tokens_details mismatch: %s", sanitized)
	}

	// Empty / nil stays nil.
	if got := SanitizeRawUsage(nil); got != nil {
		t.Fatalf("nil raw_usage became %q", got)
	}
	if got := SanitizeRawUsage(json.RawMessage("   ")); got != nil {
		t.Fatalf("whitespace raw_usage became %q", got)
	}

	// Null is preserved verbatim for legacy Codex null replay.
	if got := SanitizeRawUsage(json.RawMessage(" null ")); !bytes.Equal(got, []byte("null")) {
		t.Fatalf("null raw_usage became %q", got)
	}

	// Object with only unrecognized keys becomes valid {} so invalidUsageEvidence stays false.
	onlyUnknown := SanitizeRawUsage(json.RawMessage(`{"attribution":` + blob + `}`))
	if !bytes.Equal(onlyUnknown, []byte(`{}`)) {
		t.Fatalf("unknown-only object became %q, want {}", onlyUnknown)
	}
	rates := Rates{Provider: "codex", Version: CurrentRateVersion, DispatchAt: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)}
	if invalidUsageEvidence(rates, Usage{Model: "gpt-6.2-sol", Raw: onlyUnknown}) {
		t.Fatal("sanitized empty object falsely flagged as invalid usage evidence")
	}

	// Malformed or non-object payloads stay invalid and bounded.
	hugeNonObject := json.RawMessage(`"` + strings.Repeat("x", 10*1024) + `"`)
	bounded := SanitizeRawUsage(hugeNonObject)
	if len(bounded) > 64 {
		t.Fatalf("huge non-object was not bounded: %d bytes", len(bounded))
	}
	if !invalidUsageEvidence(rates, Usage{Model: "gpt-6.2-sol", Raw: bounded}) {
		t.Fatal("bounded huge non-object no longer flagged as invalid")
	}

	// Invalid detail field remains invalid while dropping attribution.
	badDetails := SanitizeRawUsage(json.RawMessage(`{"input_tokens":10,"input_tokens_details":"bad","attribution":` + blob + `}`))
	if strings.Contains(string(badDetails), "attribution") {
		t.Fatalf("attribution leaked on bad details: %s", badDetails)
	}
	if !invalidUsageEvidence(rates, Usage{Model: "gpt-6.2-sol", Raw: badDetails}) {
		t.Fatal("malformed input_tokens_details no longer flagged as invalid")
	}

	// Journal Observe, Settle, and Open sanitize raw_usage and preserve duplicate Settle idempotency.
	path := filepath.Join(t.TempDir(), "codex.ndjson")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
	p := testPolicy(t, at)
	p.Provider, p.Unit, p.FiveHour, p.ClientFiveHour = "codex", "credits", 0, 0
	p.Rates.Provider = "codex"
	if err := p.Rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	admit(t, j, "att-1", p, at)
	if err := j.Observe("att-1", Usage{Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "att-1:usage", Revision: 1, Raw: codexRaw}, at); err != nil {
		t.Fatal(err)
	}
	finalUsage := Usage{
		Input: count(1200), Cached: count(400), Output: count(300),
		Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol",
		Mode: "cumulative", EventID: "att-1:usage", Revision: 2, Raw: codexRaw,
	}
	if err := j.Settle("att-1", finalUsage, at); err != nil {
		t.Fatal(err)
	}
	seqAfterSettle := j.Sequence()
	if err := j.Settle("att-1", finalUsage, at); err != nil {
		t.Fatal(err)
	}
	if j.Sequence() != seqAfterSettle {
		t.Fatal("duplicate Settle with bloated raw_usage was not idempotent")
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	diskData, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskData), "attribution") {
		t.Fatal("new journal NDJSON persisted attribution payload")
	}

	// Simulate a legacy bloated NDJSON line on disk and verify Open sanitizes it in memory.
	legacyPath := filepath.Join(t.TempDir(), "legacy-bloated.ndjson")
	jLegacy, err := Open(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	admit(t, jLegacy, "legacy-att", p, at)
	if err := jLegacy.Settle("legacy-att", finalUsage, at); err != nil {
		t.Fatal(err)
	}
	snap := jLegacy.Snapshots()[0]
	if err := jLegacy.Close(); err != nil {
		t.Fatal(err)
	}
	snap.Sequence = 1
	snap.Usage.Raw = codexRaw
	snap.Observation = &Usage{Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "legacy-att:usage", Revision: 1, Raw: codexRaw}
	c := snap.Components["att-1:usage"]
	c.Raw = codexRaw
	snap.Components["att-1:usage"] = c
	rawLine, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, append(rawLine, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	loaded := reopened.Snapshots()[0]
	for label, raw := range map[string]json.RawMessage{
		"usage":       loaded.Usage.Raw,
		"observation": loaded.Observation.Raw,
		"component":   loaded.Components["att-1:usage"].Raw,
	} {
		if strings.Contains(string(raw), "attribution") {
			t.Fatalf("Open left attribution in memory for %s", label)
		}
	}
}

func TestJournalTerminalFoldingPreservesExactAccountingAndBoundsMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "folded.ndjson")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cycleAnchor := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	codexPolicy := func(at time.Time) Policy {
		r := Rates{Provider: "codex", Version: CurrentRateVersion, DispatchAt: at}
		if err := r.Freeze(); err != nil {
			t.Fatal(err)
		}
		return Policy{
			Provider: "codex", Unit: "credits", AccountID: "acct-codex", PoolID: "pool-codex",
			Weekly: amount(t, "10000"), ClientWeekly: amount(t, "10000"), Reserve: amount(t, "1"),
			CycleStart: cycleAnchor, Rates: r,
		}
	}
	glmPolicy := func(at time.Time) Policy {
		r := Rates{Provider: "glm-coding-plan", Version: CurrentRateVersion, DispatchAt: at}
		if err := r.Freeze(); err != nil {
			t.Fatal(err)
		}
		return Policy{
			Provider: "glm-coding-plan", Unit: "points", AccountID: "acct-glm", PoolID: "pool-glm",
			Weekly: amount(t, "10000"), FiveHour: amount(t, "50"), ClientWeekly: amount(t, "10000"),
			ClientFiveHour: amount(t, "50"), Reserve: amount(t, "1"),
			CycleStart: cycleAnchor, Rates: r,
		}
	}
	deepseekPolicy := func(at time.Time) Policy {
		r := Rates{
			Provider: "deepseek", Version: CurrentRateVersion, DispatchAt: at,
			CalendarVersion: "cn-2026", CalendarSource: "fixture",
			CalendarValidFrom:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			CalendarValidUntil: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		}
		if err := r.Freeze(); err != nil {
			t.Fatal(err)
		}
		return Policy{
			Provider: "deepseek", Unit: "CNY", AccountID: "acct-ds", PoolID: "pool-ds",
			ClientLifetime: amount(t, "10000"), Reserve: amount(t, "1"),
			CycleStart: cycleAnchor, Rates: r,
		}
	}

	// Write 600 old settled attempts (day 1) across Codex, GLM, and DeepSeek.
	// Using direct append of validated settled records keeps test runtime fast while
	// exercising real NDJSON persistence and replay.
	day1 := cycleAnchor.Add(2 * time.Hour)
	var expectedCodexAlice, expectedCodexBob, expectedGLM, expectedDeepSeek Amount
	const oldCount = 600
	for i := range oldCount {
		at := day1.Add(time.Duration(i) * time.Second)
		switch i % 3 {
		case 0:
			p := codexPolicy(at)
			client := "alice"
			charge := amount(t, "0.5")
			if i%6 == 3 {
				client = "bob"
				expectedCodexBob += charge
			} else {
				expectedCodexAlice += charge
			}
			a := AttemptSnapshot{
				AttemptID: fmt.Sprintf("old-codex-%d", i), ExecutionID: fmt.Sprintf("exec-%d", i),
				ClientID: client, Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID,
				CycleID: cycleAnchor.Format(time.RFC3339), Unit: p.Unit, State: "settled",
				Charged: charge, Reserved: 0, AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
				Policy: p,
			}
			if err := j.append(a); err != nil {
				t.Fatal(err)
			}
		case 1:
			p := glmPolicy(at)
			charge := amount(t, "1.25")
			expectedGLM += charge
			a := AttemptSnapshot{
				AttemptID: fmt.Sprintf("old-glm-%d", i), ExecutionID: fmt.Sprintf("exec-%d", i),
				ClientID: "alice", Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID,
				CycleID: cycleAnchor.Format(time.RFC3339), Unit: p.Unit, State: "settled",
				Charged: charge, Reserved: 0, AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
				Policy: p,
			}
			if err := j.append(a); err != nil {
				t.Fatal(err)
			}
		case 2:
			p := deepseekPolicy(at)
			charge := amount(t, "0.75")
			expectedDeepSeek += charge
			a := AttemptSnapshot{
				AttemptID: fmt.Sprintf("old-ds-%d", i), ExecutionID: fmt.Sprintf("exec-%d", i),
				ClientID: "alice", Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID,
				CycleID: cycleAnchor.Format(time.RFC3339), Unit: p.Unit, State: "settled",
				Charged: charge, Reserved: 0, AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
				Policy: p,
			}
			if err := j.append(a); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Add one old unresolved pending attempt on day 1 (must NEVER be folded).
	pPending := codexPolicy(day1)
	if err := j.Admit(AttemptSnapshot{AttemptID: "old-pending", ExecutionID: "exec-p", ClientID: "alice", Policy: pPending}, day1); err != nil {
		t.Fatal(err)
	}
	if err := j.Pending("old-pending", "upstream attempt ended without complete billable usage", day1); err != nil {
		t.Fatal(err)
	}

	// Advance time by 3 days (still inside the same 7-day cycle, but >24h after day1).
	day4 := day1.Add(72 * time.Hour)
	pRecentCodex := codexPolicy(day4)
	if err := j.Admit(AttemptSnapshot{AttemptID: "recent-codex", ExecutionID: "exec-r1", ClientID: "alice", Policy: pRecentCodex}, day4); err != nil {
		t.Fatal(err)
	}
	if err := j.Settle("recent-codex", Usage{Input: count(0), Cached: count(0), Output: count(4000), Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "recent-codex:usage", Revision: 1}, day4); err != nil {
		t.Fatal(err)
	}
	expectedCodexAlice += amount(t, "1") // 4000 * 250 / 1_000_000 = 1 credit

	if len(j.attempts) > 5 {
		t.Fatalf("old terminal attempts were not folded in runtime: active=%d folded=%d", len(j.attempts), j.foldedCount)
	}
	if j.foldedCount != oldCount {
		t.Fatalf("foldedCount = %d, want %d", j.foldedCount, oldCount)
	}
	if _, ok := j.attempts["old-pending"]; !ok {
		t.Fatal("unresolved pending attempt was folded")
	}

	// Restart journal and verify exact state after Open.
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	if j.foldedCount != oldCount || len(j.attempts) != 2 {
		t.Fatalf("after restart: active=%d folded=%d, want active=2 folded=%d", len(j.attempts), j.foldedCount, oldCount)
	}

	// ConfirmCodexCycle must still discover the folded Codex cycle baseline.
	confirmed, err := j.ConfirmCodexCycle("acct-codex", "pool-codex", "workspace", day4.Add(-time.Hour), day4.Add(7*24*time.Hour-time.Hour), day4, cycleAnchor)
	if err != nil || confirmed.ID != cycleAnchor.Format(time.RFC3339) {
		t.Fatalf("ConfirmCodexCycle lost folded baseline: %+v err=%v", confirmed, err)
	}

	// Verify Admit enforces exact folded + active weekly capacity for Codex (alice has expectedCodexAlice + 1 pending reserve).
	tightCodex := codexPolicy(day4)
	tightCodex.ClientWeekly = expectedCodexAlice + amount(t, "1") // exact used + pending reserve, no room for another 1 credit reserve
	if err := j.Admit(AttemptSnapshot{AttemptID: "codex-over", ExecutionID: "e", ClientID: "alice", Policy: tightCodex}, day4); err == nil {
		t.Fatal("folded Codex weekly charges were forgotten by Admit")
	}
	tightCodex.ClientWeekly = expectedCodexAlice + amount(t, "2")
	if err := j.Admit(AttemptSnapshot{AttemptID: "codex-fits", ExecutionID: "e", ClientID: "alice", Policy: tightCodex}, day4); err != nil {
		t.Fatalf("Codex admission with exact remaining capacity failed: %v", err)
	}
	if err := j.ReleaseUndispatched("codex-fits", day4); err != nil {
		t.Fatal(err)
	}

	// Verify GLM 5-hour window excludes >24h folded charges while weekly window includes them.
	tightGLM := glmPolicy(day4)
	tightGLM.FiveHour, tightGLM.ClientFiveHour = amount(t, "2"), amount(t, "2")
	tightGLM.Weekly, tightGLM.ClientWeekly = expectedGLM+amount(t, "1"), expectedGLM+amount(t, "1")
	if err := j.Admit(AttemptSnapshot{AttemptID: "glm-ok", ExecutionID: "e", ClientID: "alice", Policy: tightGLM}, day4); err != nil {
		t.Fatalf("old folded GLM charges leaked into 5h window or miscalculated weekly: %v", err)
	}
	if err := j.ReleaseUndispatched("glm-ok", day4); err != nil {
		t.Fatal(err)
	}
	tightGLM.ClientWeekly = expectedGLM // no room for 1 point reserve
	if err := j.Admit(AttemptSnapshot{AttemptID: "glm-over-week", ExecutionID: "e", ClientID: "alice", Policy: tightGLM}, day4); err == nil {
		t.Fatal("folded GLM weekly charges escaped Admit")
	}

	// Verify DeepSeek lifetime limit enforces folded charges across cycles.
	day20 := day1.Add(20 * 24 * time.Hour)
	tightDS := deepseekPolicy(day20)
	tightDS.ClientLifetime = expectedDeepSeek // no room for 1 CNY reserve
	if err := j.Admit(AttemptSnapshot{AttemptID: "ds-over", ExecutionID: "e", ClientID: "alice", Policy: tightDS}, day20); err == nil {
		t.Fatal("folded DeepSeek lifetime charges escaped Admit")
	}
	tightDS.ClientLifetime = expectedDeepSeek + amount(t, "1")
	if err := j.Admit(AttemptSnapshot{AttemptID: "ds-ok", ExecutionID: "e", ClientID: "alice", Policy: tightDS}, day20); err != nil {
		t.Fatalf("DeepSeek lifetime admission failed with exact remaining budget: %v", err)
	}
	if err := j.ReleaseUndispatched("ds-ok", day20); err != nil {
		t.Fatal(err)
	}

	// Verify QuotaViewEntries totals match exact expected charges across folded + active entries.
	var gotCodexAlice, gotCodexBob, gotGLM, gotDS Amount
	var gotCodexPending int
	for _, e := range j.QuotaViewEntries() {
		switch e.Provider {
		case "codex":
			if e.CycleID == cycleAnchor.Format(time.RFC3339) {
				if e.ClientID == "alice" {
					gotCodexAlice += e.Charged
				} else if e.ClientID == "bob" {
					gotCodexBob += e.Charged
				}
			}
			if e.State == "pending" {
				gotCodexPending++
			}
		case "glm-coding-plan":
			if e.CycleID == cycleAnchor.Format(time.RFC3339) {
				gotGLM += e.Charged
			}
		case "deepseek":
			gotDS += e.Charged
		}
	}
	if gotCodexAlice != expectedCodexAlice || gotCodexBob != expectedCodexBob || gotGLM != expectedGLM || gotDS != expectedDeepSeek || gotCodexPending != 1 {
		t.Fatalf("QuotaViewEntries mismatch: codexAlice=%s/%s codexBob=%s/%s glm=%s/%s ds=%s/%s pending=%d",
			gotCodexAlice, expectedCodexAlice, gotCodexBob, expectedCodexBob, gotGLM, expectedGLM, gotDS, expectedDeepSeek, gotCodexPending)
	}

	// Verify ReplaySnapshotsAfter(0) streams all folded + active non-binding snapshots.
	replayed := map[string]AttemptSnapshot{}
	if err := j.ReplaySnapshotsAfter(0, func(a AttemptSnapshot) error {
		if a.State == "binding" {
			return nil
		}
		replayed[a.AttemptID] = a
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(replayed) < oldCount+2 {
		t.Fatalf("full replay missed folded attempts: got %d, want at least %d", len(replayed), oldCount+2)
	}

	// Verify ReplaySnapshotsAfter(j.Sequence()) skips everything.
	skippedCount := 0
	if err := j.ReplaySnapshotsAfter(j.Sequence(), func(a AttemptSnapshot) error {
		skippedCount++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if skippedCount != 0 {
		t.Fatalf("incremental replay at latest sequence emitted %d snapshots", skippedCount)
	}
}

func TestCloneAttemptDeepCopiesWithoutMutation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clone.ndjson")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	p := testPolicy(t, at)
	p.AllowedModels = []string{"glm-5.3"}
	rem := amount(t, "50")
	p.UpstreamRemaining = &rem
	if err := p.Rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	admit(t, j, "a", p, at)
	settle(t, j, "a", at)

	snaps := j.Snapshots()
	snaps[0].Policy.AllowedModels[0] = "mutated"
	*snaps[0].Policy.UpstreamRemaining = 0
	snaps[0].Policy.Rates.Catalog["mutated"] = Price{}
	*snaps[0].Usage.Output = 999999

	again := j.Snapshots()[0]
	if again.Policy.AllowedModels[0] != "glm-5.3" || *again.Policy.UpstreamRemaining != rem || *again.Usage.Output != 1000 {
		t.Fatalf("mutating snapshot leaked into journal: %+v", again)
	}
	if _, leaked := again.Policy.Rates.Catalog["mutated"]; leaked {
		t.Fatal("mutating catalog map leaked into journal")
	}
}

func TestDeepSeekSharedLifetimeCeilingEnforcesPoolExhausted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deepseek-lifetime.ndjson")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()

	day1 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	makePolicy := func(at time.Time, sharedLifetime, clientLifetime, reserve string) Policy {
		r := Rates{
			Provider: "deepseek", Version: CurrentRateVersion, DispatchAt: at,
			CalendarVersion: "cn-2026", CalendarSource: "fixture",
			CalendarValidFrom:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			CalendarValidUntil: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		}
		if err := r.Freeze(); err != nil {
			t.Fatal(err)
		}
		p := Policy{
			Provider: "deepseek", Unit: "CNY", AccountID: "acct-ds", PoolID: "pool-ds",
			ClientLifetime: amount(t, clientLifetime), Reserve: amount(t, reserve),
			CycleStart: day1, Rates: r,
		}
		if sharedLifetime != "" {
			p.Lifetime = amount(t, sharedLifetime)
		}
		return p
	}

	// Alice settles 3 CNY on day 1 (old attempt that will be folded after 24h).
	pDay1 := makePolicy(day1, "5", "10", "1")
	if err := j.append(AttemptSnapshot{
		AttemptID: "alice-old", ExecutionID: "exec-1", ClientID: "alice",
		Provider: pDay1.Provider, AccountID: pDay1.AccountID, PoolID: pDay1.PoolID,
		CycleID: day1.Format(time.RFC3339), Unit: pDay1.Unit, State: "settled",
		Charged: amount(t, "3"), Reserved: 0,
		AdmittedAt: day1, DispatchAt: day1, BillingAt: day1, UpdatedAt: day1, Policy: pDay1,
	}); err != nil {
		t.Fatal(err)
	}

	// Move forward 3 days so alice-old is folded into foldedCycleGlobal.
	day4 := day1.Add(72 * time.Hour)
	pBob := makePolicy(day4, "5", "10", "1")
	if err := j.Admit(AttemptSnapshot{AttemptID: "bob-1", ExecutionID: "exec-2", ClientID: "bob", Policy: pBob}, day4); err != nil {
		t.Fatalf("bob first attempt should fit within shared 5 CNY ceiling: %v", err)
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "bob-2", ExecutionID: "exec-3", ClientID: "bob", Policy: pBob}, day4); err != nil {
		t.Fatalf("bob second attempt should reach exact 5 CNY ceiling (3 folded + 2 reserved): %v", err)
	}

	// Third attempt for bob exceeds shared 5 CNY ceiling even though bob's own ClientLifetime is 10 CNY.
	errOver := j.Admit(AttemptSnapshot{AttemptID: "bob-over", ExecutionID: "exec-4", ClientID: "bob", Policy: pBob}, day4)
	var admErr *AdmissionError
	if errOver == nil || !strings.Contains(errOver.Error(), "shared cumulative quota exhausted") {
		t.Fatalf("expected shared cumulative quota exhausted error, got %v", errOver)
	}
	if ok := func() bool {
		if e, ok := errOver.(*AdmissionError); ok {
			admErr = e
			return true
		}
		return false
	}(); !ok || admErr.Failure != AdmissionPoolExhausted {
		t.Fatalf("expected AdmissionPoolExhausted, got %#v", errOver)
	}

	// When Lifetime == 0 (unset), shared ceiling is disabled and bob is admitted under his per-client limit.
	pUnbounded := makePolicy(day4, "", "10", "1")
	if err := j.Admit(AttemptSnapshot{AttemptID: "bob-unbounded", ExecutionID: "exec-5", ClientID: "bob", Policy: pUnbounded}, day4); err != nil {
		t.Fatalf("unset shared Lifetime (0) must preserve per-client-only behavior: %v", err)
	}
}
