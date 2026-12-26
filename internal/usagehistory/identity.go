package usagehistory

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

const identitySchema = `
CREATE TABLE IF NOT EXISTS history_identity (
 request_id TEXT PRIMARY KEY,
 client_id TEXT NOT NULL,
 at INTEGER NOT NULL,
 tenant_id TEXT,
 tenant_name TEXT NOT NULL,
 user_name TEXT NOT NULL,
 attribution TEXT NOT NULL CHECK (attribution IN ('captured','unknown','conflict'))
);
CREATE INDEX IF NOT EXISTS history_identity_tenant ON history_identity(tenant_id, at, client_id);
CREATE INDEX IF NOT EXISTS history_identity_at ON history_identity(at);
`

var _ usage.HistoryStartRecorder = (*Store)(nil)

type IdentityFields struct {
	TenantID         *string `json:"tenant_id"`
	TenantName       string  `json:"tenant_name"`
	UserName         string  `json:"user_name"`
	Attribution      string  `json:"attribution"`
	IdentityConflict bool    `json:"identity_conflict,omitempty"`
}

type IdentityCoverage struct {
	CapturedCalls    int64      `json:"captured_calls"`
	UnknownCalls     int64      `json:"unknown_calls"`
	ConflictingCalls int64      `json:"conflicting_calls"`
	UnknownUsage     bool       `json:"unknown_usage"`
	IncompleteSince  *time.Time `json:"incomplete_since,omitempty"`
}

type TokenCoverage struct {
	Observations   int64 `json:"observations"`
	InputReported  int64 `json:"input_reported"`
	OutputReported int64 `json:"output_reported"`
	CachedReported int64 `json:"cached_reported"`
	// RequestsWithoutObservation counts primary requests lacking an observation from their own provider.
	RequestsWithoutObservation int64 `json:"requests_without_observation"`
}

func (c *TokenCoverage) add(other TokenCoverage) {
	c.Observations += other.Observations
	c.InputReported += other.InputReported
	c.OutputReported += other.OutputReported
	c.CachedReported += other.CachedReported
	c.RequestsWithoutObservation += other.RequestsWithoutObservation
}

func (c *TokenCoverage) columns() []any {
	return []any{&c.Observations, &c.InputReported, &c.OutputReported, &c.CachedReported, &c.RequestsWithoutObservation}
}

// RecordRequestStart records attribution without creating a counted request row.
func (s *Store) RecordRequestStart(start usage.HistoryStart) {
	r := start.Result
	if r.ID == "" || r.ClientID == "" || r.At.IsZero() {
		s.recordIdentityHealth(time.Now(), errors.New("request identity requires a stable request, client and start time"))
		return
	}
	var tenant any
	state, tenantName, userName := "unknown", "", r.ClientID
	if i := start.Identity; i != nil && i.TenantID != "" {
		tenant, tenantName, userName, state = i.TenantID, i.TenantName, i.UserName, "captured"
		if userName == "" {
			userName = r.ClientID
		}
	}
	_, err := s.db.Exec(`INSERT INTO history_identity (request_id,client_id,at,tenant_id,tenant_name,user_name,attribution)
VALUES (?,?,?,?,?,?,?)
ON CONFLICT(request_id) DO UPDATE SET attribution='conflict'
WHERE history_identity.client_id != excluded.client_id OR history_identity.at != excluded.at
   OR history_identity.tenant_id IS NOT excluded.tenant_id
   OR history_identity.tenant_name != excluded.tenant_name OR history_identity.user_name != excluded.user_name`,
		requestKey(r.ID), r.ClientID, r.At.UnixMilli(), tenant, tenantName, userName, state)
	s.recordIdentityHealth(r.At, err)
}

func (s *Store) recordIdentityHealth(at time.Time, err error) {
	if err != nil {
		if s.identityIncompleteSince.CompareAndSwap(0, at.UnixMilli()) {
			log.WithError(err).Error("usage history: identity recording incomplete")
		}
		return
	}
	s.persistIdentityHealth()
}

func (s *Store) persistIdentityHealth() {
	if since := s.identityIncompleteSince.Load(); since != 0 {
		if _, err := s.db.Exec(`INSERT INTO history_meta VALUES ('identity_incomplete_since',?)
ON CONFLICT(key) DO UPDATE SET value=MIN(value,excluded.value)`, since); err != nil {
			log.WithError(err).Debug("usage history: could not persist identity coverage")
		}
	}
}

