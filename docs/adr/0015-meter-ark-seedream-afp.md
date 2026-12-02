# 0015. Meter Ark Seedream image generation in AFP

## Status

Accepted. Recorded 2026-12-02.

## Context

Ark Agent Plan uses a dedicated inference API key and base URL. The personal Large plan applies daily image and monthly plan AFP quotas. Catalog authentication can fail while a configured image model works. Image usage is measured by successful output images, independently of any tokens reported in the response.

## Decision

Add an explicit `ark-agent-plan` protocol to API upstreams. Operators bind the inference keys and management environment variables to one stable account ID and configure the upstream Seedream model and its public alias. Both management APIs must identify a consistent personal Large plan. The operator supplies the association between the inference keys and that same account's read-only AK/SK. Store catalog and generation test results independently in the provider details view.

Filter compatible model candidates by public model and operation before selecting a credential. Check the actual upstream model again for each attempt. Legacy entries without operations default to chat and `image: true` enables generation and editing. Ark accepts synchronous text-to-image requests for one URL image, with sequential generation disabled.

Use the existing official rate store and DeepSeek extractor configuration. Verify the amount, model, unit, output condition, and source before publication. Renew verification for 48 hours after a successful check and keep the last valid version after a failed refresh. Capture the version, source, and exact per-image price before dispatch.

In SQLite, reserve one image against the user's calendar-month allocation in Asia/Shanghai. Apply fresh upstream daily and monthly limits, including in-flight local usage and charges completed after collection. Display weekly and five-hour observations for reference. A fresh confirmed inactive or mismatched plan blocks generation. The default `deny` policy blocks on unavailable or stale observations. Explicit `allow` keeps the local allocation in force and records pending settlement when plan identity is unverified.

Renew each quota snapshot before its configured TTL ends. Start the read one third of the TTL early, with a maximum lead of 30 seconds. Recheck at an earlier applicable plan or quota reset boundary. Automatic checks and a simultaneous manual refresh share one in-flight read per account and credential. A failed read leaves the previous snapshot's expiry intact. The next automatic attempt waits one minute. A configuration reload recomputes the schedule, and a changed account or management credential needs its own verified snapshot.

Store the reservation and its billing projection in one database transaction. A definite upstream rejection releases the reservation before another credential can try the request. Ambiguous delivery or an invalid result stays pending and stops retries. The terminal update accepts one observation per gateway execution. An explicitly reported zero and a successful output have distinct completed charges. Provider, client, and captured tenant attribution drive Usage History and Usage Dashboard queries.

## Consequences

The gateway can admit only a known per-output price. A successful managed request for one URL image charges 60 AFP at the current official rate. SQLite history is required for dispatch. Local reservations provide protection between upstream reads, which can include other usage on the same account.

Administrators edit per-user allocations and monitor upstream quota in Quotas and Allocations. [ADR 0017](0017-edit-ark-allocations-in-quota-console.md) defines the shared settings and refresh behavior.

## Evidence

- [Controlled gateway fixture](../../internal/api/ark_seedream_e2e_test.go)
- [Controlled-clock quota renewal](../../internal/api/server_ark_quota_refresh_test.go)
- [Ark visual model integration](https://console.volcengine.com/ark/region:cn-beijing/docs/agent-plan-personal-visual-models)
- [Personal AFP rate rules](https://console.volcengine.com/ark/region:cn-beijing/docs/agent-plan-personal-afp-credits-billing-rules)
