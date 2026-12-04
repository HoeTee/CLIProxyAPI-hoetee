# 0023. Validate managed Codex options and media before admission

## Status

Accepted. Recorded 2026-12-04.

## Context

Managed Codex could silently drop a known Responses option before validation. Native tool outputs also bypassed the media checks applied to ordinary messages. A payload rule can add an unsupported field after the client request has passed validation.

## Decision

Check known options before filtering native Responses input or translating Chat. Use the selected target's contract on every attempt. Apply payload rules once to the adapted body. Check changed output without rewriting it. A violation returns HTTP 400 with `invalid_request_error` and the affected field path before the attempt sends a generation request or reserves Credits. An earlier attempt keeps its own accounting if a retry selects a route that rejects the request. [Dispatch capability selection](0022-scope-managed-codex-capabilities-to-dispatch.md)

| Setting | Official PlanSession | Monitored OAuth |
| --- | --- | --- |
| Output token limits | Reject explicit Chat and native limits. | Map Chat limits to `max_output_tokens` and preserve the native field. |
| `top_logprobs` | Reject explicit Chat and native values. | Keep the Chat mapping and native client filtering. Reject native rule injection. |
| Moderation, persisted conversation, audio, file or tool search | Reject unsupported values by field. | Reject unsupported values by field. |
| Inline PDF, image context compression, native SSE obfuscation, context compaction, explicit cache options and breakpoints | Require evidence for the exact route, outbound model, incoming protocol, and field position. | Apply the same evidence requirement. |

Use one media validator for native message content and tool output. Keep ordered text and URL-based images and preserve tool replay metadata. File IDs, remote file URLs, and audio inputs return a field error. Chat maps user image parts to native input images. Flattened system instructions cannot retain a cache breakpoint.

## Evidence and consequences

The production opt-in table starts empty. Controlled adapter tests confirm that an exact test-only PDF capability preserves the synthetic file's bytes and position. To enable PDF for a route, verify the selected model reads the known phrase from a synthetic file in each supported position. For compaction, verify second-turn replay. For native obfuscation and explicit caching, verify the requested behavior in upstream output or usage. Verify all applicable billing fields before enabling a capability. [Media tests](../../internal/runtime/executor/helps/codex_plan_media_test.go)

The controlled HTTP fixtures verify both managed routes, rule-injected violations, retry selection, and terminal accounting. A successful attempt settles once from reported input, cached input, and output tokens. Missing billable usage leaves a pending attempt. [HTTP and Credits acceptance](../../internal/api/codex_compat_acceptance_test.go)
