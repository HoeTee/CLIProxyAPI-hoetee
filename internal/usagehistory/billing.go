package usagehistory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const billingSchema = `
CREATE TABLE IF NOT EXISTS history_execution (request_id TEXT PRIMARY KEY, trace_id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS history_billing (
  attempt_id TEXT PRIMARY KEY,
  sequence INTEGER NOT NULL,
  request_id TEXT NOT NULL,
  at INTEGER NOT NULL,
  client_id TEXT NOT NULL,
  provider TEXT NOT NULL,
  state TEXT NOT NULL,
  unit TEXT NOT NULL,
  snapshot TEXT NOT NULL,
  pool_id TEXT NOT NULL DEFAULT '',
  charged TEXT NOT NULL DEFAULT '0',
  reserved TEXT NOT NULL DEFAULT '0'
);
CREATE INDEX IF NOT EXISTS history_billing_request ON history_billing(request_id, provider);
CREATE INDEX IF NOT EXISTS history_billing_filter ON history_billing(state, unit, at);
`

const billingStructuredIndexes = `
CREATE INDEX IF NOT EXISTS history_billing_request_cover ON history_billing(request_id, pool_id, provider, state, unit, charged, reserved);
CREATE INDEX IF NOT EXISTS history_billing_pool_at ON history_billing(at, provider, pool_id, state, unit);
`

// migrateBillingColumns adds structured billing columns to legacy databases and
// backfills them in bounded Go batches so large snapshots never parse inside SQLite WASM.
func migrateBillingColumns(db *sql.DB) error {
	cols := map[string]bool{}
	rows, err := db.Query(`PRAGMA table_info(history_billing)`)
	if err != nil {
		return fmt.Errorf("inspect history_billing schema: %w", err)
	}
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan history_billing schema: %w", err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate history_billing schema: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close history_billing schema: %w", err)
	}

	addedColumn := false
	for _, spec := range []struct{ name, ddl string }{
		{"pool_id", `ALTER TABLE history_billing ADD COLUMN pool_id TEXT NOT NULL DEFAULT ''`},
		{"charged", `ALTER TABLE history_billing ADD COLUMN charged TEXT NOT NULL DEFAULT '0'`},
		{"reserved", `ALTER TABLE history_billing ADD COLUMN reserved TEXT NOT NULL DEFAULT '0'`},
	} {
		if !cols[spec.name] {
			if _, err := db.Exec(spec.ddl); err != nil {
				return fmt.Errorf("add history_billing.%s column: %w", spec.name, err)
			}
			addedColumn = true
		}
	}

	var migrated int
	err = db.QueryRow(`SELECT value FROM history_meta WHERE key = 'billing_columns_v1'`).Scan(&migrated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read billing_columns_v1 marker: %w", err)
	}
	if addedColumn || migrated == 0 {
		if err := backfillBillingColumns(db); err != nil {
			return err
		}
		if _, err := db.Exec(`INSERT OR REPLACE INTO history_meta (key, value) VALUES ('billing_columns_v1', 1)`); err != nil {
			return fmt.Errorf("persist billing_columns_v1 marker: %w", err)
		}
	}
	if _, err := db.Exec(billingStructuredIndexes); err != nil {
		return fmt.Errorf("create history_billing structured indexes: %w", err)
	}
	return nil
}

