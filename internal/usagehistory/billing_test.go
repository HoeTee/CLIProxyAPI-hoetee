package usagehistory

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestBillingProjectionTracksRetriesAndCorrectionsBeforeCompletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	at := time.Now().UTC().Truncate(time.Millisecond)
	ctx, request := usage.BeginHistoryRequest(context.Background(), s, usage.HistoryResult{ID: "execution", TraceID: "trace", At: at, ClientID: "client", Provider: "deepseek", Model: "deepseek-flash"})
	a := usage.BillingSnapshot{ContractVersion: quotameter.ContractVersion, Sequence: 1, AttemptID: "attempt-one", ExecutionID: "execution", TraceID: "trace", ClientID: "client", Provider: "deepseek", AccountID: "account", PoolID: "pool", Unit: "CNY", State: "dispatched", Reserved: quotameter.Amount(10_000_000), AdmittedAt: at, DispatchAt: at, BillingAt: at}
	if err := usage.ObserveHistoryBilling(ctx, a); err != nil {
		t.Fatal(err)
	}
	request.Complete("failed", 502)
	a.Sequence, a.State, a.Reserved, a.Charged = 2, "settled", 0, 1
	if err := s.RecordBilling(a); err != nil {
		t.Fatal(err)
	}
	stale := a
	stale.Sequence, stale.Charged = 1, 0
	if err := s.RecordBilling(stale); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordBilling(a); err != nil {
		t.Fatal(err)
	}
	b := a
	b.AttemptID, b.Sequence, b.State, b.Charged, b.Reserved = "attempt-two", 3, "pending", 0, quotameter.Amount(10_000_000)
	if err := s.RecordBilling(b); err != nil {
		t.Fatal(err)
	}
	f := Filter{From: at.Add(-time.Second), To: at.Add(time.Second), Bucket: "hour", Limit: 50}
	rows, err := s.Requests(context.Background(), f)
	if err != nil || rows.Total != 1 || len(rows.Rows) != 1 {
		t.Fatalf("rows: %+v error %v", rows, err)
	}
	r := rows.Rows[0]
	if r.TraceID != "trace" || r.Outcome != "failed" || len(r.Billing) != 2 || r.Billing[0].Charged != 1 {
		t.Fatalf("billing correlation: %+v", r)
	}
	summary, err := s.Summary(context.Background(), f)
	if err != nil || len(summary.Billing) != 1 || summary.Billing[0].Charged != 1 || summary.Billing[0].Reserved != 10_000_000 || summary.Billing[0].Pending != 1 {
		t.Fatalf("summary: %+v error %v", summary, err)
	}
	raw, err := json.Marshal(summary)
	if err != nil || !strings.Contains(string(raw), `"charged":"0.000000001"`) {
		t.Fatalf("lost precision: %s error %v", raw, err)
	}
	f.BillingStatus = "pending"
	rows, err = s.Requests(context.Background(), f)
	if err != nil || rows.Total != 1 {
		t.Fatalf("pending filter: %+v error %v", rows, err)
	}
	f.Unit = "credits"
	rows, err = s.Requests(context.Background(), f)
	if err != nil || rows.Total != 0 {
		t.Fatalf("unit filter: %+v error %v", rows, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplayBilling([]usage.BillingSnapshot{a, b}); err != nil {
		t.Fatal(err)
	}
	f.Unit, f.BillingStatus = "", ""
	summary, err = s.Summary(context.Background(), f)
	if err != nil || summary.Totals.Calls != 1 || len(summary.Billing) != 1 || summary.Billing[0].Charged != 1 {
		t.Fatalf("replay changed charge: %+v error %v", summary, err)
	}
}
