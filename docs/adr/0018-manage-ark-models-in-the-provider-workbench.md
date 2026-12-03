# 0018. Manage Ark models in the provider workbench

## Status

Accepted. Recorded 2026-12-03.

## Context

The console displayed Ark configuration in a page-top Image generation section and counted the same connections under OpenAI Compatible. The image entry grew around the first Seedream integration. Embeddings, video, and speech need the same provider identity, permission checks, and accounting while using different protocols or usage measures.

## Decision

Keep `ark-agent-plan` connections in `openai-compatibility` and project them into a Volcengine Ark group in the console. The Workbench owns the provider list and resource panel. Its existing Sheet owns editing and tests. A new Ark connection can save without models and publish a model after it is configured. Existing records appear in the group with their current IDs, model names, public aliases, and plan bindings.

Connection saves patch connection fields and retain the current model list. Model saves patch the list for a stable provider ID and compare the original list under the same lock as the save. A stale model save returns 409. Both writes retain the latest allocations in the connection's billing unit. Management saves edit a separate copy of the runtime configuration. The editing copy follows the latest saved file while an earlier reload finishes. Requests can read the current runtime snapshot while a save publishes its replacement. The quota page owns allocation edits, upstream quota refresh, and official rate sync.

Validate model operations on config load and save. Dispatch and retry select a compatible credential for the public model and operation. Publish a model operation in the console after the gateway implements its public route, credential check, management test, and billing. Keep catalog results independent of operation tests.

## Consequences

Stock OpenAI Compatible still uses its own Workbench group and its existing chat and image contracts. Ark exposes single URL image generation with the Seedream settlement defined in [ADR 0015](0015-meter-ark-seedream-afp.md). Model operation identifiers provide the common contract for subsequent adapters. See the [adapter development reference](../ark-adapter-development.md) for their route, configuration, and accounting integration points.

The Ark group also includes the distinct PAYG connection for embedding operations. The connection Sheet records the billing mode on creation and displays its unit with the associated allocations. [ADR 0019](0019-meter-ark-payg-embeddings-in-cny.md)

[ADR 0020](0020-persist-ark-video-tasks-and-settlement.md) adds durable Agent Plan video tasks.

[ADR 0021](0021-meter-ark-voice-at-terminal-results.md) adds synthesis, file transcription, and realtime transcription to the same Ark model Sheet.
