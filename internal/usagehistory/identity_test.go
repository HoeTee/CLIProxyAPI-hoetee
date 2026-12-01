package usagehistory

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func openIdentityTestStore(t *testing.T) (*Store, string, time.Time) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, path, time.Now().UTC().Truncate(time.Millisecond)
}

func startIdentity(s *Store, id, client, tenant, name string, at time.Time) {
	s.RecordRequestStart(usage.HistoryStart{
		Result:   usage.HistoryResult{ID: id, ClientID: client, At: at},
		Identity: &usage.RequestIdentity{TenantID: tenant, TenantName: "Tenant " + tenant, UserName: name},
	})
}

func finishIdentity(s *Store, id, client, provider string, at time.Time) {
	s.RecordRequest(usage.HistoryResult{ID: id, ClientID: client, Provider: provider, At: at, Outcome: "succeeded", StatusCode: 200})
}

func identityFilter(at time.Time) Filter {
	return Filter{From: at.Add(-time.Second), To: at.Add(time.Hour), Bucket: "hour", Limit: 100}
}

func TestIdentityCapturedAtStartWithoutCountAndRetainedAfterMove(t *testing.T) {
	s, path, at := openIdentityTestStore(t)
	ctx, request := usage.BeginHistoryRequestWithIdentity(context.Background(), s, usage.HistoryResult{ID: "before", ClientID: "alice", Provider: "codex", At: at},
		&usage.RequestIdentity{TenantID: "a", TenantName: "Tenant a", UserName: "Alice"})
	nested, nestedOwner := usage.BeginHistoryRequestWithIdentity(ctx, s, usage.HistoryResult{ID: "nested", ClientID: "alice", At: at},
		&usage.RequestIdentity{TenantID: "b", TenantName: "Tenant b", UserName: "Alice moved"})
	_ = nested
	if nestedOwner != nil {
		t.Fatal("nested call owns a new request")
	}
	summary, err := s.Summary(context.Background(), identityFilter(at))
	if err != nil || summary.Totals.Calls != 0 {
		t.Fatalf("start counted as request: %+v %v", summary, err)
	}
	var captured int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM history_identity").Scan(&captured); err != nil || captured != 1 {
		t.Fatalf("nested capture: %d %v", captured, err)
	}
	request.Complete("succeeded", 200)
	request.Complete("failed", 500)
	startIdentity(s, "after", "alice", "b", "Alice moved", at.Add(time.Second))
	finishIdentity(s, "after", "alice", "codex", at.Add(time.Second))
	finishIdentity(s, "legacy", "retired", "codex", at.Add(2*time.Second))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	}()
	f := identityFilter(at)
	summary, err = reopened.Summary(context.Background(), f)
	if err != nil || summary.Totals.Calls != 3 || len(summary.TenantClients) != 3 {
		t.Fatalf("reopened groups: %+v %v", summary, err)
	}
	if summary.IdentityCoverage.CapturedCalls != 2 || summary.IdentityCoverage.UnknownCalls != 1 {
		t.Fatalf("identity coverage: %+v", summary.IdentityCoverage)
	}
	f.Tenant = "a"
	rows, err := reopened.Requests(context.Background(), f)
	if err != nil || len(rows.Rows) != 1 || rows.Rows[0].RequestID != "before" || rows.Rows[0].UserName != "Alice" {
		t.Fatalf("old membership changed: %+v %v", rows, err)
	}
	f.Tenant = "b"
	rows, err = reopened.Requests(context.Background(), f)
	if err != nil || len(rows.Rows) != 1 || rows.Rows[0].RequestID != "after" {
		t.Fatalf("new membership: %+v %v", rows, err)
	}
	summary, err = reopened.Summary(context.Background(), f)
	if err != nil || summary.IdentityCoverage.UnknownCalls != 1 || summary.Totals.Calls != 1 {
		t.Fatalf("excluded unknown coverage: %+v %v", summary, err)
	}
}

