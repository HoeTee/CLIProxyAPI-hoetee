package usagehistory

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
)

func seedScopeUsers(t testing.TB, s *Store, at time.Time, users int) {
	t.Helper()
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackQuery(tx)
	for i := 0; i < users; i++ {
		id := fmt.Sprintf("user-%03d", i)
		tenant := "a"
		if i%2 == 1 {
			tenant = "b"
		}
		if _, err := tx.Exec("INSERT INTO history_request VALUES (?,?,?,?,?,?,?)", "live:"+id, at.UnixMilli(), id, "codex", "model", "succeeded", 200); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("INSERT INTO history_identity VALUES (?,?,?,?,?,?,?)", "live:"+id, id, at.UnixMilli(), tenant, "Tenant "+tenant, fmt.Sprintf("User %03d", i), "captured"); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestClientScopeUsesWholeHistoricalScopeForSearchAndSelection(t *testing.T) {
	s, _, at := openIdentityTestStore(t)
	seedScopeUsers(t, s, at, 500)
	finishIdentity(s, "unknown", "retired", "codex", at)
	startIdentity(s, "default", "default-user", "default", "Default user", at)
	finishIdentity(s, "default", "default-user", "codex", at)
	f := identityFilter(at)
	f.Provider = "codex"
	f.Tenant = "a"
	f.Client = "user-004"
	result, err := s.ClientScope(context.Background(), f, ScopeQuery{Limit: 50, Offset: 100, SelectedClient: "user-000"})
	if err != nil || result.Total != 250 || len(result.Rows) != 50 || result.SelectedInScope == nil || !*result.SelectedInScope ||
		result.Selected == nil || result.Selected.ClientID != "user-000" || len(result.TenantOptions) != 4 {
		t.Fatalf("paged selected scope: %+v %v", result, err)
	}
	for _, item := range result.Rows {
		var index int
		if _, err := fmt.Sscanf(item.ClientID, "user-%d", &index); err != nil || index%2 != 0 {
			t.Fatalf("other tenant in scope: %+v", item)
		}
	}
	names := map[string]string{"user-499": "特别显示名", "new-member": "User without historical calls"}
	f.Tenant = "b"
	result, err = s.ClientScope(context.Background(), f, ScopeQuery{Query: "特别", Limit: 50, SelectedClient: "user-001", Names: names})
	if err != nil || result.Total != 1 || len(result.Rows) != 1 || result.Rows[0].ClientID != "user-499" ||
		result.Selected == nil || result.Selected.ClientID != "user-001" {
		t.Fatalf("current name search or independent selected item: %+v %v", result, err)
	}
	result, err = s.ClientScope(context.Background(), f, ScopeQuery{Query: "user-499", Limit: 50, Names: names})
	if err != nil || result.Total != 1 || result.Rows[0].UserName != "特别显示名" || result.SelectedInScope != nil {
		t.Fatalf("stable ID search: %+v %v", result, err)
	}
	result, err = s.ClientScope(context.Background(), f, ScopeQuery{SelectedClient: "new-member", Names: names})
	if err != nil || result.SelectedInScope == nil || *result.SelectedInScope || result.Selected != nil {
		t.Fatalf("current directory invented history: %+v %v", result, err)
	}
	f.Tenant = "missing"
	result, err = s.ClientScope(context.Background(), f, ScopeQuery{SelectedClient: "user-001", Names: names})
	if err != nil || result.Total != 0 || len(result.Rows) != 0 || result.SelectedInScope == nil || *result.SelectedInScope {
		t.Fatalf("empty scope fell back to directory: %+v %v", result, err)
	}
	f.Tenant = ""
	f.Attribution = "unknown"
	result, err = s.ClientScope(context.Background(), f, ScopeQuery{})
	if err != nil || result.Total != 1 || result.Rows[0].ClientID != "retired" {
		t.Fatalf("unknown/default merged: %+v %v", result, err)
	}
}

func TestTenantSummaryDoesNotSplitNamesOrLimitToDetailPage(t *testing.T) {
	s, _, at := openIdentityTestStore(t)
	seedScopeUsers(t, s, at, 500)
	startIdentity(s, "renamed", "user-000", "a", "Renamed <user>", at.Add(time.Second))
	finishIdentity(s, "renamed", "user-000", "codex", at.Add(time.Second))
	startIdentity(s, "moved", "user-000", "b", "Moved", at.Add(2*time.Second))
	finishIdentity(s, "moved", "user-000", "codex", at.Add(2*time.Second))
	f := identityFilter(at)
	f.Provider = "codex"
	f.Limit = 1
	summary, err := s.Summary(context.Background(), f)
	if err != nil || summary.Totals.Calls != 502 || len(summary.Clients) != 500 || len(summary.TenantClients) != 501 {
		t.Fatalf("aggregation used page or name as key: calls %d clients %d groups %d err %v", summary.Totals.Calls, len(summary.Clients), len(summary.TenantClients), err)
	}
	var sum int64
	for _, tenant := range summary.TenantTotals {
		sum += tenant.Calls
	}
	if sum != 502 {
		t.Fatalf("tenant totals disagree: %d", sum)
	}
	for _, item := range summary.TenantClients {
		if item.ClientID == "user-000" && item.TenantID != nil && *item.TenantID == "a" {
			if item.Calls != 2 || item.UserName != "Renamed <user>" {
				t.Fatalf("name split or stale fallback: %+v", item)
			}
		}
	}
	page, err := s.Requests(context.Background(), f)
	if err != nil || len(page.Rows) != 1 || page.Total != 502 {
		t.Fatalf("detail limit changed totals: %+v %v", page, err)
	}
}

func BenchmarkHistoryTenantScope500(b *testing.B) {
	s, err := Open(b.TempDir() + "/usage.sqlite")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := s.Close(); err != nil {
			b.Error(err)
		}
	})
	now := time.Now().UTC()
	start := now.AddDate(-1, 0, 0)
	const records = 100_000
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM n WHERE i+1<?)
INSERT INTO history_request SELECT 'live:'||i, ?+i*?, 'client-'||(i%500),
CASE i%3 WHEN 0 THEN 'codex' WHEN 1 THEN 'deepseek' ELSE 'glm' END,
'test-model','succeeded',200 FROM n;`, records, start.UnixMilli(), now.Sub(start).Milliseconds()/records); err != nil {
		b.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO history_identity SELECT id,client_id,at,
'tenant-'||(CAST(SUBSTR(client_id,8) AS INTEGER)%8),'Tenant '||(CAST(SUBSTR(client_id,8) AS INTEGER)%8),
client_id,'captured' FROM history_request;
INSERT INTO history_tokens SELECT id,at,provider,20,10,5 FROM history_request;`); err != nil {
		b.Fatal(err)
	}
	f := Filter{From: start, To: now, Bucket: "month", Limit: 50}
	b.Run("Summary", func(b *testing.B) {
		for b.Loop() {
			result, err := s.Summary(context.Background(), f)
			if err != nil || result.Totals.Calls != records {
				b.Fatalf("summary calls %d error %v", result.Totals.Calls, err)
			}
		}
	})
	b.Run("Search", func(b *testing.B) {
		for b.Loop() {
			result, err := s.ClientScope(context.Background(), f, ScopeQuery{Query: "client-499", Limit: 50, SelectedClient: "client-1"})
			if err != nil || result.Total != 1 || result.Selected == nil {
				b.Fatalf("scope %+v error %v", result, err)
			}
		}
	})
}

func BenchmarkHistoryIdentityStart(b *testing.B) {
	s, err := Open(b.TempDir() + "/usage.sqlite")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := s.Close(); err != nil {
			b.Error(err)
		}
	})
	at := time.Now().UTC()
	identity := &usage.RequestIdentity{TenantID: "tenant-a", TenantName: "Tenant A", UserName: "Alice"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.RecordRequestStart(usage.HistoryStart{Result: usage.HistoryResult{ID: fmt.Sprint(i), ClientID: "alice", At: at}, Identity: identity})
	}
	if s.identityIncompleteSince.Load() != 0 {
		b.Fatal("identity recording failed")
	}
}
