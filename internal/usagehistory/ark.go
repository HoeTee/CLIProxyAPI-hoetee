package usagehistory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const arkSchema = `
CREATE TABLE IF NOT EXISTS history_ark (
  execution_id TEXT PRIMARY KEY,
  attempt_key TEXT NOT NULL,
  account_id TEXT NOT NULL,
  client_id TEXT NOT NULL,
  dispatched_at INTEGER NOT NULL,
  settled_at INTEGER NOT NULL,
  held INTEGER NOT NULL,
  state TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS history_ark_quota ON history_ark(account_id, dispatched_at, client_id);
`

// ReserveArk serializes local and upstream-window checks with reservation.
func (s *Store) ReserveArk(ctx context.Context, r arkplan.Reservation) error {
	b := r.Billing
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuery(tx)
	row, err := tx.ExecContext(ctx, `INSERT INTO history_ark VALUES (?, ?, ?, ?, ?, 0, ?, 'in_flight') ON CONFLICT DO NOTHING`,
		b.ExecutionID, b.AttemptID, b.AccountID, b.ClientID, b.DispatchAt.UnixMilli(), int64(b.Reserved))
	if err != nil {
		return err
	}
	if n, err := row.RowsAffected(); err != nil || n != 1 {
		return &clienterror.GatewayError{Status: http.StatusConflict, Code: "ark_execution_exists", Message: "Ark execution already has a reservation"}
	}
	current := int64(b.Reserved)
	if r.MonthlyAllocation != nil {
		var used int64
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(held),0) FROM history_ark
WHERE account_id=? AND client_id=? AND dispatched_at>=? AND execution_id<>?`,
			b.AccountID, b.ClientID, r.MonthStart.UnixMilli(), b.ExecutionID).Scan(&used)
		if err != nil {
			return err
		}
		if used > int64(*r.MonthlyAllocation)-current {
			return &clienterror.GatewayError{Status: http.StatusTooManyRequests, Code: "ark_allocation_exhausted",
				Message: "Client monthly AFP allocation is exhausted", RetryAt: r.MonthReset}
		}
	}
	for _, limit := range r.Limits {
		var used int64
		err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(held),0) FROM history_ark
WHERE account_id=? AND dispatched_at>=? AND execution_id<>? AND (state!='settled' OR settled_at>=?)`,
			b.AccountID, limit.Since.UnixMilli(), b.ExecutionID, r.ObservedAt.UnixMilli()).Scan(&used)
		if err != nil {
			return err
		}
		if used > int64(limit.Remaining)-current {
			return &clienterror.GatewayError{Status: http.StatusTooManyRequests, Code: "ark_upstream_quota_exhausted",
				Message: "Ark " + limit.Window + " AFP quota is exhausted", RetryAt: limit.Reset}
		}
	}
	return s.commitArkBilling(ctx, tx, b)
}

// FinishArk accepts one terminal observation per reserved execution.
func (s *Store) FinishArk(ctx context.Context, b quotameter.AttemptSnapshot) error {
	if b.State != "settled" && b.State != "pending" && b.State != "released" {
		return errors.New("invalid Ark settlement state")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuery(tx)
	var row sql.Result
	if b.State == "released" {
		row, err = tx.ExecContext(ctx, `DELETE FROM history_ark WHERE execution_id=? AND attempt_key=? AND state='in_flight'`, b.ExecutionID, b.AttemptID)
	} else {
		held := b.Charged
		if b.State == "pending" {
			held = b.Reserved
		}
		row, err = tx.ExecContext(ctx, `UPDATE history_ark SET state=?, held=?, settled_at=? WHERE execution_id=? AND attempt_key=? AND state='in_flight'`,
			b.State, int64(held), b.UpdatedAt.UnixMilli(), b.ExecutionID, b.AttemptID)
	}
	if err != nil {
		return err
	}
	n, err := row.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if b.State == "released" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM history_billing WHERE attempt_id=?`, "ark:"+b.ExecutionID); err != nil {
			return err
		}
		return tx.Commit()
	}
	return s.commitArkBilling(ctx, tx, b)
}

func (s *Store) commitArkBilling(ctx context.Context, tx *sql.Tx, b quotameter.AttemptSnapshot) error {
	b.AttemptID = "ark:" + b.ExecutionID
	if err := tx.QueryRowContext(ctx, `INSERT INTO history_meta VALUES ('billing_sequence', 1)
ON CONFLICT(key) DO UPDATE SET value=value+1 RETURNING value`).Scan(&b.Sequence); err != nil {
		return err
	}
	key := "live:" + b.ExecutionID
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO history_request VALUES (?, ?, ?, ?, ?, 'pending', 0) ON CONFLICT DO NOTHING`,
		key, b.AdmittedAt.UnixMilli(), b.ClientID, providerID(b.Provider), b.Usage.Model); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO history_billing VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(attempt_id) DO UPDATE SET sequence=excluded.sequence, state=excluded.state, snapshot=excluded.snapshot
WHERE excluded.sequence>history_billing.sequence`, b.AttemptID, b.Sequence, key, b.AdmittedAt.UnixMilli(), b.ClientID,
		providerID(b.Provider), b.State, b.Unit, string(raw)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for previous := s.billingSequence.Load(); b.Sequence > previous; previous = s.billingSequence.Load() {
		if s.billingSequence.CompareAndSwap(previous, b.Sequence) {
			break
		}
	}
	return nil
}
