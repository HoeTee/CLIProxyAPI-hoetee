# CLI Proxy API 接口参考

模型调用走 `/v1`，用客户端 API Key。管理员查询用量、租户和额度走 `/v0/management`，用管理密钥。现有 Usage Board 可以沿用原有管理接口，用独立的看板只读密钥查询受限范围。本文以当前项目源码为准，已部署版本的接口和字段可能有差异。

示例在服务运行的机器上使用 `http://127.0.0.1:8317`。从其他机器调用时，把它替换成实际可访问的 HTTPS 网关地址。接口地址从网关根路径开始拼接，无需加 `/management.html`。管理接口可用 `X-Management-Key` 或 `Authorization: Bearer <管理密钥>` 鉴权；远程访问还需服务端允许。

## 模型调用

| 方法与路径 | 请求与响应 |
| --- | --- |
| GET `/v1/models` | 列出可用模型。示例中的模型 ID 要换成当前客户端可调用的 ID。 |
| POST `/v1/chat/completions` | 提交 `model` 和 `messages`。非流式响应从 `choices` 读取回复；上游返回用量时可读取 `usage`。 |
| POST `/v1/responses` | 提交 `model` 和 `input`，按 Responses 格式读取输出。使用前确认所选模型支持该路径。 |
| POST `/v1/video/tasks` | 使用已配置的 Ark Seedance 公开模型名创建任务。提交 `Idempotency-Key`。 |
| GET `/v1/video/tasks` | 列出当前客户端和租户的任务，用 `limit` 和 `before` 分页。 |
| GET、DELETE `/v1/video/tasks/:id` | 查询网关任务，或向方舟请求取消排队任务、删除已结算的终态记录。 |
| POST `/v1/images/generations` | 使用配置中的公开模型名发起生图。Ark Seedream 支持文本生成一张 URL 图片。 |
| POST `/v1/embeddings` | 使用已配置的 Ark 按量公开别名，为一个字符串或一批字符串分别返回文本向量。 |
| POST `/v1/embeddings/multimodal` | 使用已配置的 Ark 按量公开别名，为带类型的文本和图片输入返回一个联合向量。 |
| POST `/v1/audio/speech` | 使用 Ark 合成模型生成音频，返回 MP3、WAV、PCM 或 Ogg Opus。 |
| POST `/v1/audio/transcriptions` | 使用 Ark 转写模型识别上传的 WAV，返回 JSON 或纯文本。 |
| GET `/v1/audio/realtime` | WebSocket 实时转写，输入 PCM16 帧，返回中间及最终文本。 |

请求只需要客户端 Key 和正常的模型参数。服务端根据 Key 识别用户，再按请求发生时的归属记录租户。客户端无需传租户 ID。

统一模型调用入口是 `/v1/chat/completions`。受监控 Codex OAuth 优先使用 `max_completion_tokens`，兼容旧的 `max_tokens`，两者均映射到上游的 `max_output_tokens`。官方 PlanSession 要求省略输出上限和 `top_logprobs`。JSON 模式、JSON Schema 和 `verbosity` 转成上游 Responses 的 `text` 设置。

托管 Codex 会忽略 Chat 请求中已识别对象上的未知字段，包括 `messages`、内容块数组内的对象及其嵌套对象。未知字段的整个值都会跳过，包括数组和对象。工具参数和 JSON Schema 保留原有数据。需要多候选、非默认采样、停止序列或音频等能力时，网关返回 400 并指出受限选项。自定义工具支持非流式请求。GLM 和 DeepSeek 的原生 Chat 路径透传请求参数。

OpenCode 等客户端可在 `user` 消息的 `content` 数组中混合文本和图片。图片使用 `{"type":"image_url","image_url":{"url":"https://example.com/diagram.png","detail":"high"}}`，也可传 `data:image/...;base64,...`。`detail` 可省略。网关按原顺序把图片转换成上游 Responses 的 `input_image`，图片理解能力由所选模型决定。

托管 Codex 的原生 Responses 请求需要数组形式的 `input`、`stream: true` 和 `store: false`。受监控 OAuth 接受 `max_output_tokens`。该入口继续忽略客户端的 `top_logprobs`，并拒绝 payload 规则注入的原生 `top_logprobs`。续聊时在 `input` 提交完整历史。适配器会忽略字符串形式的 `previous_response_id`，并拒绝非空的 `conversation` 引用。

