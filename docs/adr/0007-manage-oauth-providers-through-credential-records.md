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

Align file-based OAuth credential settings in Auth Files with the OpenAI Compatible editor Sheet (`size="lg"`, provider name, 2-column prefix + `priority`, `disabled` and `disable_cooling` toggles, exposing `disable_cooling` and `model_aliases` on `GET /v0/management/auth-files` and validating `priority`/`disabled`/`disable_cooling`/`model_aliases` on `PATCH /v0/management/auth-files/fields`), while keeping Protected Plan credentials on their compact `md` Sheet with registration-owned `model_aliases`. Use endpoint-driven manual model selection (`selected_models`) in an OpenAI-compatible-style collapsible Custom Models section for file-based Codex OAuth credentials, backed by single-account live upstream discovery (`POST /v0/management/auth-files/models/refresh` and `GET /v0/management/auth-files/models?source=upstream`). Legacy Codex OAuth credentials with no `selected_models` configured continue publishing their full upstream catalog (and honoring any legacy `excluded_models`) until an explicit selection is saved; clearing `selected_models` restores that default. Exclusive credential-level `model_aliases` (`fork: false`, `force-mapping: true`, public `display-name`) combine with the provider `prefix` as `<prefix>-<alias>`, suppress channel-wide aliases for the same upstream ID, hide raw upstream model names in public catalogs and JSON/SSE responses, reject collisions case-insensitively without falling back to raw names, and keep canonical upstream base IDs authoritative for official rate matching and settlement. For non-Codex OAuth credentials and API upstreams, keep the searchable exclusion picker with upstream model IDs and custom wildcard rules. The dashboard inventory reads public IDs from the registry. Channel-wide aliases and exclusions stay under Advanced options in Auth Files.

Each reauthorizable OAuth card exposes a single smart credential-update action: it attempts silent refresh first (failing fast on permanently invalidated refresh tokens such as `refresh_token_invalidated`, `refresh_token_reused`, `invalid_grant`, or `token_revoked` with `requires_relogin: true`), and automatically launches pre-bound in-place OAuth re-login when silent refresh is unsupported or permanently invalidated; Protected Codex Plan cards promote reauthorization directly onto the card, keep existing registration name and prefix read-only during reauthorization, and route `deployment_pending` follow-ups straight to the card's deployment confirmation section. Both ordinary OAuth and Protected Codex Plan flows provide explicit cancel actions that release server-side pending sessions and provider-name reservations, and starting another OAuth login cancels prior post-success auto-clear timers. Re-starting targeted reauthorization for the same `auth_id` supersedes and cancels any prior pending OAuth session and reservation for that same `auth_id` (while still returning HTTP 409 when a different authorization claims the same provider name or prefix), and callback-setup failures release reservations immediately. Targeted reauthorization validates target existence, provider match, and workspace/member identity before writing anything to storage (rejecting unverifiable Kimi/Kimi AI re-login targets rather than blindly overwriting) so wrong-account sign-ins perform zero writes, preserves provider settings, `model_aliases`, quota pools, ledgers, and user permissions/allocations across same-account rotation, invalidates stale quota-card 401 caches and cached model modals after credential or alias edits, and clears obsolete authentication-related quota monitor backoff and cached 401 rejections only upon actual credential rotation while allowing one serialized automatic silent 401 refresh on managed Codex calls.

## Implementation evidence

- [Plan registration storage](../../internal/auth/codex/plan_auth.go)
- [Credential inventory](../../internal/api/handlers/management/auth_files.go)
- [Plan publication and removal](../../sdk/cliproxy/service_plan.go)
