package usagehistory

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type ReportSeries struct {
	Coverage
	View                string         `json:"view"`
	Series              []SeriesBucket `json:"series"`
	UnknownUsageBuckets []string       `json:"unknown_usage_buckets"`
}

type SeriesBucket struct {
	At string `json:"at"`
	TenantClientTotals
	InputTokenRequests  int64            `json:"input_token_requests"`
	OutputTokenRequests int64            `json:"output_token_requests"`
	ChargedCallsByUnit  map[string]int64 `json:"charged_calls_by_unit,omitempty"`
}

// ReportSeries groups retained requests, token observations and actual charges in a single read snapshot.
func (s *Store) ReportSeries(ctx context.Context, f Filter) (ReportSeries, error) {
	result := ReportSeries{Coverage: s.coverage(), View: "report_series", Series: []SeriesBucket{}, UnknownUsageBuckets: []string{}}
	query, args := f.requestFacts(true, true)
	query += `, bucketed AS MATERIALIZED (
 SELECT *, strftime(?, at / 1000, 'unixepoch', '+8 hours') AS bucket_at FROM filtered
), scoped AS (
 SELECT * FROM bucketed WHERE 1 = 1`
	args = append(args, bucketFormat(f.Bucket))
	if f.Tenant != "" {
		query += " AND tenant_id = ?"
		args = append(args, f.Tenant)
	}
	if f.Attribution != "" {
		query += " AND attribution = ?"
		args = append(args, f.Attribution)
	}
	where, values := billingFilter(f)
	args = append(args, values...)
	query += `
), bucket_totals AS (
 SELECT bucket_at, provider, client_id, tenant_id, attribution,
        MAX(printf('%020lld',at)||id) AS latest, MAX(identity_conflict), ` + sumColumns + `, ` + tokenCoverageColumns + `,
        COUNT(DISTINCT id) FILTER (WHERE input_tokens IS NOT NULL),
        COUNT(DISTINCT id) FILTER (WHERE output_tokens IS NOT NULL)
 FROM scoped GROUP BY bucket_at, provider, client_id, tenant_id, attribution
), billed_requests AS (
 SELECT id, bucket_at, client_id, tenant_id, attribution,
        COALESCE(MAX(provider) FILTER (WHERE primary_row = 1), MIN(provider)) AS provider,
        MAX(primary_row = 1 AND outcome != 'imported') AS primary_call
 FROM scoped GROUP BY id, bucket_at, client_id, tenant_id, attribution
), billing_buckets AS (
 SELECT r.bucket_at, r.provider, r.client_id, r.tenant_id, r.attribution,
        json_group_array(json_object('request', CASE WHEN r.primary_call THEN r.id END,
          'unit', b.unit, 'state', b.state, 'charged', json_extract(b.snapshot, '$.charged'))) AS charges
 FROM history_billing b JOIN billed_requests r ON r.id = b.request_id
 WHERE ` + where + `
 GROUP BY r.bucket_at, r.provider, r.client_id, r.tenant_id, r.attribution
)
SELECT u.*, CASE WHEN u.attribution = 'captured' THEN COALESCE(i.tenant_name, '') ELSE '' END,
       COALESCE(NULLIF(i.user_name, ''), u.client_id), COALESCE(b.charges, '[]'), 0
FROM bucket_totals u
LEFT JOIN history_identity i ON i.request_id = substr(u.latest, 21) AND i.client_id = u.client_id
LEFT JOIN billing_buckets b ON b.bucket_at = u.bucket_at AND b.provider = u.provider AND b.client_id = u.client_id
 AND b.tenant_id IS u.tenant_id AND b.attribution = u.attribution
UNION ALL
SELECT DISTINCT bucket_at, '', '', NULL, 'unknown', '', 0,
       0, 0, 0, 0, 0, 0, NULL, NULL, NULL,
       0, 0, 0, 0, 0, 0, 0, '', '', '[]', 1
FROM bucketed WHERE attribution = 'unknown'
ORDER BY bucket_at, provider, client_id, tenant_id, attribution`
	err := eachRow(ctx, s.readDB(), query, args, func(rows *sql.Rows) error {
		var item SeriesBucket
		var latest, charges string
		var coverageOnly bool
		scan := []any{&item.At, &item.Provider, &item.ClientID, &item.TenantID, &item.Attribution, &latest, &item.IdentityConflict}
		scan = append(scan, item.Totals.columns()...)
		scan = append(scan, item.TokenCoverage.columns()...)
		scan = append(scan, &item.InputTokenRequests, &item.OutputTokenRequests, &item.TenantName, &item.UserName, &charges, &coverageOnly)
		if err := rows.Scan(scan...); err != nil {
			return err
		}
		if coverageOnly {
			result.UnknownUsageBuckets = append(result.UnknownUsageBuckets, item.At)
			return nil
		}
		if err := item.addCharges(charges); err != nil {
			return err
		}
		result.Series = append(result.Series, item)
		return nil
	})
	return result, err
}

func (b *SeriesBucket) addCharges(raw string) error {
	if raw == "[]" {
		return nil
	}
	// Keep the existing fixed-point charge representation through SQLite's JSON projection.
	var attempts []struct {
		Request string            `json:"request"`
		Unit    string            `json:"unit"`
		State   string            `json:"state"`
		Charged quotameter.Amount `json:"charged"`
	}
	if err := json.Unmarshal([]byte(raw), &attempts); err != nil {
		return err
	}
	type requestUnit struct{ request, unit string }
	seen := make(map[requestUnit]bool)
	for _, attempt := range attempts {
		if !hasRecordedCharge(attempt.State, attempt.Charged) {
			continue
		}
		if err := b.ChargedByUnit.add(attempt.Unit, attempt.Charged); err != nil {
			return err
		}
		key := requestUnit{attempt.Request, attempt.Unit}
		if attempt.Request != "" && !seen[key] {
			seen[key] = true
			if b.ChargedCallsByUnit == nil {
				b.ChargedCallsByUnit = make(map[string]int64)
			}
			b.ChargedCallsByUnit[attempt.Unit]++
		}
	}
	return nil
}