原生 `function_call_output` 和 `custom_tool_call_output` 支持字符串或有序内容数组。数组可混合 `input_text` 和 URL 形式的 `input_image`，工具结果的回放字段随原位置保留。消息和工具结果内的文件 ID、远程文件 URL 和音频均返回对应路径的 400。

显式审核要求返回字段错误，例如 `moderation.policy.input.mode`。内联 PDF、原生 Responses 的 `image.context_compression`、`stream_options.include_obfuscation` 和 `context_management`，以及非空缓存选项和内容断点，需要对应路由、模型、入口和位置的能力验证。当前能力表为空。原生空 `prompt_cache_options: {}` 会被忽略。无效的客户端字段或 payload 规则注入返回 `invalid_request_error`，该次尝试不会调用上游生成或新增额度预留。 [托管 Codex 字段和媒体契约](adr/0023-validate-managed-codex-options-and-media.md)

下面的命令适用于 Bash / WSL。先在当前终端设置 `CLIPROXY_API_KEY`，再执行：

```bash
BASE_URL=http://127.0.0.1:8317
curl -sS -X POST "$BASE_URL/v1/chat/completions" \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"business-gpt-6.2-sol","messages":[{"role":"user","content":"从 1 数到 100"}],"max_completion_tokens":32}'

curl -NsS -X POST "$BASE_URL/v1/responses" \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"business-gpt-6.2-sol","input":[{"role":"user","content":"从 1 数到 100"}],"max_output_tokens":32,"stream":true,"store":false}'
```

将示例模型名换成 `/v1/models` 返回的实际公开 ID。调用官方 PlanSession 时，分别省略示例中的 `max_completion_tokens` 和 `max_output_tokens`。Codex Chat 达到输出上限时返回 `finish_reason: "length"`，遇到内容过滤时返回 `finish_reason: "content_filter"`。Chat 流式请求传 `stream_options.include_usage: true` 时，上游用量出现在 `[DONE]` 前独立的 `choices: []` 分片。Chat 的 `stream_options.include_obfuscation` 控制网关生成的 SSE。直接调用 Responses 时，达到上限对应 `response.incomplete`，且 `incomplete_details.reason` 为 `max_output_tokens`。

两种常见的网关 503 可按响应正文区分。

| 错误消息 | 排查位置 |
| --- | --- |
| `managed quota policy is unavailable` | 查看「额度与分配」的策略、启用状态和绑定凭据。 |
| `unverified Codex model rate` | 查看同一提供商的官方费率和同步结果，确认实际模型的费率已通过核验。 |

### 火山方舟按量向量

在「API 上游配置 → 火山方舟 Ark」新增连接时选择「按量 / CNY」。填写开通 `doubao-embedding-vision-251215` 的 Ark 标准 API Key 和稳定账号 ID。Base URL 为 `https://ark.cn-beijing.volces.com/api/v3`。在同一连接下可用两个公开别名分别发布 `embeddings` 和 `multimodal-embeddings`。在「额度与分配」为获准用户设置月度 CNY 分配，按北京时间自然月计算。

| 范围 | 契约 |
| --- | --- |
| 文本 `input` | 一个非空字符串或最多 64 个非空字符串。响应 `data` 为数组，`index` 从 0 开始，顺序与输入一致。 |
| 图文 `input` | 最多 64 个带类型的 `text` 或 `image_url` 项。图片使用 HTTP(S) URL 或 `data:image/...;base64,...`。`data.embedding` 为一个联合向量。可选 `instructions` 为字符串。 |
| 密集向量 | `dimensions` 支持 1024 和 2048，默认 2048。`encoding_format` 支持 `float` 和 `base64`，默认 `float`。Base64 解码后为小端 float32。 |
| 计费 | 使用实际文本和图片 Token 按核验的分项费率结算。管理台和用量历史按 CNY 展示。多项文本分别发上游请求，入账时合计观测用量。 |
| 错误 | 无权限或无分配返回 403，月度预算不足返回 429，缺少有效费率返回 503。缺失可信计量或结果不明确时返回 502 并保留待结算。 |

管理台在保存的模型行提供凭据和操作测试。管理员直接测试可产生上游费用。使用公开别名调用会生成归属客户端和租户的用量记录。

