# 0007. Manage OAuth providers through credential records

## Status

Accepted. Recorded 2026-11-30.

## Context

The provider inventory listed verified Codex Plan registrations by the fallback name `codex`. Those registrations had no row in Auth Files because they live in a protected store. Administrators could see advertised models without a corresponding connection to disable or remove.

## Decision

Use Auth Files to manage connected OAuth providers. Show the provider identity on each credential and open its settings from the card's gear. Use the stored credential or registration ID for updates. Keep onboarding in OAuth Login and API-key configuration in API Upstreams.

When authorization saves a credential and provider setup requires attention, show the saved status and link to the credential in Auth Files. The operator can complete the settings using the saved credential.

When completing setup from Auth Files, save the provider policy before writing the completed credential profile. Publish the completed profile after it is stored so config reloads cannot replay an intermediate pending profile.

Return a metadata row for each protected Plan registration in the existing Auth Files read response. The protected store remains the source of the Plan registration. Keep the Plan prefix, editable name, and disabled state on that registration. Existing unnamed registrations keep their routing names until an administrator edits the prefix. Plan registration operations use the protected management route, with identity verification required for runtime publication.

## Consequences

The same registration appears after restart. Disabling or removing it withdraws its models. Existing quota bindings and history stay available for audit or reconnection. The Auth Files response exposes the connection status and metadata needed by the console. The Plan access token, refresh token, and ID token stay in protected storage.

Existing API-key and file-based OAuth clients continue using their management routes. The public model and request formats continue to follow the existing compatibility contract.

Use the same searchable exclusion picker in API Upstreams and in the editor for file-based OAuth credentials. The picker uses upstream model IDs. The dashboard inventory reads public IDs from the registry. Existing exact exclusions and wildcard rules stay editable. Channel-wide aliases and exclusions stay under Advanced options in Auth Files.

## Implementation evidence

- [Plan registration storage](../../internal/auth/codex/plan_auth.go)
- [Credential inventory](../../internal/api/handlers/management/auth_files.go)
- [Plan publication and removal](../../sdk/cliproxy/service_plan.go)
