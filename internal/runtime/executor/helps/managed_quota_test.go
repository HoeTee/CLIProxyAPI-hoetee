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

func observedCodexAttempt(t *testing.T) (*ManagedAttempt, string) {
	t.Helper()
	at := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	rates := quotameter.Rates{Provider: "codex", Version: quotameter.CurrentRateVersion, DispatchAt: at}
	if err := rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	policy := quotameter.Policy{Provider: "codex", AccountID: "fixture-account", PoolID: "fixture-pool", Unit: "Credits", Weekly: quotameter.Amount(100 * quotameter.Scale), ClientWeekly: quotameter.Amount(100 * quotameter.Scale), Reserve: quotameter.Amount(quotameter.Scale), CycleStart: at, Rates: rates}
	path := filepath.Join(t.TempDir(), "ledger.ndjson")
	journal, err := quotameter.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := quotameter.AttemptSnapshot{AttemptID: "attempt", ExecutionID: "execution", ClientID: "fixture-client", Provider: "codex", Policy: policy}
	if err := journal.Admit(snapshot, at); err != nil {
		t.Fatal(err)
	}
	if err := journal.Dispatch(snapshot.AttemptID, at); err != nil {
		t.Fatal(err)
	}
	attempt := &ManagedAttempt{journal: journal, snapshot: snapshot}
	t.Cleanup(func() {
		if err := attempt.journal.Close(); err != nil {
			t.Error(err)
		}
	})
	return attempt, path
}

func reopenCodexAttempt(t *testing.T, attempt *ManagedAttempt, path string) {
	t.Helper()
	if err := attempt.journal.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := quotameter.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	attempt.journal = journal
}

func admitNextCodexAttempt(attempt *ManagedAttempt) error {
	next := attempt.snapshot
	next.AttemptID = "next"
	return attempt.journal.Admit(next, next.Policy.Rates.DispatchAt)
}

func TestCodexMissingAndNullUsageRetainReservationWithoutFreezingClient(t *testing.T) {
	for _, payload := range []string{
		`{"type":"response.created","response":{"model":"gpt-6.1-sol"}}`,
		`{"model":"gpt-6.1-sol","usage":null}`,
		`{"type":"response.created","response":{"model":"gpt-6.1-sol","usage":null}}`,
		`{"type":"response.failed","response":{"model":"gpt-6.1-sol","usage":null}}`,
	} {
		t.Run(payload, func(t *testing.T) {
			attempt, path := observedCodexAttempt(t)
			if err := attempt.ObserveJSON([]byte(payload), false); err != nil {
				t.Fatalf("absent usage was treated as invalid evidence: %v", err)
			}
			attempt.Finish()
			row := attempt.journal.Snapshots()[0]
			if row.State != "pending" || row.PendingKind != "usage" || row.Reserved != attempt.snapshot.Policy.Reserve || row.Charged != 0 {
				t.Fatalf("missing usage lost its ordinary reservation: %+v", row)
			}
			reopenCodexAttempt(t, attempt, path)
			if err := admitNextCodexAttempt(attempt); err != nil {
				t.Fatalf("missing usage froze the client after replay: %v", err)
			}
		})
	}
}

func TestCodexServiceTiersSettleCanonicalRates(t *testing.T) {
	usage := `{"input_tokens":19,"input_tokens_details":{"cached_tokens":0},"output_tokens":5}`
	for _, tc := range []struct {
		name, nested, top, charge string
	}{
		{"omitted", "", "", "0.0022"},
		{"default", `"service_tier":"default",`, "", "0.0022"},
		{"nested null", `"service_tier":null,`, "", "0.0022"},
		{"top null", "", `"service_tier":null,`, "0.0022"},
		{"priority", `"service_tier":"priority",`, "", "0.0044"},
		{"fast", `"service_tier":"fast",`, "", "0.0044"},
		{"nested null falls back", `"service_tier":null,`, `"service_tier":"priority",`, "0.0044"},
		{"nested takes precedence", `"service_tier":"priority",`, `"service_tier":"default",`, "0.0044"},
		{"root null usage falls back", "", `"usage":null,`, "0.0022"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempt, path := observedCodexAttempt(t)
			payload := []byte(fmt.Sprintf(`{"response":{"model":"gpt-6.1-sol",%s"usage":%s},%s"fixture":0}`, tc.nested, usage, tc.top))
			for range 2 {
				if err := attempt.ObserveJSON(payload, true); err != nil {
					t.Fatalf("supported response did not settle: %v", err)
				}
			}
			attempt.Finish()
			want, err := quotameter.ParseAmount(tc.charge)
			if err != nil {
				t.Fatal(err)
			}
			row := attempt.journal.Snapshots()[0]
			if row.State != "settled" || row.Reserved != 0 || row.Charged != want {
				t.Fatalf("unexpected charge after repeated cumulative usage: %+v", row)
			}
			reopenCodexAttempt(t, attempt, path)
			if err := admitNextCodexAttempt(attempt); err != nil {
				t.Fatalf("settled supported response froze client after replay: %v", err)
			}
		})
	}
}