### 火山方舟 Agent Plan

在「API 上游配置 → 火山方舟 Ark」添加或编辑 Ark 连接。填写个人版 Large 的专属 Base URL `https://ark.cn-beijing.volces.com/api/plan/v3` 和套餐 API Key。在连接下添加上游模型 `doubao-seedream-5.0-flash`，操作为 `image-generation`。例如前缀 `design` 和别名 `seedream` 发布 `design-seedream`。在模型行可编辑别名或测试生图。其他兼容供应商可在 `operations` 配置 `chat`、`image-generation` 和 `image-edit`。省略操作时，`image: true` 启用生成与编辑，其余模型启用聊天。

用户需要该供应商的调用权限及月度 AFP 分配。在「额度与分配」选择相应 Ark 供应商，按租户或用户查找并保存分配。留空会清除分配，0 AFP 会保留为已分配。保存后的 `ark-plan.monthly-allocations` 是准入来源，按北京时间自然月计算。上游配置页负责账号绑定和凭据。通过 `access-key-env` 和 `secret-key-env` 引用同一账号的只读管理凭据。

个人版生图使用日、月上游窗口，周和五小时窗口供参考。额度页显示上游额度、重置时间、快照采集时间和最近刷新结果。失败的刷新保留上一份成功快照及其有效期。日或月窗口未知或过期时，默认的 `deny` 会阻止请求。`allow` 继续执行本地分配和其他有效准入窗口的限制，身份未验证的生成进入待结算。

```bash
curl -sS "$BASE_URL/v1/images/generations" \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"design-seedream","prompt":"白色陶瓷杯的产品照片","n":1,"response_format":"url"}'
```

读 `data[0].url` 获取图片地址。网关在缺少可用费率时返回 `503 ark_rate_unavailable`。操作不匹配返回 `400 model_operation_not_supported`，用户权限或分配缺失返回 403，额度耗尽返回 429，格式不明的上游响应返回 `502 ark_response_invalid` 并保留待结算记录。使用当前官方费率成功输出一张图时，结算 60 AFP。已明确报告的零输出在历史中保留零费用。

| 方法与路径 | 用途 |
| --- | --- |
| POST、GET、PATCH、DELETE `/v0/management/openai-compatibility` | 新增、读取、编辑和删除 API 上游。PATCH 支持稳定 ID `{"provider_id":"openai-compatible-ark","value":{...}}`，也兼容按原名称定位。模型编辑提交读取时的 `expected_models` 和 `value.models`，模型列表变动时返回 409。DELETE 可用 `provider_id` 查询参数定位。上游写入保留现存 AFP 或 CNY 分配。 |
| GET `/v0/management/ark-upstreams/:provider` | 读取观测、快照状态、最近刷新结果、分配和当前有效费率。`:provider` 使用提供商概览返回的 ID。 |
| PATCH `/v0/management/ark-upstreams/:provider/allocations/:client` | 提交 `{"expected_allocation":null,"allocation":"120.000000001"}` 按连接的 AFP 或 CNY 单位保存精确到九位小数的分配。两个字段都必填，可用 `null` 表示未分配。当前值与期望值不同时返回 409。 |
| POST `/v0/management/ark-upstreams/:provider/catalog` | 提交 `{"key_index":0}` 测试上游目录，分别返回上游 HTTP 状态和测试状态。目录可读时返回 `models`。 |
| POST `/v0/management/ark-upstreams/:provider/image-generation` | 提交 `model`（上游名）、`prompt` 和 `key_index` 测试上游实际生图。成功时返回 `image_url`。管理测试直接消耗套餐 AFP，客户历史记录来自公开生图接口。 |
| POST `/v0/management/ark-upstreams/:provider/embeddings`、`/multimodal-embeddings` | 使用标准按量凭据测试已配置的上游模型。提交 `model`、`input`、`key_index` 及所需的向量选项。 |
| POST `/v0/management/ark-upstreams/:provider/speech` | 提交上游 `model`、`input`、`voice`、可选 `response_format` 和 `key_index`。成功时返回 Base64 `audio`、`content_type` 和上游 `text_words`。 |
| POST `/v0/management/ark-upstreams/:provider/transcription`、`/realtime-audio` | 提交上游 `model`、Base64 `wav` 和 `key_index`。调用对应的上游识别路径，返回 `text` 和 `duration_ms`。 |
| POST `/v0/management/ark-upstreams/:provider/refresh-quota` | 用绑定的管理凭据更新个人套餐和 AFP 窗口。响应的 `refresh.state` 表示本次尝试结果，顶层 `state` 表示当前快照状态。 |
| POST `/v0/management/ark-upstreams/:provider/sync-official-rates` | 手动核验并发布当前官方费率，和启动及每 24 小时检查共用同一流程。 |

