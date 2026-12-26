package usagehistory

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestLegacyNineColumnMigrationBackfillsWithoutWASMJsonExtract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-9col.sqlite")
	rawDB, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	legacyDDL := schema + identitySchema + `
CREATE TABLE history_execution (request_id TEXT PRIMARY KEY, trace_id TEXT NOT NULL);
CREATE TABLE history_billing (
  attempt_id TEXT PRIMARY KEY,
  sequence INTEGER NOT NULL,
  request_id TEXT NOT NULL,
  at INTEGER NOT NULL,
  client_id TEXT NOT NULL,
  provider TEXT NOT NULL,
  state TEXT NOT NULL,
  unit TEXT NOT NULL,
  snapshot TEXT NOT NULL
);`
	if _, err := rawDB.Exec(legacyDDL); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	inTok, outTok := int64(1000), int64(200)
	bloatedRaw := json.RawMessage(`{"attribution":{"items":["` + strings.Repeat("x", 150*1024) + `"]}}`)
	uObj := quotameter.Usage{Input: &inTok, Output: &outTok, Complete: true, ToolsComplete: true, Model: "gpt-5", Raw: bloatedRaw}
	charged, _ := quotameter.ParseAmount("1.25")
	reserved, _ := quotameter.ParseAmount("3.5")
	snapSettled := usage.BillingSnapshot{
		ContractVersion: quotameter.ContractVersion, Sequence: 1,
		ClientID: "alice", Provider: "codex", AccountID: "acct", PoolID: "codex-pool-1",
		Unit: "credits", State: "settled", Charged: charged,
		AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
		Usage: &uObj, Observation: &uObj, Components: map[string]quotameter.Usage{"a": uObj},
	}
	settledJSON, err := json.Marshal(snapSettled)
	if err != nil {
		t.Fatal(err)
	}
	snapPending := snapSettled
	snapPending.State = "pending"
	snapPending.Charged = 0
	snapPending.Reserved = reserved
	pendingJSON, err := json.Marshal(snapPending)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := rawDB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("live:req-%d", i)
		ts := at.Add(time.Duration(i) * time.Minute).UnixMilli()
		if _, err := tx.Exec(`INSERT INTO history_request VALUES (?, ?, 'alice', 'codex', 'gpt-5', 'succeeded', 200)`, id, ts); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO history_identity VALUES (?, 'alice', ?, 'union_staff', 'Union Staff', 'Alice', 'captured')`, id, ts); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO history_tokens VALUES (?, ?, 'codex', 1000, 200, 100)`, id, ts); err != nil {
			t.Fatal(err)
		}
		state, body := "settled", string(settledJSON)
		if i == 11 {
			state, body = "pending", string(pendingJSON)
		}
		if _, err := tx.Exec(`INSERT INTO history_billing VALUES (?, ?, ?, ?, 'alice', 'codex', ?, 'credits', ?)`,
			fmt.Sprintf("att-%d", i), i+1, id, ts, state, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatalf("open legacy 9-column db: %v", err)
	}
	defer func() { _ = s.Close() }()

	// Even with a tight 2 MiB SQLite heap limit, ReportSeries and Summary must succeed
	// because structured columns and covering indexes avoid reading bloated snapshots.
	if s.reader != nil {
		if _, err := s.reader.Exec(`PRAGMA hard_heap_limit = 2097152`); err != nil {
			t.Fatal(err)
		}
	}
	f := Filter{
		From: at.Add(-time.Hour), To: at.Add(24 * time.Hour),
		Tenant: "union_staff", Provider: "codex", PoolID: "codex-pool-1", Bucket: "day", Limit: 50,
	}
	wantCharged, _ := quotameter.ParseAmount("13.75") // 11 * 1.25
	series, err := s.ReportSeries(context.Background(), f)
	if err != nil {
		t.Fatalf("ReportSeries after migration: %v", err)
	}
	if len(series.Series) != 1 || series.Series[0].Calls != 12 || series.Series[0].ChargedByUnit["credits"] != wantCharged || series.Series[0].ChargedCallsByUnit["credits"] != 11 {
		t.Fatalf("unexpected series after legacy migration: %+v", series.Series)
	}
	summary, err := s.Summary(context.Background(), f)
	if err != nil {
		t.Fatalf("Summary after migration: %v", err)
	}
	if summary.Totals.Calls != 12 || len(summary.Billing) != 1 || summary.Billing[0].Charged != wantCharged ||
		summary.Billing[0].Reserved != reserved || summary.Billing[0].Pending != 1 {
		t.Fatalf("unexpected summary after legacy migration: %+v", summary)
	}
}