func backfillBillingColumns(db *sql.DB) error {
	const batchSize = 100
	type rowUpdate struct {
		rowID    int64
		poolID   string
		charged  string
		reserved string
	}
	var lastRowID int64
	for {
		rows, err := db.Query(`SELECT rowid, snapshot FROM history_billing WHERE rowid > ? ORDER BY rowid LIMIT ?`, lastRowID, batchSize)
		if err != nil {
			return fmt.Errorf("query billing backfill batch: %w", err)
		}
		batch := make([]rowUpdate, 0, batchSize)
		for rows.Next() {
			var rowID int64
			var raw string
			if err := rows.Scan(&rowID, &raw); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan billing backfill row: %w", err)
			}
			poolID, charged, reserved := extractBillingScalars(raw)
			batch = append(batch, rowUpdate{rowID: rowID, poolID: poolID, charged: charged, reserved: reserved})
			lastRowID = rowID
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("iterate billing backfill batch: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("close billing backfill batch: %w", err)
		}
		if len(batch) == 0 {
			return nil
		}
		tx, err := db.BeginTx(context.Background(), nil)
		if err != nil {
			return fmt.Errorf("begin billing backfill tx: %w", err)
		}
		stmt, err := tx.Prepare(`UPDATE history_billing SET pool_id = ?, charged = ?, reserved = ? WHERE rowid = ?`)
		if err != nil {
			rollbackQuery(tx)
			return fmt.Errorf("prepare billing backfill update: %w", err)
		}
		for _, item := range batch {
			if _, err := stmt.Exec(item.poolID, item.charged, item.reserved, item.rowID); err != nil {
				_ = stmt.Close()
				rollbackQuery(tx)
				return fmt.Errorf("update billing backfill row %d: %w", item.rowID, err)
			}
		}
		if err := stmt.Close(); err != nil {
			rollbackQuery(tx)
			return fmt.Errorf("close billing backfill stmt: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit billing backfill batch: %w", err)
		}
	}
}

func extractBillingScalars(raw string) (poolID, charged, reserved string) {
	var fields struct {
		PoolID   string          `json:"pool_id"`
		Charged  json.RawMessage `json:"charged"`
		Reserved json.RawMessage `json:"reserved"`
	}
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return "", "0", "0"
	}
	return fields.PoolID, parseScalarAmountText(fields.Charged), parseScalarAmountText(fields.Reserved)
}

func parseScalarAmountText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "0"
	}
	var amount quotameter.Amount
	if err := json.Unmarshal(raw, &amount); err != nil {
		return "0"
	}
	return amount.String()
}

type BillingCoverage struct {
	IncompleteSince *time.Time `json:"incomplete_since,omitempty"`
	LastSequence    uint64     `json:"last_sequence"`
}

type BillingTotal struct {
	Provider string            `json:"provider"`
	ClientID string            `json:"client_id,omitempty"`
	Unit     string            `json:"unit"`
	Charged  quotameter.Amount `json:"charged"`
	Reserved quotameter.Amount `json:"reserved"`
	Pending  int64             `json:"pending"`
}

type chargedByUnit map[string]quotameter.Amount

func (charges *chargedByUnit) add(unit string, charged quotameter.Amount) error {
	if *charges == nil {
		*charges = make(chargedByUnit)
	}
	total, err := quotameter.Add((*charges)[unit], charged)
	if err != nil {
		return err
	}
	(*charges)[unit] = total
	return nil
}

// projectBillingSnapshot trims journal-only evidence fields from a billing
// snapshot before storing it in SQLite or returning it to management clients,
// while preserving structured token counts, policy rates, and billing totals.
func projectBillingSnapshot(snapshot usage.BillingSnapshot) usage.BillingSnapshot {
	snapshot.Components = nil
	snapshot.Covered = nil
	snapshot.Observation = nil
	if snapshot.Usage != nil {
		u := *snapshot.Usage
		u.Raw = nil
		snapshot.Usage = &u
	}
	return snapshot
}

