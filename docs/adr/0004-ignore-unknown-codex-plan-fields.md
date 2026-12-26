# 0004. Ignore unknown request fields in the Codex Plan adapter

## Status

Accepted. Recorded 2026-11-29. Updated 2026-12-04 for nested Chat fields and route-specific validation.

## Context

OpenAI-compatible clients can add request fields before the Codex Plan adapter supports them. Rejecting those requests makes a client upgrade enough to break a working model connection. Passing the fields straight through leaves compatibility up to the destination endpoint.

## Decision

Chat Completions is the common external model interface. On monitored OAuth, the managed Chat adapter maps `max_completion_tokens` to Responses `max_output_tokens` and falls back to `max_tokens` for older clients. It also maps `top_logprobs`. Official PlanSession rejects explicit output limits and `top_logprobs` in Chat and native Responses. The adapter maps structured output, supported message roles (translating all Chat `system` messages—including leading ones—to `developer` items inside `input` rather than top-level `instructions`, because Codex upstream does not prefix-cache `instructions`), and tool calls to their Responses counterparts. Outbound managed Codex requests align `prompt_cache_key` in the JSON body with the `Session-Id` HTTP header (accepting caller `prompt_cache_key`, `Session-Id`/`Session_id`/`X-Session-Id`, session metadata, or a deterministic per-client fallback UUID) so repeated turns hit the same upstream cache shard and KV bucket. Known options that change behavior and have no supported mapping return a field-specific 400.

The Plan adapters ignore unknown top-level fields. Managed Chat also ignores unknown fields on recognized protocol objects, including message and content arrays and the nested `image_url` object. The value of an unknown field is ignored as a whole. User-defined JSON Schemas and tool arguments retain their own fields. Unsupported content types and known options without a supported mapping return a field-specific 400. Native GLM and DeepSeek Chat routes preserve the request fields for the upstream provider.

Managed Chat maps a user `image_url` part to an ordered Responses `input_image` item. The image must be an HTTP(S) URL or base64 image data URL, with optional `detail`. Managed native Responses also accepts this URL-based image shape. The [OpenAI Responses reference](https://developers.openai.com/api/reference/resources/responses/methods/create) and the [Codex wire protocol](https://github.com/openai/codex/blob/main/codex-rs/protocol/src/models.rs) define the upstream representation. [OpenAI's image input guide](https://developers.openai.com/api/docs/guides/images-vision?api-mode=chat) describes vision input token usage. Quota settlement continues to use the terminal token usage reported by upstream. A missing terminal usage record keeps the reservation pending.

Managed native Responses forwards ordered `input` items and tools after validating the request. It accepts direct functions, custom tools, namespaces with function and custom children, and web search. Responses Lite can carry these declarations in an `additional_tools` item. Clients can replay a `web_search_call` with its ID, status, and action. The adapter retains the standard tier, array input, `store: false`, and `stream: true` requirements. Unverified typed items return a field-specific 400.

Managed Codex applies its configured payload rules once after native Responses normalization or Chat translation. A read-only check validates the final payload before dispatch. Streaming delivers the upstream Responses events, including the completed search record. Quota admission and settlement use the existing managed execution path.

The request adapter and final check receive the same selected target for that attempt. Verified support for opt-in capabilities is scoped to that target and to the field position. [Managed Codex capability selection](0022-scope-managed-codex-capabilities-to-dispatch.md)

Validate known native options before filtering the root object. A non-null moderation request or conversation reference returns a field error. Clients submit their complete history in `input`. The adapter omits a valid `previous_response_id` and an empty native `prompt_cache_options` object. Options that require upstream evidence use the selected target's capability table. [Managed validation](0023-validate-managed-codex-options-and-media.md)

The Chat response keeps multipart text, refusals, and token usage. Token limits and content filtering produce the corresponding Chat finish reasons. On a successful stream, `include_usage: true` puts available usage in a separate chunk before `[DONE]`. Chat `include_obfuscation` controls gateway-produced SSE, and native Responses obfuscation requires upstream evidence. Accounting observes upstream usage independently of the client's streaming options.

The [Chat Completions reference](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create), [Chat streaming events](https://developers.openai.com/api/reference/resources/chat/subresources/completions/streaming-events/) and [Responses migration guide](https://developers.openai.com/api/docs/guides/migrate-to-responses) specify the public wire formats. Feature availability also depends on the Codex subscription endpoint and the selected model.

## Consequences

Clients can add optional fields to recognized Chat objects without breaking an otherwise valid request. Image forwarding preserves the original URL, detail setting, and position. The selected upstream model determines whether it can process the image. The API reference describes the accepted fields and the output limit.

## Implementation evidence

- [Chat request adapter](../../internal/runtime/executor/helps/codex_plan_chat.go) and [field compatibility tests](../../internal/runtime/executor/helps/codex_plan_test.go)
- [Managed execution and terminal events](../../internal/runtime/executor/codex_plan_executor.go), [verified Plan integration test](../../internal/runtime/executor/codex_plan_integration_test.go) and [Chat HTTP integration test](../../internal/api/codex_chat_contract_test.go)
- [Native Responses HTTP contract](../../internal/api/codex_responses_contract_test.go) and [Codex egress privacy](0012-strip-codex-location-at-egress.md)