func TestReaderRecoversFromOOMPanicWithoutDeadlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oom-recovery.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if s.reader == nil {
		t.Skip("WAL reader unavailable on this platform")
	}

	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	startIdentity(s, "ok-1", "alice", "union_staff", "Alice", at)
	finishIdentity(s, "ok-1", "alice", "codex", at)

	// Force real SQLITE_NOMEM panic inside ncruces/go-sqlite3 on the reader pool.
	origReader := s.readDB()
	if _, err := origReader.Exec(`PRAGMA hard_heap_limit = 1`); err != nil {
		t.Fatalf("set hard_heap_limit: %v", err)
	}

	// Trigger a read that allocates enough memory to hit SQLITE_NOMEM during Step and Reset.
	err = s.withReadTx(context.Background(), func(tx *sql.Tx) error {
		return eachRow(context.Background(), tx, `WITH RECURSIVE n(i, s) AS (VALUES(1, printf('%010000d', 0)) UNION ALL SELECT i+1, s||s FROM n WHERE i < 16) SELECT length(s) FROM n`, nil, func(rows *sql.Rows) error {
			var n int
			return rows.Scan(&n)
		})
	})
	if err == nil {
		t.Fatal("expected error from OOM-constrained query")
	}

	// The reader pool must have been replaced so subsequent queries succeed immediately.
	if s.readDB() == origReader {
		t.Fatal("reader pool was not replaced after OOM panic")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	f := Filter{From: at.Add(-time.Hour), To: at.Add(time.Hour), Bucket: "hour", Limit: 10}
	sum, err := s.Summary(ctx, f)
	if err != nil || sum.Totals.Calls != 1 {
		t.Fatalf("Summary failed after OOM recovery: sum=%+v err=%v", sum, err)
	}
	series, err := s.ReportSeries(ctx, f)
	if err != nil || len(series.Series) != 1 || series.Series[0].Calls != 1 {
		t.Fatalf("ReportSeries failed after OOM recovery: series=%+v err=%v", series, err)
	}
}

func TestReaderRecoversAfterContextCancelAndTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cancel-recovery.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	startIdentity(s, "req-1", "alice", "union_staff", "Alice", at)
	finishIdentity(s, "req-1", "alice", "codex", at)

	f := Filter{From: at.Add(-time.Hour), To: at.Add(time.Hour), Bucket: "hour", Limit: 10}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Summary(canceledCtx, f); err == nil {
		t.Fatal("expected error for canceled context on Summary")
	}
	if _, err := s.ReportSeries(canceledCtx, f); err == nil {
		t.Fatal("expected error for canceled context on ReportSeries")
	}

	expiredCtx, expireCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expireCancel()
	if _, err := s.Summary(expiredCtx, f); err == nil {
		t.Fatal("expected error for expired context on Summary")
	}

	okCtx, okCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer okCancel()
	sum, err := s.Summary(okCtx, f)
	if err != nil || sum.Totals.Calls != 1 {
		t.Fatalf("Summary did not recover after canceled/expired requests: %+v err=%v", sum, err)
	}
	series, err := s.ReportSeries(okCtx, f)
	if err != nil || len(series.Series) != 1 || series.Series[0].Calls != 1 {
		t.Fatalf("ReportSeries did not recover after canceled/expired requests: %+v err=%v", series, err)
	}
}