### 方舟视频任务

在 Ark 连接下添加 Seedance 模型并选择 `video-generation`。网关根据公开别名、客户端授权、配额和个人版官方费率决定是否受理。请求正文包含 `model` 和 `content`，可设置 `resolution`、`duration` 等模型参数。视频结果从 `content.video_url` 读取，原地址的有效期由方舟决定。

```bash
curl -sS "$BASE_URL/v1/video/tasks" \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H "Idempotency-Key: render-001" \
  -H "Content-Type: application/json" \
  -d '{"model":"design-render","resolution":"480p","duration":4,"content":[{"type":"text","text":"树影在墙面上移动"}]}'
```

202 响应的 `id` 和 `Location` 指向网关任务。同一用户在同一租户内用相同键和正文重试时仍返回原任务。正文不同返回 409。`creation_unknown` 表示网关已保存任务和预留，尚未确认方舟是否创建。继续用同一个键查询，避免重复生成。列表返回 `items` 和 `next_before`。将后者传给下一次请求的 `before`。任务查询会刷新可查询状态。后台也会追踪已知的方舟任务。

DELETE 排队任务成功且方舟确认取消时返回 200 和 `cancelled`。删除已结算的成功、失败或过期任务返回 204。运行中、创建结果未知或终态计量不足的任务返回 409。已删除任务保留历史和幂等记录。成功任务使用实际 `usage.completion_tokens`、实际分辨率和输入条件结算。`settlement_status` 显示本地结算状态。

| 方法与路径 | 用途 |
| --- | --- |
| POST `/v0/management/ark-upstreams/:provider/video-generation` | 使用上游模型名、`key_index` 和 `prompt` 创建测试任务，或提交 `task_id` 读取该凭据的任务状态。创建测试可能消耗 AFP。 |
| POST `/v0/management/ark-video/tasks/:id/reconcile` | 管理员根据原提交的上游证据，提交 `{"upstream_id":"cgt-..."}`。网关使用原凭据核对后认领任务。无法证明对应关系时保留预留。 |

### 方舟语音

在 Ark 连接下添加语音模型。为 `doubao-seed-tts-2.0` 选择 `speech`，为 `doubao-seed-asr-2.0` 选择 `transcription` 或 `realtime-audio`。可为两种转写操作配置不同的公开别名。连接仍填写 Agent Plan 专属 Base URL 和套餐 API Key，语音请求自动使用 `openspeech.bytedance.com`。模型行提供语音试跑及费率状态，管理测试可消耗上游 AFP。

下面的示例使用公开别名 `lab-tts` 和 `lab-asr`。合成的 `voice` 填 Ark 音色 ID，`response_format` 默认为 `mp3`，也支持 `wav`、`pcm` 和 `opus`。PCM 为 24 kHz 单声道有符号 16 位小端 samples，Opus 放在 Ogg 容器中。可通过 `speed` 指定 0.5 至 2 倍语速。

```bash
curl -fsS "$BASE_URL/v1/audio/speech" \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"lab-tts","input":"你好，语音验收。","voice":"zh_female_vv_uranus_bigtts","response_format":"wav"}' \
  -o speech.wav

curl -fsS "$BASE_URL/v1/audio/transcriptions" \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -F model=lab-asr -F file=@sample.wav -F response_format=json
```

文件需为 16 kHz 单声道 PCM16 WAV，最长 60 秒。JSON 返回 `{"text":"..."}`，`response_format=text` 返回纯文本。

