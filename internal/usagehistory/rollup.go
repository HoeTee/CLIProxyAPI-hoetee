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

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
)

const hourMillis = int64(time.Hour / time.Millisecond)

const rollupSchema = `
CREATE TABLE IF NOT EXISTS history_rollup_dirty (
  hour_at INTEGER PRIMARY KEY
);
CREATE TABLE IF NOT EXISTS history_rollup_hour (
  hour_at INTEGER NOT NULL,
  provider TEXT NOT NULL,
  logical_provider TEXT NOT NULL,
  pool_scope TEXT NOT NULL,
  client_id TEXT NOT NULL,
  tenant_id TEXT NOT NULL,
  attribution TEXT NOT NULL,
  identity_conflict INTEGER NOT NULL,
  conflicting_calls INTEGER NOT NULL,
  latest_key TEXT NOT NULL,
  calls INTEGER NOT NULL,
  succeeded INTEGER NOT NULL,
  failed INTEGER NOT NULL,
  rejected INTEGER NOT NULL,
  canceled INTEGER NOT NULL,
  imported INTEGER NOT NULL,
  input_tokens INTEGER,
  output_tokens INTEGER,
  cached_tokens INTEGER,
  observations INTEGER NOT NULL,
  input_reported INTEGER NOT NULL,
  output_reported INTEGER NOT NULL,
  cached_reported INTEGER NOT NULL,
  requests_without_obs INTEGER NOT NULL,
  input_token_requests INTEGER NOT NULL,
  output_token_requests INTEGER NOT NULL,
  PRIMARY KEY (hour_at, provider, logical_provider, pool_scope, client_id, tenant_id, attribution)
);
CREATE INDEX IF NOT EXISTS history_rollup_hour_lookup
  ON history_rollup_hour(hour_at, tenant_id, provider, pool_scope);

CREATE TABLE IF NOT EXISTS history_rollup_billing_hour (
  hour_at INTEGER NOT NULL,
  billing_provider TEXT NOT NULL,
  billing_client_id TEXT NOT NULL,
  pool_id TEXT NOT NULL,
  unit TEXT NOT NULL,
  req_provider TEXT NOT NULL,
  req_logical_provider TEXT NOT NULL,
  req_pool_scope TEXT NOT NULL,
  req_client_id TEXT NOT NULL,
  tenant_id TEXT NOT NULL,
  attribution TEXT NOT NULL,
  charged_scaled INTEGER NOT NULL,
  reserved_scaled INTEGER NOT NULL,
  pending_count INTEGER NOT NULL,
  recorded_charge_count INTEGER NOT NULL,
  charged_calls INTEGER NOT NULL,
  PRIMARY KEY (hour_at, billing_provider, billing_client_id, pool_id, unit, req_provider, req_logical_provider, req_pool_scope, req_client_id, tenant_id, attribution)
);
CREATE INDEX IF NOT EXISTS history_rollup_billing_hour_lookup
  ON history_rollup_billing_hour(hour_at, tenant_id, billing_provider, pool_id);

CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_req_ins AFTER INSERT ON history_request
BEGIN
  INSERT INTO history_rollup_dirty (hour_at) VALUES ((NEW.at / 3600000) * 3600000) ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_req_upd AFTER UPDATE ON history_request
BEGIN
  INSERT INTO history_rollup_dirty (hour_at) VALUES ((OLD.at / 3600000) * 3600000) ON CONFLICT(hour_at) DO NOTHING;
  INSERT INTO history_rollup_dirty (hour_at) VALUES ((NEW.at / 3600000) * 3600000) ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_req_del AFTER DELETE ON history_request
BEGIN
  INSERT INTO history_rollup_dirty (hour_at) VALUES ((OLD.at / 3600000) * 3600000) ON CONFLICT(hour_at) DO NOTHING;
END;

CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_tok_ins AFTER INSERT ON history_tokens
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = NEW.request_id), (NEW.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_tok_upd AFTER UPDATE ON history_tokens
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = OLD.request_id), (OLD.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = NEW.request_id), (NEW.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_tok_del AFTER DELETE ON history_tokens
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = OLD.request_id), (OLD.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;

CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_id_ins AFTER INSERT ON history_identity
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = NEW.request_id), (NEW.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_id_upd AFTER UPDATE ON history_identity
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = OLD.request_id), (OLD.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = NEW.request_id), (NEW.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_id_del AFTER DELETE ON history_identity
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = OLD.request_id), (OLD.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;

CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_bill_ins AFTER INSERT ON history_billing
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = NEW.request_id), (NEW.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_bill_upd AFTER UPDATE ON history_billing
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = OLD.request_id), (OLD.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = NEW.request_id), (NEW.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;
CREATE TRIGGER IF NOT EXISTS history_rollup_dirty_bill_del AFTER DELETE ON history_billing
BEGIN
  INSERT INTO history_rollup_dirty (hour_at)
  VALUES (COALESCE((SELECT (at / 3600000) * 3600000 FROM history_request WHERE id = OLD.request_id), (OLD.at / 3600000) * 3600000))
  ON CONFLICT(hour_at) DO NOTHING;
END;
`

