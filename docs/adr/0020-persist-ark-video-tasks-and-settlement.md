# 0020. Persist Ark video tasks and settlement together

## Status

Accepted. Recorded 2026-12-03.

## Context

Ark Personal Agent Plan returns a task ID from an asynchronous video create. Its documented endpoints provide no create idempotency or request-ID lookup. The task result reports billable completion tokens and actual resolution. The AFP coefficient depends on the model, actual resolution, and the presence of reference video in the input.

## Decision

Route `video-generation` aliases through the configured Ark auth manager and the dedicated Plan origin. Bind tasks to the authenticated client and tenant. Check the current provider grant on every client operation and keep the original Ark provider, plan account, origin, and credential ID for upstream follow-up. Configure each model in the Ark Workbench. Use the selected saved credential for the privileged probe.

Require `Idempotency-Key` for create. Store its hash and a canonical request digest. Acquire the unique key, save the task as `creation_unknown`, and reserve AFP with its immutable rate snapshot in one SQLite transaction. Send the Ark POST once after commit. A repeated create with the same key and body returns the existing task. A different body returns 409. A definite rejection releases the reservation and keeps the response status for replay.

Disabling a model withdraws its alias for new video creates and new management inference probes. An existing task continues through its saved owner, provider, account, and credential binding. Idempotent replay, polling, and settlement continue while the model is disabled.

After a lost receipt, retain the task and reservation. An administrator may attach an upstream task ID obtained from evidence of the original create. Verify the candidate with the original credential and check the echoed user identifier, model, creation time, and unique upstream binding. A match on model, time, or user identifier alone cannot establish that a particular submission created the task. Use the operator's original request evidence to make that decision. Keep an unmatched task pending. Known upstream IDs resume polling after restart, even if the caller never polls.

Reuse the Asia/Shanghai monthly client allocation and verified plan's daily and monthly windows. Reserve using a conservative estimate for the requested resolution and documented duration limits. Freeze the official Personal AFP coefficient table for that model and input type at dispatch. Refresh the video table with the existing official rate workflow and expire its verification after 48 hours. When the upstream reports success, charge `usage.completion_tokens / 10,000 × coefficient` using the reported resolution. Failed, cancelled, and expired tasks with no conflicting usage settle at zero. Missing or contradictory terminal evidence keeps the reservation pending. A positive charge for a task created with unverified plan identity waits for a fresh verification of that account.

Update the task, reservation, token facts, and history charge in one transaction. Once settled, later observations leave the charge unchanged. Use Ark DELETE to request cancellation for a queued task and verify the resulting state before releasing AFP. Allow deletion of settled succeeded, failed, and expired records. Keep the gateway tombstone and settlement after upstream deletion.

## Consequences

The gateway does not guess a lost create outcome or replay a potentially billable POST. Recovery of an unknown upstream ID depends on an operator obtaining evidence from the original create. If a queue-to-terminal transition races an upstream DELETE and the record disappears before metering, the gateway keeps the reservation pending. The initial adapter accepts documented typed text and media inputs with published Personal AFP rates. Draft chaining, account-owned asset references, callbacks, tool fees, and paid overflow require their own verified contracts.

## Evidence

- [Gateway fixture and integration replay](../../test/fixtures/ark_video/README.md)
- [Ark Personal visual models](https://docs.volcengine.com/docs/ark/agent-plan-personal-visual-models?lang=zh)
- [Personal AFP rate rules](https://ark.volcengine.com/region:cn-beijing/docs/agent-plan-personal-afp-credits-billing-rules.md)
- [Task status and billing tokens](https://docs.volcengine.com/docs/ark/get-video-generation-task-api?lang=zh)
- [Ark DELETE semantics](https://docs.volcengine.com/docs/ark/cancel-or-delete-video-generation-tasks-api)
