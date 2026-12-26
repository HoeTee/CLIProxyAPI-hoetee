# 0001. Isolate managed Codex quota by OAuth account

## Status

Accepted. Recorded 2026-11-28.

## Context

A single Codex quota policy could bind only one upstream account even when the administrator connected both a personal and a Business workspace. The same email can appear on both. Display names and model prefixes are editable, while the identity used to associate allocations and ledger entries must survive those edits.

## Options considered

- Keep a single Codex quota pool and switch its OAuth binding. This keeps one policy to administer. It prevents simultaneous allocation against independent upstream accounts and makes the binding change affect everyone on the pool.
- Give each distinct managed Codex OAuth account a stable provider and pool identity. This allows simultaneous use at the cost of separate setup, allocations and accounting for each connection.

## Decision

Give each distinct managed Codex OAuth account its own provider identity, budget, user allocations and ledger binding. Use the upstream account and workspace membership to distinguish connections. Preserve the existing pool when the same upstream identity is connected again.

Keep the provider name and optional public model prefix editable. Validate namespace conflicts before accepting a change and report the existing owner. When adopting an existing Codex policy, preserve its accounting identity and ledger.

Publish the billing `unit` on the existing provider overview. Resolve it with the same gateway rule used for settlement. The usage board selects the configured unit for each provider and displays the corresponding settled charges. A provider rename does not change its unit or combine its balance with other pools.

Dashboard, Quick Start and user management open rates and quotas with the registered provider ID. Quick Start carries the selected catalog provider, model and operation in the current history entry. It keeps typed addresses and manual model IDs local to the form. An empty directory offers OAuth and API upstream setup.

## Consequences

Personal and Business connections can run side by side even when their labels show the same email. Renaming a provider preserves its budget and accounting history. Changing its prefix can change the public model IDs clients use.

Administrators allocate quota separately for each pool. An unused allocation in one pool is unavailable to clients of another pool.

Free OAuth pools with an explicit upstream permission state can use a local accounting week when the account has no weekly window. The account and ledger bindings remain the same. [Free Codex accounting](0006-separate-free-codex-account-protection-from-local-week.md)

In management Usage History, a named pool scopes the summary by its accounting identity. The user comparison uses that scope and groups requests by user and historical tenant. Rows in the summary retain the recorded provider, which can be the protocol name.

Provider selectors follow current registrations. Deleting the last credential associated with a named OAuth provider removes it from the current inventory. Its pool settings and historical records remain available for reconnection and audit. An OAuth credential that is still present can be registered and disabled at the same time.

The Auth Files page also lists protected Codex Plan registrations. Editing a Plan name or prefix uses the existing registration ID. Removing the local registration leaves any associated pool and accounting history in place. [OAuth credential lifecycle](0007-manage-oauth-providers-through-credential-records.md)

The management comparison displays recorded charges alongside requests and Tokens. It uses the configured provider unit and groups charges by historical user or time bucket within the selected query.

## Implementation evidence

- [OAuth onboarding and pool binding](../../internal/api/handlers/management/oauth_onboarding.go)
- [Codex pool identity and configuration](../../internal/config/codex_pools.go)
- [Independent budgets, duplicate accounts, renames and namespace conflicts](../../internal/api/handlers/management/codex_oauth_providers_test.go)
- [User comparison for selected pools](../../internal/api/tenant_panel_test.go)
