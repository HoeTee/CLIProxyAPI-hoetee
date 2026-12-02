# 0011. Persist usage board snapshots

## Status

Accepted. Recorded 2026-12-01.

## Context

The board previously ran grouped history and tenant activity queries when a visitor opened the page or changed the selection. A slow gateway query delayed the report. The data can be up to five minutes old for normal monitoring.

## Decision

Generate a snapshot at startup and every five minutes on the usage dashboard service. Reuse the gateway's existing hourly and daily summary views at one cutoff. Derive tenant activity from the daily call totals. Keep the original history data in the gateway.

Write the completed snapshot to a temporary file in the snapshot directory and atomically replace `latest.json`. Keep only the latest successful snapshot. Compose mounts a private named volume at `/var/lib/usage-dashboard`. The snapshot lives at `/var/lib/usage-dashboard/snapshots/latest.json`. A direct source run defaults to `usage-dashboard/data/snapshots/latest.json`.

Keep `/api/options`, `/api/usage`, and `/api/today` as the serving interfaces. Check the current monitoring scope before using a snapshot and match the snapshot to the authorized scope. Use the original report cutoff in `to`. Use `snapshot_generated_at` for publication time and `snapshot_stale` for an outdated result. Return `503 snapshot_pending` while a matching snapshot is unavailable. On a report generation failure, serve the last successful snapshot if the scope still matches.

## Consequences

Opening the dashboard and changing the period read prepared reports. The gateway permission check still runs during the request. A named volume lets the board reload a valid snapshot during restart. Snapshot data lives outside the published HTML and the image build context.
