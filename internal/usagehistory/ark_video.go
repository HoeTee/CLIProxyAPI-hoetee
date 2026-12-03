package usagehistory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
)

const arkVideoSchema = `
CREATE TABLE IF NOT EXISTS ark_video_task (
 id TEXT PRIMARY KEY,
 client_id TEXT NOT NULL,
 tenant_id TEXT NOT NULL,
 key_digest TEXT NOT NULL,
 account_id TEXT NOT NULL,
 provider TEXT NOT NULL,
 upstream_id TEXT,
 state TEXT NOT NULL,
 next_poll INTEGER,
 data TEXT NOT NULL,
 UNIQUE(client_id, tenant_id, key_digest),
 UNIQUE(account_id, upstream_id)
);
CREATE INDEX IF NOT EXISTS ark_video_owner ON ark_video_task(client_id, tenant_id, id DESC);
CREATE INDEX IF NOT EXISTS ark_video_poll ON ark_video_task(next_poll) WHERE next_poll IS NOT NULL;
`

func (s *Store) ReserveVideo(ctx context.Context, task arkplan.VideoTask, r arkplan.Reservation) (bool, error) {
	task.Billing = r.Billing
	task.State = "creation_unknown"
	raw, err := json.Marshal(task)
	if err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer rollbackQuery(tx)
	row, err := tx.ExecContext(ctx, `INSERT INTO ark_video_task VALUES (?, ?, ?, ?, ?, ?, NULL, ?, NULL, ?)
ON CONFLICT(client_id, tenant_id, key_digest) DO NOTHING`, task.ID, task.Client, task.Identity.TenantID,
		task.KeyDigest, task.Account, task.Provider, task.State, string(raw))
	if err != nil {
		return false, err
	}
	n, err := row.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if err = reserveArkTx(ctx, tx, r); err != nil {
		return false, err
	}
	at := task.Billing.AdmittedAt.UnixMilli()
	if _, err = tx.ExecContext(ctx, `INSERT INTO history_request VALUES (?, ?, ?, ?, ?, 'pending', 0)`,
		"live:"+task.ID, at, task.Client, providerID(task.Provider), task.Model); err != nil {
		return false, err
	}
	if task.Billing.TraceID != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO history_execution VALUES (?, ?)`, "live:"+task.ID, task.Billing.TraceID); err != nil {
			return false, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO history_identity VALUES (?, ?, ?, ?, ?, ?, 'captured')`,
		"live:"+task.ID, task.Client, at, task.Identity.TenantID, task.Identity.TenantName, task.Identity.UserName); err != nil {
		return false, err
	}
	return true, s.commitArkBilling(ctx, tx, task.Billing)
}

func readVideo(row interface{ Scan(...any) error }) (arkplan.VideoTask, error) {
	var task arkplan.VideoTask
	var raw string
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return task, arkplan.ErrVideoNotFound
		}
		return task, err
	}
	err := json.Unmarshal([]byte(raw), &task)
	return task, err
}

func (s *Store) VideoByKey(ctx context.Context, client, tenant, key string) (arkplan.VideoTask, error) {
	return readVideo(s.readDB().QueryRowContext(ctx,
		"SELECT data FROM ark_video_task WHERE client_id=? AND tenant_id=? AND key_digest=?", client, tenant, key))
}

func (s *Store) VideoByID(ctx context.Context, id string) (arkplan.VideoTask, error) {
	return readVideo(s.readDB().QueryRowContext(ctx, "SELECT data FROM ark_video_task WHERE id=?", id))
}

func (s *Store) ListVideos(ctx context.Context, client, tenant, allowed, before string, limit int) ([]arkplan.VideoTask, error) {
	query := `SELECT data FROM ark_video_task WHERE client_id=? AND tenant_id=? AND state<>'deleted'
AND (?='' OR instr(','||?||',', ','||provider||',')>0) AND (?='' OR id<?) ORDER BY id DESC LIMIT ?`
	return listVideoRows(s.readDB().QueryContext(ctx, query, client, tenant, allowed, allowed, before, before, limit))
}

