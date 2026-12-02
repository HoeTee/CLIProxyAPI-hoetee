# 0009. Retain removed users' usage in the database

Accepted. Recorded 2026-11-30.

The user inventory and allocation pages read active configuration. Usage reports read persisted request and billing records. Removing an identity therefore requires revoking its credential and changing what the reports expose while keeping the historical facts intact.

The existing client patch accepts an explicit removal action with a configuration revision. It records the removed client ID in SQLite, removes the profile and allocations from configuration, and revokes the key from both client and legacy key lists. The removal takes effect in reports after the gateway publishes the new identity directory. This keeps the current view consistent if the config save or reload fails after the SQLite write. Administrators can register the same ID again with a fresh key and new settings. An empty key inventory remains authenticated after removal.

History report queries exclude removed IDs while they have no current registration. Registering an ID again makes its retained usage visible in the console and to the holder of the new key. The usage board refreshes its cached roster and reports when the runtime client registrations change, including when an ID comes back with a new key. Operators can query the SQLite facts directly at any time. Retained records follow the existing retention policy.

Batch removal uses the existing user and tenant edit routes in order. Each request uses the previous saved revision. The console stops at the first failed change and refreshes the inventory. A tenant can be removed after its members have been moved or removed. The default tenant is reserved.

Bulk provider access uses the same revision sequence and updates only `allowed_providers`. Grant and revoke build a separate allowlist for every selected user. An unrestricted user who loses one provider keeps access to other registered providers and requires explicit grants for future providers. Block a revocation that cannot be expressed as a nonempty allowlist. Reload the identity list after a partial save. The operation keeps the user's credential, allocations, and historical usage.

The Excel import form and results can stay open while users are removed. The console serializes import and removal writes. Once a removal succeeds, the console drops its revoked key from the displayed import results and keeps the original import count.
