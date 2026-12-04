# 0022. Scope managed Codex capabilities to the selected dispatch target

## Status

Accepted. Recorded 2026-12-04.

## Context

Managed Codex sends translated Chat requests and native Responses requests through official PlanSession or monitored OAuth. The routes can differ in which fields they accept. An attachment accepted in an ordinary message may have different support in a tool result. Routing can also select a different credential and model on retry.

## Decision

Build a `PlanRequestContext` on each attempt after the executor selects the route. Its model is the identifier sent in the body. Use the same context for `PreparePlanRequest` and `ValidatePlanPayloadRules`. This keeps client input and configured payload rules subject to the selected target's contract. The executor adapts the original payload, applies configured rules once, and checks changed bytes without rewriting them.

Evaluate opt-in capabilities by exact route, outbound model, incoming protocol, capability, and field position. Request options, instructions, message content, and tool output have separate positions. A missing match leaves the capability disabled. Use evidence from the applicable route, model, protocol, and position when adding an entry.

## Consequences

Each retry evaluates the selected target independently. The initial capability table is empty. Existing request and response behavior continues through the existing compatibility rules. The adapter helpers accept the target by value and carry no credentials or mutable per-request state between attempts.

[Capability lookup](../../internal/runtime/executor/helps/codex_plan_capabilities.go) · [Managed Codex executor](../../internal/runtime/executor/codex_plan_executor.go) · [Native tool replay](0014-preserve-native-codex-responses-tool-turns.md)