// billingTotals attributes each committed attempt target once. Prefer the
// request's provider group when both a request and token observations match.
func billingTotals(ctx context.Context, db rowQueryer, f Filter, format string, users map[tenantClientKey]*TenantClientTotals, timeline map[string]*TimeTotals) ([]BillingTotal, error) {
	query, args := f.facts()
	query += `, billed_requests AS (
 SELECT id, at, client_id, COALESCE(tenant_id, '') AS tenant_id, attribution,
 COALESCE(MAX(provider) FILTER (WHERE primary_row = 1), MIN(provider)) AS provider
 FROM filtered GROUP BY id, at, client_id, tenant_id, attribution
)
SELECT b.provider, b.client_id, b.unit, b.state,
 b.charged,
 b.reserved,
 r.provider, r.client_id, r.tenant_id, r.attribution,
 strftime(?, r.at / 1000, 'unixepoch', '+8 hours')
FROM history_billing b JOIN billed_requests r ON r.id = b.request_id`
	args = append(args, format)
	where, values := billingFilter(f)
	type key struct{ provider, client, unit string }
	totals := map[key]BillingTotal{}
	err := eachRow(ctx, db, query+" WHERE "+where, append(args, values...), func(rows *sql.Rows) error {
		var provider, clientID, unit, state, chargedText, reservedText, bucket string
		var group tenantClientKey
		if err := rows.Scan(&provider, &clientID, &unit, &state, &chargedText, &reservedText, &group.provider, &group.id, &group.tenant, &group.attribution, &bucket); err != nil {
			return err
		}
		charged, err := quotameter.ParseAmount(chargedText)
		if err != nil {
			return fmt.Errorf("parse billing charged amount: %w", err)
		}
		reserved, err := quotameter.ParseAmount(reservedText)
		if err != nil {
			return fmt.Errorf("parse billing reserved amount: %w", err)
		}
		k := key{providerID(provider), clientID, unit}
		t := totals[k]
		t.Provider, t.ClientID, t.Unit = k.provider, k.client, k.unit
		if t.Charged, err = quotameter.Add(t.Charged, charged); err != nil {
			return err
		}
		if t.Reserved, err = quotameter.Add(t.Reserved, reserved); err != nil {
			return err
		}
		if state == "pending" {
			t.Pending++
		}
		totals[k] = t
		if !hasRecordedCharge(state, charged) {
			return nil
		}
		user, timeGroup := users[group], timeline[bucket]
		if user == nil || timeGroup == nil {
			return errors.New("billing attempt has no matching usage summary group")
		}
		if err := user.ChargedByUnit.add(unit, charged); err != nil {
			return err
		}
		return timeGroup.ChargedByUnit.add(unit, charged)
	})
	result := make([]BillingTotal, 0, len(totals))
	for _, t := range totals {
		result = append(result, t)
	}
	slices.SortFunc(result, func(a, b BillingTotal) int {
		if n := strings.Compare(a.Provider, b.Provider); n != 0 {
			return n
		}
		if n := strings.Compare(a.ClientID, b.ClientID); n != 0 {
			return n
		}
		return strings.Compare(a.Unit, b.Unit)
	})
	return result, err
}

func billingFilter(f Filter) (string, []any) {
	var conditions []string
	var args []any
	if f.Provider != "" && f.PoolID == "" {
		conditions = append(conditions, "b.provider = ?")
		args = append(args, providerID(f.Provider))
	}
	if f.PoolID != "" {
		conditions = append(conditions, "b.pool_id = ?")
		args = append(args, f.PoolID)
	}
	if f.BoardProviders != nil {
		where, values := boardBillingPredicate(f.BoardProviders)
		conditions = append(conditions, where)
		args = append(args, values...)
	}
	if f.BillingStatus != "" {
		conditions = append(conditions, "b.state = ?")
		args = append(args, f.BillingStatus)
	}
	if f.Unit != "" {
		conditions = append(conditions, "b.unit = ?")
		args = append(args, f.Unit)
	}
	if len(conditions) == 0 {
		return "1 = 1", nil
	}
	return strings.Join(conditions, " AND "), args
}

func hasRecordedCharge(state string, charged quotameter.Amount) bool {
	return state == "settled" || charged != 0
}