func TestQueryPlansUseStructuredColumnsAndRollupTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "explain.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	at := time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)
	startIdentity(s, "r1", "alice", "union_staff", "Alice", at)
	finishIdentity(s, "r1", "alice", "codex", at)
	s.RecordTokens("r1", at, usage.Record{Provider: "codex", Detail: usage.Detail{InputTokens: 100, OutputTokens: 50}})
	charged, _ := quotameter.ParseAmount("1.5")
	if err := s.RecordBilling(usage.BillingSnapshot{
		ContractVersion: quotameter.ContractVersion, Sequence: 1,
		AttemptID: "att-1", ExecutionID: "r1", ClientID: "alice", Provider: "codex",
		AccountID: "acct", PoolID: "codex-pool-1", Unit: "credits", State: "settled",
		Charged: charged, AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}

	f := Filter{From: at.Add(-time.Hour), To: at.Add(24 * time.Hour), Tenant: "union_staff", Provider: "codex", PoolID: "codex-pool-1", Bucket: "day", Limit: 50}
	// Warm rollup via ReportSeries.
	if _, err := s.ReportSeries(context.Background(), f); err != nil {
		t.Fatal(err)
	}

	// Verify covering index on raw billingTotals query and rollup table usage.
	query, args := f.facts()
	where, values := billingFilter(f)
	rawBillingSQL := query + `, billed_requests AS (
 SELECT id, at, client_id, COALESCE(tenant_id, '') AS tenant_id, attribution,
 COALESCE(MAX(provider) FILTER (WHERE primary_row = 1), MIN(provider)) AS provider
 FROM filtered GROUP BY id, at, client_id, tenant_id, attribution
)
SELECT b.provider, b.client_id, b.unit, b.state, b.charged, b.reserved
FROM history_billing b JOIN billed_requests r ON r.id = b.request_id WHERE ` + where
	if strings.Contains(rawBillingSQL, "json_extract") || strings.Contains(rawBillingSQL, "snapshot") || strings.Contains(rawBillingSQL, "json_group_array") {
		t.Fatalf("raw billing query still references snapshot/json functions: %s", rawBillingSQL)
	}
	var plans []string
	if err := eachRow(context.Background(), s.readDB(), "EXPLAIN QUERY PLAN "+rawBillingSQL, append(args, values...), func(rows *sql.Rows) error {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			return err
		}
		plans = append(plans, detail)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plans, "\n")
	if !strings.Contains(joined, "USING COVERING INDEX history_billing_request_cover") {
		t.Fatalf("expected history_billing_request_cover covering index in plan:\n%s", joined)
	}

	// Verify rollup table was populated and contains zero dirty hours for the queried window.
	var rollupRows, dirtyRows int
	if err := s.readDB().QueryRow(`SELECT COUNT(*) FROM history_rollup_hour`).Scan(&rollupRows); err != nil {
		t.Fatal(err)
	}
	if err := s.readDB().QueryRow(`SELECT COUNT(*) FROM history_rollup_dirty`).Scan(&dirtyRows); err != nil {
		t.Fatal(err)
	}
	if rollupRows == 0 || dirtyRows != 0 {
		t.Fatalf("expected populated clean rollup: rollupRows=%d dirtyRows=%d", rollupRows, dirtyRows)
	}
}

