# 0025. Bound quota journal memory and billing snapshots

## Status

Accepted. Recorded 2026-12-08.

The SQLite `json_extract` read strategy in this record is superseded by [ADR 0027](0027-structured-billing-columns-hourly-rollups-and-reader-recovery.md), which promotes `pool_id`, `charged`, and `reserved` to indexed columns, adds hourly rollups, and adds reader panic recovery.

## Context

Upstream Codex responses can include large `usage.attribution.items` payloads (~200 KB per long-context request). Previously, four behaviors compounded that payload into unbounded RAM growth and disk bloat:

1. `internal/runtime/executor/helps/managed_quota.go` copied the full raw upstream `usage` object into `quotameter.Usage.Raw` (`raw_usage`), which was written three times per attempt (`components`, `usage`, and `observation`) in both the NDJSON quota journal and SQLite `history_billing.snapshot`.
2. `sdk/quotameter.Journal` kept every historical `AttemptSnapshot` in `Journal.attempts` for the lifetime of the process, growing memory linearly with total request count across restarts.
3. `Journal.Snapshots()` deep-cloned every attempt via `json.Marshal` and `json.Unmarshal`, and was called during startup billing replay and on every quota view refresh.
4. `internal/usagehistory` stored `components`, `covered`, `observation`, and `usage.raw_usage` in `history_billing.snapshot`, and `billingTotals` read and unmarshaled full `snapshot` blobs in Go to extract six scalar fields.

Production upgrades replace only the container image; existing bloated NDJSON journals and `usage.sqlite` databases on disk remain unchanged and must continue to work without data loss or accounting drift.

## Decision

Keep the authoritative NDJSON journal format and SQLite schema backward compatible while bounding in-memory and projected billing data:

- **Whitelist-sanitize `raw_usage` at write and load time.** `quotameter.SanitizeRawUsage` retains only the JSON object keys inspected by `invalidUsageEvidence` (`prompt_tokens`, `completion_tokens`, `input_tokens`, `output_tokens`, `prompt_cache_hit_tokens`, `prompt_cache_miss_tokens`, `server_tool_use`, and `cached_tokens` inside `prompt_tokens_details` / `input_tokens_details`), dropping `attribution` and all other unrecognized keys. Non-object values such as `null` are preserved verbatim (with huge malformed non-objects replaced by a compact invalid sentinel `[]`) so integrity checks and legacy Codex `null` replay remain intact. `Journal.Observe`, `Journal.Settle`, `ManagedAttempt.observeJSON`, and `Journal.Open` (after legacy `null` replay normalization) all sanitize `raw_usage`.
- **Fold old terminal attempts into scalar aggregates.** `Journal` retains all active/unresolved attempts (`reserved`, `dispatched`, `pending`), all `binding` records, and terminal (`settled`, `released`) attempts within a 24-hour active window relative to the journal's own latest timestamp. Older validated terminal attempts with zero reservation are folded into in-memory cycle, lifetime, and Codex-cycle aggregates used by `Admit`, `ConfirmCodexCycle`, and `QuotaViewEntries`.
- **Eliminate JSON round-trip cloning and full-history replay copies.** `cloneAttempt` copies Go structs directly. `ReadManagedQuotaState` reads lightweight scalar rows via `Journal.QuotaViewEntries`. Startup billing projection replay (`SetManagedBillingRecorder` and `managedJournal`) checks `BillingSequence()` and `BillingIncomplete()` on the recorder to skip already-persisted sequences, and streams any older folded terminal snapshots from disk in O(1) memory via `Journal.ReplaySnapshotsAfter`.
- **Project slim billing snapshots in SQLite and avoid full blob scans.** `usagehistory` strips `components`, `covered`, `observation`, and `usage.raw_usage` before writing `history_billing.snapshot` and before returning `row.Billing` from legacy rows, while retaining structured `usage` token counts and `policy.rates` for the management console. `billingTotals` extracts scalar `charged` and `reserved` values in SQLite via `json_extract` instead of copying full snapshot blobs into Go.

## Evidence and consequences

- Existing production NDJSON journals and `usage.sqlite` files load without migration. Legacy bloated rows remain queryable, report identical 5-hour/weekly/lifetime/Codex-cycle quotas and historical billing totals, and do not forward stripped `attribution` blobs to management clients.
- Steady-state memory in `sdk/quotameter.Journal` is bounded by the 24-hour active attempt window plus per-(pool, cycle, client) folded totals rather than total historical request count.
- Unit tests verify raw usage sanitization, legacy `null` replay compatibility, terminal folding equivalence across restarts and admission/view/cycle checks, incremental startup replay, and legacy bloated SQLite snapshot reads. [Journal memory tests](../../sdk/quotameter/journal_memory_test.go) · [Managed quota tests](../../internal/runtime/executor/helps/managed_quota_memory_test.go) · [Usage history billing tests](../../internal/usagehistory/billing_test.go)
