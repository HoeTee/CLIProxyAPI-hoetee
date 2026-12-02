# 0013. Serve login branding before authentication

## Status

Accepted. Recorded 2026-12-02. [ADR 0016](0016-render-console-branding-with-the-document.md) replaces the login rendering decision and preserves the API contracts in this record.

## Context

The console renders the login page before the browser has a management credential. Existing deployments store a sidebar title and console logo. Administrators need to edit those values alongside the login title, logo and artwork text.

## Decision

Edit the settings together in Version Information. Authenticated reads and writes use `/v1/management/console-branding`. Preserve the two-field read and write contract on the legacy endpoint, including when a legacy client saves after an upgrade.

Serve the login title, resolved login image and three artwork lines from `GET /management/branding` without authentication. Return an explicit field allowlist and bypass caches. The login page uses the title and artwork built into the bundle when the corresponding values are empty. A missing login image inherits the console logo and falls back to the bundled logo when both are empty. Persist the fields in the existing console branding configuration.

## Consequences

Fresh sessions see saved branding before entering the management key. Restarts use the same values from configuration. The public endpoint is available only when the management panel is enabled and Home mode is off.