实时客户端在 `/v1/audio/realtime?model=lab-live&max_duration_ms=6000` 发送 WebSocket 握手，并带普通 Bearer Key。连接成功后先读取 `session.ready`，再发送 16 kHz 单声道 PCM16 小端二进制帧。每帧最多 200 ms，建议按实际音频的节奏上传 100 至 200 ms。发送 `{"type":"finish"}` 结束上传。服务端发送 `transcript.partial` 更新当前文本，并在终态结算后发送带 `text` 和 `duration_ms` 的 `transcript.done`，然后以 1000 关闭。异常会话可能收到 `error` 事件并以 1011 关闭。断线后可重新发起会话，新连接重新检查权限与额度。

语音与生图共用每用户月度分配和有效的上游日、月窗口。当前官方费率为 1350 AFP／万计费字符和 450 AFP／小时；准入时固定费率版本，结算采用上游报告的字符数或毫秒。无法确认终态的请求会保留待结算，明确拒绝的调用会释放预留。

## 用量历史

| 方法与路径 | 主要返回字段 |
| --- | --- |
| GET `/v0/management/usage-history/summary` | `totals`：请求次数、各结果计数及 Token；`timeline`：按时间分段的趋势；`tenant_totals`、`tenant_clients`：按供应商分组的租户、用户用量；`billing`：按计费单位统计的已扣额度、预留额度及待结算笔数。 |
| GET `/v0/management/usage-history/requests` | `rows`：请求时间、请求 ID、用户、租户、供应商、模型、结果、HTTP 状态、Token，以及有记录时的结算明细；`total`、`limit`、`offset` 用来分页。 |
| GET `/v0/management/usage-history/clients` | 给历史报表的筛选器提供可选租户和用户。支持用 `q` 搜索用户名或 ID；可用 `selected_client` 检查当前选择是否仍在范围内。 |

汇总和明细常用参数：

| 参数 | 含义 |
| --- | --- |
| `from`、`to` | RFC 3339 时间，必须带时区，例如 `2026-11-18T00:00:00+08:00`。起点包含、终点不包含；默认截至当前时间的过去 24 小时，最长 400 天。 |
| `provider`、`tenant`、`client`、`model` | 按提供商、租户 ID、用户 ID、模型过滤。当前提供商的 ID 取自 `GET /v0/management/provider-overview` 的 `providers[].id`。 |
| `outcome` | 请求结果：`succeeded`、`failed`、`rejected`、`canceled`、`imported`、`pending`。 |
| `billing_status`、`unit` | 按结算状态、计费单位过滤。例如 `billing_status=pending`，单位可用 `points`、`credits`、`CNY`、`AFP`。 |
| `bucket` | 汇总趋势粒度：`hour`、`day`、`month`。查询跨度超过 31 天时不能用 `hour`。 |
| `limit`、`offset` | 明细分页。每页默认 50 行，可设 1–100；偏移量默认 0。 |

汇总接口还支持 `view=report_series`。使用 `bucket=hour` 或 `bucket=day` 按北京时间、提供商、租户和用户分组。响应包含 `view`、`coverage_start` 和 `series`。每条记录包含统计起点 `at`、各类调用次数、Token、按单位统计的扣费，以及分别有输入和输出 Token 的请求数 `input_token_requests` 和 `output_token_requests`。省略 `view` 时返回原有汇总格式。

下面的例子查指定两天的汇总。先设置 `CLIPROXY_MANAGEMENT_KEY`，使用管理密钥。请按需要替换日期；`--data-urlencode` 会正确传递时区里的加号。

```bash
BASE_URL=http://127.0.0.1:8317
curl -sS -G "$BASE_URL/v0/management/usage-history/summary" \
  -H "X-Management-Key: $CLIPROXY_MANAGEMENT_KEY" \
  --data-urlencode "from=2026-11-18T00:00:00+08:00" \
  --data-urlencode "to=2026-11-20T00:00:00+08:00" \
  --data-urlencode "bucket=day"
```

如果使用 Windows PowerShell，先设置 `$env:CLIPROXY_MANAGEMENT_KEY`，可以用这条命令查最近 24 小时：

```powershell
Invoke-RestMethod -Uri 'http://127.0.0.1:8317/v0/management/usage-history/summary' -Headers @{'X-Management-Key' = $env:CLIPROXY_MANAGEMENT_KEY}
```

报表取数时，`timeline` 用于画趋势，`tenant_totals` 用于租户对比，`tenant_clients` 用于同一供应商下的用户对比。用户换租户后，历史按请求发生时的归属统计。缺失的 Token 返回 `null`。积分、Credits、人民币和 AFP 分开汇总。查询范围由接口的时间参数决定。

