# 0024. Adapt the Ark Agent Plan to every personal tier and modality

## Status

Accepted. Recorded 2026-12-07. Extends [Ark Agent Plan](0015-meter-ark-seedream-afp.md), [Ark PAYG embeddings](0019-meter-ark-payg-embeddings-in-cny.md), and the [Ark workbench](0018-manage-ark-models-in-the-provider-workbench.md).

## Context

The Volcengine Ark Personal Agent Plan sells one AFP subscription across four personal tiers (`Small`, `Medium`, `Large`, `Max`) that covers text, image, embeddings, video, and audio. The gateway accepted only `Large`, served image, video, and voice under the plan, forced embeddings onto PAYG CNY, and required an IAM AK/SK pair before a call could pass quota admission. A fresh installation had no verified Seedream rate until a live document sync succeeded, so a new connection failed with `ark_quota_unknown` or `ark_rate_unavailable` before an operator could configure management credentials. The workbench showed a `测试凭据` selector for single-key connections, embedded a test probe in the model form, rendered the model ID twice under `全部模型`, and hid compatible connections under empty category tabs.

## Decision

**Tiers and modalities.** Treat `Small`, `Medium`, `Large`, and `Max` as the personal Agent Plan family. Under `ark-agent-plan`, require one operation per row and allow chat (`doubao-seed-*`, `deepseek-*`, `glm-*`, `kimi-*`), three Seedream image models, plan embeddings (`doubao-embedding-vision`, `doubao-embedding-vision-251215`), Seedance video, and Seed voice. Reject a duplicate public alias for the same operation inside one connection. Settle chat and plan embeddings from reported tokens with a per-model AFP coefficient per 10,000 tokens, rounded up to one nano-AFP. Keep PAYG embeddings in CNY on `ark-payg` and send the configured upstream embedding model ID on either protocol.

**Bootstrap rates.** Ship the coefficients verified against the official documentation on 2026-12-02 as built-in bootstrap rates. A store without a synced record serves them for chat, plan embeddings, images, video, voice, and PAYG embeddings. A successful sync replaces them. Official Markdown verification does not fail solely because an optional DeepSeek extractor endpoint is unreachable or unauthorized, while a disagreeing extractor response still blocks publication. A synced record keeps its strict validity window and never falls back to the bootstrap table after it expires, so [rate publication](0003-publish-verified-provider-rate-snapshots.md) is unchanged.

**Optional IAM credentials.** Accept a direct `access-key`/`secret-key` pair beside the environment references. YAML persists the pair. Management JSON omits it and reports only `ark-management-key-saved` and a masked `ark-access-key-preview`. A patch merges `ark-plan` fields and preserves the account binding, allocations, and the saved pair unless the write replaces or clears it. Without management credentials the effective `unknown-quota` policy is `allow`: calls run under local monthly allocations and settle instead of staying pending, and the background quota scheduler skips the connection rather than polling without credentials. With credentials the default stays `deny`.

**Workbench.** Register Text chat as the first category with a chat probe that posts a minimal non-streaming completion and returns `{state, status, reply, usage}`. Offer embeddings for both billing protocols through the billing selector. Render both the model category tabs and the dedicated Connections tab using the same workbench table, typography weight, chip, status badge, and icon-action design system as OpenAI Compatible so the console stays visually unified. Place connection management (API key, base URL, optional Volcengine AK/SK with a direct link to Volcengine Console API Access Keys, quota link, enable/disable, edit, delete) in the Connections tab so model category tabs list models cleanly without repeating a connection header, while adding a model defaults to the saved connection and its API key. Suggest the official upstream IDs of the selected operation. Render the upstream ID only when it differs from the public alias. Remove the test probe from the model form, show the credential selector only with two or more usable keys, lead the Test sheet with inference, and move the catalog check into a secondary area that explains a plan catalog 401. In Quotas and Allocations, match the other providers' toolbar (omitting an extra Usage History button), disable the quota refresh and omit upstream quota cards/failure banners when no AK/SK pair is configured, and explain local-allocation-only mode with a direct link to Volcengine Console API Access Keys.

## Consequences

An inference-key-only Agent Plan connection works across all five modalities on first start. Operators who want live upstream AFP windows add a read-only IAM pair later. Until then, admission relies on local allocations and built-in rates. When Volcengine changes a coefficient or adds a model, update the bootstrap table and the model lists together. Probe calls consume upstream quota.

## Evidence

- [Domain](../../internal/arkplan/arkplan_test.go), [bootstrap rates](../../internal/providerrates/ark_test.go), [config validation](../../internal/config/model_operations_test.go)
- [Chat, image, plan embeddings, probe, IAM save, and tier refresh](../../internal/api/ark_chat_e2e_test.go)
- [Workbench writes and panel scripts](../../internal/api/server_ark_workbench_test.go), [tier refresh](../../internal/api/server_ark_quota_refresh_test.go)
- [Personal Agent Plan](https://console.volcengine.com/ark/region:cn-beijing/subscription/agent-plan)
