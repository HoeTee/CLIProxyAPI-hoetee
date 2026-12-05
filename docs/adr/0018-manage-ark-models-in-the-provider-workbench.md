# 0018. Manage Ark models in the provider workbench

## Status

Accepted. Recorded 2026-12-03.

## Context

The console displayed Ark configuration in a page-top Image generation section and counted the same connections under OpenAI Compatible. The image entry grew around the first Seedream integration. Embeddings, video, and speech need the same provider identity, permission checks, and accounting while using different protocols or usage measures.

## Decision

Keep `ark-agent-plan` connections in `openai-compatibility` and project them into a Volcengine Ark group in the console. The Workbench owns the provider list and resource panel. Its existing Sheet owns editing and tests. A new Ark connection can save without models and publish a model after it is configured. Existing records appear in the group with their current IDs, model names, public aliases, and plan bindings.

Show the four model category filters in the toolbar before any connection exists. The toolbar opens the selected category. A connection's Add model action starts from that connection when it can serve the selected operation. Global New opens the same Sheet and also supports creating a connection on its own. The Sheet defaults to a usable registration for the operation's protocol or presents the fields for a new connection. Keep the model ID and alias draft by operation and new connection fields by billing protocol. Refresh the model list after a model save and return focus to the originating control when the Sheet closes.

Keep account and quota administration fields out of the routine Sheet. An Ark create through the compatible-provider API assigns and saves an opaque account ID when the request omits the billing settings. When a credential already belongs to a registration for that protocol, select that registration to keep its account binding. An inference key does not identify the upstream billing account across different keys. Routine patches omit advanced settings. Replacing the primary key changes the first credential's key in the saved config while keeping its metadata and every additional credential. Existing defaults for quota observation and admission apply to new Plan bindings.

Connection saves patch the fields changed since opening the Sheet. Another editor can save a different connection field or replace the first key without undoing those changes. A saved first key stays masked until the operator chooses to replace it. An older connection with an empty first slot can save other fields, and the operator can fill that slot with a key. Model saves patch the list for a stable provider ID and compare the original list under the same lock as the save. A stale model save returns 409. Both writes retain the latest allocations in the connection's billing unit. Management saves edit a separate copy of the runtime configuration. The editing copy follows the latest saved file while an earlier reload finishes. Requests can read the current runtime snapshot while a save publishes its replacement. The quota page owns allocation edits, upstream quota refresh, and official rate sync.

Validate model operations on config load and save. Dispatch and retry select a compatible credential for the public model and operation. Publish a model operation in the console after the gateway implements its public route, credential check, management test, and billing. The editor can check the catalog for a saved connection. Run inference probes from the saved model row and report the catalog, authentication, upstream quota, and inference results separately. Show usable keys in the probe and send their original slot indices even when earlier slots are empty or disabled.

Offer Test, Edit, and Disable or Enable on each Ark model row. Put the public alias and upstream ID together and let both wrap. On narrower panels, place status and actions below the identifiers. Save `models[].disabled` through the same revision-checked model list and confirm after the gateway applies it. An omitted flag enables the model. Keep the row and its public name reserved in the configuration. The model hash changes on toggle so the watcher republishes the active inventory. The registry omits disabled rows, and dispatch and retry check the row's availability for the requested operation.

Send the public model alias with each console inference probe so a saved row can be resolved even if multiple rows share an upstream ID and operation. An upstream-ID-only probe can still use an enabled model when every matching row is enabled. If a matching row is disabled, require an enabled public alias. Model state leaves the connection's grant, quota, credentials, and historical usage intact.

## Consequences

Stock OpenAI Compatible still uses its own Workbench group and its existing chat and image contracts. Ark exposes single URL image generation with the Seedream settlement defined in [ADR 0015](0015-meter-ark-seedream-afp.md). Model operation identifiers provide the common contract for subsequent adapters. See the [adapter development reference](../ark-adapter-development.md) for their route, configuration, and accounting integration points.

The Ark group also includes the distinct PAYG connection for embedding operations. The connection Sheet records the billing mode on creation and displays its unit with the associated allocations. [ADR 0019](0019-meter-ark-payg-embeddings-in-cny.md)

[ADR 0020](0020-persist-ark-video-tasks-and-settlement.md) adds durable Agent Plan video tasks.

[ADR 0021](0021-meter-ark-voice-at-terminal-results.md) adds synthesis, file transcription, and realtime transcription to the same Ark model Sheet.

The Workbench bundles LobeHub's color [Volcengine SVG](https://github.com/lobehub/lobe-icons/blob/master/packages/static-svg/icons/volcengine-color.svg) in `internal/api/volcengine.svg`. See the [LobeHub MIT license](https://github.com/lobehub/lobe-icons/blob/master/LICENSE) and the [Volcengine Ark product page](https://www.volcengine.com/product/ark).
