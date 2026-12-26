package usagehistory

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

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

type seriesBucketKey struct {
	at, provider, clientID, tenant, attribution string
}

// ReportSeries groups retained requests, token observations and actual charges in a single read snapshot.
func (s *Store) ReportSeries(ctx context.Context, f Filter) (ReportSeries, error) {
	result := ReportSeries{Coverage: s.coverage(), View: "report_series", Series: []SeriesBucket{}, UnknownUsageBuckets: []string{}}
	w := s.prepareRollup(ctx, f)
	err := s.withReadTx(ctx, func(tx *sql.Tx) error {
		if w.eligible {
			ok, err := canUseRollupTx(ctx, tx, w.midStart, w.midEnd)
			if err != nil {
				return err
			}
			if ok {
				format := bucketFormat(f.Bucket)
				acc := newSeriesAccumulator()
				if err := s.accumulateRollupSeries(ctx, tx, f, w.midStart, w.midEnd, format, acc); err != nil {
					return err
				}
				if w.leading != nil {
					if err := s.accumulateRawSeriesSlice(ctx, tx, *w.leading, format, acc); err != nil {
						return err
					}
				}
				if w.trailing != nil {
					if err := s.accumulateRawSeriesSlice(ctx, tx, *w.trailing, format, acc); err != nil {
						return err
					}
				}
				return s.finalizeSeriesAccumulator(ctx, tx, acc, &result)
			}
		}
		return s.reportSeriesRaw(ctx, tx, f, &result)
	})
	return result, err
}

func (s *Store) reportSeriesRaw(ctx context.Context, tx *sql.Tx, f Filter, result *ReportSeries) error {
	format := bucketFormat(f.Bucket)
	query, args := f.requestFacts(true, false)
	totalsQuery := query + `, bucket_totals AS (
 SELECT strftime(?, at / 1000, 'unixepoch', '+8 hours') AS bucket_at,
        provider, client_id, tenant_id, attribution,
        MAX(printf('%020lld',at)||id) AS latest, MAX(identity_conflict), ` + sumColumns + `, ` + tokenCoverageColumns + `,
        COUNT(DISTINCT id) FILTER (WHERE input_tokens IS NOT NULL),
        COUNT(DISTINCT id) FILTER (WHERE output_tokens IS NOT NULL)
 FROM filtered
 GROUP BY bucket_at, provider, client_id, tenant_id, attribution
)
SELECT u.*, CASE WHEN u.attribution = 'captured' THEN COALESCE(i.tenant_name, '') ELSE '' END,
       COALESCE(NULLIF(i.user_name, ''), u.client_id)
FROM bucket_totals u
LEFT JOIN history_identity i ON i.request_id = substr(u.latest, 21) AND i.client_id = u.client_id
ORDER BY u.bucket_at, u.provider, u.client_id, u.tenant_id, u.attribution`
	totalsArgs := append(slices.Clone(args), format)
	indexByKey := make(map[seriesBucketKey]int)
	if err := eachRow(ctx, tx, totalsQuery, totalsArgs, func(rows *sql.Rows) error {
		var item SeriesBucket
		var latest string
		scan := []any{&item.At, &item.Provider, &item.ClientID, &item.TenantID, &item.Attribution, &latest, &item.IdentityConflict}
		scan = append(scan, item.Totals.columns()...)
		scan = append(scan, item.TokenCoverage.columns()...)
		scan = append(scan, &item.InputTokenRequests, &item.OutputTokenRequests, &item.TenantName, &item.UserName)
		if err := rows.Scan(scan...); err != nil {
			return err
		}
		tenant := ""
		if item.TenantID != nil {
			tenant = *item.TenantID
		}
		key := seriesBucketKey{item.At, item.Provider, item.ClientID, tenant, item.Attribution}
		indexByKey[key] = len(result.Series)
		result.Series = append(result.Series, item)
		return nil
	}); err != nil {
		return err
	}

	// Stream billing rows directly from structured columns without json_group_array or json_extract.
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
		bucket int
		req    string
		unit   string
	}
	seenRequestUnit := make(map[requestUnit]bool)
	if err := eachRow(ctx, tx, billingQuery, billingArgs, func(rows *sql.Rows) error {
		var key seriesBucketKey
		var requestID, unit, state, chargedText string
		if err := rows.Scan(&key.at, &key.provider, &key.clientID, &key.tenant, &key.attribution, &requestID, &unit, &state, &chargedText); err != nil {
			return err
		}
		idx, ok := indexByKey[key]
		if !ok {
			return nil
		}
		charged, err := quotameter.ParseAmount(chargedText)
		if err != nil {
			return fmt.Errorf("parse series billing charged amount: %w", err)
		}
		if !hasRecordedCharge(state, charged) {
			return nil
		}
		item := &result.Series[idx]
		if err := item.ChargedByUnit.add(unit, charged); err != nil {
			return err
		}
		if requestID != "" {
			seenKey := requestUnit{bucket: idx, req: requestID, unit: unit}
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

	// Report buckets that contain excluded unknown-attribution usage within the same scope.
	unknownFilter := f
	unknownFilter.Tenant, unknownFilter.Attribution = "", ""
	unknownQuery, unknownArgs := unknownFilter.requestFacts(true, true)
	unknownQuery += `SELECT DISTINCT strftime(?, at / 1000, 'unixepoch', '+8 hours') AS bucket_at
FROM filtered WHERE attribution = 'unknown' ORDER BY bucket_at`
	if err := eachRow(ctx, tx, unknownQuery, append(unknownArgs, format), func(rows *sql.Rows) error {
		var bucketAt string
		if err := rows.Scan(&bucketAt); err != nil {
			return err
		}
		result.UnknownUsageBuckets = append(result.UnknownUsageBuckets, bucketAt)
		return nil
	}); err != nil {
		return err
	}
	slices.SortFunc(result.UnknownUsageBuckets, strings.Compare)
	return nil
}
