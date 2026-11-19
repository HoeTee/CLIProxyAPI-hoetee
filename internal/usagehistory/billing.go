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
  snapshot TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS history_billing_request ON history_billing(request_id, provider);
CREATE INDEX IF NOT EXISTS history_billing_filter ON history_billing(state, unit, at);
`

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

// billingTotals sums the latest committed attempt targets, never individual
// revisions and never different units. Money stays exact in the response.
func billingTotals(ctx context.Context, db rowQueryer, f Filter) ([]BillingTotal, error) {
	query, args := f.facts()
	query += `SELECT snapshot FROM history_billing b WHERE b.request_id IN (SELECT DISTINCT id FROM filtered)`
	if f.Provider != "" {
		query += " AND b.provider = ?"
		args = append(args, providerID(f.Provider))
	}
	if f.BillingStatus != "" {
		query += " AND b.state = ?"
		args = append(args, f.BillingStatus)
	}
	if f.Unit != "" {
		query += " AND b.unit = ?"
		args = append(args, f.Unit)
	}
	type key struct{ provider, client, unit string }
	totals := map[key]BillingTotal{}
	err := eachRow(ctx, db, query, args, func(rows *sql.Rows) error {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var a usage.BillingSnapshot
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return err
		}
		k := key{providerID(a.Provider), a.ClientID, a.Unit}
		t := totals[k]
		t.Provider, t.ClientID, t.Unit = k.provider, k.client, k.unit
		var err error
		if t.Charged, err = quotameter.Add(t.Charged, a.Charged); err != nil {
			return err
		}
		if t.Reserved, err = quotameter.Add(t.Reserved, a.Reserved); err != nil {
			return err
		}
		if a.State == "pending" {
			t.Pending++
		}
		totals[k] = t
		return nil
	})
	result := make([]BillingTotal, 0, len(totals))
	for _, t := range totals {
		result = append(result, t)
	}
	slices.SortFunc(result, func(a, b BillingTotal) int {
		if n := strings.Compare(a.Provider, b.Provider); n != 0 {
			return n
		}
		return strings.Compare(a.ClientID, b.ClientID)
	})
	return result, err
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
	raw, err := json.Marshal(snapshot)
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
	if _, err = tx.Exec(`INSERT INTO history_billing VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(attempt_id) DO UPDATE SET sequence=excluded.sequence, state=excluded.state, snapshot=excluded.snapshot
WHERE excluded.sequence > history_billing.sequence`, snapshot.AttemptID, snapshot.Sequence, key, at.UnixMilli(), snapshot.ClientID,
		providerID(snapshot.Provider), snapshot.State, snapshot.Unit, string(raw)); err != nil {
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

func attachBilling(ctx context.Context, db rowQueryer, result *Requests) error {
	for i := range result.Rows {
		row := &result.Rows[i]
		if row.RequestID == "" {
			continue
		}
		key := "live:" + row.RequestID
		if err := eachRow(ctx, db, `SELECT trace_id FROM history_execution WHERE request_id = ?`, []any{key}, func(rows *sql.Rows) error { return rows.Scan(&row.TraceID) }); err != nil {
			return err
		}
		if err := eachRow(ctx, db, `SELECT snapshot FROM history_billing WHERE request_id = ? AND provider = ? ORDER BY attempt_id`, []any{key, row.Provider}, func(rows *sql.Rows) error {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			var snapshot usage.BillingSnapshot
			if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
				return err
			}
			row.Billing = append(row.Billing, snapshot)
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