func (s *Store) identityCoverage(ctx context.Context, db querySnapshot, f Filter) (IdentityCoverage, error) {
	// Keep the requested provider/client/window while reporting excluded unknown attribution.
	f.Tenant, f.Attribution = "", ""
	query, args := f.facts()
	result := IdentityCoverage{}
	if since := s.identityIncompleteSince.Load(); since != 0 {
		at := time.UnixMilli(since).UTC()
		result.IncompleteSince = &at
	}
	err := db.QueryRowContext(ctx, query+`SELECT
COUNT(*) FILTER (WHERE primary_row=1 AND outcome!='imported' AND attribution='captured'),
COUNT(*) FILTER (WHERE primary_row=1 AND outcome!='imported' AND attribution='unknown'),
COUNT(*) FILTER (WHERE primary_row=1 AND outcome!='imported' AND identity_conflict=1),
COUNT(*) FILTER (WHERE attribution='unknown')>0
FROM filtered`, args...).Scan(&result.CapturedCalls, &result.UnknownCalls, &result.ConflictingCalls, &result.UnknownUsage)
	return result, err
}

const tokenCoverageColumns = `COUNT(*) FILTER (WHERE primary_row=0),
COUNT(input_tokens) FILTER (WHERE primary_row=0),
COUNT(output_tokens) FILTER (WHERE primary_row=0),
COUNT(cached_tokens) FILTER (WHERE primary_row=0),
COUNT(DISTINCT id) FILTER (WHERE primary_row=1) -
COUNT(DISTINCT id) FILTER (WHERE primary_row=0 AND logical_provider=provider)`

type TenantClientTotals struct {
	Provider string `json:"provider"`
	ClientID string `json:"client_id"`
	IdentityFields
	Totals
	TokenCoverage TokenCoverage `json:"token_coverage"`
	ChargedByUnit chargedByUnit `json:"charged_by_unit,omitempty"`
}

type tenantClientKey struct{ provider, id, tenant, attribution string }

type TenantTotals struct {
	Provider    string  `json:"provider"`
	TenantID    *string `json:"tenant_id"`
	TenantName  string  `json:"tenant_name"`
	Attribution string  `json:"attribution"`
	Totals
}

func tenantGroupKey(item TenantClientTotals) string {
	tenant := ""
	if item.TenantID != nil {
		tenant = *item.TenantID
	}
	return item.Provider + "\x00" + tenant + "\x00" + item.ClientID + "\x00" + item.Attribution
}

func (s *Store) finishTenantSummary(ctx context.Context, db querySnapshot, f Filter, result *Summary, latest map[string]string) error {
	if err := s.populateTenantNamesAndTotals(ctx, db, result, latest); err != nil {
		return err
	}
	var err error
	result.IdentityCoverage, err = s.identityCoverage(ctx, db, f)
	return err
}

func (s *Store) populateTenantNamesAndTotals(ctx context.Context, db querySnapshot, result *Summary, latest map[string]string) error {
	stmt, err := db.PrepareContext(ctx, "SELECT tenant_name,user_name FROM history_identity WHERE request_id=? AND client_id=?")
	if err != nil {
		return err
	}
	defer func() {
		if closePanic := safeCloseStmt(stmt); closePanic != nil {
			panic(closePanic)
		}
	}()
	type key struct{ provider, tenant, attribution string }
	totals := map[key]*TenantTotals{}
	result.TenantTotals = []TenantTotals{}
	for i := range result.TenantClients {
		item := &result.TenantClients[i]
		item.UserName = item.ClientID
		var tenantName, userName string
		err := stmt.QueryRowContext(ctx, latest[tenantGroupKey(*item)], item.ClientID).Scan(&tenantName, &userName)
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
		tenant := ""
		if item.TenantID != nil {
			tenant = *item.TenantID
		}
		k := key{item.Provider, tenant, item.Attribution}
		if totals[k] == nil {
			totals[k] = &TenantTotals{Provider: item.Provider, TenantID: item.TenantID, TenantName: item.TenantName, Attribution: item.Attribution}
			result.TenantTotals = append(result.TenantTotals, *totals[k])
		}
		totals[k].Totals.add(item.Totals)
	}
	for i := range result.TenantTotals {
		item := &result.TenantTotals[i]
		tenant := ""
		if item.TenantID != nil {
			tenant = *item.TenantID
		}
		item.Totals = totals[key{item.Provider, tenant, item.Attribution}].Totals
	}
	return nil
}
