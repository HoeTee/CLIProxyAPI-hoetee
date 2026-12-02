# 0008. Validate mounted quota plugins before dispatch

## Context

The Compose files mount the operator's plugin directory. A new gateway image can therefore run alongside a quota library from a previous deployment. An older Codex library can intercept a request before the gateway checks its named Credits pool and return a missing USD allocation error.

Activation checks also need to find legacy journals that use their default path. A nonempty legacy file can contain unsettled liabilities or charges whose account and owner require review.

## Decision

Keep plugin mounts explicit. Check the registered accounting contract before running a managed provider's plugin interceptors. Report a missing library or an incompatible contract through the existing request error envelope. Keep other provider hooks and intentionally configured legacy accounting available.

Treat a named Codex accounting view as a projection of the selected pool. Preserve the configured legacy journal path in the projection so that cycle verification, status and request admission inspect the same file.

Accept a named Codex provider and its local budget before verifying the first accounting cycle. Use the verified upstream weekly boundary and the mounted plugin's accounting contract to identify finalized USD charges from an earlier week. Keep those entries in the historical journal. Block admission when the ledger contains current or unverified liability. Reject edits that redirect a nonempty legacy journal or replace the account, pool, or journal binding of an existing pool with recorded liability.

## Consequences

Mounted quota libraries and the gateway must be built from a compatible source. Existing plans, allocations and journals keep their identity and units during the switch. Historical liability review uses the original records.

## Implementation evidence

- [Plugin host contract check](../../internal/pluginhost/managed_quota.go)
- [Configuration transition validation](../../internal/config/quota_transition.go)
- [Named Codex policy projection](../../internal/config/codex_pools.go)
- [Codex onboarding and admission with a legacy journal](../../internal/api/handlers/management/oauth_onboarding_test.go)
