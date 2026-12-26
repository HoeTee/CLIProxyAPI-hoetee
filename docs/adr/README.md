# Architecture decision records

These records explain significant choices in CLIProxyAPI and the constraints that shaped them. Each covers one decision and points to code or tests that describe its current implementation.

| Record | Decision | Status | Recorded |
| --- | --- | --- | --- |
| [0001](0001-isolate-codex-oauth-quota-pools.md) | Isolate managed Codex quota by OAuth account | Accepted | 2026-11-28 |
| [0002](0002-admit-requests-against-unresolved-reservations.md) | Admit requests against unresolved reservations | Accepted | 2026-11-28 |
| [0003](0003-publish-verified-provider-rate-snapshots.md) | Publish verified provider rate snapshots | Accepted | 2026-11-28 |
| [0004](0004-ignore-unknown-codex-plan-fields.md) | Ignore unknown request fields in the Codex Plan adapter | Accepted | 2026-11-29 |
| [0005](0005-scope-usage-board-by-provider.md) | Scope usage_board access by provider and tenant | Accepted | 2026-11-29 |
| [0006](0006-separate-free-codex-account-protection-from-local-week.md) | Separate Free Codex account protection from the local accounting week | Accepted | 2026-11-30 |
| [0007](0007-manage-oauth-providers-through-credential-records.md) | Manage OAuth providers through credential records | Accepted | 2026-11-30 |
| [0008](0008-validate-mounted-quota-plugins-before-dispatch.md) | Validate mounted quota plugins before dispatch | Accepted | 2026-11-30 |
| [0009](0009-retain-removed-user-usage-in-database.md) | Retain removed users' usage in the database | Accepted | 2026-11-30 |
| [0010](0010-aggregate-usage-board-reports-in-the-gateway.md) | Aggregate usage board reports in the gateway | Accepted | 2026-12-01 |
| [0011](0011-persist-usage-board-snapshots.md) | Persist usage board snapshots | Accepted | 2026-12-01 |
| [0012](0012-strip-codex-location-at-egress.md) | Strip structured location and client origin information from Codex egress | Accepted | 2026-12-02 |
| [0013](0013-serve-login-branding-before-authentication.md) | Serve login branding before authentication | Accepted | 2026-12-02 |
| [0014](0014-preserve-native-codex-responses-tool-turns.md) | Preserve native Codex Responses across tool turns | Accepted | 2026-12-02 |
| [0015](0015-meter-ark-seedream-afp.md) | Meter Ark Seedream image generation in AFP | Accepted | 2026-12-02 |
| [0016](0016-render-console-branding-with-the-document.md) | Render console branding with the document | Accepted | 2026-12-03 |
| [0017](0017-edit-ark-allocations-in-quota-console.md) | Edit Ark allocations in Quotas and allocations | Accepted | 2026-12-03 |
| [0018](0018-manage-ark-models-in-the-provider-workbench.md) | Manage Ark models in the provider workbench | Accepted | 2026-12-03 |
| [0019](0019-meter-ark-payg-embeddings-in-cny.md) | Meter Ark PAYG embeddings in CNY | Accepted | 2026-12-03 |
| [0020](0020-persist-ark-video-tasks-and-settlement.md) | Persist Ark video tasks and AFP settlement | Accepted | 2026-12-03 |
| [0021](0021-meter-ark-voice-at-terminal-results.md) | Meter Ark voice at terminal results | Accepted | 2026-12-03 |
| [0022](0022-scope-managed-codex-capabilities-to-dispatch.md) | Scope managed Codex capabilities to the selected dispatch target | Accepted | 2026-12-04 |
| [0023](0023-validate-managed-codex-options-and-media.md) | Validate managed Codex options and media before admission | Accepted | 2026-12-04 |
| [0024](0024-adapt-ark-agent-plan-full-modalities.md) | Adapt the Ark Agent Plan to every personal tier and modality | Accepted | 2026-12-07 |
| [0025](0025-bound-quota-journal-memory-and-billing-snapshots.md) | Bound quota journal memory and billing snapshots | Accepted | 2026-12-08 |
| [0026](0026-configure-official-rate-sources.md) | Configure official rate sources with built-in defaults | Accepted | 2026-12-08 |
| [0027](0027-structured-billing-columns-hourly-rollups-and-reader-recovery.md) | Index structured billing columns, hourly rollups, and reader panic recovery | Accepted | 2026-12-09 |
| [0028](0028-auto-track-glm-upstream-weekly-reset.md) | Auto-track GLM upstream weekly resets and align the five-hour window | Accepted | 2026-12-11 |
| [0029](0029-preserve-report-scope-and-cutoff.md) | Preserve report scope and cutoff across the console and usage board | Accepted | 2026-12-12 |

“Recorded” is the date the decision was documented. When a decision changes, link the replacement and mark the original as superseded.