func initRollup(db *sql.DB) error {
	if _, err := db.Exec(rollupSchema); err != nil {
		return fmt.Errorf("initialize usage history rollup: %w", err)
	}
	var seeded int
	err := db.QueryRow(`SELECT value FROM history_meta WHERE key = 'rollup_v1'`).Scan(&seeded)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read rollup_v1 marker: %w", err)
	}
	if seeded == 0 {
		tx, err := db.BeginTx(context.Background(), nil)
		if err != nil {
			return fmt.Errorf("begin rollup seed tx: %w", err)
		}
		defer rollbackQuery(tx)
		if _, err := tx.Exec(`INSERT OR IGNORE INTO history_rollup_dirty (hour_at)
SELECT DISTINCT (at / 3600000) * 3600000 FROM history_request`); err != nil {
			return fmt.Errorf("seed dirty rollup hours: %w", err)
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO history_meta (key, value) VALUES ('rollup_v1', 1)`); err != nil {
			return fmt.Errorf("persist rollup_v1 marker: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit rollup seed tx: %w", err)
		}
	}
	return nil
}

func floorHourMillis(ms int64) int64 {
	if ms >= 0 {
		return (ms / hourMillis) * hourMillis
	}
	return ((ms - hourMillis + 1) / hourMillis) * hourMillis
}

func ceilHourMillis(ms int64) int64 {
	f := floorHourMillis(ms)
	if f == ms {
		return f
	}
	return f + hourMillis
}

// rollupWindow splits [f.From, f.To) into an optional pre-aggregated complete-hour
// range [midStart, midEnd) and at most two partial-hour edge slices.
type rollupWindow struct {
	eligible bool
	midStart int64
	midEnd   int64
	leading  *Filter
	trailing *Filter
}

func planRollupWindow(f Filter, now time.Time) rollupWindow {
	if f.Model != "" || f.Outcome != "" || f.RequestID != "" || f.BillingStatus != "" || f.Unit != "" {
		return rollupWindow{}
	}
	if f.BoardProviders != nil && len(f.BoardProviders) == 0 {
		return rollupWindow{}
	}
	fromMs := f.From.UnixMilli()
	toMs := f.To.UnixMilli()
	if fromMs >= toMs {
		return rollupWindow{}
	}
	midStart := ceilHourMillis(fromMs)
	midEnd := floorHourMillis(toMs)
	nowHour := floorHourMillis(now.UnixMilli())
	if midEnd > nowHour {
		midEnd = nowHour
	}
	if midStart >= midEnd {
		return rollupWindow{}
	}
	w := rollupWindow{eligible: true, midStart: midStart, midEnd: midEnd}
	if fromMs < midStart {
		lead := f
		lead.From = time.UnixMilli(fromMs).UTC()
		lead.To = time.UnixMilli(midStart).UTC()
		w.leading = &lead
	}
	if midEnd < toMs {
		trail := f
		trail.From = time.UnixMilli(midEnd).UTC()
		trail.To = time.UnixMilli(toMs).UTC()
		w.trailing = &trail
	}
	return w
}

// refreshDirtyRollupHours incrementally updates any dirty complete hours in [fromHour, toHour).
func (s *Store) refreshDirtyRollupHours(ctx context.Context, fromHour, toHour int64) error {
	var hasDirty bool
	if err := s.withReadDB(func(db *sql.DB) error {
		return db.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM history_rollup_dirty WHERE hour_at >= ? AND hour_at < ?)`,
			fromHour, toHour).Scan(&hasDirty)
	}); err != nil {
		return err
	}
	if !hasDirty {
		return nil
	}

	s.rollupMu.Lock()
	defer s.rollupMu.Unlock()

	hours := []int64{}
	err := eachRow(ctx, s.db, `SELECT hour_at FROM history_rollup_dirty WHERE hour_at >= ? AND hour_at < ? ORDER BY hour_at`,
		[]any{fromHour, toHour}, func(rows *sql.Rows) error {
			var h int64
			if err := rows.Scan(&h); err != nil {
				return err
			}
			hours = append(hours, h)
			return nil
		})
	if err != nil {
		return err
	}
	for i := 0; i < len(hours); {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Batch contiguous dirty hours up to 24 hours per transaction to avoid per-hour commit overhead.
		start := hours[i]
		end := start + hourMillis
		j := i + 1
		for j < len(hours) && j-i < 24 && hours[j] == end {
			end += hourMillis
			j++
		}
		if err := s.refreshRollupSpan(ctx, start, end); err != nil {
			return err
		}
		i = j
	}
	return nil
}

