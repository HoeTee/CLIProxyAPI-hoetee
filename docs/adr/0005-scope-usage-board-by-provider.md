# 0005. Scope usage_board access by provider and tenant

## Status

Accepted. Recorded 2026-11-29.

Compatibility update recorded 2026-11-29. The board service applies the gateway's existing monitoring settings for installations that use a Management Key.

## Context

The external usage board discovered providers through the provider directory and read history with a general Management Key. The monitoring setting was already available through the gateway API. Reports include summaries, per-user details, and paths that omit a provider.

## Decision

Ark upstreams use their stable registered provider IDs and publish `AFP` as their unit. Their SQLite billing records use the same provider and historical tenant scope for requests, totals, and report series. [Ark AFP accounting](0015-meter-ark-seedream-afp.md)

Put a monitoring switch for each provider in the management console's Usage History page. Persist it by stable provider ID. The first migration preserves monitoring for existing providers and new providers default to disabled after migration.

Place these controls in a collapsed management section after the report. Opening it reads the current settings. Show the effect on board visitors before a confirmed write. Offer undo against the saved revision. Report queries and metric changes never write monitoring settings. [Report scope and cutoff](0029-preserve-report-scope-and-cutoff.md)

The board service uses its existing Management Key to read `GET /v0/management/usage-board/providers`. The response decides which providers are available and supplies their stable IDs, names, statuses, and billing units. Apply the provider and tenant restrictions before serving a report or looking up its cache. Associate each cached aggregate with its permitted providers. [Usage board report queries](0010-aggregate-usage-board-reports-in-the-gateway.md) describes how the board fetches report data.

The gateway continues enforcing its existing scope for separately authenticated read-only callers. An administrator using a Management Key directly can read history across providers. [Removed users' records](0009-retain-removed-user-usage-in-database.md) are available through SQLite while the ID is unregistered. The board applies the operator's monitoring settings within the board service for deployments that use that key.

Populate the board's tenant picker from recorded usage for the selected provider across its today, week, and month windows. Apply the board's `USAGE_TENANTS` allowlist to both the tenant directory and report requests. A blank value uses every tenant available to the configured credential. A nonblank value permits only the configured tenant IDs that the credential can access. Initially select the first available tenant. A read-only board key continues to use the gateway's authorized tenants.

The existing history summary endpoints expose `view=tenant_activity` for callers that need to find tenants with a counted call. The gateway filters the result by the credential's tenant scope. The board now derives the picker from the same daily call totals as its [periodic snapshot](0011-persist-usage-board-snapshots.md). Clients that omit the view continue to receive the full summary.

## Consequences

Disabling a provider removes it from the board's provider list, aggregate reports, and direct report links. The board checks the scope before serving cached data and returns an error when it cannot confirm the scope. Model routing, quota settlement, and administrator history continue to use their existing records and permissions. Deploy a gateway that supports the tenant activity view before updating the board image. Keep the existing Management Key and deployment settings.

The gateway builds the monitoring directory from current provider registrations. When the last OAuth credential for a provider is deleted, the provider leaves the directory. Its stored switch applies if the same provider is registered again.

## Implementation evidence

- [Provider switches and scope](../../internal/api/handlers/management/usage_board.go) and [Usage History controls](../../internal/api/usage_history_panel.js)
- [Gateway scope](../../internal/api/server_usage_board.go), [history filtering](../../internal/usagehistory/board_scope.go), and [scope tests](../../internal/api/server_usage_board_test.go)
- [Board bridge and cache](../../usage-dashboard/app/server.py) and [scope tests](../../usage-dashboard/tests/test_scopes.py)
