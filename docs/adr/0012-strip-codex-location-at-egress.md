# 0012. Strip Codex location at egress

## Status

Accepted. Recorded 2026-12-02.

## Context

Codex can attach structured search location to a tool declaration and send client origin information in transport headers. Configured payload and header rules can write the same fields. Search history can be replayed on later requests.

## Decision

Apply the policy to managed Codex Responses, managed Chat, and the standalone Codex Alpha Search forwarding route. Validate recognized search structures before dispatch, including the declarations inside `additional_tools`. Remove `request_country` and remove location values from search declarations, replayed web search records, and Alpha Search commands. Send `user_location: {"type":"approximate"}` on Responses web search declarations. Public Responses uses this shape to avoid the default US search location. The Business Codex backend also accepts it.

Remove client origin IP and geolocation headers after credential custom headers merge on each attempt. Clean structured Codex turn metadata and drop metadata headers whose JSON cannot be interpreted. Clean source headers before variable expansion so a custom header cannot copy the original location or IP under another name.

Apply payload rules after normalization. Validate the configured payload before dispatch and reject any structured location reintroduced by a rule or a rule that removes the required type-only location object.

## Consequences

Search queries and prompts can still name places explicitly. The upstream receives the gateway network connection. The policy runs on retries and keeps native search results available for replay.

## Implementation evidence

- [Header and Alpha Search policy](../../internal/runtime/executor/helps/codex_privacy.go) and [native Responses tool handling](../../internal/runtime/executor/helps/codex_plan_responses.go)
- [Gateway HTTP and retry tests](../../internal/api/codex_responses_contract_test.go) and [Alpha Search route tests](../../internal/api/server_test.go)