func (s *Store) refreshRollupSpan(ctx context.Context, startHour, endHour int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollbackQuery(tx)

	if _, err := tx.ExecContext(ctx, `DELETE FROM history_rollup_hour WHERE hour_at >= ? AND hour_at < ?`, startHour, endHour); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM history_rollup_billing_hour WHERE hour_at >= ? AND hour_at < ?`, startHour, endHour); err != nil {
		return err
	}

	const insertSpanQuery = `WITH req_pools AS (
  SELECT b.request_id,
    CASE
      WHEN COUNT(DISTINCT CASE WHEN b.pool_id != '' THEN b.pool_id END) = 0 THEN ''
      WHEN COUNT(DISTINCT CASE WHEN b.pool_id != '' THEN b.pool_id END) = 1 THEN MAX(CASE WHEN b.pool_id != '' THEN b.pool_id END)
      ELSE '*'
    END AS pool_scope
  FROM history_billing b
  WHERE b.request_id IN (SELECT id FROM history_request WHERE at >= ? AND at < ?)
  GROUP BY b.request_id
),
matched AS (
  SELECT r.id, r.at, (r.at / 3600000) * 3600000 AS hour_at, r.client_id, r.provider, r.outcome,
    CASE WHEN i.client_id = r.client_id AND i.attribution = 'captured' THEN i.tenant_id ELSE '' END AS tenant_id,
    CASE WHEN i.client_id = r.client_id AND i.attribution = 'captured' THEN 'captured' ELSE 'unknown' END AS attribution,
    CASE WHEN i.attribution = 'conflict' OR i.client_id != r.client_id THEN 1 ELSE 0 END AS identity_conflict,
    COALESCE(p.pool_scope, '') AS pool_scope
  FROM history_request r
  LEFT JOIN history_identity i ON i.request_id = r.id
  LEFT JOIN req_pools p ON p.request_id = r.id
  WHERE r.at >= ? AND r.at < ?
),
facts AS (
  SELECT id, at, hour_at, client_id, provider, provider AS logical_provider, pool_scope,
         outcome, 1 AS primary_row,
         NULL AS input_tokens, NULL AS output_tokens, NULL AS cached_tokens,
         tenant_id, attribution, identity_conflict
  FROM matched
  UNION ALL
  SELECT r.id, r.at, r.hour_at, r.client_id, COALESCE(NULLIF(t.provider, ''), r.provider) AS provider, r.provider AS logical_provider, r.pool_scope,
         r.outcome, 0 AS primary_row,
         t.input_tokens, t.output_tokens, t.cached_tokens,
         r.tenant_id, r.attribution, r.identity_conflict
  FROM matched r
  JOIN history_tokens t ON t.request_id = r.id
)
INSERT INTO history_rollup_hour (
  hour_at, provider, logical_provider, pool_scope, client_id, tenant_id, attribution,
  identity_conflict, conflicting_calls, latest_key,
  calls, succeeded, failed, rejected, canceled, imported,
  input_tokens, output_tokens, cached_tokens,
  observations, input_reported, output_reported, cached_reported,
  requests_without_obs, input_token_requests, output_token_requests
)
SELECT hour_at, provider, logical_provider, pool_scope, client_id, tenant_id, attribution,
  MAX(identity_conflict),
  COUNT(*) FILTER (WHERE primary_row = 1 AND outcome != 'imported' AND identity_conflict = 1),
  MAX(printf('%020lld', at) || id),
  COUNT(*) FILTER (WHERE primary_row = 1 AND outcome != 'imported'),
  COUNT(*) FILTER (WHERE primary_row = 1 AND outcome = 'succeeded'),
  COUNT(*) FILTER (WHERE primary_row = 1 AND outcome = 'failed'),
  COUNT(*) FILTER (WHERE primary_row = 1 AND outcome = 'rejected'),
  COUNT(*) FILTER (WHERE primary_row = 1 AND outcome = 'canceled'),
  COUNT(*) FILTER (WHERE primary_row = 1 AND outcome = 'imported'),
  SUM(input_tokens), SUM(output_tokens), SUM(cached_tokens),
  COUNT(*) FILTER (WHERE primary_row = 0),
  COUNT(input_tokens) FILTER (WHERE primary_row = 0),
  COUNT(output_tokens) FILTER (WHERE primary_row = 0),
  COUNT(cached_tokens) FILTER (WHERE primary_row = 0),
  COUNT(DISTINCT id) FILTER (WHERE primary_row = 1) - COUNT(DISTINCT id) FILTER (WHERE primary_row = 0 AND logical_provider = provider),
  COUNT(DISTINCT id) FILTER (WHERE input_tokens IS NOT NULL),
  COUNT(DISTINCT id) FILTER (WHERE output_tokens IS NOT NULL)
FROM facts
GROUP BY hour_at, provider, logical_provider, pool_scope, client_id, tenant_id, attribution`
	if _, err := tx.ExecContext(ctx, insertSpanQuery, startHour, endHour, startHour, endHour); err != nil {
		return fmt.Errorf("refresh rollup span [%d,%d): %w", startHour, endHour, err)
	}

	type billingRollupKey struct {
		hourAt             int64
		billingProvider    string
		billingClientID    string
		poolID             string
		unit               string
		reqProvider        string
		reqLogicalProvider string
		reqPoolScope       string
		reqClientID        string
		tenantID           string
		attribution        string
	}
	type billingRollupAgg struct {
		charged             quotameter.Amount
		reserved            quotameter.Amount
		pendingCount        int64
		recordedChargeCount int64
		chargedCalls        int64
		seenRequests        map[string]struct{}
	}
	billingAggs := map[billingRollupKey]*billingRollupAgg{}
	const billingSpanQuery = `WITH req_pools AS (
  SELECT b.request_id,
    CASE
      WHEN COUNT(DISTINCT CASE WHEN b.pool_id != '' THEN b.pool_id END) = 0 THEN ''
      WHEN COUNT(DISTINCT CASE WHEN b.pool_id != '' THEN b.pool_id END) = 1 THEN MAX(CASE WHEN b.pool_id != '' THEN b.pool_id END)
      ELSE '*'
    END AS pool_scope
  FROM history_billing b
  WHERE b.request_id IN (SELECT id FROM history_request WHERE at >= ? AND at < ?)
  GROUP BY b.request_id
)
SELECT (r.at / 3600000) * 3600000, b.request_id, b.provider, b.client_id, b.pool_id, b.unit, b.state, b.charged, b.reserved,
       r.provider, COALESCE(p.pool_scope, ''), r.client_id,
       CASE WHEN i.client_id = r.client_id AND i.attribution = 'captured' THEN i.tenant_id ELSE '' END,
       CASE WHEN i.client_id = r.client_id AND i.attribution = 'captured' THEN 'captured' ELSE 'unknown' END,
       CASE WHEN r.outcome != 'imported' THEN 1 ELSE 0 END
FROM history_request r
JOIN history_billing b ON b.request_id = r.id
LEFT JOIN history_identity i ON i.request_id = r.id
LEFT JOIN req_pools p ON p.request_id = r.id
WHERE r.at >= ? AND r.at < ?`
	if err := eachRow(ctx, tx, billingSpanQuery, []any{startHour, endHour, startHour, endHour}, func(rows *sql.Rows) error {
		var hourAt int64
		var requestID, bProvider, bClientID, poolID, unit, state, chargedText, reservedText string
		var rProvider, rPoolScope, rClientID, tenantID, attribution string
		var primaryCall int
		if err := rows.Scan(&hourAt, &requestID, &bProvider, &bClientID, &poolID, &unit, &state, &chargedText, &reservedText,
			&rProvider, &rPoolScope, &rClientID, &tenantID, &attribution, &primaryCall); err != nil {
			return err
		}
		charged, err := quotameter.ParseAmount(chargedText)
		if err != nil {
			return fmt.Errorf("parse rollup billing charged: %w", err)
		}
		reserved, err := quotameter.ParseAmount(reservedText)
		if err != nil {
			return fmt.Errorf("parse rollup billing reserved: %w", err)
		}
		k := billingRollupKey{
			hourAt:             hourAt,
			billingProvider:    providerID(bProvider),
			billingClientID:    bClientID,
			poolID:             poolID,
			unit:               unit,
			reqProvider:        rProvider,
			reqLogicalProvider: rProvider,
			reqPoolScope:       rPoolScope,
			reqClientID:        rClientID,
			tenantID:           tenantID,
			attribution:        attribution,
		}
		agg := billingAggs[k]
		if agg == nil {
			agg = &billingRollupAgg{seenRequests: make(map[string]struct{})}
			billingAggs[k] = agg
		}
		if agg.charged, err = quotameter.Add(agg.charged, charged); err != nil {
			return err
		}
		if agg.reserved, err = quotameter.Add(agg.reserved, reserved); err != nil {
			return err
		}
		if state == "pending" {
			agg.pendingCount++
		}
		if hasRecordedCharge(state, charged) {
			agg.recordedChargeCount++
			if primaryCall == 1 {
				if _, seen := agg.seenRequests[requestID]; !seen {
					agg.seenRequests[requestID] = struct{}{}
					agg.chargedCalls++
				}
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("scan rollup billing span [%d,%d): %w", startHour, endHour, err)
	}

	if len(billingAggs) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO history_rollup_billing_hour (
  hour_at, billing_provider, billing_client_id, pool_id, unit,
  req_provider, req_logical_provider, req_pool_scope, req_client_id, tenant_id, attribution,
  charged_scaled, reserved_scaled, pending_count, recorded_charge_count, charged_calls
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		for k, agg := range billingAggs {
			if _, err := stmt.ExecContext(ctx, k.hourAt, k.billingProvider, k.billingClientID, k.poolID, k.unit,
				k.reqProvider, k.reqLogicalProvider, k.reqPoolScope, k.reqClientID, k.tenantID, k.attribution,
				int64(agg.charged), int64(agg.reserved), agg.pendingCount, agg.recordedChargeCount, agg.chargedCalls); err != nil {
				_ = stmt.Close()
				return fmt.Errorf("insert rollup billing span [%d,%d): %w", startHour, endHour, err)
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM history_rollup_dirty WHERE hour_at >= ? AND hour_at < ?`, startHour, endHour); err != nil {
		return err
	}
	return tx.Commit()
}

