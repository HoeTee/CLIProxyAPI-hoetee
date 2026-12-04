# 001 托管 Codex 请求协议兼容计划

## 状态

| 项目 | 内容 |
| --- | --- |
| 状态 | 已合入 Codex 候选分支，待独立验收 |
| 优先级 | P1。先处理静默丢失和校验不一致，再开放经验证的能力 |
| 工作量与风险 | L / MED。涉及两种入口、两类上游，以及已有客户端兼容 |
| 类别和领域 | bug / bugs, test |
| 依赖 | 当前工作区已有的 OpenCode 图片输入修复 |
| 基线 | 桌面本地 `main` 为 `de7cdd8dd0035e5fd016c4d2054476d51a8c1534`。图片快照为 `2b584d54788cdaca847c68f4cfce8cf4ea321ef8`，共同基线为 `a6f8853261b9f82bfc07ad1433722be8000a2743`。 |

## 合入记录

`codex/compat-integration` 依次合入请求字段 `561b37ef6fbf6457ed5cfb149e0ac5d674ec32d6`、媒体回放 `94433d8c44140cc0514166faf2613f52c70ec9c6` 和验收夹具 `883d736ca1a1567bdb1f69503c7a4d20cad1c9e1`。下文保留原计划及基线行为。

合入后的两类受控上游验证了字段错误路径、零生成、零新增额度预留、成功请求单次结算和缺失用量时待结算。生产能力表仍为空。OpenCode 独立复验与真实上游能力验证仍待完成。 [能力决策](../docs/adr/0023-validate-managed-codex-options-and-media.md) · [从候选提交复验](../test/fixtures/native_codex_responses/README.md#rerun-managed-codex-acceptance-from-a-candidate)

## 实施前记录

实施前运行 `git rev-parse --short HEAD`、`git status --short` 和 `git diff --stat de7cdd8dd -- internal/runtime/executor internal/api internal/translator/codex/openai/chat-completions DESIGN.md docs/adr docs/api-reference_CN.md`。该提交之后的工作区差异包含待保留的图片修复。若换 worktree，先带入该修复并重跑图片回归。保留已存在的 `docs/adr/README.md` 和 ADR 0014 内容。

## 目标

让 OpenCode 发送的图文和文件请求按实际套餐能力执行。客户端使用 OpenAI 已定义的字段时，网关应当保留其语义或在发送前指出受限字段。未知附加字段仍可忽略。普通消息和工具结果中的媒体按同一规则处理，保留各自的顺序和原生回放结构。

## 现状与边界

| 入口和上游 | 当前路径 |
| --- | --- |
| `POST /v1/chat/completions` | `PreparePlanRequest` → `preparePlanChatRequest` → Responses 请求。原始 Chat 请求仍用于构造 Chat JSON 或 SSE 响应。 |
| `POST /v1/responses` | `PreparePlanRequest` → 按根层允许列表删除字段 → `preparePlanResponsesItems`。直接返回上游 SSE。 |
| 受监控 OAuth | `planRequest` → `chatgpt.com/backend-api/codex/responses`。 |
| 官方已验证 PlanSession | `planRequest` → `api.openai.com/v1/responses`。凭据类型由既有身份判断决定。 |
| 两类上游共用 | `prepareManagedCodexBody` 适配请求，应用一次配置中的 payload 规则。规则改变请求时，再用 `ValidatePlanPayloadRules` 校验。请求校验错误沿现有 HTTP 400 `invalid_request_error` 路径返回，额度尝试在其后。 |

[入口分流与出站规则](../internal/runtime/executor/codex_plan_executor.go#L31) · [请求标准化](../internal/runtime/executor/helps/codex_plan.go#L12)

当前差异可以从三个位置确认。

- `planChatMessageContent` 对内容块区分 `text`、`image_url` 和 `refusal`。OpenCode 读图后发出的用户图片能转成 `input_image`，`file` 和 `input_audio` 落到未支持分支。 [Chat 内容转换](../internal/runtime/executor/helps/codex_plan_chat.go#L287)
- `preparePlanResponsesItems` 会检查普通消息的 `content[]`，但 `function_call_output` 和 `custom_tool_call_output` 直接经过同一个空分支。目前把 `input_image.file_id` 放进工具结果能通过初始与最终两道校验。 [原生输入项](../internal/runtime/executor/helps/codex_plan_responses.go#L47)
- `allowedPlanResponsesField` 缺少 `moderation`、`image`、`stream_options`、`conversation`、`context_management`、`prompt_cache_options`。原生入口会丢掉整个对象或数组。Chat 的 `include_usage` 和 `include_obfuscation` 已在出站响应转换中生效。 [根层过滤](../internal/runtime/executor/helps/codex_plan.go#L46) · [Chat SSE 转换](../internal/translator/codex/openai/chat-completions/codex_openai_response.go#L90)

公开 Chat 和 Responses 文档用于确定字段格式。OpenAI 的 Sign in with ChatGPT 预览限制针对官方 PlanSession 使用的 `api.openai.com/v1`，它允许模型支持的文本、图像和文件输入，排除了音视频、Files 上传、持久会话、`moderation` 和多类托管工具。受监控 OAuth 以同路径、同模型的证据确认能力。公开 API 的示例和模拟上游通过都不能证明该 OAuth 路径支持。 [Chat 参考](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create) · [Responses 参考](https://developers.openai.com/api/reference/resources/responses/methods/create) · [ChatGPT Plan 限制](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations)

## 字段处置

| 字段 | 落地规则 |
| --- | --- |
| Chat `messages[].content[].image_url` | 保留现有 HTTP(S) 和 Base64 Data URL、`detail` 及顺序。继续把 OpenCode 工具结果之后的用户图片转换成 `input_image`。 |
| Chat `content[].file` 和原生 Responses `content[].input_file` | 首批仅实现经相应路由确认可用的内联文件形态。Chat 的 `file.file_data` 和 `file.filename` 转为 `input_file.file_data` 和 `filename`。模型或路由未核验时返回字段错误。文件 ID、远程文件 URL 和额外的文件渲染参数单独确认。 |
| Responses `function_call_output.output[]`、`custom_tool_call_output.output[]` | 保留字符串和有序内容数组。把其中的图像、文件接到同一媒体校验。保留工具结果类型、`call_id`、声明位置及响应回放顺序。 |
| `input_image.file_id`、`file.file_id`、`input_file.file_id`、`input_file.file_url` | 分别返回具体字段错误，直到确认对应上游和文件归属语义。官方 Plan 预览不启用 Files 上传能力。 |
| Chat `input_audio.{data,format}`、`messages[].audio.id`、`audio.{voice,format}`、音频输出 `modalities` | 为已知音频字段返回明确错误。官方 Plan 的音视频不支持。受监控 OAuth 缺少证据时执行相同拒绝。 |
| `moderation.policy.{input,output}.mode` | 两个入口识别这个对象。在未提供该能力的路由上，省略或 `null` 表示未请求额外审核，其他值都返回字段错误。验证 `block` 请求在生成请求发往上游前失败。 |
| Responses `conversation`、`conversation.id`、`previous_response_id` | 对字符串 ID 和 `{ "id": "…" }` 分别返回 `conversation` 和 `conversation.id` 字段错误，并提示在 `input` 提交历史。缺省与 `null` 按无会话引用处理。保留 `previous_response_id` 的既有兼容行为，文档继续要求客户端携带完整历史。 |
| Responses `image.context_compression`、`stream_options.include_obfuscation` | 分路由确认支持后保留显式值，并证明实际请求或 SSE 生效。证据缺失时返回字段错误。Chat 自有的流式选项继续生效。 |
| Responses `context_management[].compact_threshold` | 以连续两轮测试验证压缩产生的记录及其回放。阈值只有在完整回放可证实的路由上开放。其余路由明确报错。 |
| `prompt_cache_options`、内容块 `prompt_cache_breakpoint` | 顶层选项与内容块断点成对验证。保留已有原生空对象的兼容行为。非空选项与显式断点只有在路由证实接受并能保留位置时开放。校验系统提示转成 `instructions` 时的断点行为。 |
| Responses `file_search`、`tool_search`、`tool_search_call`、`tool_search_output` | 保持官方 Plan 的明确拒绝并覆盖配置插入路径。受监控 OAuth 未核验同类能力时保持拒绝。保留已工作的函数、命名空间、`additional_tools` 和网页搜索回放。文件输入和托管文件搜索分别验收。 |
| Chat `web_search_options`、`prediction.content`、`messages[].name`、流式 `tools[].custom.format.grammar` | 保持现有明确拒绝并固定测试。网页搜索可继续使用已支持的原生入口。任何 Chat 搜索映射都需另行证明引用、工具行为和计费。位置处理遵循 ADR 0012。非流式自定义语法及普通工具继续可用。 |
| 映射后的 `max_output_tokens`、`top_logprobs` | 官方 Plan 预览文档明确排除，两条入口在官方 Plan 路由上应拒绝请求中实际指定的限制，不做静默降级。受监控 OAuth 保留现有映射。官方 Plan 模拟成功用例移除两个字段，另加真实校验顺序的拒绝用例。 |

未支持的 `type` 值、已知字段的错误类型和失配的角色都要返回路径明确的 400。可选字段缺省与协议允许的 `null` 按其定义处理。协议对象中未知键的整个值可以忽略，包括任意深度的数组和对象。工具参数字符串、JSON Schema、语法定义、原生回放字段及显式提供的 `phase` 按其协议保留。路由能力取自代码中经过验证的合同。

## 实施步骤

### 1. 建立合同用例，修正静默丢失

在 `internal/runtime/executor/helps/codex_plan_test.go` 增加表驱动用例覆盖上述字段。每条按 Chat 或 Responses 入口、字段位置、期望出站字段或错误编写。先保留红测证据，覆盖 `moderation.block` 被丢、原生会话和压缩选项被丢，以及媒体嵌套层校验不一致。每个阶段复用同一套样例。

在 `helps/codex_plan.go`、`helps/codex_plan_chat.go` 和 `helps/codex_plan_responses.go` 里区分已知且可用、已知但受限、已知格式错误、未知扩展四种情况。保留现有按类型分支和构造出站对象的方法。按受影响的协议路径读取字段，避免递归过滤工具参数或 Schema。对暂未开放的明确字段走现有请求错误，路径写进错误消息。保留当前 `previous_response_id` 和空 `prompt_cache_options: {}` 的兼容测试。

在 `codex_plan_executor.go` 从已有官方 PlanSession 和受监控 OAuth 分支传入上游合同。现有 `PreparePlanRequest` 和 `ValidatePlanPayloadRules` 的其他调用点一并核对。请求转换前验证 Chat 语义，原生标准化和配置覆盖后的校验使用相同的上游限制。保留 payload 规则只执行一次的行为。最终请求中的受限项返回字段错误。把新增能力判定放在 `helps/codex_plan.go` 所属适配层，以已选择的上游类型、实际上游模型 ID 和能力为键。从未验证的组合默认拒绝新增能力。执行器在每次选择凭据后使用本次上游的合同，重试不得继承前一次的能力判断。

**验证** `go test ./internal/runtime/executor/helps -run 'TestPlan(Chat|Responses|DropsUnknownTopLevelFields|KnownOptions)' -count=1`。已知受限路径返回字段错误，未知扩展与现有兼容样例通过。

### 2. 统一工具输出和普通消息的媒体校验

在 `helps/codex_plan_responses.go` 为两种工具结果补充显式分支。对已提交的结果内容验证 `output` 是字符串或合法的内容块数组。对媒体共用已有 URL 和 `detail` 检查与后续文件检查，路径区分 `input[i].content[j]` 和 `input[i].output[j]`。保留原生数组的顺序、已有 `id`、`call_id`、`status` 和其他回放元数据。对协议允许的缺省值和 `null`，把兼容样例写进测试。配置改变数组内容后再次校验已知字段。Chat 仍按其官方格式处理工具消息文本和随后独立的用户附件。

**验证** `go test ./internal/runtime/executor/helps -run 'TestPlan(ResponsesImage|ToolOutputMedia)' -count=1`。覆盖混合文字和图片、合法字符串、两种工具类型、损坏 URL、未支持文件 ID、未知媒体类型及缺少必填字段。HTTP 测试需证明非法输入不会调用上游，也不会新增额度预留。

### 3. 打通 OpenCode 内联文件和有证据的选项

按官方 Plan 与受监控 OAuth 分别确认预期入参和账单。用不含业务数据的最小 PDF，验证模型回答文件中事先设定的短句，排除上游接受请求却忽略附件。文件映射读取已核验的官方形态，校验文件名、编码与适用大小。网关只处理客户提交的文件数据。既有图片数据不转换成文本或代理上传。

待模型与路由验证后，再打开原生和 Chat 共用的 `input_file` 分支。普通消息和工具结果数组分别用一条请求证明该场景的支持情况，只开放通过的位置。对于图片压缩、原生流混淆和缓存选项，用每次只改变一个字段的请求确认显式值及可观测结果。上下文压缩需要回放验证。若官方资料与实际返回不一致，保留拒绝并在能力表写明。继续实施其余已证实的项目。

**验证** `go test ./internal/runtime/executor/helps ./internal/api -run 'Test(PlanInlineFile|ManagedCodex(Chat|Responses)HTTPContract)' -count=1`。预期模拟上游收到原始文件内容、顺序及对应模型。两个入口回包符合各自的协议。实际能力验收在第 4 步记录。

### 4. 验证计费、公开入口和发布条件

复用现有 HTTP 网关 fixture 与已验证 Plan 集成用例。新增拒绝路径与合法媒体路径的 ledger 断言。拒绝请求零上游调用、零预留。成功请求仍按已确认的终态输入、缓存和输出 token 结算一次。上游缺少计费数据时保留待结算。若出现新计费桶或费用，保留该能力的禁用状态，先补其账单合同与用例。

真实验证使用隔离凭据和预算。受监控 Business 可扩展已有 `TestManagedCodexResponsesBusinessProbe`，沿用 `CPA_CODEX_RESPONSES_PROBE_AUTH` 指向仅 access token 的隔离凭据文件。官方 PlanSession 的真实用例需走授权完成且符合部署要求的独立连接。验证记录只写上游类型、模型、客户端版本、请求形态、状态、结果、用量类型和是否实际计费。正式接入分别记录通过的模型与路由。失败或无法验证的能力留在明确拒绝状态。

在本地网关跑 OpenCode 读图、读 PDF、工具回合回放。分别记录真实客户端、模拟上游和真实上游的覆盖。更新 `DESIGN.md`、ADR 0004、ADR 0014 与 `docs/api-reference_CN.md`。将两类上游的能力边界与错误约定写入新的 ADR，按实施时的可用编号更新索引。

真实 Business 验证使用 `go test ./internal/api -run '^TestManagedCodexResponsesBusinessProbe$' -count=1 -v`。扩展探针后，用病例名称区分附件位置和选项。官方 PlanSession 使用隔离运行的网关，把已验证 PlanSession 对应的公开模型加入测试用户权限和额度。先经网关的 `/v1/responses` 提交可回放的文本与内联媒体，再通过 `/v1/chat/completions` 提交等价 Chat 请求。对比授权范围内的流结束、内容与用量。现有 `TestOfficialPlanVerifiedFlowSettlesCreditsAndDeniesNextAttempt` 仅提供模拟证据。OpenCode 验证记录 `opencode --version`、隔离配置中的网关地址和模型别名，以及流式回合是否通过。可用现有 Docker fixture 补测原生客户端回放。 [本地 fixture 与命令](../test/fixtures/native_codex_responses/README.md)

## 预计文件范围

- 请求和执行 `internal/runtime/executor/helps/codex_plan.go`、`codex_plan_chat.go`、`codex_plan_responses.go`，以及 `internal/runtime/executor/codex_plan_executor.go`。如需提取共享媒体逻辑，放在同一 `helps` 目录，避免改变普通 Codex 或其他提供商。
- 单元和接口回归 `internal/runtime/executor/helps/codex_plan_test.go`、`internal/runtime/executor/codex_plan_integration_test.go`、`internal/api/codex_chat_contract_test.go`、`internal/api/codex_responses_contract_test.go`。
- 文档 `DESIGN.md`、`docs/adr/0004-ignore-unknown-codex-plan-fields.md`、`docs/adr/0014-preserve-native-codex-responses-tool-turns.md`、新 ADR 与索引、`docs/api-reference_CN.md`、计划索引。
- OAuth 授权、模型发现、部署、额度公式和一般 OpenAI 兼容提供商属于其他改动。计费证据与本方案不兼容时，先限制该能力，另行确定计费改动范围。

## 验收与命令

从仓库根目录运行。

```powershell
$planGoFiles = @(
    'internal/runtime/executor/helps/codex_plan.go',
    'internal/runtime/executor/helps/codex_plan_chat.go',
    'internal/runtime/executor/helps/codex_plan_responses.go',
    'internal/runtime/executor/helps/codex_plan_test.go',
    'internal/runtime/executor/codex_plan_executor.go',
    'internal/runtime/executor/codex_plan_integration_test.go',
    'internal/api/codex_chat_contract_test.go',
    'internal/api/codex_responses_contract_test.go'
)
gofmt -w $planGoFiles
go test ./internal/runtime/executor/helps ./internal/runtime/executor ./internal/api ./internal/translator/codex/openai/chat-completions -run '^(TestPlan|TestManagedCodex|TestOfficialPlanVerifiedFlowSettlesCreditsAndDeniesNextAttempt)' -count=1
go test ./...
$binary = Join-Path ([IO.Path]::GetTempPath()) ('cliproxyapi-verify-' + [guid]::NewGuid().ToString('N') + '.exe')
try {
    go build -o $binary ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw 'CLIProxyAPI build failed' }
} finally {
    if (Test-Path -LiteralPath $binary) { Remove-Item -LiteralPath $binary }
}
git diff --check
```

普通本地与 CI 测试保持 `CPA_CODEX_RESPONSES_PROBE_AUTH` 未设置。真实探针仅在单独验收中运行。已修改的 Go 文件先执行 `gofmt`。编译产物放入系统临时目录，验收后清理。如全量测试在 Windows 长时间未完成，记录实际状态并在 CI 或隔离环境重跑，分别报告专项与全量结果。

发布前在隔离部署复验已开放的模型和路由，保留现有版本作为回退目标。如果已支持的图文请求、工具回放或额度结算出现回归，停止推广并回退服务版本。真实套餐探针及部署分别按运行环境和预算授权执行。

- [ ] 未知字段携带对象、多层数组时被跳过。已知键收到错误值或未知 `type` 时返回对应路径。
- [ ] `moderation.block` 等已属协议但网关无法执行的配置产生明确 HTTP 400。原始请求和 payload 规则注入都覆盖。
- [ ] 图片和文件在普通消息、工具结果中的兼容规则一致，工具记录和串行回放顺序可重现。
- [ ] OpenCode 图文回合、Chat 流式与非流式、原生 Responses SSE、函数调用、结构化输出、网页搜索回放回归通过。
- [ ] 实际开放的能力拥有对应模型和上游路由的通过证据。未验证的路由仍明确拒绝。
- [ ] 不支持请求的额度预留为零。已有计费场景的结算和待结算回归通过。
- [ ] 对照实施基线检查已提交与未提交改动，确认在上面的文件范围内。编译与文档验收完成后更新计划索引。

## 停止条件

字段语义或计费无法确认时，只冻结对应能力并记录缺口。发现模型默默忽略附件或设置、原生续聊丢失回放项、位置字段绕过处理、拒绝请求产生预留时，先修复或停在该阶段。需要新上传接口、状态存储、托管工具或修改计费时，单独确定范围。现有图片修复因基线漂移未带入时，先恢复并验证再继续。

## 执行记录

| 项目 | 记录 |
| --- | --- |
| 模式 | 规划，交付可执行 Markdown |
| 已确定范围 | 托管 Codex Chat 和 Responses 的字段契约、媒体和工具回放一致性、对应验证 |
| 推荐取舍 | 已知受限字段明确拒绝，内联文件先行，其他能力按上游和模型证据开放 |
| 依据 | 本地网关用例与适配器样例，官方公共协议及 ChatGPT Plan 限制 |
| 基线验证 | `go test` 定向执行网关合同、官方 Plan 结算、适配器和 Chat 响应测试，四个包均通过。真实新能力尚待验证。 |
| 计划校核 | 独立通读后补充了两种会话 ID 形态、按媒体位置验证的能力合同和真实探针命令。 |
| 实施授权 | 当前请求交付计划。代码修改和真实上游验证留在实施阶段。 |
| 人工验收 | 实施后核对真实路由支持表、OpenCode 回合及计费证据 |

## 证据

- [Chat HTTP 合同](../internal/api/codex_chat_contract_test.go#L44) · [Responses HTTP 合同与 Business 探针](../internal/api/codex_responses_contract_test.go#L360) · [官方 Plan 集成与结算](../internal/runtime/executor/codex_plan_integration_test.go#L39)
- [现有原生回放决策](../docs/adr/0014-preserve-native-codex-responses-tool-turns.md) · [出站位置处理](../docs/adr/0012-strip-codex-location-at-egress.md) · [现有 HTTP 接口说明](../docs/api-reference_CN.md)
- [文件输入](https://developers.openai.com/api/docs/guides/file-inputs) · [上下文压缩](https://developers.openai.com/api/docs/guides/compaction) · [提示缓存](https://developers.openai.com/api/docs/guides/prompt-caching)
