# 0028. Auto-track GLM upstream weekly resets and align the five-hour window

## Status

Accepted. Recorded 2026-12-11.

## Context

GLM Coding Plan exposes an authoritative upstream quota API (`https://open.bigmodel.cn/api/monitor/usage/quota/limit`) returning an exact millisecond `nextResetTime` for its seven-day credit window. Operators can also trigger a manual package reset from the GLM web console, which immediately starts a fresh seven-day window and resets both the weekly and five-hour upstream allowances.

Previously, GLM shared the static `ResolveCycleAnchor` path with a fixed `weekly-anchor` saved in `config.yaml` on initial setup and a `±5s` phase-conflict check in both runtime admission (`sdk/quotameter/binding.go`) and management setup (`internal/api/handlers/management/provider_quota_setup.go`). Clicking reset on the GLM console shifted the upstream weekly phase and caused every subsequent GLM request to fail with HTTP 503 (`configured weekly boundary conflicts with the verified upstream cycle`), while the management console rejected re-saving with HTTP 409. Furthermore, local five-hour usage continued counting pre-reset settled charges from the previous cycle until five hours elapsed.

## Decision

1. **Auto-track verified GLM upstream weekly resets (`sdk/quotameter/binding.go`, `internal/runtime/executor/helps/managed_quota_migration.go`)**:
   - Introduce `Journal.ResolveUpstreamCycleAnchor` (and read-only `ValidateUpstreamCycleAnchor`) for `glm-coding-plan`, keeping `ResolveCycleAnchor` intact for strict static-anchor callers.
   - Treat minor rounding, NTP drift, and small clock-skew clamping within `60s` (`upstreamCycleJitterTolerance`) as the same cycle so in-cycle settled usage cannot be forgiven by jitter.
   - Persist the active weekly boundary when a natural seven-day rollover is actually observed, so an un-observed rollover never blocks an earlier manual reset while observed cycles still enforce monotonic forward progression.
   - When the official GLM endpoint reports a valid seven-day reset whose start moves strictly forward past the `60s` deadband (`observed >= candidate > previous + 60s`, clamping up to `5s` of positive clock skew to `observed` in whole-second UTC), automatically advance the persisted `cycle:glm-coding-plan:...` binding in `bindings.ndjson` without failing on a stale `config.yaml` `weekly-anchor`. Reject expired, out-of-window (`> observed + 7d + 5s`), or backwards timestamps fail-closed.
2. **Align the local five-hour window to the active weekly cycle (`sdk/quotameter/journal.go`, `internal/runtime/executor/helps/managed_quota_view.go`)**:
   - Count settled charges in the five-hour window only when they belong to the active weekly `CycleID` and fall within the last five hours (`old.BillingAt.After(now - 5h) && old.CycleID == a.CycleID`), so an upstream reset clears both local weekly and five-hour settled usage together while preserving historical records under the previous `CycleID`.
   - Keep unresolved `Reserved` liabilities (active and ordinary pending attempts) carried across every weekly and five-hour boundary.
3. **Validate and sync `weekly-anchor` on GLM setup (`internal/api/handlers/management/provider_quota_setup.go`)**:
   - Validate the upstream `WeeklyReset` through `ValidateManagedUpstreamCycle` before writing `config.yaml`, rejecting invalid or backwards resets with HTTP `409 quota.binding_conflict` and updating `p.WeeklyAnchor` smoothly on valid resets.

## Verification

- `sdk/quotameter/meter_test.go`: `TestResolveUpstreamCycleAnchorAdvancesOnResetAndRejectsInvalid`, `TestFiveHourWindowAlignsToNewWeeklyCycleWhileKeepingPendingReserves`
- `internal/runtime/executor/helps/managed_quota_overcommit_test.go`: `TestGLMUpstreamResetAutoTracksCycleAndResetsFiveHourView`
- `internal/api/handlers/management/provider_quota_setup_test.go`: `TestGLMQuotaSetupSyncsWeeklyAnchorAfterUpstreamReset`
- `verify-pending-quota` regression checks (`TestGLMDisconnectedClientRetainsReservationWithoutFreezingHealthyQuota`, `TestGLMQuotaViewCarriesOldReservationsWithoutOldCharges`)
