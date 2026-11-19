package quotameter

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const missingUsageReason = "upstream attempt ended without complete billable usage"

func pendingFixture(t *testing.T) (*Journal, Policy, time.Time, string) {
	t.Helper()
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "ledger")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	p := testPolicy(t, at)
	admit(t, j, "pending", p, at)
	if err = j.Pending("pending", missingUsageReason, at); err != nil {
		t.Fatal(err)
	}
	return j, p, at, path
}

func TestOrdinaryPendingAdmissionUsesRemainingCapacity(t *testing.T) {
	j, p, at, _ := pendingFixture(t)
	p.Weekly, p.ClientWeekly = amount(t, "7000"), amount(t, "7000")
	p.FiveHour, p.ClientFiveHour = amount(t, "7000"), amount(t, "7000")
	admit(t, j, "billed", p, at)
	if err := j.Settle("billed", Usage{Input: count(0), Cached: count(0), Output: count(3142), Complete: true, ToolsComplete: true, Model: "glm-5.3", Mode: "cumulative", EventID: "usage", Revision: 1}, at); err != nil {
		t.Fatal(err)
	}
	if err := j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: "client", Policy: p}, at); err != nil {
		t.Fatalf("settled 7.5408 plus pending 1 froze quota 7000: %v", err)
	}
	if s := j.attempts["pending"]; s.State != "pending" || s.Reserved != amount(t, "1") || s.Charged != 0 {
		t.Fatalf("admission mutated pending liability: %+v", s)
	}
}

func TestOrdinaryPendingCapacityLimitsAndRollover(t *testing.T) {
	for _, boundary := range []string{"shared weekly", "individual weekly", "shared five-hour", "individual five-hour"} {
		for _, age := range []time.Duration{0, 8 * 24 * time.Hour} {
			t.Run(fmt.Sprintf("%s/%s", boundary, age), func(t *testing.T) {
				j, p, at, _ := pendingFixture(t)
				switch boundary {
				case "shared weekly":
					p.Weekly = p.Reserve
				case "individual weekly":
					p.ClientWeekly = p.Reserve
				case "shared five-hour":
					p.FiveHour = p.Reserve
				case "individual five-hour":
					p.ClientFiveHour = p.Reserve
				}
				client := "client"
				if strings.HasPrefix(boundary, "shared") {
					client = "other"
				}
				err := j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: client, Policy: p}, at.Add(age))
				if err == nil || !strings.Contains(err.Error(), boundary+" quota exhausted") {
					t.Fatalf("unresolved reserve escaped %s capacity at age %s: %v", boundary, age, err)
				}
			})
		}
	}
}

func TestOrdinaryPendingDeepSeekLimitsRemainEnforced(t *testing.T) {
	for _, limit := range []string{"lifetime", "upstream"} {
		t.Run(limit, func(t *testing.T) {
			j, p, at, _ := pendingFixture(t)
			// Rebuild the fixture for the provider-specific policy.
			_ = j.Close()
			j, err := Open(filepath.Join(t.TempDir(), "deepseek"))
			if err != nil {
				t.Fatal(err)
			}
			defer j.Close()
			p.Provider = "deepseek"
			p.ClientLifetime = amount(t, "100")
			remaining := amount(t, "100")
			p.UpstreamRemaining, p.UpstreamObservedAt = &remaining, at
			admit(t, j, "pending", p, at)
			if err = j.Pending("pending", missingUsageReason, at); err != nil {
				t.Fatal(err)
			}
			if limit == "lifetime" {
				p.ClientLifetime = p.Reserve
			} else {
				remaining = p.Reserve
			}
			err = j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: "client", Policy: p}, at.Add(30*24*time.Hour))
			want := "individual cumulative quota exhausted"
			if limit == "upstream" {
				want = "upstream remaining capacity"
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s liability escaped: %v", limit, err)
			}
		})
	}
}