func TestRollupMatchesRawExactlyAcrossFiltersAndBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollup-parity.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	// Seed 4 days of diverse historical traffic well in the past so complete hours use rollup.
	base := time.Date(2026, 11, 1, 0, 15, 0, 0, time.UTC)
	seq := uint64(0)
	addEvent := func(id string, at time.Time, client, tenant, userName, provider, outcome string, inTok, outTok, cachedTok *int64, poolID, unit, billState, chargedStr, reservedStr string) {
		t.Helper()
		res := usage.HistoryResult{ID: id, At: at, ClientID: client, Provider: provider, Model: "model-x", Outcome: outcome, StatusCode: 200}
		if tenant != "" {
			s.RecordRequestStart(usage.HistoryStart{
				Result:   res,
				Identity: &usage.RequestIdentity{TenantID: tenant, TenantName: "Tenant " + tenant, UserName: userName},
			})
		}
		s.RecordRequest(res)
		if inTok != nil || outTok != nil || cachedTok != nil {
			var detail usage.Detail
			if inTok != nil {
				detail.InputTokens = *inTok
				detail.TokenFields |= usage.ReportedInput
			}
			if outTok != nil {
				detail.OutputTokens = *outTok
				detail.TokenFields |= usage.ReportedOutput
			}
			if cachedTok != nil {
				detail.CachedTokens = *cachedTok
				detail.TokenFields |= usage.ReportedCacheRead
			}
			s.RecordTokens(id, at, usage.Record{Provider: provider, Detail: detail})
		}
		if unit != "" {
			seq++
			ch, _ := quotameter.ParseAmount(chargedStr)
			rv, _ := quotameter.ParseAmount(reservedStr)
			if err := s.RecordBilling(usage.BillingSnapshot{
				ContractVersion: quotameter.ContractVersion, Sequence: seq,
				AttemptID: "att-" + id + "-" + unit, ExecutionID: id, ClientID: client,
				Provider: provider, AccountID: "acct-" + provider, PoolID: poolID,
				Unit: unit, State: billState, Charged: ch, Reserved: rv,
				AdmittedAt: at, DispatchAt: at, BillingAt: at, UpdatedAt: at,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Leading partial hour (00:15..00:45), multiple full middle hours across 3 days, and trailing partial hour.
	addEvent("lead-1", base, "alice", "t1", "Alice Old", "codex", "succeeded", pointer(100), pointer(40), pointer(10), "pool-codex-a", "credits", "settled", "1.25", "0")
	addEvent("mid-1", base.Add(time.Hour), "alice", "t1", "Alice New", "codex", "succeeded", pointer(200), pointer(80), pointer(0), "pool-codex-a", "credits", "settled", "2.5", "0")
	// Recorded zero settled charge.
	addEvent("mid-2", base.Add(2*time.Hour), "alice", "t1", "Alice New", "codex", "succeeded", pointer(50), nil, nil, "pool-codex-a", "credits", "settled", "0", "0")
	// Pending reservation.
	addEvent("mid-3", base.Add(3*time.Hour), "alice", "t1", "Alice New", "codex", "failed", nil, nil, nil, "pool-codex-a", "credits", "pending", "0", "4.0")
	// Different pool on same protocol.
	addEvent("mid-4", base.Add(4*time.Hour), "bob", "t1", "Bob", "codex", "succeeded", pointer(300), pointer(120), nil, "pool-codex-b", "credits", "settled", "3.0", "0")
	// Unpooled provider + another tenant.
	addEvent("mid-5", base.Add(25*time.Hour), "carol", "t2", "Carol", "ark", "succeeded", pointer(400), pointer(150), pointer(50), "", "AFP", "settled", "10", "0")
	// Unknown attribution request (no start identity).
	addEvent("mid-unk", base.Add(26*time.Hour), "ghost", "", "", "glm-coding-plan", "rejected", nil, nil, nil, "pool-glm", "points", "settled", "0.5", "0")
	// Identity conflict request.
	addEvent("mid-conf", base.Add(27*time.Hour), "dave", "t1", "Dave", "codex", "succeeded", pointer(10), pointer(5), nil, "pool-codex-a", "credits", "settled", "0.1", "0")
	startIdentity(s, "mid-conf", "dave", "t2", "Dave Moved", base.Add(27*time.Hour))
	// Removed client.
	addEvent("mid-rem", base.Add(28*time.Hour), "removed-user", "t1", "Removed", "codex", "succeeded", pointer(99), pointer(11), nil, "pool-codex-a", "credits", "settled", "9.9", "0")
	if err := s.MarkClientRemoved(context.Background(), "removed-user"); err != nil {
		t.Fatal(err)
	}
	// Trailing partial hour (day 3 at 03:30).
	trailAt := time.Date(2026, 11, 3, 3, 30, 0, 0, time.UTC)
	addEvent("trail-1", trailAt, "alice", "t1", "Alice Latest", "codex", "canceled", pointer(77), pointer(22), nil, "pool-codex-a", "credits", "settled", "0.75", "0")
	// Multiple attempts on one request (same unit & second unit).
	seq++
	extraCNY, _ := quotameter.ParseAmount("5.5")
	if err := s.RecordBilling(usage.BillingSnapshot{
		ContractVersion: quotameter.ContractVersion, Sequence: seq,
		AttemptID: "att-mid-1-cny", ExecutionID: "mid-1", ClientID: "alice",
		Provider: "codex", AccountID: "acct-codex", PoolID: "pool-codex-a",
		Unit: "CNY", State: "settled", Charged: extraCNY,
		AdmittedAt: base.Add(time.Hour), DispatchAt: base.Add(time.Hour), BillingAt: base.Add(time.Hour), UpdatedAt: base.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	seq++
	extraCredits, _ := quotameter.ParseAmount("0.25")
	if err := s.RecordBilling(usage.BillingSnapshot{
		ContractVersion: quotameter.ContractVersion, Sequence: seq,
		AttemptID: "att-mid-1-credits-2", ExecutionID: "mid-1", ClientID: "alice",
		Provider: "codex", AccountID: "acct-codex", PoolID: "pool-codex-a",
		Unit: "credits", State: "settled", Charged: extraCredits,
		AdmittedAt: base.Add(time.Hour), DispatchAt: base.Add(time.Hour), BillingAt: base.Add(time.Hour), UpdatedAt: base.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	// Test window spanning leading partial hour + middle full rollup hours + trailing partial hour.
	from := base
	to := trailAt.Add(15 * time.Minute)
	cases := []struct {
		name   string
		filter Filter
	}{
		{"all-hour", Filter{From: from, To: to, Bucket: "hour"}},
		{"all-day", Filter{From: from, To: to, Bucket: "day"}},
		{"all-month", Filter{From: from, To: to, Bucket: "month"}},
		{"tenant-t1-day", Filter{From: from, To: to, Tenant: "t1", Bucket: "day"}},
		{"tenant-t1-pool-a-day", Filter{From: from, To: to, Tenant: "t1", Provider: "codex", PoolID: "pool-codex-a", Bucket: "day"}},
		{"provider-ark-day", Filter{From: from, To: to, Provider: "ark", Bucket: "day"}},
		{"client-alice-hour", Filter{From: from, To: to, Client: "alice", Bucket: "hour"}},
		{"attr-unknown-day", Filter{From: from, To: to, Attribution: "unknown", Bucket: "day"}},
		{"attr-captured-day", Filter{From: from, To: to, Attribution: "captured", Bucket: "day"}},
		{"configured-reincludes-removed", Filter{From: from, To: to, ConfiguredClients: []string{"removed-user"}, Bucket: "day"}},
		{"board-scope-pooled-and-unpooled", Filter{
			From: from, To: to, Bucket: "day",
			BoardProviders: []BoardProviderScope{
				{Provider: "codex-a", Protocol: "codex", PoolID: "pool-codex-a"},
				{Provider: "ark", Protocol: "ark", PoolID: ""},
			},
		}},
		{"board-scope-tenant-t1", Filter{
			From: from, To: to, Tenant: "t1", Bucket: "hour",
			BoardProviders: []BoardProviderScope{
				{Provider: "codex-a", Protocol: "codex", PoolID: "pool-codex-a"},
			},
		}},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSum, err := s.Summary(ctx, tc.filter)
			if err != nil {
				t.Fatalf("Summary failed: %v", err)
			}
			var rawSum Summary
			rawSum.Coverage = gotSum.Coverage
			rawSum.Clients = []ClientTotals{}
			rawSum.Timeline = []TimeTotals{}
			if err := s.withReadTx(ctx, func(tx *sql.Tx) error {
				return s.summaryRaw(ctx, tx, tc.filter, &rawSum)
			}); err != nil {
				t.Fatalf("summaryRaw failed: %v", err)
			}
			if !reflect.DeepEqual(gotSum, rawSum) {
				gotJSON, _ := json.MarshalIndent(gotSum, "", "  ")
				rawJSON, _ := json.MarshalIndent(rawSum, "", "  ")
				t.Fatalf("Summary rollup mismatch:\nGOT:\n%s\nWANT:\n%s", gotJSON, rawJSON)
			}

			if tc.filter.Bucket == "month" {
				return
			}
			gotSeries, err := s.ReportSeries(ctx, tc.filter)
			if err != nil {
				t.Fatalf("ReportSeries failed: %v", err)
			}
			var rawSeries ReportSeries
			rawSeries.Coverage = gotSeries.Coverage
			rawSeries.View = "report_series"
			rawSeries.Series = []SeriesBucket{}
			rawSeries.UnknownUsageBuckets = []string{}
			if err := s.withReadTx(ctx, func(tx *sql.Tx) error {
				return s.reportSeriesRaw(ctx, tx, tc.filter, &rawSeries)
			}); err != nil {
				t.Fatalf("reportSeriesRaw failed: %v", err)
			}
			if !reflect.DeepEqual(gotSeries, rawSeries) {
				gotJSON, _ := json.MarshalIndent(gotSeries, "", "  ")
				rawJSON, _ := json.MarshalIndent(rawSeries, "", "  ")
				t.Fatalf("ReportSeries rollup mismatch:\nGOT:\n%s\nWANT:\n%s", gotJSON, rawJSON)
			}
		})
	}
}
