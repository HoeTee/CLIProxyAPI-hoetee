# 0004. Ignore unknown top-level fields in the Codex Plan adapter

## Status

Accepted. Recorded 2026-11-29.

## Context

OpenAI-compatible clients can add request fields before the Codex Plan adapter supports them. Rejecting those requests makes a client upgrade enough to break a working model connection. Passing the fields straight through leaves compatibility up to the destination endpoint.

## Decision

Chat Completions is the common external model interface. The managed Codex Chat adapter maps `max_completion_tokens` to Responses `max_output_tokens` and falls back to `max_tokens` for older clients. It maps structured output, supported message roles, and tool calls to their Responses counterparts. Known options that change behavior and have no supported mapping return a field-specific 400.

The Plan adapters ignore unknown top-level fields. The existing direct Responses route retains its request rules. Native GLM and DeepSeek Chat routes preserve the request fields for the upstream provider.

The Chat response keeps multipart text, refusals, and token usage. Token limits and content filtering produce the corresponding Chat finish reasons. On a successful stream, `include_usage: true` puts available usage in a separate chunk before `[DONE]`. Accounting observes upstream usage independently of the client's streaming options.

The [Chat Completions reference](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create), [Chat streaming events](https://developers.openai.com/api/reference/resources/chat/subresources/completions/streaming-events/) and [Responses migration guide](https://developers.openai.com/api/docs/guides/migrate-to-responses) specify the public wire formats. Feature availability also depends on the Codex subscription endpoint and the selected model.

## Consequences

Clients can send additional top-level fields without breaking an otherwise valid Plan request. Clients can rely on a field's behavior once the adapter documents support for it. The API reference describes the accepted fields and the output limit.

## Implementation evidence

- [Chat request adapter](../../internal/runtime/executor/helps/codex_plan_chat.go) and [field compatibility tests](../../internal/runtime/executor/helps/codex_plan_test.go)
- [Managed execution and terminal events](../../internal/runtime/executor/codex_plan_executor.go), [verified Plan integration test](../../internal/runtime/executor/codex_plan_integration_test.go) and [Chat HTTP integration test](../../internal/api/codex_chat_contract_test.go)
