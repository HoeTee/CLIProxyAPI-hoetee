# 0019. Meter Ark PAYG embeddings in CNY

## Status

Accepted. Recorded 2026-12-03.

## Context

The personal Agent Plan confines embedding use to its supported tool scope. A public gateway needs the standard Ark API and an account approved for pay-as-you-go inference. The Ark workbench already owns connection and model configuration. Its first billing contract covers Seedream AFP. [Agent Plan use restrictions](https://console.volcengine.com/ark/region:cn-beijing/docs/agent-plan-personal-plan-overview) · [Ark workbench](0018-manage-ark-models-in-the-provider-workbench.md)

## Decision

Register a separate `ark-payg` protocol under the Ark workbench. Its `ark-payg.account-id` binds the standard Ark key to the CNY ledger and local monthly allocations. Keep a stable provider ID for access rules and history. Reject changes between billing modes and credential reuse across modes or PAYG account bindings. The management console labels the PAYG connection and budget in CNY.

Use the online `doubao-embedding-vision-251215` model family rate for the model and freeze a verified price version before dispatch. Both gateway routes send inference to `/api/v3/embeddings/multimodal`. Send one typed text item per input on the text route and return ordered vectors with zero-based indices. Send the ordered typed input together on the multimodal route and return one joint vector. Expose 1024 or 2048 dimensions, with float or Base64 little-endian float32 results. [Online model pricing](https://console.volcengine.com/ark/region:cn-beijing/docs/model-pricing#embedding-models) · [Model list](https://console.volcengine.com/ark/region:cn-beijing/docs/model-list) · [Multimodal embedding API](https://console.volcengine.com/ark/region:cn-beijing/docs/multimodal-vectorization-api)

Reserve the maximum allowed context at the applicable input rate per upstream call. Mixed inputs use the larger of the two rates for the reserve. Settle observed text and image input tokens at their own rates. A definite rejection before any charge releases the reservation and allows the existing credential retry policy. Stop after a partially billed batch and settle the portion with observed usage if the next call was definitely rejected. Keep ambiguous outcomes and missing or contradictory usage pending. The public gateway reports original client and tenant attribution through the shared SQLite history ledger.

## Consequences

Clients can select a stable text or joint model alias. A text batch of up to 64 items uses one upstream POST per item. Conservative reservations can block a request whose eventual charge would fit its allocation. Monthly reservations and historical charges stay scoped to CNY. An operator can run a privileged model probe from the configured connection. Probe requests incur upstream inference costs, and application billing enters client history through the public routes. Pending charge reconciliation requires independent upstream billing evidence.
