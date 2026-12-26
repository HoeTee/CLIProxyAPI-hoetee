# 0029. Preserve report scope and cutoff across the console and usage board

## Status

Accepted. Recorded 2026-12-12.

## Context

The board serves a snapshot while Usage History queries the gateway. An operator comparing the two can pick the same user and still get different numbers if one product changes the selected user, shifts the cutoff, or interprets a week as seven rolling days.

## Decision

The applied query owns the provider, historical tenant, client, time window and advanced filters. Empty history for a selected client stays scoped to that client. Offer an explicit action to show all users. A failed scope read leaves the selection intact. The gateway continues to enforce authorization.

Keep pending advanced edits separate from the applied query. Quick filters act immediately. Selecting a ranked user applies the historical identity and opens the request page in one action. Loading a report never writes board settings.

The console records a relative preset with `range=relative`. Refresh resolves that preset again. Changing the provider or tenant for comparison keeps the current interval. Links with explicit `from` and `to` and no relative marker retain their original interval. A custom date range includes the selected end date.

Today, This week and This month begin at midnight in Beijing on the current day, Monday or the first of the month. The board copies its existing exclusive `to` timestamp. The console accepts this timestamp as `cutoff`, interprets unzoned values in Beijing time and freezes the window until the operator releases it. The existing gateway APIs receive explicit bounds. No shared client storage or new API is required.

The board retains the period and metric when the scope changes. If the charge unit is unavailable or changes, it switches to calls and explains why. Scope changes close the inline user details. Updates preserve the selected row’s position and keyboard focus when possible.

## Consequences

Both frontends can compare the same period while retaining their own access rules. The same cutoff cannot correct incomplete source coverage, late events or differences in selected filters. Operators should check the provider, tenant, identity, metric and units alongside the interval. The snapshot cadence and authorization checks remain unchanged.

## Evidence

- [Console state and queries](../../internal/api/usage_history_panel.js) and [interaction tests](../../internal/api/tenant_panel_test.go)
- [Board controls](../../usage-dashboard/app/static/index.html), [scope tests](../../usage-dashboard/tests/test_scope_switch.js) and [detail tests](../../usage-dashboard/tests/test_detail_visibility.js)
- [Monitoring access](0005-scope-usage-board-by-provider.md) and [snapshot contract](0011-persist-usage-board-snapshots.md)
- [Cross-service browser check](../../internal/api/testdata/management_console/report-scope.cjs) and [local fixture instructions](../../internal/api/testdata/management_console/README.md#compare-the-board-with-usage-history)
