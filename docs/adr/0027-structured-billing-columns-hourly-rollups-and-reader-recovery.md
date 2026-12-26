# 0027. Index structured billing columns, hourly rollups, and reader panic recovery

## Status

Accepted. Recorded 2026-12-09.

Supersedes the SQLite `json_extract` query strategy in [ADR 0025](0025-bound-quota-journal-memory-and-billing-snapshots.md) and extends [ADR 0010](0010-aggregate-usage-board-reports-in-the-gateway.md).

## Context

In production, `usage.sqlite` accumulated ~2.11 GB of historical bloated `history_billing.snapshot` rows from before [ADR 0025](0025-bound-quota-journal-memory-and-billing-snapshots.md) took effect. Although `v0.2.20` eliminated Go-side blob decoding by switching to SQLite `json_extract(b.snapshot, ...)` and `json_group_array(...)`, `ncruces/go-sqlite3` (WebAssembly SQLite) still had to read multi-hundred-kilobyte `snapshot` overflow pages and parse JSON inside WASM memory on every `Summary` and `ReportSeries` query.

Two failure modes resulted:

1. **WASM SQLite OOM and latency:** `view=report_series&bucket=day` took 13s–27s and triggered `panic: sqlite3: out of memory` inside `ncruces/go-sqlite3` (`stmt.Step` / `stmt.Reset`).
2. **Permanent reader deadlock after a single panic:** The WAL read-only pool used `SetMaxOpenConns(1)`. When `stmt.Step` panicked with `SQLITE_NOMEM`, Go unwound into `defer rows.Close()`, which invoked `stmt.Reset()` and panicked a second time with `SQLITE_NOMEM` before `database/sql` released the pooled connection (`dc.inUse` remained `true` forever). Every subsequent `/v0/management/usage-history/summary` call hung indefinitely until process restart.

## Decision

1. **Promote billing query fields to structured indexed columns.** Extend `history_billing` with `pool_id`, `charged`, and `reserved`, maintained on all writes (`RecordBilling`, `commitArkBilling`) and covered by `history_billing_request_cover(request_id, pool_id, provider, state, unit, charged, reserved)` and `history_billing_pool_at(at, provider, pool_id, state, unit)`. On startup, `migrateBillingColumns` adds missing columns via `ALTER TABLE` and backfills legacy rows in bounded 100-row Go batches (gated by `history_meta['billing_columns_v1']`) so legacy databases never parse large JSON inside SQLite WASM. Remove all `json_extract(b.snapshot, ...)` and `json_group_array(...)` calls from `Summary`, `ReportSeries`, `ActiveTenants`, `ClientScope`, `board_scope`, and `attachBilling`; retain `snapshot` only for paginated single-request detail attachment.
2. **Pre-aggregate completed hours in incremental rollup tables.** Add `history_rollup_hour`, `history_rollup_billing_hour`, and `history_rollup_dirty` maintained by `ON CONFLICT(hour_at) DO NOTHING` SQLite triggers on `history_request`, `history_tokens`, `history_identity`, and `history_billing`. When `Summary` or `ReportSeries` runs without request-only filters (`Model`, `Outcome`, `RequestID`, `BillingStatus`, `Unit`), split `[From, To)` into complete historical hours `[midStart, midEnd)` (refreshed in up to 24-hour batched transactions before the read snapshot and verified clean inside the same read-only transaction) plus at most two partial-hour edge slices (`[From, midStart)` and `[midEnd, To)`) merged in Go inside the same read snapshot.
3. **Make the WAL reader pool concurrent and self-healing.** Raise the WAL reader pool to `SetMaxOpenConns(4)` / `SetMaxIdleConns(2)`. Wrap read transactions and queries in `withReadTx` / `withReadDB` with panic-safe `rows.Close` / `stmt.Close` / `tx.Rollback`. When a driver panic (such as `sqlite3: out of memory`) occurs, avoid calling `tx.Rollback()` on the panicked transaction (which would self-deadlock on `tx.closemu.Lock`), convert the panic into a returned error, and atomically replace `s.reader` with a fresh `*sql.DB` while closing the poisoned pool asynchronously.

## Evidence and consequences

- `EXPLAIN QUERY PLAN` confirms `Summary` and `ReportSeries` never read `history_billing.snapshot` overflow pages or invoke `json_extract` / `json_group_array`, using `history_billing_request_cover` on raw slices and `history_rollup_hour` / `history_rollup_billing_hour` for completed historical hours.
- Legacy 9-column databases with bloated snapshots migrate safely on startup without WASM OOM and remain queryable even under a 2 MiB `PRAGMA hard_heap_limit`.
- Simulated `SQLITE_NOMEM` panics and canceled/expired contexts return clean errors and automatically replace the reader pool without deadlocking subsequent summary or report-series calls.
- Parity tests verify 100% `reflect.DeepEqual` equivalence between rollup-accelerated and pure-raw `Summary` and `ReportSeries` across mid-hour boundaries, multi-pool board scopes, removed/re-registered clients, zero settled charges, pending reservations, and identity conflicts. [Resilience and rollup parity tests](../../internal/usagehistory/resilience_test.go) · [Rollup implementation](../../internal/usagehistory/rollup.go) · [Reader recovery](../../internal/usagehistory/store.go)
