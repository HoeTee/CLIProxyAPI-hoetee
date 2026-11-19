package helps

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
)

func observedAttempt(t *testing.T) (*ManagedAttempt, *quotameter.Journal) {
	t.Helper()
	at := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	r := quotameter.Rates{Provider: "deepseek", Version: quotameter.CurrentRateVersion, DispatchAt: at, CalendarVersion: "fixture", CalendarSource: "verified-fixture", CalendarValidFrom: at.Add(-24 * time.Hour), CalendarValidUntil: at.Add(24 * time.Hour)}
	if err := r.Freeze(); err != nil {
		t.Fatal(err)
	}
	p := quotameter.Policy{Provider: "deepseek", AccountID: "account", PoolID: "pool", Unit: "CNY", ClientLifetime: quotameter.Amount(100 * quotameter.Scale), Reserve: quotameter.Amount(quotameter.Scale), Rates: r}
	j, err := quotameter.Open(filepath.Join(t.TempDir(), "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := j.Close(); err != nil {
			t.Error(err)
		}
	})
	snapshot := quotameter.AttemptSnapshot{AttemptID: "attempt", ExecutionID: "execution", ClientID: "client", Policy: p}
	if err := j.Admit(snapshot, at); err != nil {
		t.Fatal(err)
	}
	if err := j.Dispatch(snapshot.AttemptID, at); err != nil {
		t.Fatal(err)
	}
	snapshot.Provider = "deepseek"
	return &ManagedAttempt{journal: j, snapshot: snapshot}, j
}

func TestManagedFinishUndispatchedReleasesAndIsIdempotent(t *testing.T) {
	a, j := observedAttempt(t)
	snapshot := a.snapshot
	snapshot.AttemptID = "never-sent"
	if err := j.Admit(snapshot, snapshot.Policy.Rates.DispatchAt); err != nil {
		t.Fatal(err)
	}
	a = &ManagedAttempt{journal: j, snapshot: snapshot}
	a.Finish()
	before := j.Snapshots()[1]
	if before.State != "released" || before.Reserved != 0 || before.Charged != 0 || !before.DispatchAt.IsZero() {
		t.Fatalf("undispatched reserve retained: %+v", before)
	}
	a.Finish()
	if after := j.Snapshots()[1]; after.Sequence != before.Sequence {
		t.Fatal("repeat finish appended a release")
	}
	if err := a.Dispatch(); err == nil {
		t.Fatal("dispatch after finish accepted")
	}
}

func TestManagedFinishPreservesPendingEvidenceAndAllowsCapacity(t *testing.T) {
	for _, reason := range []string{"upstream attempt ended without complete billable usage", "contradictory cache buckets", "unknown integrity failure"} {
		t.Run(reason, func(t *testing.T) {
			a, j := observedAttempt(t)
			if reason != "upstream attempt ended without complete billable usage" {
				if err := j.Pending(a.snapshot.AttemptID, reason, time.Now()); err != nil {
					t.Fatal(err)
				}
			} else {
				a.Finish()
			}
			before := j.Snapshots()[0]
			a.Finish()
			a.Finish()
			after := j.Snapshots()[0]
			if after.Sequence != before.Sequence || after.Reason != before.Reason || after.Reserved != before.Reserved || after.State != "pending" {
				t.Fatalf("finish rewrote pending evidence: before=%+v after=%+v", before, after)
			}
			next := a.snapshot
			next.AttemptID = "next"
			err := j.Admit(next, next.Policy.Rates.DispatchAt)
			if reason == "upstream attempt ended without complete billable usage" && err != nil {
				t.Fatalf("ordinary pending froze remaining lifetime capacity: %v", err)
			}
			if reason != "upstream attempt ended without complete billable usage" && err == nil {
				t.Fatal("integrity pending admitted")
			}
		})
	}
}

func TestManagedFinishLogsCommitFailure(t *testing.T) {
	a, j := observedAttempt(t)
	j.SetBeforeCommit(func(quotameter.AttemptSnapshot) error { return errors.New("fixture finish failure") })
	var output bytes.Buffer
	logger := log.StandardLogger()
	previous := logger.Out
	logger.SetOutput(&output)
	defer logger.SetOutput(previous)
	a.Finish()
	if !strings.Contains(output.String(), "finish") || !strings.Contains(output.String(), "quota") {
		t.Fatalf("finish discarded journal failure: %s", output.String())
	}
	if got := j.Snapshots()[0]; got.State != "dispatched" || got.Reserved == 0 {
		t.Fatal("failed commit released liability")
	}
}

