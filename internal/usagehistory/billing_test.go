package usagehistory

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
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

func TestSummaryChargesUseHistoricalTenantAndRequestBucket(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	at := time.Now().UTC().AddDate(0, 0, -2).Truncate(time.Hour)
	ctx := context.Background()

	sequence := uint64(0)
	recordBilling := func(at time.Time, request, attempt, pool, unit, state, amount string) {
		t.Helper()
		charged, err := quotameter.ParseAmount(amount)
		if err != nil {
			t.Fatal(err)
		}
		sequence++
		if err := s.RecordBilling(usage.BillingSnapshot{
			ContractVersion: quotameter.ContractVersion, Sequence: sequence,
			AttemptID: attempt, ExecutionID: request, ClientID: "alice", Provider: "codex",
			PoolID: pool, Unit: unit, State: state, Charged: charged,
			AdmittedAt: at.Add(time.Minute), BillingAt: at.Add(3 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i, row := range []struct{ id, tenant string }{
		{"old-tenant", "a"},
		{"new-tenant", "b"},
		{"unknown-tenant", ""},
		{"pending", "c"},
	} {
		started := at.Add(time.Duration(i) * time.Hour)
		result := usage.HistoryResult{ID: row.id, At: started, ClientID: "alice", Provider: "codex", Outcome: "succeeded"}
		if row.tenant != "" {
			s.RecordRequestStart(usage.HistoryStart{Result: result, Identity: &usage.RequestIdentity{
				TenantID: row.tenant, TenantName: row.tenant, UserName: "Alice",
			}})
		}
		s.RecordRequest(result)
		s.RecordTokens(row.id, started, usage.Record{Provider: "codex", Detail: usage.Detail{InputTokens: 10}})
		s.RecordTokens(row.id, started, usage.Record{Provider: "other", Detail: usage.Detail{InputTokens: 3}})
	}
	s.RecordTokens("old-tenant", at, usage.Record{Provider: "codex", Detail: usage.Detail{
		OutputTokens: 2, TokenFields: usage.ReportedInput | usage.ReportedOutput,
	}})
	recordBilling(at, "old-tenant", "a-credits", "pool", "credits", "settled", "1.000000001")
	recordBilling(at, "old-tenant", "a-credits-zero", "pool", "credits", "settled", "0")
	recordBilling(at, "old-tenant", "a-cny", "pool", "CNY", "settled", "3")
	recordBilling(at, "old-tenant", "other-pool", "other", "credits", "settled", "90")
	recordBilling(at.Add(time.Hour), "new-tenant", "b-credits", "pool", "credits", "settled", "2")
	recordBilling(at.Add(2*time.Hour), "unknown-tenant", "unknown-credits", "pool", "credits", "settled", "0")
	recordBilling(at.Add(3*time.Hour), "pending", "pending-credits", "pool", "credits", "pending", "0")

	type chargeRow struct {
		At          string            `json:"at"`
		Provider    string            `json:"provider"`
		TenantID    string            `json:"tenant_id"`
		Attribution string            `json:"attribution"`
		Charges     map[string]string `json:"charged_by_unit"`
	}
	readComparison := func(f Filter) ([]chargeRow, []chargeRow) {
		t.Helper()
		summary, err := s.Summary(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(summary)
		if err != nil {
			t.Fatal(err)
		}
		var comparison struct {
			Users    []chargeRow `json:"tenant_clients"`
			Timeline []chargeRow `json:"timeline"`
		}
		if err := json.Unmarshal(raw, &comparison); err != nil {
			t.Fatal(err)
		}
		return comparison.Users, comparison.Timeline
	}
	f := Filter{From: at, To: at.Add(4 * time.Hour), Provider: "named-codex", PoolID: "pool", Bucket: "hour"}
	users, timeline := readComparison(f)
	byTenant := map[string]map[string]string{}
	for _, group := range users {
		if group.Provider != "codex" && len(group.Charges) != 0 {
			t.Fatalf("token-only group duplicated the request charge: %+v", group)
		}
		if group.Provider == "codex" {
			byTenant[group.TenantID] = group.Charges
		}
		if group.TenantID == "" && group.Attribution != "unknown" {
			t.Fatalf("legacy request gained a tenant: %+v", group)
		}
	}
	if byTenant["a"]["credits"] != "1.000000001" || byTenant["a"]["CNY"] != "3" ||
		byTenant["b"]["credits"] != "2" || byTenant[""]["credits"] != "0" || len(byTenant["c"]) != 0 {
		t.Fatalf("comparison did not preserve tenant, unit, scope and recorded zero: %+v", byTenant)
	}
	if len(timeline) != 4 ||
		timeline[0].Charges["credits"] != "1.000000001" || timeline[0].Charges["CNY"] != "3" ||
		timeline[1].Charges["credits"] != "2" || timeline[2].Charges["credits"] != "0" || len(timeline[3].Charges) != 0 {
		t.Fatalf("comparison did not preserve request time and separate units: %+v", timeline)
	}
	if want := at.In(time.FixedZone("Shanghai", 8*60*60)).Format(time.RFC3339); timeline[0].At != want {
		t.Fatalf("first charge bucket: got %s, want %s", timeline[0].At, want)
	}
	t.Run("report series", func(t *testing.T) {
		series, err := s.ReportSeries(ctx, f)
		if err != nil || series.View != "report_series" || len(series.Series) != 8 {
			t.Fatalf("report series = %+v, %v", series, err)
		}
		wantBuckets := []string{timeline[2].At}
		if !slices.Equal(series.UnknownUsageBuckets, wantBuckets) {
			t.Fatalf("unknown usage buckets = %v, want %v", series.UnknownUsageBuckets, wantBuckets)
		}
		for i := range series.Series {
			item := series.Series[i]
			if item.Provider == "other" {
				if item.Calls != 0 || item.InputTokens == nil || *item.InputTokens != 3 || len(item.ChargedByUnit) != 0 {
					t.Fatalf("token-only group = %+v", item)
				}
				continue
			}
			bucket := timeline[i/2]
			inputObservations, outputRequests := int64(1), int64(0)
			if i == 0 {
				inputObservations, outputRequests = 2, 1
			}
			if item.At != bucket.At || item.Calls != 1 || item.Succeeded != 1 || item.InputTokens == nil || *item.InputTokens != 10 ||
				item.TokenCoverage.InputReported != inputObservations || item.TokenCoverage.RequestsWithoutObservation != 0 ||
				item.InputTokenRequests != 1 || item.OutputTokenRequests != outputRequests {
				t.Fatalf("primary group = %+v", item)
			}
			if len(item.ChargedByUnit) != len(bucket.Charges) {
				t.Fatalf("charges for %v = %v, want %v", item.At, item.ChargedByUnit, bucket.Charges)
			}
			for unit, amount := range bucket.Charges {
				if item.ChargedByUnit[unit].String() != amount || item.ChargedCallsByUnit[unit] != 1 {
					t.Fatalf("%s charge or charged request count = %+v", unit, item)
				}
			}
		}
		scoped := f
		scoped.Tenant, scoped.Unit, scoped.BillingStatus, scoped.Bucket = "a", "CNY", "settled", "day"
		series, err = s.ReportSeries(ctx, scoped)
		if err != nil || len(series.Series) != 2 || len(series.UnknownUsageBuckets) != 0 {
			t.Fatalf("filtered report = %+v, %v", series, err)
		}
		first := series.Series[0]
		if first.At != timeline[0].At[:10]+"T00:00:00+08:00" || first.TenantID == nil || *first.TenantID != "a" ||
			first.UserName != "Alice" || first.TenantName != "a" || first.ChargedByUnit["CNY"].String() != "3" || len(first.ChargedByUnit) != 1 {
			t.Fatalf("filtered group = %+v", first)
		}
	})

	f.Tenant, f.Unit, f.BillingStatus = "a", "CNY", "settled"
	users, timeline = readComparison(f)
	if len(users) != 2 || len(users[0].Charges) != 1 || users[0].Charges["CNY"] != "3" ||
		len(timeline) != 1 || len(timeline[0].Charges) != 1 || timeline[0].Charges["CNY"] != "3" {
		t.Fatalf("comparison escaped requested tenant, unit or status: users %+v, timeline %+v", users, timeline)
	}
}
