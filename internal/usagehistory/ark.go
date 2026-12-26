package usagehistory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// ArkUsageSummary reports settled and pending local usage in an Ark billing unit.
type ArkUsageSummary struct {
	Used    quotameter.Amount `json:"used"`
	Pending quotameter.Amount `json:"pending"`
}

// ArkAccountMonthlyUsage summarizes local Beijing-month usage for one Ark account.
type ArkAccountMonthlyUsage struct {
	MonthStart time.Time                  `json:"month_start"`
	MonthReset time.Time                  `json:"month_reset"`
	Total      ArkUsageSummary            `json:"total"`
	Clients    map[string]ArkUsageSummary `json:"clients"`
}

func arkBeijingLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}

// ArkMonthlyUsage returns the current Beijing-month settled and pending usage for an Ark account.
func (s *Store) ArkMonthlyUsage(ctx context.Context, accountID string, now time.Time) (ArkAccountMonthlyUsage, error) {
	loc := arkBeijingLocation()
	if now.IsZero() {
		now = time.Now()
	}
	local := now.In(loc)
	monthStart := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc)
	monthReset := monthStart.AddDate(0, 1, 0)
	summary := ArkAccountMonthlyUsage{
		MonthStart: monthStart,
		MonthReset: monthReset,
		Clients:    make(map[string]ArkUsageSummary),
	}
	if s == nil || s.db == nil || accountID == "" {
		return summary, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT client_id, state, COALESCE(SUM(held), 0)
		FROM history_ark
		WHERE account_id=? AND dispatched_at>=?
		GROUP BY client_id, state`, accountID, monthStart.UnixMilli())
	if err != nil {
		return summary, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var clientID, state string
		var held int64
		if err := rows.Scan(&clientID, &state, &held); err != nil {
			return summary, err
		}
		if held <= 0 {
			continue
		}
		amount := quotameter.Amount(held)
		entry := summary.Clients[clientID]
		switch state {
		case "settled":
			entry.Used += amount
			summary.Total.Used += amount
		case "in_flight", "pending":
			entry.Pending += amount
			summary.Total.Pending += amount
		default:
			continue
		}
		summary.Clients[clientID] = entry
	}
	return summary, rows.Err()
}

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
	if err = reserveArkTx(ctx, tx, r); err != nil {
		return err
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
	raw, err := json.Marshal(projectBillingSnapshot(b))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO history_request VALUES (?, ?, ?, ?, ?, 'pending', 0) ON CONFLICT DO NOTHING`,
		key, b.AdmittedAt.UnixMilli(), b.ClientID, providerID(b.Provider), b.Usage.Model); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO history_billing (attempt_id, sequence, request_id, at, client_id, provider, state, unit, snapshot, pool_id, charged, reserved)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(attempt_id) DO UPDATE SET
  sequence=excluded.sequence,
  state=excluded.state,
  snapshot=excluded.snapshot,
  pool_id=excluded.pool_id,
  charged=excluded.charged,
  reserved=excluded.reserved
WHERE excluded.sequence>history_billing.sequence`, b.AttemptID, b.Sequence, key, b.AdmittedAt.UnixMilli(), b.ClientID,
		providerID(b.Provider), b.State, b.Unit, string(raw), b.PoolID, b.Charged.String(), b.Reserved.String()); err != nil {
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