func TestLegacyPendingClassificationAndIntegrity(t *testing.T) {
	for _, reason := range []string{missingUsageReason, "process restarted with unresolved attempt", "usage is incomplete", "invalid or partial usage response", "conflicting usage revision", "unknown legacy failure"} {
		t.Run(reason, func(t *testing.T) {
			j, p, at, path := pendingFixture(t)
			a := j.attempts["pending"]
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			a.Sequence, a.Reason = 1, reason
			b, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			var legacy map[string]json.RawMessage
			if err = json.Unmarshal(b, &legacy); err != nil {
				t.Fatal(err)
			}
			delete(legacy, "pending_kind")
			b, err = json.Marshal(legacy)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, append(b, '\n'), 0600); err != nil {
				t.Fatal(err)
			}
			j, err = Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer j.Close()
			err = j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: "client", Policy: p}, at)
			ordinary := reason == missingUsageReason || reason == "process restarted with unresolved attempt" || reason == "usage is incomplete" || reason == "invalid or partial usage response"
			if ordinary && err != nil {
				t.Fatalf("legacy ordinary pending froze user: %v", err)
			}
			if !ordinary && err == nil {
				t.Fatal("integrity or unknown pending admitted")
			}
		})
	}
}

func TestLegacyFinishCannotEraseDurableIntegrityHistory(t *testing.T) {
	j, p, at, path := pendingFixture(t)
	if err := j.Pending("pending", "contradictory cache buckets", at); err != nil {
		t.Fatal(err)
	}
	a := j.Snapshots()[0]
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i, line := range lines {
		var record map[string]json.RawMessage
		if err = json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		delete(record, "pending_kind")
		b, errMarshal := json.Marshal(record)
		if errMarshal != nil {
			t.Fatal(errMarshal)
		}
		lines[i] = string(b)
	}
	// Simulate the old Finish overwriting the immediately preceding dispute.
	a.Sequence++
	a.Reason = missingUsageReason
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if err = json.Unmarshal(b, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy, "pending_kind")
	b, err = json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	lines = append(lines, string(b))
	if err = os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	if got := j.Snapshots()[0]; got.Reason != "contradictory cache buckets" {
		t.Fatalf("replay forgot prior integrity evidence: %+v", got)
	}
	if err = j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: "client", Policy: p}, at); err == nil {
		t.Fatal("legacy overwritten integrity admitted")
	}
}

func TestInvalidAndConflictingUsageRemainBlocking(t *testing.T) {
	for _, fault := range []string{"contract", "negative incomplete", "negative complete", "conflicting", "decreased"} {
		t.Run(fault, func(t *testing.T) {
			j, p, at, _ := pendingFixture(t)
			u := Usage{Input: count(0), Cached: count(0), Output: count(1000), Complete: true, ToolsComplete: true, Model: "glm-5.3", Mode: "cumulative", EventID: "usage", Revision: 1}
			switch fault {
			case "contract":
				u.Mode = "unknown"
			case "negative incomplete":
				u.Complete = false
				u.Output = count(-1)
			case "negative complete":
				u.Output = count(-1)
			case "conflicting", "decreased":
				if err := j.Settle("pending", u, at); err != nil {
					t.Fatal(err)
				}
				u.Output = count(1)
				if fault == "decreased" {
					u.Revision++
				}
			}
			_ = j.Settle("pending", u, at)
			if got := j.Snapshots()[0]; got.State != "pending" {
				t.Fatalf("invalid usage not pending: %+v", got)
			}
			// A later incomplete event cannot downgrade existing integrity evidence.
			u.Revision++
			u.Output = nil
			u.Complete = false
			_ = j.Settle("pending", u, at)
			if err := j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: "client", Policy: p}, at); err == nil {
				t.Fatal("invalid or conflicting usage admitted")
			}
		})
	}
}