通过 `provider` 查询命名的额度池时，汇总按该额度池筛选。响应中 `tenant_clients[].provider` 保留历史记录里的提供商值，例如 `codex`。用户对比使用本次查询返回的记录，按用户和历史租户归属汇总。

`tenant_clients[].charged_by_unit` 和 `timeline[].charged_by_unit` 分别给出用户历史归属分组和时间段的已记账费用。每项按计费单位返回精确的十进制字符串，例如 `{"credits":"0.125"}`。无记账记录时字段省略。实际结算为零时返回字符串 `"0"`。管理台在「用量对比」按当前提供商配置的 `unit` 展示该指标。

`GET /v0/management/provider-overview` 返回当前注册清单。删除最后一个关联认证文件后，该 OAuth 提供商会从清单和相关选择器移除。历史记录及额度配置仍保留。

## 租户、用户和额度

| 方法与路径 | 主要返回或操作 |
| --- | --- |
| GET `/v0/management/tenants` | `tenants`：租户 ID、名称和成员数；`revision`：配置版本。 |
| GET `/v0/management/clients` | `clients`：用户 ID、显示名、当前租户、启停状态、允许的供应商和额度配置。不返回现有明文 Key。 |
| POST `/v0/management/tenants` / PATCH `/v0/management/tenants/:id` | 创建或修改租户。 |
| POST `/v0/management/clients` / PATCH `/v0/management/clients/:id` | 创建或修改用户。 |
| POST `/v0/management/clients/:id/rotate` | 轮换客户端 Key。 |
| GET `/v0/management/provider-quota-policies/:provider` | 返回共享额度规则、用户分配和用量、可获取的上游状态、额度评估及配置生效状态。 |
| PATCH `/v0/management/provider-quota-policies/:provider` | 修改共享规则或批量保存用户额度。 |

`:provider` 可填 `glm`（也接受 `glm-coding-plan`）、`codex` 或 `deepseek`。批量更新时先 GET 读取 `revision`，再把它作为 PATCH 的 `expected_revision`，在 `clients` 数组里提交各用户的 `id` 和该供应商的 `policy`。收到 `409` 且错误码为 `quota.revision_conflict` 时，应重新 GET 后再提交。

合计分配超过本地共享上限或已核验的适用上游额度时，保存结果可在 `assessment.warnings` 返回警告。保存成功不代表运行状态已生效；可对照 `saved_revision` 与 `applied_revision`，并检查 `active`。

普通客户端 Key 无权访问这些管理员接口。usage_board 所用的查询接口见下文。

## 官方费率和计费日历

本地网关在启动时加载已有快照，并在后台检查 Codex Personal、Codex Business、GLM、DeepSeek 的适用费率。之后每 24 小时检查一次。Home 托管模式跳过本地自动检查。`--local-model` 只影响模型发现。同步失败时继续使用最近验证通过的快照。

| 方法与路径 | 用途 |
| --- | --- |
| GET `/v0/management/provider-quota-policies/:provider` | 读取 Codex、GLM 或 DeepSeek 的 `official_rates`，含费率类型和当前快照。Codex、DeepSeek 返回缺费率模型，GLM 返回模型费率和配置就绪状态。同时返回配额就绪状态。 |
| POST `/v0/management/provider-quota-policies/:provider/setup` | 传入 `{"operation":"sync-official-rates"}`，手动刷新 Codex、GLM 或 DeepSeek 费率。 |
| GET `/v0/management/provider-quota-policies/glm-coding-plan/rates` | 查看 GLM 的费率快照和已配置模型状态。 |
| POST `/v0/management/provider-quota-policies/glm-coding-plan/rates/sync` | 手动刷新 GLM 费率。 |

管理台在「额度与分配」统一展示官方费率状态和手动同步入口。快照的 `last_checked_at`、`last_success_at` 和 `last_error` 分别表示最近检查、最近验证成功和最近失败原因。检查成功且官网内容未变时，快照版本可以保持不变。若 GLM 上游不提供模型列表，连接编辑器使用本地已验证费率列出的模型作为建议。