func listVideoRows(rows *sql.Rows, err error) ([]arkplan.VideoTask, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var tasks []arkplan.VideoTask
	for rows.Next() {
		task, err := readVideo(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (s *Store) VideosToPoll(ctx context.Context, now time.Time, limit int) ([]arkplan.VideoTask, error) {
	// Claim a batch with one write so a broken credential cannot starve later tasks.
	rows, err := s.db.QueryContext(ctx, `UPDATE ark_video_task SET next_poll=? WHERE id IN
(SELECT id FROM ark_video_task WHERE next_poll<=? ORDER BY next_poll, id LIMIT ?) RETURNING data`,
		now.Add(time.Minute).UnixMilli(), now.UnixMilli(), limit)
	return listVideoRows(rows, err)
}

func (s *Store) videoWrite(ctx context.Context, id string) (*sql.Tx, arkplan.VideoTask, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, arkplan.VideoTask{}, err
	}
	task, err := readVideo(tx.QueryRowContext(ctx, "UPDATE ark_video_task SET id=id WHERE id=? RETURNING data", id))
	if err != nil {
		rollbackQuery(tx)
		return nil, task, err
	}
	return tx, task, nil
}

func updateVideo(ctx context.Context, tx *sql.Tx, task arkplan.VideoTask, nextPoll time.Time) error {
	raw, err := json.Marshal(task)
	if err != nil {
		return err
	}
	var next any
	if task.UpstreamID != "" && !task.Settled {
		next = nextPoll.UnixMilli()
	}
	_, err = tx.ExecContext(ctx, `UPDATE ark_video_task SET upstream_id=NULLIF(?, ''), state=?, next_poll=?, data=? WHERE id=?`,
		task.UpstreamID, task.State, next, string(raw), task.ID)
	return err
}

func (s *Store) BindVideo(ctx context.Context, id, upstream string) (arkplan.VideoTask, error) {
	if !arkplan.ValidVideoID(upstream) {
		return arkplan.VideoTask{}, arkplan.ErrVideoConflict
	}
	tx, task, err := s.videoWrite(ctx, id)
	if err != nil {
		return task, err
	}
	defer rollbackQuery(tx)
	if task.UpstreamID == upstream {
		return task, nil
	}
	if task.State != "creation_unknown" || task.UpstreamID != "" {
		return task, arkplan.ErrVideoConflict
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ark_video_task WHERE account_id=? AND upstream_id=?)", task.Account, upstream).Scan(&exists); err != nil {
		return task, err
	}
	if exists {
		return task, arkplan.ErrVideoConflict
	}
	task.UpstreamID, task.State = upstream, "queued"
	if err = updateVideo(ctx, tx, task, time.Now()); err != nil {
		return task, err
	}
	return task, tx.Commit()
}

func (s *Store) RejectVideo(ctx context.Context, id string, status int) error {
	tx, task, err := s.videoWrite(ctx, id)
	if err != nil {
		return err
	}
	defer rollbackQuery(tx)
	if task.State != "creation_unknown" {
		return arkplan.ErrVideoConflict
	}
	task.State, task.Rejection, task.Settled = "rejected", status, true
	task.Billing.Reserved = 0
	task.Billing.State, task.Billing.Reason = "released", "ark_video_create_rejected"
	if err = updateVideo(ctx, tx, task, time.Now()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM history_ark WHERE execution_id=?", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM history_billing WHERE attempt_id=?", "ark:"+id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE history_request SET outcome='rejected', status_code=? WHERE id=?", status, "live:"+id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ObserveVideo(ctx context.Context, id string, result arkplan.VideoResult, now time.Time, verified bool) (arkplan.VideoTask, error) {
	tx, task, err := s.videoWrite(ctx, id)
	if err != nil {
		return task, err
	}
	defer rollbackQuery(tx)
	if task.Settled {
		return task, nil
	}
	if result.ID != task.UpstreamID || !result.ValidStatus() {
		return task, arkplan.ErrVideoConflict
	}
	previous := task.Result
	if previous.Terminal() && previous.Status != result.Status ||
		previous.Status == "running" && result.Status == "queued" ||
		previous.UpdatedAt > result.UpdatedAt {
		return task, nil
	}
	task.State, task.Result = result.Status, result
	if verified && task.Billing.Reason == "ark_plan_unverified" {
		task.Billing.Reason = "ark_video_unobserved"
	}
	tokens, billable := result.BillingTokens()
	charged, priced := arkplan.VideoCharge(task.Billing.Policy.Rates, result.Resolution, tokens)
	if result.Terminal() && result.Status != "succeeded" {
		charged, priced = 0, true
	}
	if !billable || !priced || charged > 0 && task.Billing.Reason == "ark_plan_unverified" {
		if err = updateVideo(ctx, tx, task, now.Add(time.Minute)); err != nil {
			return task, err
		}
		return task, tx.Commit()
	}
	task.Settled = true
	b := &task.Billing
	b.State, b.Reason, b.Reserved, b.Charged, b.UpdatedAt = "settled", "", 0, charged, now
	zero := int64(0)
	b.Usage.Input, b.Usage.Output, b.Usage.Cached = &zero, &tokens, &zero
	b.Usage.Complete, b.Usage.ToolsComplete = true, true
	b.Usage.Tools = map[string]int64{"video_billing_tokens": tokens}
	b.Usage.Speed = result.Resolution
	if task.InputVideo {
		b.Usage.Tools["video_input"] = 1
	}
	if err = updateVideo(ctx, tx, task, now); err != nil {
		return task, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE history_ark SET state='settled', held=?, settled_at=? WHERE execution_id=?`, int64(charged), now.UnixMilli(), task.ID); err != nil {
		return task, err
	}
	key := "live:" + task.ID
	outcome := result.Status
	switch outcome {
	case "expired":
		outcome = "failed"
	case "cancelled":
		outcome = "canceled"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE history_request SET outcome=?, status_code=200 WHERE id=?`, outcome, key); err != nil {
		return task, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO history_tokens VALUES (?, ?, ?, 0, ?, 0)`, key, b.AdmittedAt.UnixMilli(), providerID(task.Provider), tokens); err != nil {
		return task, err
	}
	return task, s.commitArkBilling(ctx, tx, *b)
}

func (s *Store) DeleteVideo(ctx context.Context, id string) (arkplan.VideoTask, error) {
	tx, task, err := s.videoWrite(ctx, id)
	if err != nil {
		return task, err
	}
	defer rollbackQuery(tx)
	if task.State == "deleted" {
		return task, nil
	}
	if !task.Settled || task.Rejection != 0 {
		return task, arkplan.ErrVideoConflict
	}
	task.State, task.Result = "deleted", arkplan.VideoResult{}
	if err = updateVideo(ctx, tx, task, time.Now()); err != nil {
		return task, err
	}
	return task, tx.Commit()
}

func reserveArkTx(ctx context.Context, tx *sql.Tx, r arkplan.Reservation) error {
	b := r.Billing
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
				Message: "Client monthly " + b.Unit + " allocation is exhausted", RetryAt: r.MonthReset}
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
	return nil
}