func TestOrdinaryPendingJournalFailureAndCorruptLiabilityBlock(t *testing.T) {
	for _, fault := range []string{"commit", "negative", "missing reserve"} {
		t.Run(fault, func(t *testing.T) {
			j, p, at, _ := pendingFixture(t)
			switch fault {
			case "commit":
				j.SetBeforeCommit(func(AttemptSnapshot) error { return errors.New("fixture commit failure") })
			case "negative":
				a := j.attempts["pending"]
				a.Reserved = -1
				j.attempts["pending"] = a
			case "missing reserve":
				a := j.attempts["pending"]
				a.Reserved = 0
				j.attempts["pending"] = a
			}
			for _, id := range []string{"next", "retry"} {
				if err := j.Admit(AttemptSnapshot{AttemptID: id, ExecutionID: "e", ClientID: "client", Policy: p}, at); err == nil {
					t.Fatalf("%s fault admitted", fault)
				}
			}
		})
	}
}

func TestOrdinaryPendingConcurrentCapacity(t *testing.T) {
	j, p, at, _ := pendingFixture(t)
	p.FiveHour, p.ClientFiveHour = amount(t, "7"), amount(t, "7")
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if j.Admit(AttemptSnapshot{AttemptID: fmt.Sprint(i), ExecutionID: "e", ClientID: "client", Policy: p}, at) == nil {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := accepted.Load(); got != 6 {
		t.Fatalf("accepted %d; want 6 with 1 pending and capacity 7", got)
	}
}

func TestPendingVerifiedSettlementReplaysOnce(t *testing.T) {
	j, _, at, path := pendingFixture(t)
	u := Usage{Input: count(0), Cached: count(0), Output: count(1000), Complete: true, ToolsComplete: true, Model: "glm-5.3", Mode: "cumulative", EventID: "verified", Revision: 1}
	if err := j.Settle("pending", u, at); err != nil {
		t.Fatal(err)
	}
	first := j.Snapshots()[0]
	if err := j.Settle("pending", u, at); err != nil {
		t.Fatal(err)
	}
	if got := j.Snapshots()[0]; got.Sequence != first.Sequence || got.Charged != amount(t, "2.4") || got.Reserved != 0 {
		t.Fatalf("duplicate settlement: %+v", got)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	if err = j.Settle("pending", u, at); err != nil {
		t.Fatal(err)
	}
	if got := j.Snapshots()[0]; got.Sequence != first.Sequence || got.Charged != first.Charged || got.State != "settled" {
		t.Fatalf("restart replay posted twice: %+v", got)
	}
}

func TestPendingRawEvidenceDoesNotHideInvalidUsage(t *testing.T) {
	for _, raw := range []string{`"broken"`, `{"prompt_tokens":"broken"}`, `{"prompt_tokens":null}`, `{"completion_tokens":-1}`, `{"prompt_tokens":1,"prompt_tokens_details":{"cached_tokens":2}}`, `{"prompt_tokens":10,"prompt_cache_hit_tokens":9,"prompt_cache_miss_tokens":2}`, `{"server_tool_use":{"mcp_search":1.5}}`, `{"server_tool_use":{"new_paid_tool":1}}`} {
		t.Run(raw, func(t *testing.T) {
			j, p, at, _ := pendingFixture(t)
			_ = j.Observe("pending", Usage{Model: "glm-5.3", Raw: json.RawMessage(raw)}, at)
			if err := j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: "client", Policy: p}, at); err == nil {
				t.Fatal("malformed provisional usage admitted as ordinary incomplete usage")
			}
		})
	}
}

func TestOldChargeDoesNotFollowReserveIntoNewWindows(t *testing.T) {
	j, p, at, _ := pendingFixture(t)
	a := j.attempts["pending"]
	a.Charged = amount(t, "8")
	a.Reason = "fixture integrity dispute"
	j.attempts["pending"] = a
	p.Weekly, p.FiveHour = amount(t, "2"), amount(t, "2")
	if err := j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "e", ClientID: "other", Policy: p}, at.Add(8*24*time.Hour)); err != nil {
		t.Fatalf("historical charge followed outstanding reserve into new windows: %v", err)
	}
}
