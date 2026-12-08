# 0026. Configure official rate sources with built-in defaults

## Status

Accepted. Recorded 2026-12-08.

Extends [0003. Publish verified provider rate snapshots](0003-publish-verified-provider-rate-snapshots.md).

## Context

[ADR 0003](0003-publish-verified-provider-rate-snapshots.md) introduced verified, persisted official rate snapshots synchronized from provider documentation pages and an optional AI rate-parser helper. Initially, every official pricing document URL and the helper endpoint were hardcoded constants inside `internal/providerrates` and `internal/glmrates`, and catalog validation rejected any source string that did not exactly match those constants.

In practice, providers occasionally rename documentation paths, move pricing pages, or require operators in restricted networks to route rate checks through an approved internal HTTPS mirror or a custom OpenAI-compatible extractor endpoint. Hardcoding all seven URLs forced a binary rebuild for any URL relocation or mirror override, even when the document format and validation rules remained unchanged.

## Options considered

- **Keep all source URLs hardcoded in binaries.** Simplest provenance check, but forces a new release whenever a vendor relocates a pricing URL or an operator uses a verified mirror.
- **Allow arbitrary unchecked URLs and unrestricted redirects.** Maximizes flexibility, but exposes the gateway to SSRF, cleartext tampering, credential-bearing URLs, and silent cross-origin redirects.
- **Keep built-in official URLs as defaults while allowing validated overrides in configuration and the management console.** Preserves zero-config behavior for standard deployments while letting operators adjust URLs without rebuilding, and keeps strict URL validation, redirect origin rules, and full candidate rate verification intact.

## Decision

Add an optional top-level `official-rate-sources` configuration block in `config.yaml` covering all six provider rate sources (`codex-personal`, `codex-business`, `deepseek`, `glm-coding-plan`, `ark-agent-plan`, `ark-payg`) plus the optional AI rate-parser helper endpoint (`extractor-url`, with `DEEPSEEK_EXTRACTOR_URL` as an environment fallback). Every omitted or empty field defaults to the built-in official URL.

Enforce strict URL safety at configuration validation, store mutation, and management API write time:

- Require `https://` URLs, permitting `http://` only for loopback hosts (`localhost` or loopback IP) for local mirrors and tests.
- Reject embedded userinfo credentials, fragments, control characters, whitespace, and oversized URLs.
- Keep redirect protections intact (`providerrates` refuses redirects; `glmrates` restricts redirects to the same configured host and scheme).
- Validate persisted snapshots against valid source URLs on load so existing verified catalogs survive restarts across default or custom URLs, and require newly published candidates to match the active configured source URL before persisting.

Apply `official-rate-sources` to both rate stores at startup and on every config reload. Expose `GET` and `PUT /v0/management/official-rate-sources` (supporting partial updates, empty-string reset to built-in default, and Home-managed HTTP 409 protection), surface active `source`, `configured_source`, and `default_source` fields in official rate statuses, and provide an inline "Source URL" editor Sheet on every Official Rates card in Quotas and Allocations (Codex, GLM, DeepSeek, Ark Agent Plan, and Ark PAYG).

## Consequences

- Standard deployments require no new configuration and continue fetching the built-in official URLs.
- Operators can update relocated vendor pricing URLs, point to internal HTTPS mirrors, or customize the optional AI rate-parser endpoint at runtime via `config.yaml` or the management console, and reset any field to its built-in default with one click.
- Candidate parsing, structural verification, baseline model checks, and retention of the last verified catalog on failure remain unchanged; an override URL cannot publish unverified or malformed billing rates.

## Implementation evidence

- [Configuration schema and URL validation](../../internal/config/official_rate_sources.go) and [config validation tests](../../internal/config/official_rate_sources_test.go)
- [GLM configurable source and extractor URLs](../../internal/glmrates/store.go) and [GLM source tests](../../internal/glmrates/store_sources_test.go)
- [Codex, DeepSeek, and Ark configurable sources](../../internal/providerrates/store.go) and [provider source tests](../../internal/providerrates/store_sources_test.go)
- [Server startup/reload wiring](../../internal/api/server_reload.go), [management API handler](../../internal/api/handlers/management/official_rate_sources.go), and [API tests](../../internal/api/handlers/management/official_rate_sources_test.go)
- [Quota console source editor Sheet](../../internal/api/client_quota_panel.js), [Ark official rates card integration](../../internal/api/ark_upstream_panel.js), and [UI tests](../../internal/api/client_quota_panel_unification_test.go)
