package quotameter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func amount(t *testing.T, s string) Amount {
	t.Helper()
	v, e := ParseAmount(s)
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func TestCalendarCoverageAndWeekBoundaries(t *testing.T) {
	anchor := time.Date(2026, 11, 17, 2, 15, 0, 0, time.UTC)
	for _, delta := range []time.Duration{-14 * 24 * time.Hour, -7 * 24 * time.Hour, -time.Nanosecond, 0, time.Nanosecond, 7 * 24 * time.Hour} {
		at := anchor.Add(delta)
		start := CycleStart(anchor, at)
		if at.Before(start) || !at.Before(start.Add(7*24*time.Hour)) {
			t.Fatalf("at=%s start=%s", at, start)
		}
	}
	r := Rates{Provider: "deepseek", Version: CurrentRateVersion, CalendarVersion: "fixture2026", CalendarSource: "verified-test", CalendarValidFrom: anchor, CalendarValidUntil: anchor.Add(time.Hour), DispatchAt: anchor}
	if _, err := r.Price("deepseek-flash", "standard"); err != nil {
		t.Fatal(err)
	}
	r.DispatchAt = r.CalendarValidUntil
	if _, err := r.Price("deepseek-flash", "standard"); err == nil {
		t.Fatal("expired calendar accepted")
	}
}

func TestBindingCannotForgetMissingOrTruncatedFinancialJournal(t *testing.T) {
	dir := t.TempDir()
	bindings, _ := Open(filepath.Join(dir, "bindings"))
	defer bindings.Close()
	path := filepath.Join(dir, "financial")
	if err := bindings.BindLedger("glm-coding-plan", "account", "pool", path); err != nil {
		t.Fatal(err)
	}
	j, _ := Open(path)
	j.SetBeforeCommit(func(a AttemptSnapshot) error { return bindings.RecordLedgerSequence("glm-coding-plan", a.Sequence) })
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	admit(t, j, "a", testPolicy(t, at), at)
	j.Close()
	if err := bindings.BindLedger("glm-coding-plan", "account", "pool", filepath.Join(dir, "empty")); err == nil {
		t.Fatal("nonempty journal rebound")
	}
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if err := bindings.BindLedger("glm-coding-plan", "account", "pool", path); err == nil {
		t.Fatal("cleared journal accepted")
	}
}

func TestUpstreamRemainingReservesAreAtomic(t *testing.T) {
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	j, _ := Open(filepath.Join(t.TempDir(), "ledger"))
	defer j.Close()
	p := testPolicy(t, at)
	remaining := amount(t, "1")
	p.UpstreamRemaining = &remaining
	p.UpstreamObservedAt = at.Add(-time.Minute)
	if err := j.Admit(AttemptSnapshot{AttemptID: "a", ExecutionID: "e", ClientID: "first", Policy: p}, at); err != nil {
		t.Fatal(err)
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "b", ExecutionID: "e", ClientID: "second", Policy: p}, at); err == nil {
		t.Fatal("shared upstream snapshot over-reserved")
	}
}

