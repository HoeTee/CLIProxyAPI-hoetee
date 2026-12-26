# 0017. Edit Ark allocations in Quotas and allocations

## Status

Accepted. Recorded 2026-12-03.

## Context

Ark image admission already reads the user's AFP allocation from `ark-plan.monthly-allocations`. The upstream editor used to submit the entire allocation map along with credentials and model settings. An open form could restore stale allocations when the operator saved a credential or model change.

[Ark Seedream metering](0015-meter-ark-seedream-afp.md) defines the billing and admission rules.

## Decision

Open Ark quotas by stable provider ID. Give the quota page a dedicated authenticated command to change one user allocation. The command compares the expected saved value with the current value under the existing configuration write lock. A decimal string sets the value and JSON `null` removes it. Zero is a set allocation. A successful response confirms that the saved value was applied to the running gateway.

An open editor tracks its user and provider across background reads. The first edit captures the expected allocation or policy revision, and manual upstream reads never silently advance that revision past unsaved policy edits. Concurrent updates require an explicit choice to load saved values or keep the edits against the reviewed version. All managed quota allocation lists (Codex, GLM, DeepSeek, and Ark) share one cross-page `Select all` / `Deselect all` toggle over eligible filtered rows with contextual bulk actions; GLM flags single-window allocations as incomplete rather than active, DeepSeek reports an unset shared ceiling explicitly, Ark surfaces monthly ledger read failures as unavailable rather than zero and blocks saving `deny` without IAM credentials, and carried selections with zero eligible recipients stay on the list with skip reasons rather than auto-opening an empty bulk Sheet. Bulk preview accounts for the original selection, lists skipped IDs with reasons and shows the exact distribution across eligible users. A new selection or allocation version invalidates the preview.

Compatibility provider writes and the raw management YAML editor carry forward the current allocation map for matching provider IDs. New providers start with no allocation through these management routes. An existing YAML installation still loads its allocation map at startup. User removal also deletes the user's allocations.

Use API Upstreams for the account binding, credentials, model names, and public aliases. Existing Ark records retain their ID and appear under Volcengine Ark. A regular compatibility record needs a separate Ark provider to use the dedicated protocol and credentials. [Ark workbench](0018-manage-ark-models-in-the-provider-workbench.md)

Present the last successful quota observation and the last refresh result separately. The daily and monthly upstream windows apply to image admission. Weekly and five-hour windows are reference values. Local allocations use calendar months in Asia/Shanghai. Manual reads and background renewal use the same per-account refresh and the same expiry policy.

## Evidence

- [Ark Seedream gateway fixture](../../internal/api/ark_seedream_e2e_test.go)
- [Ark renewal fixture](../../internal/api/server_ark_quota_refresh_test.go)
- [Browser fixture](../../test/fixtures/ark_seedream/browser.mjs)