// canUseRollupTx verifies inside the read snapshot that the rollup range is completely
// clean and contains no multi-pool or cross-provider-token edge cases that need raw resolution.
func canUseRollupTx(ctx context.Context, tx *sql.Tx, midStart, midEnd int64) (bool, error) {
	var ineligible bool
	err := tx.QueryRowContext(ctx, `SELECT
  EXISTS(SELECT 1 FROM history_rollup_dirty WHERE hour_at >= ? AND hour_at < ?)
  OR EXISTS(SELECT 1 FROM history_rollup_hour WHERE hour_at >= ? AND hour_at < ? AND (pool_scope = '*' OR provider != logical_provider))`,
		midStart, midEnd, midStart, midEnd).Scan(&ineligible)
	if err != nil {
		return false, err
	}
	return !ineligible, nil
}

func rollupClientVisibilityPredicate(column string, configuredClients []string) (string, []any) {
	if len(configuredClients) == 0 {
		return fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM history_removed_client removed WHERE removed.client_id = %s)`, column), nil
	}
	clients, _ := json.Marshal(configuredClients)
	return fmt.Sprintf(`(NOT EXISTS (SELECT 1 FROM history_removed_client removed WHERE removed.client_id = %s) OR %s IN (SELECT value FROM json_each(?)))`, column, column), []any{string(clients)}
}

func rollupFactWhere(f Filter, midStart, midEnd int64, includeTenantAndAttr bool) (string, []any) {
	conds := []string{"h.hour_at >= ?", "h.hour_at < ?"}
	args := []any{midStart, midEnd}
	visCond, visArgs := rollupClientVisibilityPredicate("h.client_id", f.ConfiguredClients)
	conds = append(conds, visCond)
	args = append(args, visArgs...)
	if f.Client != "" {
		conds = append(conds, "h.client_id = ?")
		args = append(args, f.Client)
	}
	if includeTenantAndAttr {
		if f.Tenant != "" {
			conds = append(conds, "h.attribution = 'captured' AND h.tenant_id = ?")
			args = append(args, f.Tenant)
		}
		if f.Attribution != "" {
			conds = append(conds, "h.attribution = ?")
			args = append(args, f.Attribution)
		}
	}
	if f.PoolID != "" {
		conds = append(conds, "h.pool_scope = ?")
		args = append(args, f.PoolID)
	}
	if f.BoardProviders != nil {
		clauses := make([]string, 0, len(f.BoardProviders))
		for _, scope := range f.BoardProviders {
			id := providerID(scope.Provider)
			if scope.PoolID == "" {
				clauses = append(clauses, `(h.provider = ? AND h.logical_provider = ? AND h.pool_scope = '')`)
				args = append(args, id, id)
			} else {
				clauses = append(clauses, `(h.provider IN (?, ?) AND h.pool_scope = ?)`)
				args = append(args, id, providerID(scope.Protocol), scope.PoolID)
			}
		}
		conds = append(conds, boardScopeDisjunction(clauses))
	} else if f.Provider != "" && f.PoolID == "" {
		conds = append(conds, "h.provider = ?")
		args = append(args, providerID(f.Provider))
	}
	return strings.Join(conds, " AND "), args
}

func rollupBillingWhere(f Filter, midStart, midEnd int64) (string, []any) {
	conds := []string{"b.hour_at >= ?", "b.hour_at < ?"}
	args := []any{midStart, midEnd}
	visCond, visArgs := rollupClientVisibilityPredicate("b.req_client_id", f.ConfiguredClients)
	conds = append(conds, visCond)
	args = append(args, visArgs...)
	if f.Client != "" {
		conds = append(conds, "b.req_client_id = ?")
		args = append(args, f.Client)
	}
	if f.Tenant != "" {
		conds = append(conds, "b.attribution = 'captured' AND b.tenant_id = ?")
		args = append(args, f.Tenant)
	}
	if f.Attribution != "" {
		conds = append(conds, "b.attribution = ?")
		args = append(args, f.Attribution)
	}
	if f.PoolID != "" {
		conds = append(conds, "b.req_pool_scope = ? AND b.pool_id = ?")
		args = append(args, f.PoolID, f.PoolID)
	}
	if f.BoardProviders != nil {
		reqClauses := make([]string, 0, len(f.BoardProviders))
		billClauses := make([]string, 0, len(f.BoardProviders))
		var reqArgs, billArgs []any
		for _, scope := range f.BoardProviders {
			id := providerID(scope.Provider)
			if scope.PoolID == "" {
				reqClauses = append(reqClauses, `(b.req_provider = ? AND b.req_logical_provider = ? AND b.req_pool_scope = '')`)
				reqArgs = append(reqArgs, id, id)
				billClauses = append(billClauses, `(b.billing_provider = ? AND b.pool_id = '')`)
				billArgs = append(billArgs, id)
			} else {
				reqClauses = append(reqClauses, `(b.req_provider IN (?, ?) AND b.req_pool_scope = ?)`)
				reqArgs = append(reqArgs, id, providerID(scope.Protocol), scope.PoolID)
				billClauses = append(billClauses, `b.pool_id = ?`)
				billArgs = append(billArgs, scope.PoolID)
			}
		}
		conds = append(conds, boardScopeDisjunction(reqClauses))
		args = append(args, reqArgs...)
		conds = append(conds, boardScopeDisjunction(billClauses))
		args = append(args, billArgs...)
	} else if f.Provider != "" && f.PoolID == "" {
		id := providerID(f.Provider)
		conds = append(conds, "b.req_provider = ? AND b.billing_provider = ?")
		args = append(args, id, id)
	}
	return strings.Join(conds, " AND "), args
}

func (s *Store) prepareRollup(ctx context.Context, f Filter) rollupWindow {
	w := planRollupWindow(f, time.Now())
	if !w.eligible {
		return rollupWindow{}
	}
	if err := s.refreshDirtyRollupHours(ctx, w.midStart, w.midEnd); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			// Let the subsequent read transaction report the context error cleanly.
			return rollupWindow{}
		}
		log.WithError(err).Warn("usage history: rollup refresh failed; falling back to indexed raw query")
		return rollupWindow{}
	}
	return w
}

type summaryAccumulator struct {
	clients       map[clientKey]*Totals
	tenantClients map[tenantClientKey]*TenantClientTotals
	latest        map[tenantClientKey]string
	timeline      map[string]*TimeTotals
	billing       map[billingTotalKey]BillingTotal
	totals        Totals
	tokenCoverage TokenCoverage
	identityCov   IdentityCoverage
}

type clientKey struct{ provider, id string }
type billingTotalKey struct{ provider, client, unit string }

func newSummaryAccumulator() *summaryAccumulator {
	return &summaryAccumulator{
		clients:       make(map[clientKey]*Totals),
		tenantClients: make(map[tenantClientKey]*TenantClientTotals),
		latest:        make(map[tenantClientKey]string),
		timeline:      make(map[string]*TimeTotals),
		billing:       make(map[billingTotalKey]BillingTotal),
	}
}

func (a *summaryAccumulator) addClientGroup(provider, clientID string, tenantID *string, attribution string, conflict bool, latestKey string, counts Totals, cov TokenCoverage) {
	ck := clientKey{provider, clientID}
	if a.clients[ck] == nil {
		a.clients[ck] = &Totals{}
	}
	a.clients[ck].add(counts)
	a.totals.add(counts)
	tenant := ""
	if tenantID != nil {
		tenant = *tenantID
	}
	tk := tenantClientKey{provider, clientID, tenant, attribution}
	if a.tenantClients[tk] == nil {
		a.tenantClients[tk] = &TenantClientTotals{
			Provider:       provider,
			ClientID:       clientID,
			IdentityFields: IdentityFields{TenantID: tenantID, Attribution: attribution, IdentityConflict: conflict},
		}
	}
	a.tenantClients[tk].Totals.add(counts)
	a.tenantClients[tk].TokenCoverage.add(cov)
	a.tenantClients[tk].IdentityConflict = a.tenantClients[tk].IdentityConflict || conflict
	a.tokenCoverage.add(cov)
	if latestKey > a.latest[tk] {
		a.latest[tk] = latestKey
	}
}

func (a *summaryAccumulator) addTimeline(bucketAt string, counts Totals) {
	if a.timeline[bucketAt] == nil {
		a.timeline[bucketAt] = &TimeTotals{At: bucketAt}
	}
	a.timeline[bucketAt].Totals.add(counts)
}

func (a *summaryAccumulator) addBilling(bProvider, bClientID, unit string, charged, reserved quotameter.Amount, pending int64, recordCharge bool, group tenantClientKey, bucketAt string) error {
	k := billingTotalKey{providerID(bProvider), bClientID, unit}
	t := a.billing[k]
	t.Provider, t.ClientID, t.Unit = k.provider, k.client, k.unit
	var err error
	if t.Charged, err = quotameter.Add(t.Charged, charged); err != nil {
		return err
	}
	if t.Reserved, err = quotameter.Add(t.Reserved, reserved); err != nil {
		return err
	}
	t.Pending += pending
	a.billing[k] = t
	if !recordCharge {
		return nil
	}
	user, timeGroup := a.tenantClients[group], a.timeline[bucketAt]
	if user == nil || timeGroup == nil {
		return errors.New("billing attempt has no matching usage summary group")
	}
	if err := user.ChargedByUnit.add(unit, charged); err != nil {
		return err
	}
	return timeGroup.ChargedByUnit.add(unit, charged)
}

func (s *Store) accumulateRollupSummary(ctx context.Context, tx *sql.Tx, f Filter, midStart, midEnd int64, format string, acc *summaryAccumulator) error {
	where, args := rollupFactWhere(f, midStart, midEnd, true)
	clientsQuery := `SELECT h.provider, h.client_id,
  CASE WHEN h.attribution = 'captured' THEN h.tenant_id ELSE NULL END,
  h.attribution, MAX(h.identity_conflict), MAX(h.latest_key),
  SUM(h.calls), SUM(h.succeeded), SUM(h.failed), SUM(h.rejected), SUM(h.canceled), SUM(h.imported),
  SUM(h.input_tokens), SUM(h.output_tokens), SUM(h.cached_tokens),
  SUM(h.observations), SUM(h.input_reported), SUM(h.output_reported), SUM(h.cached_reported), SUM(h.requests_without_obs)
FROM history_rollup_hour h
WHERE ` + where + `
GROUP BY h.provider, h.client_id, h.tenant_id, h.attribution`
	if err := eachRow(ctx, tx, clientsQuery, args, func(rows *sql.Rows) error {
		var provider, clientID, attribution, latestKey string
		var tenantID *string
		var conflict bool
		var counts Totals
		var cov TokenCoverage
		scan := []any{&provider, &clientID, &tenantID, &attribution, &conflict, &latestKey}
		scan = append(scan, counts.columns()...)
		scan = append(scan, cov.columns()...)
		if err := rows.Scan(scan...); err != nil {
			return err
		}
		acc.addClientGroup(provider, clientID, tenantID, attribution, conflict, latestKey, counts, cov)
		return nil
	}); err != nil {
		return err
	}

	timelineQuery := `SELECT strftime(?, h.hour_at / 1000, 'unixepoch', '+8 hours') AS bucket_at,
  SUM(h.calls), SUM(h.succeeded), SUM(h.failed), SUM(h.rejected), SUM(h.canceled), SUM(h.imported),
  SUM(h.input_tokens), SUM(h.output_tokens), SUM(h.cached_tokens)
FROM history_rollup_hour h
WHERE ` + where + `
GROUP BY bucket_at`
	timelineArgs := append([]any{format}, args...)
	if err := eachRow(ctx, tx, timelineQuery, timelineArgs, func(rows *sql.Rows) error {
		var at string
		var counts Totals
		if err := rows.Scan(append([]any{&at}, counts.columns()...)...); err != nil {
			return err
		}
		acc.addTimeline(at, counts)
		return nil
	}); err != nil {
		return err
	}

	bWhere, bArgs := rollupBillingWhere(f, midStart, midEnd)
	billingQuery := `SELECT b.billing_provider, b.billing_client_id, b.unit,
  b.charged_scaled, b.reserved_scaled, b.pending_count, b.recorded_charge_count,
  b.req_provider, b.req_client_id, b.tenant_id, b.attribution,
  strftime(?, b.hour_at / 1000, 'unixepoch', '+8 hours')
FROM history_rollup_billing_hour b
WHERE ` + bWhere
	billingArgs := append([]any{format}, bArgs...)
	if err := eachRow(ctx, tx, billingQuery, billingArgs, func(rows *sql.Rows) error {
		var bProvider, bClientID, unit, bucketAt string
		var chargedScaled, reservedScaled, pendingCount, recordedCount int64
		var group tenantClientKey
		if err := rows.Scan(&bProvider, &bClientID, &unit, &chargedScaled, &reservedScaled, &pendingCount, &recordedCount,
			&group.provider, &group.id, &group.tenant, &group.attribution, &bucketAt); err != nil {
			return err
		}
		return acc.addBilling(bProvider, bClientID, unit, quotameter.Amount(chargedScaled), quotameter.Amount(reservedScaled),
			pendingCount, recordedCount > 0, group, bucketAt)
	}); err != nil {
		return err
	}

	// IdentityCoverage ignores Tenant/Attribution filters while preserving provider/client/board/pool scope.
	covWhere, covArgs := rollupFactWhere(f, midStart, midEnd, false)
	var capturedCalls, unknownCalls, conflictingCalls int64
	var unknownUsage bool
	if err := tx.QueryRowContext(ctx, `SELECT
  COALESCE(SUM(CASE WHEN h.attribution = 'captured' THEN h.calls ELSE 0 END), 0),
  COALESCE(SUM(CASE WHEN h.attribution = 'unknown' THEN h.calls ELSE 0 END), 0),
  COALESCE(SUM(h.conflicting_calls), 0),
  COUNT(*) FILTER (WHERE h.attribution = 'unknown') > 0
FROM history_rollup_hour h
WHERE `+covWhere, covArgs...).Scan(&capturedCalls, &unknownCalls, &conflictingCalls, &unknownUsage); err != nil {
		return err
	}
	acc.identityCov.CapturedCalls += capturedCalls
	acc.identityCov.UnknownCalls += unknownCalls
	acc.identityCov.ConflictingCalls += conflictingCalls
	acc.identityCov.UnknownUsage = acc.identityCov.UnknownUsage || unknownUsage
	return nil
}

func (s *Store) accumulateRawSummarySlice(ctx context.Context, tx *sql.Tx, f Filter, format string, acc *summaryAccumulator) error {
	query, args := f.facts()
	const clientsQuery = `SELECT provider, client_id,
tenant_id,attribution,MAX(identity_conflict),MAX(printf('%020lld',at)||id), ` + sumColumns + `, ` + tokenCoverageColumns + `
FROM filtered GROUP BY provider, client_id, tenant_id, attribution`
	if err := eachRow(ctx, tx, query+clientsQuery, args, func(rows *sql.Rows) error {
		var provider, clientID, attribution, latestKey string
		var tenantID *string
		var conflict bool
		var counts Totals
		var cov TokenCoverage
		scan := []any{&provider, &clientID, &tenantID, &attribution, &conflict, &latestKey}
		scan = append(scan, counts.columns()...)
		scan = append(scan, cov.columns()...)
		if err := rows.Scan(scan...); err != nil {
			return err
		}
		acc.addClientGroup(provider, clientID, tenantID, attribution, conflict, latestKey, counts, cov)
		return nil
	}); err != nil {
		return err
	}

	const timelineQuery = `SELECT strftime(?, at / 1000, 'unixepoch', '+8 hours') AS bucket_at, ` + sumColumns + ` FROM filtered GROUP BY bucket_at`
	if err := eachRow(ctx, tx, query+timelineQuery, append(slices.Clone(args), format), func(rows *sql.Rows) error {
		var at string
		var counts Totals
		if err := rows.Scan(append([]any{&at}, counts.columns()...)...); err != nil {
			return err
		}
		acc.addTimeline(at, counts)
		return nil
	}); err != nil {
		return err
	}

	billingQuery := query + `, billed_requests AS (
 SELECT id, at, client_id, COALESCE(tenant_id, '') AS tenant_id, attribution,
 COALESCE(MAX(provider) FILTER (WHERE primary_row = 1), MIN(provider)) AS provider
 FROM filtered GROUP BY id, at, client_id, tenant_id, attribution
)
SELECT b.provider, b.client_id, b.unit, b.state, b.charged, b.reserved,
 r.provider, r.client_id, r.tenant_id, r.attribution,
 strftime(?, r.at / 1000, 'unixepoch', '+8 hours')
FROM history_billing b JOIN billed_requests r ON r.id = b.request_id`
	where, values := billingFilter(f)
	billingArgs := append(slices.Clone(args), format)
	billingArgs = append(billingArgs, values...)
	if err := eachRow(ctx, tx, billingQuery+" WHERE "+where, billingArgs, func(rows *sql.Rows) error {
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
		var pending int64
		if state == "pending" {
			pending = 1
		}
		return acc.addBilling(provider, clientID, unit, charged, reserved, pending, hasRecordedCharge(state, charged), group, bucket)
	}); err != nil {
		return err
	}

	cov, err := s.identityCoverage(ctx, tx, f)
	if err != nil {
		return err
	}
	acc.identityCov.CapturedCalls += cov.CapturedCalls
	acc.identityCov.UnknownCalls += cov.UnknownCalls
	acc.identityCov.ConflictingCalls += cov.ConflictingCalls
	acc.identityCov.UnknownUsage = acc.identityCov.UnknownUsage || cov.UnknownUsage
	return nil
}

func (s *Store) finalizeSummaryAccumulator(ctx context.Context, tx *sql.Tx, acc *summaryAccumulator, result *Summary) error {
	result.Totals = acc.totals
	result.TokenCoverage = acc.tokenCoverage
	for client, totals := range acc.clients {
		result.Clients = append(result.Clients, ClientTotals{Provider: client.provider, ClientID: client.id, Totals: *totals})
	}
	slices.SortFunc(result.Clients, func(a, b ClientTotals) int {
		if byProvider := strings.Compare(a.Provider, b.Provider); byProvider != 0 {
			return byProvider
		}
		return strings.Compare(a.ClientID, b.ClientID)
	})
	for _, totals := range acc.timeline {
		result.Timeline = append(result.Timeline, *totals)
	}
	slices.SortFunc(result.Timeline, func(a, b TimeTotals) int { return strings.Compare(a.At, b.At) })
	result.Billing = make([]BillingTotal, 0, len(acc.billing))
	for _, t := range acc.billing {
		result.Billing = append(result.Billing, t)
	}
	slices.SortFunc(result.Billing, func(a, b BillingTotal) int {
		if n := strings.Compare(a.Provider, b.Provider); n != 0 {
			return n
		}
		if n := strings.Compare(a.ClientID, b.ClientID); n != 0 {
			return n
		}
		return strings.Compare(a.Unit, b.Unit)
	})
	result.TenantClients = []TenantClientTotals{}
	latestIDs := map[string]string{}
	for key, item := range acc.tenantClients {
		result.TenantClients = append(result.TenantClients, *item)
		latestIDs[tenantGroupKey(*item)] = acc.latest[key][20:]
	}
	slices.SortFunc(result.TenantClients, func(a, b TenantClientTotals) int { return strings.Compare(tenantGroupKey(a), tenantGroupKey(b)) })
	if err := s.populateTenantNamesAndTotals(ctx, tx, result, latestIDs); err != nil {
		return err
	}
	result.IdentityCoverage = acc.identityCov
	if since := s.identityIncompleteSince.Load(); since != 0 {
		at := time.UnixMilli(since).UTC()
		result.IdentityCoverage.IncompleteSince = &at
	}
	return nil
}

type seriesAccumulator struct {
	buckets        map[seriesBucketKey]*SeriesBucket
	latest         map[seriesBucketKey]string
	unknownBuckets map[string]struct{}
}

func newSeriesAccumulator() *seriesAccumulator {
	return &seriesAccumulator{
		buckets:        make(map[seriesBucketKey]*SeriesBucket),
		latest:         make(map[seriesBucketKey]string),
		unknownBuckets: make(map[string]struct{}),
	}
}

func (a *seriesAccumulator) addBucket(at, provider, clientID string, tenantID *string, attribution string, conflict bool, latestKey string, counts Totals, cov TokenCoverage, inputReqs, outputReqs int64) {
	tenant := ""
	if tenantID != nil {
		tenant = *tenantID
	}
	key := seriesBucketKey{at, provider, clientID, tenant, attribution}
	item := a.buckets[key]
	if item == nil {
		item = &SeriesBucket{
			At: at,
			TenantClientTotals: TenantClientTotals{
				Provider:       provider,
				ClientID:       clientID,
				IdentityFields: IdentityFields{TenantID: tenantID, Attribution: attribution, IdentityConflict: conflict},
			},
		}
		a.buckets[key] = item
	}
	item.Totals.add(counts)
	item.TokenCoverage.add(cov)
	item.IdentityConflict = item.IdentityConflict || conflict
	item.InputTokenRequests += inputReqs
	item.OutputTokenRequests += outputReqs
	if latestKey > a.latest[key] {
		a.latest[key] = latestKey
	}
}

func (s *Store) accumulateRollupSeries(ctx context.Context, tx *sql.Tx, f Filter, midStart, midEnd int64, format string, acc *seriesAccumulator) error {
	where, args := rollupFactWhere(f, midStart, midEnd, true)
	totalsQuery := `SELECT strftime(?, h.hour_at / 1000, 'unixepoch', '+8 hours') AS bucket_at,
  h.provider, h.client_id,
  CASE WHEN h.attribution = 'captured' THEN h.tenant_id ELSE NULL END,
  h.attribution, MAX(h.latest_key), MAX(h.identity_conflict),
  SUM(h.calls), SUM(h.succeeded), SUM(h.failed), SUM(h.rejected), SUM(h.canceled), SUM(h.imported),
  SUM(h.input_tokens), SUM(h.output_tokens), SUM(h.cached_tokens),
  SUM(h.observations), SUM(h.input_reported), SUM(h.output_reported), SUM(h.cached_reported), SUM(h.requests_without_obs),
  SUM(h.input_token_requests), SUM(h.output_token_requests)
FROM history_rollup_hour h
WHERE ` + where + `
GROUP BY bucket_at, h.provider, h.client_id, h.tenant_id, h.attribution`
	totalsArgs := append([]any{format}, args...)
	if err := eachRow(ctx, tx, totalsQuery, totalsArgs, func(rows *sql.Rows) error {
		var at, provider, clientID, attribution, latestKey string
		var tenantID *string
		var conflict bool
		var counts Totals
		var cov TokenCoverage
		var inputReqs, outputReqs int64
		scan := []any{&at, &provider, &clientID, &tenantID, &attribution, &latestKey, &conflict}
		scan = append(scan, counts.columns()...)
		scan = append(scan, cov.columns()...)
		scan = append(scan, &inputReqs, &outputReqs)
		if err := rows.Scan(scan...); err != nil {
			return err
		}
		acc.addBucket(at, provider, clientID, tenantID, attribution, conflict, latestKey, counts, cov, inputReqs, outputReqs)
		return nil
	}); err != nil {
		return err
	}

	bWhere, bArgs := rollupBillingWhere(f, midStart, midEnd)
	billingQuery := `SELECT strftime(?, b.hour_at / 1000, 'unixepoch', '+8 hours') AS bucket_at,
  b.req_provider, b.req_client_id, b.tenant_id, b.attribution,
  b.unit, b.charged_scaled, b.recorded_charge_count, b.charged_calls
FROM history_rollup_billing_hour b
WHERE ` + bWhere
	billingArgs := append([]any{format}, bArgs...)
	if err := eachRow(ctx, tx, billingQuery, billingArgs, func(rows *sql.Rows) error {
		var key seriesBucketKey
		var unit string
		var chargedScaled, recordedCount, chargedCalls int64
		if err := rows.Scan(&key.at, &key.provider, &key.clientID, &key.tenant, &key.attribution,
			&unit, &chargedScaled, &recordedCount, &chargedCalls); err != nil {
			return err
		}
		if recordedCount <= 0 {
			return nil
		}
		item := acc.buckets[key]
		if item == nil {
			return nil
		}
		if err := item.ChargedByUnit.add(unit, quotameter.Amount(chargedScaled)); err != nil {
			return err
		}
		if chargedCalls > 0 {
			if item.ChargedCallsByUnit == nil {
				item.ChargedCallsByUnit = make(map[string]int64)
			}
			item.ChargedCallsByUnit[unit] += chargedCalls
		}
		return nil
	}); err != nil {
		return err
	}

	unkWhere, unkArgs := rollupFactWhere(f, midStart, midEnd, false)
	unkQuery := `SELECT DISTINCT strftime(?, h.hour_at / 1000, 'unixepoch', '+8 hours') AS bucket_at
FROM history_rollup_hour h
WHERE ` + unkWhere + ` AND h.attribution = 'unknown'`
	return eachRow(ctx, tx, unkQuery, append([]any{format}, unkArgs...), func(rows *sql.Rows) error {
		var bucketAt string
		if err := rows.Scan(&bucketAt); err != nil {
			return err
		}
		acc.unknownBuckets[bucketAt] = struct{}{}
		return nil
	})
}

func (s *Store) accumulateRawSeriesSlice(ctx context.Context, tx *sql.Tx, f Filter, format string, acc *seriesAccumulator) error {
	query, args := f.requestFacts(true, false)
	totalsQuery := query + `SELECT strftime(?, at / 1000, 'unixepoch', '+8 hours') AS bucket_at,
 provider, client_id, tenant_id, attribution,
 MAX(printf('%020lld',at)||id) AS latest, MAX(identity_conflict), ` + sumColumns + `, ` + tokenCoverageColumns + `,
 COUNT(DISTINCT id) FILTER (WHERE input_tokens IS NOT NULL),
 COUNT(DISTINCT id) FILTER (WHERE output_tokens IS NOT NULL)
FROM filtered
GROUP BY bucket_at, provider, client_id, tenant_id, attribution`
	if err := eachRow(ctx, tx, totalsQuery, append(slices.Clone(args), format), func(rows *sql.Rows) error {
		var at, provider, clientID, attribution, latestKey string
		var tenantID *string
		var conflict bool
		var counts Totals
		var cov TokenCoverage
		var inputReqs, outputReqs int64
		scan := []any{&at, &provider, &clientID, &tenantID, &attribution, &latestKey, &conflict}
		scan = append(scan, counts.columns()...)
		scan = append(scan, cov.columns()...)
		scan = append(scan, &inputReqs, &outputReqs)
		if err := rows.Scan(scan...); err != nil {
			return err
		}
		acc.addBucket(at, provider, clientID, tenantID, attribution, conflict, latestKey, counts, cov, inputReqs, outputReqs)
		return nil
	}); err != nil {
		return err
	}

	where, values := billingFilter(f)
	billingQuery := query + `, billed_requests AS (
 SELECT id, strftime(?, at / 1000, 'unixepoch', '+8 hours') AS bucket_at,
        client_id, COALESCE(tenant_id, '') AS tenant_id, attribution,
        COALESCE(MAX(provider) FILTER (WHERE primary_row = 1), MIN(provider)) AS provider,
        MAX(primary_row = 1 AND outcome != 'imported') AS primary_call
 FROM filtered
 GROUP BY id, bucket_at, client_id, tenant_id, attribution
)
SELECT r.bucket_at, r.provider, r.client_id, r.tenant_id, r.attribution,
       CASE WHEN r.primary_call THEN r.id ELSE '' END,
       b.unit, b.state, b.charged
FROM history_billing b
JOIN billed_requests r ON r.id = b.request_id
WHERE ` + where
	billingArgs := append(slices.Clone(args), format)
	billingArgs = append(billingArgs, values...)
	type requestUnit struct {
		key  seriesBucketKey
		req  string
		unit string
	}
	seenRequestUnit := make(map[requestUnit]bool)
	if err := eachRow(ctx, tx, billingQuery, billingArgs, func(rows *sql.Rows) error {
		var key seriesBucketKey
		var requestID, unit, state, chargedText string
		if err := rows.Scan(&key.at, &key.provider, &key.clientID, &key.tenant, &key.attribution, &requestID, &unit, &state, &chargedText); err != nil {
			return err
		}
		item := acc.buckets[key]
		if item == nil {
			return nil
		}
		charged, err := quotameter.ParseAmount(chargedText)
		if err != nil {
			return fmt.Errorf("parse series billing charged amount: %w", err)
		}
		if !hasRecordedCharge(state, charged) {
			return nil
		}
		if err := item.ChargedByUnit.add(unit, charged); err != nil {
			return err
		}
		if requestID != "" {
			seenKey := requestUnit{key: key, req: requestID, unit: unit}
			if !seenRequestUnit[seenKey] {
				seenRequestUnit[seenKey] = true
				if item.ChargedCallsByUnit == nil {
					item.ChargedCallsByUnit = make(map[string]int64)
				}
				item.ChargedCallsByUnit[unit]++
			}
		}
		return nil
	}); err != nil {
		return err
	}

	unknownFilter := f
	unknownFilter.Tenant, unknownFilter.Attribution = "", ""
	unknownQuery, unknownArgs := unknownFilter.requestFacts(true, true)
	unknownQuery += `SELECT DISTINCT strftime(?, at / 1000, 'unixepoch', '+8 hours') AS bucket_at
FROM filtered WHERE attribution = 'unknown'`
	return eachRow(ctx, tx, unknownQuery, append(unknownArgs, format), func(rows *sql.Rows) error {
		var bucketAt string
		if err := rows.Scan(&bucketAt); err != nil {
			return err
		}
		acc.unknownBuckets[bucketAt] = struct{}{}
		return nil
	})
}

func (s *Store) finalizeSeriesAccumulator(ctx context.Context, tx *sql.Tx, acc *seriesAccumulator, result *ReportSeries) error {
	stmt, err := tx.PrepareContext(ctx, "SELECT tenant_name, user_name FROM history_identity WHERE request_id = ? AND client_id = ?")
	if err != nil {
		return err
	}
	defer func() {
		if closePanic := safeCloseStmt(stmt); closePanic != nil {
			panic(closePanic)
		}
	}()
	for key, item := range acc.buckets {
		item.UserName = item.ClientID
		latestReqID := acc.latest[key][20:]
		var tenantName, userName string
		err := stmt.QueryRowContext(ctx, latestReqID, item.ClientID).Scan(&tenantName, &userName)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if userName != "" {
				item.UserName = userName
			}
			if item.Attribution == "captured" {
				item.TenantName = tenantName
			}
		}
		result.Series = append(result.Series, *item)
	}
	slices.SortFunc(result.Series, compareSeriesBucket)
	for bucketAt := range acc.unknownBuckets {
		result.UnknownUsageBuckets = append(result.UnknownUsageBuckets, bucketAt)
	}
	slices.SortFunc(result.UnknownUsageBuckets, strings.Compare)
	return nil
}

func compareSeriesBucket(a, b SeriesBucket) int {
	if n := strings.Compare(a.At, b.At); n != 0 {
		return n
	}
	if n := strings.Compare(a.Provider, b.Provider); n != 0 {
		return n
	}
	if n := strings.Compare(a.ClientID, b.ClientID); n != 0 {
		return n
	}
	switch {
	case a.TenantID == nil && b.TenantID != nil:
		return -1
	case a.TenantID != nil && b.TenantID == nil:
		return 1
	case a.TenantID != nil && b.TenantID != nil:
		if n := strings.Compare(*a.TenantID, *b.TenantID); n != 0 {
			return n
		}
	}
	return strings.Compare(a.Attribution, b.Attribution)
}
