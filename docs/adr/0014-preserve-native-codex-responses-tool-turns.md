# 0014. Preserve native Codex Responses across tool turns

## Status

Accepted. Recorded 2026-12-02. Updated 2026-12-04 for tool result validation.

## Context

Managed Codex also serves clients that call Responses directly. A conversation can declare tools in the first request, add tools between messages in Responses Lite, and replay a completed web search in a later request. Translating these requests through the Chat representation would lose where tools were introduced and the typed records needed for continuation. Passing the whole body through would allow upstream request shapes before their compatibility and accounting behavior are understood.

## Decision

Normalize and validate native Responses directly in the managed Codex adapter. Preserve the order of supported input items. Keep tool declarations in top-level `tools` or the original `additional_tools` item, and retain the ID, status, and action of replayed `web_search_call` records. Return the upstream Responses stream so the client can replay the completed search record. The client supplies the continuation history.

Accept string and ordered content-array outputs for `function_call_output` and `custom_tool_call_output`. Keep existing replay metadata, including `call_id`, `id`, `status`, and `phase`. Validate URL-based images and inline file fields using the same rules as for ordinary message content. Errors identify the result part under `input[i].output[j]`. A position-specific capability is required to forward inline PDFs. [Managed validation](0023-validate-managed-codex-options-and-media.md)

Keep the Chat Completions request format and its JSON and SSE responses. Both protocols share provider selection, quota admission, and settlement. Apply configured payload rules after normalization, then validate the finalized request before dispatch. The separate egress policy governs structured location and origin information. [Chat adapter compatibility](0004-ignore-unknown-codex-plan-fields.md), [Codex egress policy](0012-strip-codex-location-at-egress.md)

## Consequences

Native clients can replay supported tool turns without a gateway conversation store. The adapter rejects unsupported typed items with a field-specific 400. Expanding the supported types requires upstream capability evidence and verification of any changes to accounting.

## Implementation evidence

- The controlled acceptance fixtures replay both tool output types on both managed routes and assert ordered outbound media, field-specific rejection, and unchanged Credits attempts for rejected input. [Managed HTTP acceptance](../../internal/api/codex_compat_acceptance_test.go)

- The controlled fixture against integration commit `9e02d02ee` exercised the HTTP and Codex CLI clients. Each completed three requests with one transport retry, totaling 3,790 Tokens and 0.16950 Credits. Its usage-history and dashboard checks verified user and provider attribution. [Fixture and expected totals](../../test/fixtures/native_codex_responses/README.md), [gateway contract tests](../../internal/api/codex_responses_contract_test.go)
- A Business probe against worker commit `327108dc5` returned HTTP 200 for Lite tool declarations with `reasoning.context=all_turns`, direct function calling, Responses web search, and replay of a completed search call. The same Lite probe returned 400 when that context field was omitted. These results cover the tested account and model. The separate Alpha Search route returned 403 through the production gateway guard. A direct Business upstream call to Alpha Search returned 200. [Business probe](../../internal/api/codex_responses_contract_test.go)
