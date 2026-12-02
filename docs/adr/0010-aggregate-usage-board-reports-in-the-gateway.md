# 0010. Aggregate usage board reports in the gateway

## Status

Accepted. Recorded 2026-12-01.

[ADR 0011](0011-persist-usage-board-snapshots.md) moves these queries to background snapshot generation.

## Context

The today report read every page of request history to build user charts by hour. The week and month reports fetched individual days and could reuse a today report with an earlier cutoff. A busy report created many queries on the history store's single reader, and its chart could disagree with its total.

## Decision

Use `view=report_series` on the existing history summary endpoints to return user statistics by hour or day. Read the request, Token, and charge statistics in one SQLite read transaction. Keep the existing provider and tenant attribution rules. Count input and output Token coverage per request so repeated observations for one request cannot hide missing data for another. Represent recorded zero charges and missing charges separately.

The board queries hourly statistics from midnight when opening today. For the week and month views, it queries daily statistics from the earlier of Monday or the first day of the month. Both views use the same daily result, including weeks that cross a month boundary. Reports in the same authorized scope reuse a cutoff within the polling interval. Each report derives its totals and chart from its buckets, and the browser reloads a cached period whose cutoff precedes a report it has already shown. Request history keeps its paginated interface for detail views.

## Consequences

The board stops fetching detail pages and individual days to build charts. Week and month can share a recent result within the same authorized scope. Deploy the gateway with the report view before updating the board. See the [usage board access rules](0005-scope-usage-board-by-provider.md) for authorization and cache requirements.