DeepSeek 的 `calendar-valid-from` 和 `calendar-valid-until` 是人工维护的峰谷计费日历覆盖范围。启动时检查覆盖是否有效，计费时仍检查请求时间是否在覆盖期内。管理台「额度与分配」或配额接口的 `active`、`reason` 可查看是否因日历缺失或过期而未就绪。

## usage_board 监控范围

在管理台「用量历史 → usage_board 监控范围」按提供商设置开关。使用 Management Key 的看板服务通过现有的 `GET /v0/management/usage-board/providers` 读取开关，只展示和查询 `enabled` 为 `true` 的提供商。模型调用、配额扣减和管理员用量历史照常执行。

看板每五分钟在后台通过用量汇总接口的 `view=report_series` 生成报表快照，并根据逐日调用次数筛选有用量的租户。`view=tenant_activity` 仍可独立查询哪些租户有调用。监控设置返回的 `providers[].unit` 来自中转站计费规则。请求次数和 Token 通用，扣费按提供商配置的单位展示，支持 `points`（积分）、`credits`（Credits）和 `CNY`（人民币）。未配置单位时只展示请求次数和 Token。

看板的 `/api/options` 只返回允许监控的提供商，并从快照筛选所选提供商下有调用的租户。看板在读取快照前检查权限。`/api/usage` 指定已关闭监控的提供商时返回 400，省略提供商时只汇总已允许的范围。读取监控范围失败时，看板返回 502。请求报表或筛选租户时，如果当前授权范围没有可读快照，返回 `503 snapshot_pending`。

`/api/usage` 和 `/api/today` 的 `to` 仍为用量统计截止时间。`snapshot_generated_at` 为快照生成时间。`snapshot_stale` 为 `true` 表示当前返回的是尚未更新的上一份快照。看板接口路径和查询参数保持兼容。 [看板 API 与快照存储](../usage-dashboard/README.md#看板-api)

首次迁移时保留原有看板提供商范围。新出现的提供商需开启开关后才会纳入看板。

| 方法与路径 | 认证和内容 |
| --- | --- |
| GET `/v0/management/usage-board/providers` | 管理密钥。返回 `revision` 和 `providers`，每项含 `id`、`name`、`enabled`、`status`，并在已配置计费单位时返回 `unit`。 |
| PATCH `/v0/management/usage-board/providers` | 管理密钥。提交 `expected_revision`、`provider` 和布尔值 `enabled`，返回更新后的列表。版本冲突时返回 409。 |
| GET `/v0/usage-board/options` | 只读密钥。返回 `revision`、已启用监控的 `providers` 和授权的 `tenants`。 |
| GET `/v0/usage-board/clients` | 只读密钥。必填 `tenant`，返回该租户下的 `clients`。 |
| GET `/v0/usage-board/usage-history/summary` | 只读密钥。沿用用量汇总的请求参数和响应格式。默认汇总和 `view=report_series` 必填 `tenant`，`view=tenant_activity` 可省略。 |
| GET `/v0/usage-board/usage-history/requests` | 只读密钥。沿用请求明细的请求参数和响应格式，必填 `tenant`。 |

`/v0/usage-board` 下的独立查询接口接受相同的只读密钥，使用 `Authorization: Bearer <看板只读密钥>`。网关的 `USAGE_BOARD_TENANTS` 指定可查询的租户 ID，多个租户用英文逗号分隔，默认是 `union_staff`。独立查询接口访问未授权租户或未启用监控的提供商时返回 403。省略 `provider` 时只汇总启用了监控的提供商。

向用户、汇总和请求明细接口传入 `options` 返回的 `revision`，可让整个报表使用同一查询范围。收到 409 时重新读取选项，再用新的版本查询。

```bash
curl -sS -G "$BASE_URL/v0/usage-board/usage-history/summary" \
  -H "Authorization: Bearer $USAGE_BOARD_KEY" \
  --data-urlencode "tenant=union_staff" \
  --data-urlencode "provider=deepseek" \
  --data-urlencode "bucket=hour"
```

## 源码索引

- [模型与兼容协议路由](../internal/api/server_routes.go)
- [管理接口路由](../internal/api/server_management.go)
- [用量查询参数](../internal/api/server_usage_history.go)和[返回字段](../internal/usagehistory/query.go)
- [供应商额度接口](../internal/api/handlers/management/provider_quota_policies.go)
- [用量记录统计口径](tenant-usage.md)