func TestVerifiedCyclePhaseSurvivesHeaderJitterAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bindings")
	j, _ := Open(path)
	reset := time.Date(2026, 11, 23, 2, 15, 0, 0, time.UTC)
	first, err := j.ResolveCycleAnchor("codex", "account", "pool", time.Time{}, reset)
	if err != nil {
		t.Fatal(err)
	}
	for _, delta := range []time.Duration{time.Second, -time.Second, 7*24*time.Hour + 2*time.Second} {
		got, err := j.ResolveCycleAnchor("codex", "account", "pool", time.Time{}, reset.Add(delta))
		if err != nil || !got.Equal(first) {
			t.Fatalf("jitter changed phase: %s %v", got, err)
		}
	}
	if _, err = j.ResolveCycleAnchor("codex", "account", "pool", time.Time{}, reset.Add(time.Hour)); err == nil {
		t.Fatal("unconfirmed new phase accepted")
	}
	if _, err = j.ResolveCycleAnchor("codex", "account", "pool", first.Add(time.Hour), reset); err == nil {
		t.Fatal("configuration and verified upstream conflict accepted")
	}
	j.Close()
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	got, err := j.ResolveCycleAnchor("codex", "account", "pool", time.Time{}, reset.Add(time.Second))
	if err != nil || !got.Equal(first) {
		t.Fatal("restart forgot cycle phase")
	}
}
func count(v int64) *int64 { return &v }
func TestAmountRejectsPrecisionAndRoundTrips(t *testing.T) {
	for _, s := range []string{"", "NaN", "Inf", "1e2", "1.0000000001", "9223372036.854775808", " 1", "1."} {
		if _, err := ParseAmount(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	for _, s := range []string{"0", "0.000000001", "9223372036.854775807", "-0.000000001"} {
		v := amount(t, s)
		b, _ := json.Marshal(v)
		var got Amount
		if err := json.Unmarshal(b, &got); err != nil || got != v {
			t.Fatalf("roundtrip %s: %s %v", s, b, err)
		}
	}
}
func TestOfficialRatesAndToolCosts(t *testing.T) {
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	cases := []struct {
		provider, model, want string
		tools                 map[string]int64
	}{{"glm-coding-plan", "glm-5.3", "2.06", map[string]int64{"mcp_search": 1}}, {"codex", "gpt-6.1-sol", "0.0525", nil}, {"deepseek", "deepseek-flash", "0.01204", map[string]int64{"tool_search": 1, "tool_fetch": 1}}}
	for _, c := range cases {
		r := Rates{Provider: c.provider, Version: CurrentRateVersion, CalendarVersion: "cn-2026", CalendarSource: "test-fixture", CalendarValidFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), CalendarValidUntil: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), DispatchAt: at}
		u := Usage{Input: count(2000), Cached: count(1000), Output: count(0), Tools: c.tools, ToolsComplete: true, Complete: true, Model: c.model}
		got, err := r.Charge(u)
		if err != nil || got != amount(t, c.want) {
			t.Errorf("%s: %s %v want %s", c.provider, got, err, c.want)
		}
	}
}
func TestOneTokenNeverRoundsToDisplayZero(t *testing.T) {
	r := Rates{Provider: "deepseek", Version: CurrentRateVersion, CalendarVersion: "cn2026", CalendarSource: "test-fixture", CalendarValidFrom: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), CalendarValidUntil: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), DispatchAt: time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)}
	u := Usage{Input: count(1), Cached: count(1), Output: count(0), ToolsComplete: true, Complete: true, Model: "deepseek-flash"}
	got, err := r.Charge(u)
	if err != nil || got != 20 {
		t.Fatalf("%s %v", got, err)
	}
	u.Cached = count(2)
	if _, err = r.Charge(u); err == nil {
		t.Fatal("cache outside input accepted")
	}
}
func testPolicy(t *testing.T, at time.Time) Policy {
	return Policy{Provider: "glm-coding-plan", Unit: "points", AccountID: "account", PoolID: "pool", Weekly: amount(t, "100"), FiveHour: amount(t, "10"), ClientWeekly: amount(t, "100"), ClientFiveHour: amount(t, "10"), Reserve: amount(t, "1"), CycleStart: at.Add(-time.Hour), Rates: Rates{Provider: "glm-coding-plan", Version: CurrentRateVersion, DispatchAt: at}}
}
func admit(t *testing.T, j *Journal, id string, p Policy, at time.Time) {
	t.Helper()
	if err := j.Admit(AttemptSnapshot{AttemptID: id, ExecutionID: "execution", ClientID: "client", Policy: p}, at); err != nil {
		t.Fatal(err)
	}
	if err := j.Dispatch(id, at); err != nil {
		t.Fatal(err)
	}
}
func settle(t *testing.T, j *Journal, id string, at time.Time) {
	t.Helper()
	if err := j.Settle(id, Usage{Input: count(0), Cached: count(0), Output: count(1000), ToolsComplete: true, Complete: true, Model: "glm-5.3", Mode: "cumulative", EventID: id + ":usage", Revision: 1}, at); err != nil {
		t.Fatal(err)
	}
}
func TestSlidingFiveHourRecoveryAndSharedWindow(t *testing.T) {
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	j, err := Open(filepath.Join(t.TempDir(), "ledger.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	p := testPolicy(t, at)
	admit(t, j, "first", p, at)
	settle(t, j, "first", at)
	p.Rates.DispatchAt = at.Add(4 * time.Hour)
	admit(t, j, "second", p, at.Add(4*time.Hour))
	settle(t, j, "second", at.Add(4*time.Hour))
	p.Reserve = amount(t, "8")
	a := AttemptSnapshot{AttemptID: "third", ExecutionID: "e", ClientID: "client", Policy: p}
	if err = j.Admit(a, at.Add(4*time.Hour)); err == nil {
		t.Fatal("shared window overrun accepted")
	}
	if err = j.Admit(a, at.Add(5*time.Hour)); err != nil {
		t.Fatalf("only first charge should expire: %v", err)
	}
}
func TestPendingSurvivesRestartAndCompletionCannotRelease(t *testing.T) {
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "ledger")
	j, _ := Open(path)
	p := testPolicy(t, at)
	admit(t, j, "a", p, at)
	if err := j.ReleaseUndispatched("a", at); err == nil {
		t.Fatal("dispatched liability refunded")
	}
	j.Close()
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	s := j.Snapshots()
	if s[0].State != "pending" || s[0].Sequence != 3 {
		t.Fatalf("recovery was not durable: %+v", s[0])
	}
	if s[0].Reserved != p.Reserve || s[0].Charged != 0 {
		t.Fatal("restart forgot unresolved liability")
	}
	if err = j.Admit(AttemptSnapshot{AttemptID: "b", ExecutionID: "e", ClientID: "client", Policy: p}, at); err != nil {
		t.Fatalf("healthy pending reservation froze available quota: %v", err)
	}
}
func TestSingleWriterAndConcurrentReservation(t *testing.T) {
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "ledger")
	j, _ := Open(path)
	defer j.Close()
	if other, err := Open(path); err == nil {
		other.Close()
		t.Fatal("two writers accepted")
	}
	p := testPolicy(t, at)
	p.Reserve = amount(t, "6")
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if j.Admit(AttemptSnapshot{AttemptID: id, ExecutionID: "e", ClientID: "client", Policy: p}, at) == nil {
				mu.Lock()
				accepted++
				mu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	if accepted != 1 {
		t.Fatalf("accepted %d", accepted)
	}
}

func TestCumulativeRevisionsIncrementalCoverageAndReplay(t *testing.T) {
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "ledger")
	j, _ := Open(path)
	p := testPolicy(t, at)
	admit(t, j, "a", p, at)
	u := Usage{Input: count(0), Cached: count(0), Output: count(1000), Complete: true, ToolsComplete: true, Model: "glm-5.3", Mode: "cumulative", EventID: "model", Revision: 1}
	if err := j.Settle("a", u, at); err != nil {
		t.Fatal(err)
	}
	sequence := j.Snapshots()[0].Sequence
	if err := j.Settle("a", u, at); err != nil {
		t.Fatal(err)
	}
	if j.Snapshots()[0].Sequence != sequence {
		t.Fatal("duplicate was posted")
	}
	u.Output = count(2000)
	u.Revision = 2
	if err := j.Settle("a", u, at); err != nil {
		t.Fatal(err)
	}
	if j.Snapshots()[0].Charged != amount(t, "4.8") {
		t.Fatal("cumulative usage charged twice")
	}
	tool := Usage{Input: count(0), Cached: count(0), Output: count(0), Complete: true, ToolsComplete: true, Tools: map[string]int64{"mcp_search": 1}, Model: "glm-5.3", Mode: "incremental", EventID: "tool-1", Revision: 1}
	if err := j.Settle("a", tool, at); err != nil {
		t.Fatal(err)
	}
	u.Revision = 3
	u.Tools = map[string]int64{"mcp_search": 1}
	u.Covers = []string{"tool-1"}
	if err := j.Settle("a", u, at); err != nil {
		t.Fatal(err)
	}
	if j.Snapshots()[0].Charged != amount(t, "6") {
		t.Fatal("aggregate charged covered tool twice")
	}
	if err := j.Settle("a", tool, at); err != nil {
		t.Fatal(err)
	}
	tool.Revision = 2
	tool.Tools = map[string]int64{"mcp_search": 2}
	if err := j.Settle("a", tool, at); err != nil {
		t.Fatal(err)
	}
	if s := j.Snapshots()[0]; s.State != "pending" || s.Charged != amount(t, "6") {
		t.Fatal("a changed covered component was silently ignored")
	}
	u.Revision = 4
	u.Tools = map[string]int64{"mcp_search": 2}
	if err := j.Settle("a", u, at); err != nil {
		t.Fatal(err)
	}
	j.Close()
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	if j.Snapshots()[0].Charged != amount(t, "7.2") {
		t.Fatal("replay lost corrected target")
	}
}