func TestManagedFinishAndDispatchHaveOneDurableOrder(t *testing.T) {
	base, j := observedAttempt(t)
	for i := range 16 {
		snapshot := base.snapshot
		snapshot.AttemptID = fmt.Sprintf("race-%d", i)
		if err := j.Admit(snapshot, snapshot.Policy.Rates.DispatchAt); err != nil {
			t.Fatal(err)
		}
		a := &ManagedAttempt{journal: j, snapshot: snapshot}
		start := make(chan struct{})
		var wg sync.WaitGroup
		var dispatchErr error
		wg.Add(2)
		go func() { defer wg.Done(); <-start; dispatchErr = a.Dispatch() }()
		go func() { defer wg.Done(); <-start; a.Finish() }()
		close(start)
		wg.Wait()
		for _, s := range j.Snapshots() {
			if s.AttemptID != snapshot.AttemptID {
				continue
			}
			if dispatchErr == nil {
				if s.State != "pending" || s.Reserved != snapshot.Policy.Reserve || s.DispatchAt.IsZero() {
					t.Fatalf("durable dispatch liability lost: %+v", s)
				}
			} else if s.State != "released" || s.Reserved != 0 || !s.DispatchAt.IsZero() {
				t.Fatalf("undispatched finish failed: %+v", s)
			}
		}
	}
}

func TestChatProvisionalUsageCannotReleaseOnReadFailure(t *testing.T) {
	a, j := observedAttempt(t)
	event := []byte("data: {\"model\":\"deepseek-flash\",\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"prompt_cache_hit_tokens\":90,\"prompt_cache_miss_tokens\":10,\"completion_tokens\":10}}\n\n")
	if err := a.ObserveSSE(event); err != nil {
		t.Fatal(err)
	}
	s := j.Snapshots()[0]
	if s.State != "dispatched" || s.Reserved == 0 || s.Charged != 0 || s.Observation == nil {
		t.Fatalf("provisional observation released liability: %+v", s)
	}
	a.Finish()
	s = j.Snapshots()[0]
	if s.State != "pending" || s.Reserved == 0 {
		t.Fatal("read failure forgot reservation")
	}
}

func TestChatTerminalMarkerSettlesLatestCumulativeUsageOnce(t *testing.T) {
	a, j := observedAttempt(t)
	for _, event := range []string{"data: {\"model\":\"deepseek-flash\",\n", "data: \"choices\":[],\"usage\":{\"prompt_tokens\":100,\"prompt_cache_hit_tokens\":90,\"prompt_cache_miss_tokens\":10,\"completion_tokens\":10}}\n\n", "data: [DONE]\n\n"} {
		if err := a.ObserveSSE([]byte(event)); err != nil {
			t.Fatal(err)
		}
	}
	s := j.Snapshots()[0]
	want, _ := quotameter.ParseAmount("0.0001036")
	if s.State != "settled" || s.Reserved != 0 || s.Charged != want {
		t.Fatalf("terminal charge %s state %s", s.Charged, s.State)
	}
	a.Finish()
	if j.Snapshots()[0].State != "settled" {
		t.Fatal("completion changed settled liability")
	}
}

func TestOutputAfterUsageNeedsNewFinalSnapshot(t *testing.T) {
	a, j := observedAttempt(t)
	for _, data := range []string{`{"model":"deepseek-flash","choices":[],"usage":{"prompt_tokens":100,"prompt_cache_hit_tokens":90,"prompt_cache_miss_tokens":10,"completion_tokens":10}}`, `{"model":"deepseek-flash","choices":[{"delta":{"content":"more"}}]}`, `[DONE]`} {
		if err := a.ObserveSSE([]byte("data: " + data + "\n\n")); err != nil {
			t.Fatal(err)
		}
	}
	a.Finish()
	if s := j.Snapshots()[0]; s.State != "pending" || s.Reserved == 0 {
		t.Fatal("stale provisional usage treated as final")
	}
}

func TestPresentCacheBucketsAreNeverSilentlyIgnored(t *testing.T) {
	for _, usage := range []string{`{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":90},"prompt_cache_miss_tokens":99,"completion_tokens":10}`, `{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":90},"prompt_cache_hit_tokens":"broken","completion_tokens":10}`, `{"prompt_tokens":100,"prompt_cache_hit_tokens":90,"prompt_cache_miss_tokens":10,"completion_tokens":10,"server_tool_use":{"new_paid_tool":1}}`} {
		t.Run(usage, func(t *testing.T) {
			a, j := observedAttempt(t)
			_ = a.ObserveJSON([]byte(`{"model":"deepseek-flash","usage":`+usage+`}`), true)
			if s := j.Snapshots()[0]; s.State != "pending" || s.Reserved == 0 || s.Charged != 0 || s.Observation == nil {
				t.Fatalf("invalid explicit bucket billed as exact: %+v", s)
			}
		})
	}
}