func TestCodexProvisionalNullUsageCanSettleOnce(t *testing.T) {
	attempt, _ := observedCodexAttempt(t)
	if err := attempt.ObserveJSON([]byte(`{"type":"response.created","response":{"model":"gpt-6.1-sol","usage":null}}`), false); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"type":"response.completed","response":{"model":"gpt-6.1-sol","usage":{"input_tokens":19,"input_tokens_details":{"cached_tokens":0},"output_tokens":5}}}`)
	for range 2 {
		if err := attempt.ObserveJSON(payload, true); err != nil {
			t.Fatal(err)
		}
	}
	attempt.Finish()
	if row := attempt.journal.Snapshots()[0]; row.State != "settled" || row.Reserved != 0 || row.Charged.String() != "0.0022" {
		t.Fatalf("valid completion did not settle exactly once: %+v", row)
	}
}

func TestCodexMalformedUsageAndUnsupportedTiersRemainBlocking(t *testing.T) {
	validUsage := `{"input_tokens":19,"input_tokens_details":{"cached_tokens":0},"output_tokens":5}`
	payloads := []string{
		`{"model":"gpt-6.1-sol","usage":"invalid"}`,
		`{"model":"gpt-6.1-sol","usage":[]}`,
		`{"model":"gpt-6.1-sol","usage":{"input_tokens":19,"input_tokens_details":{"cached_tokens":20},"output_tokens":5}}`,
		`{"model":"gpt-6.1-sol","usage":{"input_tokens":19,"input_tokens_details":{"cached_tokens":0},"output_tokens":-1}}`,
	}
	for _, tier := range []string{`"flex"`, `"auto"`, `""`, `12`, `true`, `[]`, `{}`} {
		payloads = append(payloads, fmt.Sprintf(`{"response":{"model":"gpt-6.1-sol","service_tier":%s,"usage":%s}}`, tier, validUsage))
	}
	for _, payload := range payloads {
		t.Run(payload, func(t *testing.T) {
			attempt, path := observedCodexAttempt(t)
			_ = attempt.ObserveJSON([]byte(payload), true)
			attempt.Finish()
			row := attempt.journal.Snapshots()[0]
			if row.State != "pending" || row.PendingKind != "integrity" || row.Reserved != attempt.snapshot.Policy.Reserve || row.Charged != 0 {
				t.Fatalf("invalid evidence no longer blocks safely: %+v", row)
			}
			reopenCodexAttempt(t, attempt, path)
			if err := admitNextCodexAttempt(attempt); err == nil || !strings.Contains(err.Error(), "client usage awaits reconciliation") {
				t.Fatalf("invalid evidence admitted after replay: %v", err)
			}
		})
	}
}

func TestManagedObserveJSONLogsFailureWithoutPayload(t *testing.T) {
	attempt, _ := observedCodexAttempt(t)
	var output bytes.Buffer
	logger := log.StandardLogger()
	previous := logger.Out
	logger.SetOutput(&output)
	defer logger.SetOutput(previous)
	payload := []byte(`{"model":"gpt-6.1-sol","private":"fixture-private-token","usage":{"input_tokens":19,"input_tokens_details":{"cached_tokens":0},"output_tokens":-1}}`)
	if err := attempt.ObserveJSON(payload, true); err == nil {
		t.Fatal("invalid usage lost its returned error")
	}
	message := output.String()
	for _, required := range []string{"managed quota", "codex", "attempt_id", "invalid usage observation"} {
		if !strings.Contains(message, required) {
			t.Fatalf("observation failure is not identifiable in logs: %s", message)
		}
	}
	for _, secret := range []string{"fixture-private-token", "fixture-account", "input_tokens"} {
		if strings.Contains(message, secret) {
			t.Fatalf("observation log leaked payload or account metadata: %s", message)
		}
	}
}
