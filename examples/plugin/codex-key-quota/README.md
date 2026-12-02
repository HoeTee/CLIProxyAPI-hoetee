# Codex weekly Credits quota

The managed Codex route meters Credits directly, with one configured weekly pool and stable client allocations. Disabled clients retain their allocation. Missing or zero client allowances deny access. Pro $100 does not create a local five-hour pool, and its subscription price is not converted to an invented weekly Credits capacity.

Configure `clients[].quotas.codex.weekly-credits` and `plugins.configs.codex-key-quota.weekly-credits` as decimal strings with at most nine fractional digits. Account and pool IDs, the verified weekly anchor, journal path, reservation, and account-protection policy belong to the provider configuration. All allocations must fit within the shared capacity. Actual upstream package status is an independent gate; expired or unavailable state stops admission.

The core v2 journal persists a reservation before every upstream attempt. Known costs settle even on failed requests. Missing usage remains pending across restart, and completion cannot release liability before settlement. Fixed-point amounts, frozen rates, cumulative revisions, and exclusive writer locking prevent float drift, repricing, double charging, and multiple writers.

Official Plan connections are separate from legacy CLI imports: dynamic registration, PKCE, state/nonce, JWKS signature checks, direct-use scope, and deployment applicability are verified independently. Official HTTP inference uses Responses with `store=false` and `stream=true`. Chat is an explicit adapter, and unsupported fields are rejected.

Legacy USD configuration and ledgers remain migration inputs only. Do not multiply old USD by a coefficient, initialize existing liability to zero, or reuse an old-format journal for v2. Back up and reconcile configuration, ledgers, and unresolved attempts before switching. No automatic purchase or paid API fallback is performed.

Build the nested module for the deployment target using `go build -buildmode=c-shared`; the main binary and plugin must support accounting contract v2. See [README_CN.md](README_CN.md) and the root configuration example for concrete fields and Docker build commands.