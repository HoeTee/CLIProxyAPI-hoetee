# 0011. Persist usage board snapshots

## Status

Accepted. Recorded 2026-12-01.

## Context

The board previously ran grouped history and tenant activity queries when a visitor opened the page or changed the selection. A slow gateway query delayed the report. The data can be up to five minutes old for normal monitoring.

## Decision

Generate a snapshot at startup and every five minutes on the usage dashboard service. Reuse the gateway's existing hourly and daily summary views at one cutoff. Derive tenant activity from the daily call totals. Populate each period's user list only with users who have recorded usage in that period (`calls > 0`, `input_tokens + output_tokens > 0`, or positive recorded charge), using `/v0/management/clients` only to enrich display names while preserving authorized historical identities and period totals, and apply the same filter when reading legacy persisted snapshots. Keep the original history data in the gateway.

Write the completed snapshot to a temporary file in the snapshot directory and atomically replace `latest.json`. Keep only the latest successful snapshot. Compose mounts a private named volume at `/var/lib/usage-dashboard`. The snapshot lives at `/var/lib/usage-dashboard/snapshots/latest.json`. A direct source run defaults to `usage-dashboard/data/snapshots/latest.json`.

Keep `/api/options`, `/api/usage`, and `/api/today` as the serving interfaces. Check the current monitoring scope before using a snapshot and match the snapshot to the authorized scope. Use the original report cutoff in `to`. Use `snapshot_generated_at` for publication time and `snapshot_stale` for an outdated result. Return `503 snapshot_pending` while a matching snapshot is unavailable. On a report generation failure, serve the last successful snapshot if the scope still matches.

The board displays and copies the report’s exclusive `to` timestamp in Beijing time, including seconds. A stale report keeps its original cutoff. Usage History can pin this value to reproduce the calendar interval. See [Report scope and cutoff](0029-preserve-report-scope-and-cutoff.md).

Only a loaded report can show a zero total. When the served dashboard has no report, hide the overview and explain whether credentials are missing, a snapshot is pending, the scope is empty or the service is unavailable. Clear selected report data when access is no longer configured. A directly opened HTML file keeps its offline snapshot label.

## Consequences

Opening the dashboard and changing the period read prepared reports. The gateway permission check still runs during the request. A named volume lets the board reload a valid snapshot during restart. Snapshot data lives outside the published HTML and the image build context.