// RecordBilling projects a committed journal snapshot. Older and repeated events
// cannot overwrite a correction. The journal, not this retained view, owns debt.
func (s *Store) RecordBilling(snapshot usage.BillingSnapshot) (err error) {
	if snapshot.State == "binding" {
		return nil
	}
	defer func() {
		if err != nil {
			s.billingIncompleteSince.CompareAndSwap(0, time.Now().UnixMilli())
		}
	}()
	if snapshot.AttemptID == "" || snapshot.ExecutionID == "" || snapshot.ClientID == "" || snapshot.Sequence == 0 {
		return errors.New("billing projection requires stable attempt, execution, client and sequence")
	}
	if snapshot.ContractVersion != quotameter.ContractVersion {
		return errors.New("billing projection contract mismatch")
	}
	if snapshot.Sequence > uint64(1<<63-1) {
		return errors.New("billing projection sequence overflow")
	}
	raw, err := json.Marshal(projectBillingSnapshot(snapshot))
	if err != nil {
		return fmt.Errorf("encode billing projection: %w", err)
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer rollbackQuery(tx)
	key := "live:" + snapshot.ExecutionID
	at := snapshot.AdmittedAt
	if at.IsZero() {
		at = snapshot.DispatchAt
	}
	model := ""
	if snapshot.Usage != nil {
		model = snapshot.Usage.Model
	}
	if _, err = tx.Exec(`INSERT INTO history_request VALUES (?, ?, ?, ?, ?, 'pending', 0) ON CONFLICT(id) DO NOTHING`,
		key, at.UnixMilli(), snapshot.ClientID, providerID(snapshot.Provider), model); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO history_execution VALUES (?, ?) ON CONFLICT(request_id) DO UPDATE SET trace_id = excluded.trace_id WHERE excluded.trace_id != ''`, key, snapshot.TraceID); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO history_billing (attempt_id, sequence, request_id, at, client_id, provider, state, unit, snapshot, pool_id, charged, reserved)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(attempt_id) DO UPDATE SET
  sequence=excluded.sequence,
  state=excluded.state,
  snapshot=excluded.snapshot,
  pool_id=excluded.pool_id,
  charged=excluded.charged,
  reserved=excluded.reserved
WHERE excluded.sequence > history_billing.sequence`, snapshot.AttemptID, snapshot.Sequence, key, at.UnixMilli(), snapshot.ClientID,
		providerID(snapshot.Provider), snapshot.State, snapshot.Unit, string(raw), snapshot.PoolID, snapshot.Charged.String(), snapshot.Reserved.String()); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO history_meta VALUES ('billing_sequence', ?) ON CONFLICT(key) DO UPDATE SET value = MAX(value, excluded.value)`, snapshot.Sequence); err != nil {
		return err
	}
	if err = tx.Commit(); err == nil {
		for previous := s.billingSequence.Load(); snapshot.Sequence > previous; previous = s.billingSequence.Load() {
			if s.billingSequence.CompareAndSwap(previous, snapshot.Sequence) {
				break
			}
		}
	}
	return err
}

// ReplayBilling is idempotent and repairs a lagging projection without changing
// the authoritative journal. Successful full replay clears the lag indicator.
func (s *Store) ReplayBilling(snapshots []usage.BillingSnapshot) error {
	for _, snapshot := range snapshots {
		if err := s.RecordBilling(snapshot); err != nil {
			return err
		}
	}
	s.billingIncompleteSince.Store(0)
	return nil
}

func attachBilling(ctx context.Context, db rowQueryer, result *Requests, filter Filter) error {
	for i := range result.Rows {
		row := &result.Rows[i]
		if row.RequestID == "" {
			continue
		}
		key := "live:" + row.RequestID
		if err := eachRow(ctx, db, `SELECT trace_id FROM history_execution WHERE request_id = ?`, []any{key}, func(rows *sql.Rows) error { return rows.Scan(&row.TraceID) }); err != nil {
			return err
		}
		query, args := "SELECT snapshot FROM history_billing b WHERE request_id = ?", []any{key}
		if filter.BoardProviders != nil {
			where, values := boardBillingPredicate(filter.BoardProviders)
			query += " AND " + where
			args = append(args, values...)
		} else if filter.PoolID != "" {
			query += " AND b.pool_id = ?"
			args = append(args, filter.PoolID)
		} else {
			query += " AND provider = ?"
			args = append(args, row.Provider)
		}
		query += " ORDER BY attempt_id"
		if err := eachRow(ctx, db, query, args, func(rows *sql.Rows) error {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			var snapshot usage.BillingSnapshot
			if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
				return err
			}
			row.Billing = append(row.Billing, projectBillingSnapshot(snapshot))
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
