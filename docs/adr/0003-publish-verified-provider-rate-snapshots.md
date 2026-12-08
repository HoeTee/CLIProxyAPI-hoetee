# 0003. Publish verified provider rate snapshots

## Status

Accepted. Recorded 2026-11-28.

2026-11-29 update. Record the refresh schedule, the DeepSeek calendar check, and the management console entry point.

2026-12-08 update. Allow validated runtime overrides for official rate source URLs and the optional AI rate-parser endpoint while keeping the built-in official URLs as defaults. See [0026. Configure official rate sources with built-in defaults](0026-configure-official-rate-sources.md).

## Context

An upstream provider may list a model before CLIProxyAPI has a verified rate for it. Official pricing pages also change shape. A GLM document could download successfully while synchronization failed to validate its rate table. Updating the catalog under either condition can create incorrect charges or interrupt models with known rates.

## Options considered

- Maintain rates entirely in the binary. This makes updates predictable and requires a new release whenever the official rate or model list changes.
- Publish values as soon as a parser or extraction model returns them. This reduces time to availability. A changed document or incorrect extraction can silently change what users are charged.
- Validate candidate catalogs against the official source and publish a versioned snapshot. This permits runtime updates and keeps a known rate available when a refresh fails. New models may have to wait for a verified rate.

## Decision

Use official provider documents as the basis for rate synchronization. Use the provider-specific parser or configured extractor to produce candidate rates. Validate the candidate and its source evidence in code, including rates required by previously verified models. Persist the new catalog before publishing it to the running meter.

If download, parsing, extraction, validation or persistence fails, retain the last verified catalog and report the failure. Require an applicable verified rate for managed admission, including a verified bootstrap rate where available. An upstream model listing alone cannot make a model billable. Keep the rates captured for each attempt available for settlement.

The standalone service loads existing snapshots, then checks official sources in the background at startup and every 24 hours. The checks cover Codex Personal, Codex Business, GLM Coding Plan, and DeepSeek. Manual and scheduled refreshes share the same validation and publication path. The management view exposes the latest check, latest successful check, and refresh error. Home-managed instances skip local scheduling.

Quotas and Allocations shows official rate status and manual refresh consistently across managed providers. The dashboard inventory lists the public model IDs registered for each provider in the gateway. GLM model discovery can read the verified catalog as a fallback when the upstream model endpoint is unavailable.

The DeepSeek peak and off-peak calculation uses a separately configured holiday calendar. Check coverage once at startup and validate it again at dispatch so a long-running service can handle expiry. Maintain calendar dates from verified sources through configuration.

Ark joins the same persisted store and daily check when an Agent Plan upstream is configured. A successful check verifies the current official Seedream row for 48 hours. Ark publishes its rate status and refresh control on the upstream's details page. [Ark AFP accounting](0015-meter-ark-seedream-afp.md)

## Consequences

Known models can continue using their verified rates during a failed refresh. Newly discovered models without a verified rate remain unavailable for managed calls. A source that removes a previously verified rate can cause synchronization to reject the whole candidate, so operators must be able to see the failure and its reason.

## Implementation evidence

- [Startup checks and scheduling](../../internal/api/server_official_rate_checks.go) and [scheduler and calendar tests](../../internal/api/server_official_rate_checks_test.go)
- [GLM synchronization and publication](../../internal/glmrates/store.go) and [retention and validation tests](../../internal/glmrates/catalog_test.go)
- [Codex and DeepSeek rate catalogs](../../internal/providerrates/store.go) and [failure and restart tests](../../internal/providerrates/store_test.go)
- [Per-attempt quota policy and rates](../../internal/runtime/executor/helps/managed_quota.go) and [rate verification](../../sdk/quotameter/pricing.go)