func TestIdentityConflictNeverTransfersFirstSnapshot(t *testing.T) {
	for _, differentClient := range []bool{false, true} {
		t.Run(map[bool]string{false: "tenant", true: "client"}[differentClient], func(t *testing.T) {
			s, _, at := openIdentityTestStore(t)
			startIdentity(s, "same", "alice", "a", "Alice", at)
			finishIdentity(s, "same", "alice", "codex", at)
			client := "alice"
			if differentClient {
				client = "mallory"
			}
			startIdentity(s, "same", client, "b", "Changed", at)
			f := identityFilter(at)
			f.Attribution = "unknown"
			rows, err := s.Requests(context.Background(), f)
			if err != nil || len(rows.Rows) != 1 || rows.Rows[0].TenantID != nil || !rows.Rows[0].IdentityConflict {
				t.Fatalf("conflict attributed: %+v %v", rows, err)
			}
			var tenant, name string
			if err := s.db.QueryRow("SELECT tenant_id,user_name FROM history_identity WHERE request_id='live:same'").Scan(&tenant, &name); err != nil {
				t.Fatal(err)
			}
			if tenant != "a" || name != "Alice" {
				t.Fatalf("first snapshot overwritten: %q %q", tenant, name)
			}
			summary, err := s.Summary(context.Background(), f)
			if err != nil || summary.IdentityCoverage.ConflictingCalls != 1 {
				t.Fatalf("conflict coverage: %+v %v", summary, err)
			}
			f.Attribution = ""
			f.Tenant = "b"
			summary, err = s.Summary(context.Background(), f)
			if err != nil || summary.Totals.Calls != 0 {
				t.Fatalf("transferred conflict: %+v %v", summary, err)
			}
		})
	}
}

func TestIdentityPendingCompletionReplayKeepsCapturedAttribution(t *testing.T) {
	for _, startFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "billing-first", true: "start-first"}[startFirst], func(t *testing.T) {
			s, _, at := openIdentityTestStore(t)
			a := usage.BillingSnapshot{ContractVersion: quotameter.ContractVersion, Sequence: 1,
				AttemptID: "attempt", ExecutionID: "request", ClientID: "alice", Provider: "codex",
				Unit: "credits", State: "pending", Reserved: 10, AdmittedAt: at}
			if startFirst {
				startIdentity(s, "request", "alice", "a", "Alice", at)
			}
			if err := s.RecordBilling(a); err != nil {
				t.Fatal(err)
			}
			if !startFirst {
				startIdentity(s, "request", "alice", "a", "Alice", at)
			}
			f := identityFilter(at)
			f.Tenant = "a"
			summary, err := s.Summary(context.Background(), f)
			if err != nil || summary.Totals.Calls != 1 {
				t.Fatalf("pending count: %+v %v", summary, err)
			}
			finishIdentity(s, "request", "alice", "codex", at)
			a.Sequence, a.State, a.Reserved, a.Charged = 2, "settled", 0, 3
			if err := s.ReplayBilling([]usage.BillingSnapshot{a, a}); err != nil {
				t.Fatal(err)
			}
			rows, err := s.Requests(context.Background(), f)
			if err != nil || len(rows.Rows) != 1 || rows.Rows[0].Attribution != "captured" || rows.Rows[0].Outcome != "succeeded" {
				t.Fatalf("replay attribution: %+v %v", rows, err)
			}
			summary, err = s.Summary(context.Background(), f)
			if err != nil || summary.Totals.Calls != 1 || len(summary.Billing) != 1 || summary.Billing[0].Charged != 3 {
				t.Fatalf("replay count or money: %+v %v", summary, err)
			}
			f.Tenant = "b"
			summary, err = s.Summary(context.Background(), f)
			if err != nil || summary.Totals.Calls != 0 || len(summary.Billing) != 0 {
				t.Fatalf("billing escaped tenant filter: %+v %v", summary, err)
			}
		})
	}
}

func TestIdentityRecordingFailureRemainsUnknownAndPersistsCoverage(t *testing.T) {
	s, path, at := openIdentityTestStore(t)
	if _, err := s.db.Exec("DROP TABLE history_identity"); err != nil {
		t.Fatal(err)
	}
	_, request := usage.BeginHistoryRequestWithIdentity(context.Background(), s, usage.HistoryResult{ID: "failed-capture", ClientID: "alice", At: at, Provider: "codex"},
		&usage.RequestIdentity{TenantID: "a", TenantName: "Tenant a", UserName: "Alice"})
	if request == nil {
		t.Fatal("identity failure blocked lifecycle")
	}
	if _, err := s.db.Exec(identitySchema); err != nil {
		t.Fatal(err)
	}
	request.Complete("succeeded", 200)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := restored.Close(); err != nil {
			t.Error(err)
		}
	}()
	summary, err := restored.Summary(context.Background(), identityFilter(at))
	if err != nil || summary.Totals.Calls != 1 || summary.IdentityCoverage.UnknownCalls != 1 || summary.IdentityCoverage.IncompleteSince == nil {
		t.Fatalf("failure hidden after recovery: %+v %v", summary, err)
	}
}

