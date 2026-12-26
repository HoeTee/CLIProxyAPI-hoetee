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

func TestRecordBillingProjectsSlimSnapshotAndReadsLegacyBloatedRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	at := time.Now().UTC().Truncate(time.Millisecond)
	ctx := context.Background()

	rates := quotameter.Rates{Provider: "codex", Version: quotameter.CurrentRateVersion, DispatchAt: at}
	if err := rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	inTokens, cachedTokens, outTokens := int64(2000), int64(500), int64(400)
	bloatedRaw := json.RawMessage(`{"input_tokens":2000,"output_tokens":400,"attribution":{"items":["` + strings.Repeat("x", 200*1024) + `"]}}`)
	usageObj := quotameter.Usage{
		Input: &inTokens, Cached: &cachedTokens, Output: &outTokens,
		Complete: true, ToolsComplete: true, Model: "gpt-6.2-sol",
		Mode: "cumulative", EventID: "slim-att:usage", Revision: 2, Raw: bloatedRaw,
	}
	charged, err := quotameter.ParseAmount("1.5")
	if err != nil {
		t.Fatal(err)
	}
	snap := usage.BillingSnapshot{
		ContractVersion: quotameter.ContractVersion,
		Sequence:        5,
		AttemptID:       "slim-att",
		ExecutionID:     "req-slim",
		TraceID:         "trace-slim",
		ClientID:        "alice",
		Provider:        "codex",
		AccountID:       "acct",
		PoolID:          "pool-codex",
		Unit:            "credits",
		State:           "settled",
		Charged:         charged,
		AdmittedAt:      at,
		DispatchAt:      at,
		BillingAt:       at,
		UpdatedAt:       at,
		Policy:          quotameter.Policy{Provider: "codex", AccountID: "acct", PoolID: "pool-codex", Unit: "credits", Rates: rates},
		Usage:           &usageObj,
		Observation:     &usageObj,
		Components:      map[string]quotameter.Usage{"slim-att:usage": usageObj},
		Covered:         map[string]bool{"other": true},
	}
	s.RecordRequest(usage.HistoryResult{ID: "req-slim", At: at, ClientID: "alice", Provider: "codex", Model: "gpt-6.2-sol", Outcome: "succeeded", StatusCode: 200})
	if err := s.RecordBilling(snap); err != nil {
		t.Fatal(err)
	}
	if s.BillingSequence() != 5 || s.BillingIncomplete() {
		t.Fatalf("billing metadata mismatch: seq=%d incomplete=%v", s.BillingSequence(), s.BillingIncomplete())
	}

	// Verify stored snapshot stripped journal-only fields and raw_usage while keeping usage tokens and policy rates.
	var stored string
	if err := s.db.QueryRow(`SELECT snapshot FROM history_billing WHERE attempt_id = 'slim-att'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"attribution", `"components"`, `"covered"`, `"observation"`, `"raw_usage"`} {
		if strings.Contains(stored, forbidden) {
			t.Fatalf("slim snapshot persisted %s (len=%d)", forbidden, len(stored))
		}
	}
	if !strings.Contains(stored, `"pool_id":"pool-codex"`) || !strings.Contains(stored, `"catalog"`) || !strings.Contains(stored, `"input_tokens":2000`) {
		t.Fatalf("slim snapshot dropped required console fields: %s", stored)
	}

	// Directly insert a legacy bloated row (200 KB attribution x3) and simulate reopening
	// an unmigrated database so startup migration populates the structured columns from snapshot.
	legacyCharged, err := quotameter.ParseAmount("2.25")
	if err != nil {
		t.Fatal(err)
	}
	legacySnap := snap
	legacySnap.Sequence = 4
	legacySnap.AttemptID = "legacy-bloated-att"
	legacySnap.ExecutionID = "req-legacy"
	legacySnap.Charged = legacyCharged
	legacyJSON, err := json.Marshal(legacySnap)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(legacyJSON), "attribution") {
		t.Fatal("legacy fixture did not contain attribution")
	}
	s.RecordRequest(usage.HistoryResult{ID: "req-legacy", At: at.Add(time.Second), ClientID: "alice", Provider: "codex", Model: "gpt-6.2-sol", Outcome: "succeeded", StatusCode: 200})
	if _, err := s.db.Exec(
		`INSERT INTO history_billing (attempt_id, sequence, request_id, at, client_id, provider, state, unit, snapshot) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		legacySnap.AttemptID, legacySnap.Sequence, "live:"+legacySnap.ExecutionID, at.Add(time.Second).UnixMilli(),
		legacySnap.ClientID, providerID(legacySnap.Provider), legacySnap.State, legacySnap.Unit, string(legacyJSON),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM history_meta WHERE key = 'billing_columns_v1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// Summary (billingTotals) must sum both slim and legacy bloated rows accurately via structured columns.
	f := Filter{From: at.Add(-time.Minute), To: at.Add(time.Minute), Bucket: "hour", Limit: 50}
	summary, err := s.Summary(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	wantTotal, _ := quotameter.ParseAmount("3.75")
	if len(summary.Billing) != 1 || summary.Billing[0].Charged != wantTotal {
		t.Fatalf("summary billing totals across slim+legacy = %+v, want %s", summary.Billing, wantTotal)
	}
	if len(summary.TenantClients) != 1 || summary.TenantClients[0].ChargedByUnit["credits"] != wantTotal {
		t.Fatalf("tenant client totals = %+v, want %s", summary.TenantClients, wantTotal)
	}

	// Requests (attachBilling) must strip legacy bloated fields before returning row.Billing to management clients.
	rows, err := s.Requests(ctx, f)
	if err != nil || len(rows.Rows) != 2 {
		t.Fatalf("requests = %+v err=%v", rows, err)
	}
	for _, r := range rows.Rows {
		if len(r.Billing) != 1 {
			t.Fatalf("row %s missing billing: %+v", r.RequestID, r.Billing)
		}
		b := r.Billing[0]
		if b.Components != nil || b.Covered != nil || b.Observation != nil {
			t.Fatalf("row %s leaked journal-only fields: %+v", r.RequestID, b)
		}
		if b.Usage == nil || b.Usage.Raw != nil || b.Usage.Input == nil || *b.Usage.Input != 2000 {
			t.Fatalf("row %s usage projection mismatch: %+v", r.RequestID, b.Usage)
		}
		if len(b.Policy.Rates.Catalog) == 0 {
			t.Fatalf("row %s lost policy.rates catalog needed by console", r.RequestID)
		}
	}

	// Verify BillingSequence persists across Close/Open.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.BillingSequence() != 5 || reopened.BillingIncomplete() {
		t.Fatalf("reopened billing state mismatch: seq=%d incomplete=%v", reopened.BillingSequence(), reopened.BillingIncomplete())
	}
}