func TestIdentityLegacyDatabaseAndRetentionBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema + billingSchema); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := db.Exec("INSERT INTO history_request VALUES ('live:old',?,'legacy','codex','','succeeded',200)", at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		summary, err := s.Summary(context.Background(), identityFilter(at))
		if err != nil || summary.IdentityCoverage.UnknownCalls != 1 {
			t.Fatalf("legacy became default: %+v %v", summary, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	cutoff := at.AddDate(0, -13, 0)
	startIdentity(s, "expired", "alice", "a", "Alice", cutoff.Add(-time.Millisecond))
	startIdentity(s, "at-boundary", "alice", "a", "Alice", cutoff)
	startIdentity(s, "in-flight", "alice", "a", "Alice", at)
	if err := s.prune(at); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM history_identity").Scan(&count); err != nil || count != 2 {
		t.Fatalf("retention removed boundary or uncompleted start: %d %v", count, err)
	}
}

func TestIdentityTokenCoverageSeparatesCallsAndObservations(t *testing.T) {
	s, _, at := openIdentityTestStore(t)
	startIdentity(s, "one", "alice", "default", "Alice", at)
	finishIdentity(s, "one", "alice", "deepseek", at)
	s.RecordTokens("one", at, usage.Record{Provider: "deepseek", Detail: usage.Detail{InputTokens: 0, OutputTokens: 4, TokenFields: usage.ReportedInput | usage.ReportedOutput}})
	s.RecordTokens("one", at, usage.Record{Provider: "codex", Detail: usage.Detail{InputTokens: 3}})
	startIdentity(s, "two", "bob", "default", "Bob", at.Add(time.Second))
	finishIdentity(s, "two", "bob", "deepseek", at.Add(time.Second))
	f := identityFilter(at)
	f.Tenant = "default"
	summary, err := s.Summary(context.Background(), f)
	if err != nil || summary.Totals.Calls != 2 || summary.TokenCoverage.Observations != 2 ||
		summary.TokenCoverage.InputReported != 2 || summary.TokenCoverage.OutputReported != 1 ||
		summary.TokenCoverage.CachedReported != 0 || summary.TokenCoverage.RequestsWithoutObservation != 1 {
		t.Fatalf("wrong coverage denominators: %+v %v", summary, err)
	}
	f.Provider = "codex"
	summary, err = s.Summary(context.Background(), f)
	if err != nil || summary.Totals.Calls != 0 || summary.TokenCoverage.Observations != 1 || summary.TokenCoverage.OutputReported != 0 {
		t.Fatalf("cross-provider calls changed: %+v %v", summary, err)
	}
	rows, err := s.Requests(context.Background(), f)
	if err != nil || len(rows.Rows) != 1 || !rows.Rows[0].UsageOnly || rows.Rows[0].OutputTokens != nil {
		t.Fatalf("cross-provider unknown output: %+v %v", rows, err)
	}
}

func TestIdentityUnknownStartCannotBeBackfilledFromCurrentMembership(t *testing.T) {
	s, _, at := openIdentityTestStore(t)
	s.RecordRequestStart(usage.HistoryStart{Result: usage.HistoryResult{ID: "old", ClientID: "alice", At: at}})
	startIdentity(s, "old", "alice", "default", "Current Alice", at)
	finishIdentity(s, "old", "alice", "codex", at)
	f := identityFilter(at)
	rows, err := s.Requests(context.Background(), f)
	if err != nil || len(rows.Rows) != 1 || rows.Rows[0].TenantID != nil || rows.Rows[0].Attribution != "unknown" {
		t.Fatalf("unknown start backfilled: %+v %v", rows, err)
	}
	f.Tenant = "default"
	summary, err := s.Summary(context.Background(), f)
	if err != nil || summary.Totals.Calls != 0 {
		t.Fatalf("unknown moved to default: %+v %v", summary, err)
	}
}

func TestIdentitySummaryViewsShareSnapshotDuringWrites(t *testing.T) {
	s, _, at := openIdentityTestStore(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			id := fmt.Sprintf("concurrent-%d", i)
			startIdentity(s, id, "alice", "a", "Alice", at.Add(time.Duration(i)*time.Millisecond))
			finishIdentity(s, id, "alice", "codex", at.Add(time.Duration(i)*time.Millisecond))
		}
	}()
	defer func() { <-done }()
	for i := 0; i < 6; i++ {
		summary, err := s.Summary(context.Background(), identityFilter(at))
		if err != nil {
			t.Fatal(err)
		}
		var clients, tenants, timeline int64
		for _, item := range summary.TenantClients {
			clients += item.Calls
		}
		for _, item := range summary.TenantTotals {
			tenants += item.Calls
		}
		for _, item := range summary.Timeline {
			timeline += item.Calls
		}
		if clients != summary.Totals.Calls || tenants != clients || timeline != clients {
			t.Fatalf("views span different snapshots: total=%d clients=%d tenants=%d timeline=%d", summary.Totals.Calls, clients, tenants, timeline)
		}
	}
}
