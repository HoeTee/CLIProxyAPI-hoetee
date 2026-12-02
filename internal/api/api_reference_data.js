const apiManagementPrefix = "/v0/management";
const apiUsageReportPrefix = apiManagementPrefix + "/plugins/usage-report/api";
const apiReferenceOfficial = "https://help.router-for.me/cn/management/api";
const apiReferencePluginDocs = "https://github.com/andyWang1688/cpa-usage/tree/v0.4.0";

const apiHistoryQuery = [
  ["from", "RFC3339", "开始时间。默认比 to 早 24 小时，最长可查 400 天。", "query"],
  ["to", "RFC3339", "结束时间。默认当前时间。", "query"],
  ["provider", "string", "按提供商筛选。", "query"],
  ["model", "string", "按模型名匹配。", "query"],
  ["outcome", "string", "succeeded、failed、rejected、canceled、imported、pending。", "query"],
  ["request_id", "string", "按请求 ID 筛选。", "query"],
  ["bucket", "string", "hour、day、month。hour 最长 31 天。", "query"],
  ["billing_status", "string", "reserved、dispatched、pending、settled、released。", "query"],
  ["unit", "string", "points、credits、CNY、AFP。", "query"],
  ["limit", "integer", "每页条数。1–100，默认 50。", "query"],
  ["offset", "integer", "从第几条开始。非负，默认 0。", "query"]
];
const apiAdminHistoryQuery = [...apiHistoryQuery,
  ["client", "string", "用户 ID。", "query"],
  ["tenant", "string", "租户 ID。", "query"],
  ["attribution", "string", "captured 或 unknown。unknown 不能与 tenant 同用。", "query"]
];
const apiPagination = [
  ["total", "integer", "匹配总数。"],
  ["limit", "integer", "分页大小。"],
  ["offset", "integer", "分页偏移量。"]
];
const apiUsageRows = [
  ["rows", "object[]", "请求记录。"],
  ["rows[].request_id", "string", "请求 ID，可省略。"],
  ["rows[].at", "RFC3339", "记录时间。"],
  ["rows[].provider", "string", "提供商。"],
  ["rows[].model", "string", "模型名，可省略。"],
  ["rows[].outcome", "string", "请求结果。"],
  ["rows[].status_code", "integer", "HTTP 状态码，可省略。"],
  ["rows[].input_tokens", "integer | null", "输入 token 数，null 表示无记录。"],
  ["rows[].output_tokens", "integer | null", "输出 token 数，null 表示无记录。"],
  ["rows[].cached_tokens", "integer | null", "缓存 token 数，null 表示无记录。"],
  ...apiPagination
];
const apiHistoryTallies = "calls、succeeded、failed、rejected、canceled、imported、input_tokens、output_tokens、cached_tokens。";
const apiHistoryCoverage = [
  ["coverage_start", "RFC3339", "统计覆盖起点。"],
  ["incomplete_since", "RFC3339", "存在数据缺失的起点，可省略。"],
  ["billing_projection", "object", "计费覆盖状态，含 last_sequence、incomplete_since（可省略）。"]
];
const apiClientShape = "id、display_name、tenant_id、tenant_name、note、disabled、allowed_providers、quotas";
const apiClientEdit = [
  ["expected_revision", "string", "GET /v0/management/clients 返回的 revision。", "body", true],
  ["display_name", "string", "显示名称。", "body"],
  ["tenant_id", "string", "租户 ID。", "body"],
  ["note", "string", "备注。", "body"],
  ["disabled", "boolean", "是否禁用。", "body"],
  ["allowed_providers", "string[]", "允许的提供商。", "body"],
  ["quotas", "object", "codex 使用 weekly-credits 或 weekly-usd，deepseek 使用 limit-cny，glm 使用 five-hour-points、weekly-points 或旧字段 five_hour_tokens、weekly_tokens。", "body"]
];
const apiSavedRevisions = [
  ["saved_revision", "string", "保存后的配置版本。"],
  ["applied_revision", "string", "运行中生效的配置版本。"]
];
const apiClientResult = [["client", "object", apiClientShape + "。"], ...apiSavedRevisions];
const apiIssuedKey = ["api_key", "string", "新生成的用户 Key。"];
const apiTenantFields = ["tenants", "object[]", "每项含 id、name、member_count。"];
const apiTenantName = ["name", "string", "租户名称，最多 80 字符。", "body", true];
const apiTenantRevision = ["expected_revision", "string", "GET /v0/management/tenants 返回的 revision。", "body", true];
const apiCodexOAuthProviderFields = [
  ["providers", "object[]", "已命名的 Codex OAuth 额度池。"],
  ["providers[].id", "string", "稳定的提供商 ID。旧额度池为 codex，新池为 codex-pool- 开头；改名不改变 ID。"],
  ["providers[].name", "string", "用户指定的显示名称。"],
  ["providers[].connection_id", "string", "绑定的 OAuth 认证文件 ID。个人与 Business 工作区分别绑定。"],
  ["providers[].kind", "string", "协议类型，固定为 codex。"],
  ["revision", "string", "全局配置版本，下一次写入时作为 expected_revision。"]
];
const apiCodexOAuthProviderSaved = [
  ["provider", "object", "本次创建或重命名的提供商，字段同 providers[]。"],
  ...apiCodexOAuthProviderFields,
  ["saved", "boolean", "配置是否已持久化。"]
];
const apiCodexOAuthName = ["name", "string", "1–80 个字符；忽略首尾空白及大小写后不得与其他提供商重名。", "body", true];
const apiCodexOAuthRevision = ["expected_revision", "string", "GET /codex-oauth-providers 返回的 revision。", "body", true];
const apiPluginID = ["id", "string", "插件 ID，例如 usage-report。", "path", true];
const apiPluginAuthIndex = (location, aliases) =>
  ["auth_index", "string", "认证文件的索引。别名 " + aliases + "。", location, true];
const apiOK = [["status", "string", "成功时为 ok。"]];
const apiPluginQuotaReset = [...apiOK, ["auth_index", "string", "凭据索引。"], ["message", "string", "插件返回的说明，可省略。"]];
const apiPluginQuotaResponse = [
  ["subscription", "object", "订阅信息。含 plan、tierName、tierId，可省略。"],
  ["summary", "object[]", "汇总指标。含 key、label、value、unit、format、currency，可省略。"],
  ["serverTimeOffsetMs", "integer", "服务端时间偏差（毫秒），可省略。"],
  ["groups", "object[]", "额度分组。含 displayName、buckets，可省略。"],
  ["groups[].buckets", "object[]", "额度窗口。含 window、remainingFraction、resetTime、description。"]
];
const apiPluginPricingResponse = [
  ["models", "object[]", "价格记录。每项含 model、provider、price、custom。"],
  ["models[].price", "object | null", "含 input、output、cache_read、cache_write、tiers。分段费率含 above 和对应费率。"],
  ["currency", "string", "币种。"],
  ["version", "integer", "价格版本。"],
  ["updated_at", "RFC3339", "更新时间。"],
  ["checked_at", "timestamp", "检查时间。"],
  ["update_error", "string", "刷新错误。"],
  ["source", "string", "价格数据来源。"]
];

function apiReferenceEntry(method, path, title, input, output, options = {}) {
  return {method, path, title, input, output, ...options};
}

const apiReferenceGateway = [
  apiReferenceEntry("GET", "/v1/usage", "查询自己的用量", apiHistoryQuery, apiUsageRows,
    {query: "provider=codex&limit=20", errors: "400 参数无效或提供了 client / client_id / tenant / tenant_id。401 无有效用户 Key。503 用量存储不可用。"}),
  apiReferenceEntry("GET", "/v1/models", "查询可用模型",
    [["anthropic-version", "string", "选择 Claude 模型列表格式。", "header"]],
    [["object", "string", "OpenAI 格式为 list。"], ["data", "object[]", "模型对象列表。模型 ID 位于 data[].id，元数据随提供方变化。"],
      ["first_id", "string | null", "Claude 格式的首项 ID。"], ["last_id", "string | null", "Claude 格式的末项 ID。"],
      ["has_more", "boolean", "Claude 格式的分页标记。"]]),
  apiReferenceEntry("POST", "/v1/chat/completions", "Chat Completions（含 Codex）",
    [["model", "string", "使用 /v1/models 返回的完整公开模型 ID。配置前缀 rewardee 后使用 rewardee-gpt-6.2-sol；不再使用裸名或 rewardee/gpt-6.2-sol。", "body", true],
      ["messages", "object[]", "每条含 role、content，可按角色包含 name、tool_calls、tool_call_id。content 可为字符串或内容块。", "body", true],
      ["stream", "boolean", "是否流式返回。", "body"],
      ["stream_options", "object", "include_usage 请求独立的流式用量分片，include_obfuscation 控制流式填充。", "body"],
      ["max_tokens", "integer", "旧版输出 token 上限。托管 Codex 在 max_completion_tokens 省略或为 null 时使用此值。", "body"],
      ["max_completion_tokens", "integer", "生成 token 上限，包含推理 token。托管 Codex 将此字段优先映射为 max_output_tokens。", "body"],
      ["temperature / top_p", "number", "采样设置。托管 Codex 只接受默认值。", "body"],
      ["stop", "string | string[]", "停止序列。托管 Codex 不支持。", "body"],
      ["n", "integer", "候选数。托管 Codex 只支持一个候选。", "body"],
      ["response_format", "object", "输出格式，按模型支持情况填写。", "body"],
      ["tools", "object[]", "可供模型调用的工具。", "body"],
      ["tool_choice", "string | object", "工具选择方式。", "body"],
      ["parallel_tool_calls", "boolean", "是否允许并行工具调用。", "body"],
      ["reasoning_effort", "string", "推理强度，按模型支持情况填写。", "body"],
      ["其他顶层字段", "any", "Codex Official Plan 丢弃不认识的顶层字段，继续处理其余参数。GLM、DeepSeek 原生 Chat 路径将扩展字段交给上游。", "body"]],
    [["id", "string", "响应 ID。"], ["object", "string", "响应类型。"], ["created", "integer", "创建时间（Unix 秒）。"],
      ["model", "string", "响应模型。"],
      ["choices", "object[]", "候选结果。包含 message、index、finish_reason，并可能含 logprobs。"],
      ["usage", "object", "包含 prompt_tokens、completion_tokens、total_tokens。缓存和推理明细随上游返回。"],
      ["SSE", "event stream", "stream=true 时，通过 choices[].delta 逐步返回输出，以 [DONE] 结束。"]],
    {body: {model: "business-gpt-6.2-sol", messages: [{role: "user", content: "Count from 1 to 100."}], max_completion_tokens: 32, stream: false},
      response: {model: "business-gpt-6.2-sol", choices: [{index: 0, finish_reason: "length"}], usage: {completion_tokens: 32}},
      errors: "400 必填字段缺失或受支持的参数无效。401 Key 无效。403 提供商访问受限。429 到达配额或速率限制。503 managed quota policy is unavailable 表示配额策略或账号绑定未就绪；unverified Codex model rate 表示缺少已验证费率。"}),
  apiReferenceEntry("POST", "/v1/responses", "Responses",
    [["model", "string", "使用 /v1/models 返回的完整公开模型 ID，前缀与模型名以连字符连接。", "body", true], ["input", "string | object[]", "输入文本或输入项。Codex Official Plan 要求输入项数组。", "body"],
      ["instructions", "string", "对模型的指示。", "body"], ["stream", "boolean", "是否流式返回。Codex Official Plan 要求 true。", "body"],
      ["store", "boolean", "是否保存响应。Codex Official Plan 要求 false。", "body"],
      ["tools", "object[]", "可供模型调用的工具。", "body"], ["tool_choice", "string | object", "工具选择方式。", "body"],
      ["reasoning", "object", "推理设置。", "body"], ["max_output_tokens", "integer", "输出 token 上限。", "body"],
      ["text", "object", "文本输出设置。", "body"], ["previous_response_id", "string", "由所用上游或转换器决定。Codex Official Plan 会忽略此字段，请通过 input 提交所需上下文。", "body"],
      ["其他顶层字段", "any", "Codex Official Plan 丢弃不认识的顶层字段，继续处理其余参数。", "body"]],
    [["id", "string", "响应 ID。"], ["object", "string", "响应类型。"], ["status", "string", "响应状态。"],
      ["model", "string", "响应模型。"], ["output", "object[]", "输出项。"],
      ["usage", "object", "包含 input_tokens、output_tokens、total_tokens，细分字段随提供方返回。"],
      ["SSE", "event stream", "流式返回 Responses SSE 事件。达到输出上限时可返回 response.incomplete，原因是 max_output_tokens。"]],
    {body: {model: "business-gpt-6.2-sol", input: [{role: "user", content: "Reply with OK."}], max_output_tokens: 32, stream: true, store: false}}),
  apiReferenceEntry("GET", "/healthz", "网关健康检查", [], apiOK, {auth: "none"})
];

const apiGLMRateFields = [
  ["synced", "boolean", "本次是否成功读取并发布官方文档。GET 查询时为 false。"],
  ["error", "string", "同步失败时的说明，可省略；旧有效费率仍保留。"],
  ["snapshot", "object", "当前实际使用的费率目录与同步状态。"],
  ["snapshot.bootstrap", "boolean", "是否仍使用此前核验的内置规则。"],
  ["snapshot.last_checked_at, snapshot.last_success_at", "RFC3339", "最近检查时间和最近成功验证时间。即使费率内容没有变化，也会更新检查状态。"],
  ["snapshot.last_error", "string", "最近同步或加载错误，可省略。"],
  ["snapshot.catalog.format_version", "integer", "持久化目录格式版本。"],
  ["snapshot.catalog.version, snapshot.catalog.document_sha256", "string", "文档版本与内容 SHA256。"],
  ["snapshot.catalog.source", "string", "固定官方文档来源，不接受请求指定 URL。"],
  ["snapshot.catalog.updated_at", "RFC3339", "规则核验时间。"],
  ["snapshot.catalog.unit, snapshot.catalog.divisor", "string, integer", "积分单位 points 与 Token 计算基数。"],
  ["snapshot.catalog.models", "object", "按真实上游模型 ID 索引，每项包含 input、cached、output 十进制系数。"],
  ["snapshot.catalog.models.*.promotion", "object", "可省略。限时系数的 starts_at、ends_at 为 RFC3339；original_input、original_cached、original_output 为活动外的原系数。结束时间不含该时刻，计费按请求时间选择并冻结系数。"],
  ["snapshot.catalog.tool_rates", "object", "MCP 工具调用的积分系数。"],
  ["snapshot.catalog.peak", "object", "含 utc_offset_minutes、weekdays、start_minute、end_minute 的高峰规则。"],
  ["snapshot.catalog.off_peak_multiplier", "string", "非高峰抵扣倍率。"],
  ["available_models", "string[]", "具备有效费率的模型 ID。"],
  ["models", "object[]", "已配置模型列表。name、alias 为上游模型名和别名。"],
  ["models[].configured, models[].enabled, models[].priced, models[].callable", "boolean", "分别表示已配置、已保存启用意图、费率就绪、配置级可调用；可调用仍受用户权限、额度及上游实时状态限制。"],
  ["models[].unavailable_reason", "string", "不可调用原因：rate_unverified、model_disabled、policy_unconfigured、policy_disabled、provider_disabled、credential_unavailable；配置就绪时为空字符串。"],
  ["policy_configured", "boolean", "是否已有 GLM 额度池。"],
  ["revision", "string", "当前配置版本，模型启停使用已有额度策略 PATCH。"],
  ["enabled_models", "string[]", "唯一模型启用意图，即已有 allowed-models 字段。"]
];

const apiUsageBoardProviders = [
  ["revision", "string", "当前配置版本。更新开关时作为 expected_revision。"],
  ["providers", "object[]", "每项含稳定的提供商 id、name、enabled、status，以及已配置的 unit。"],
  ["providers[].enabled", "boolean", "用量看板按此值筛选提供商。值为 true 时允许展示和查询。"],
  ["providers[].unit", "string", "中转站配置的计费单位。points 表示积分，credits 表示 Credits，CNY 表示人民币，AFP 表示方舟套餐额度。"]
];

const apiUsageBoardTenant = ["tenant", "string", "已授权的租户 ID。", "query", true];
const apiUsageBoardRevision = ["revision", "string", "可传入 /v0/usage-board/options 返回的范围版本。范围变更时返回 409。", "query"];
const apiUsageBoardHistoryQuery = [...apiHistoryQuery, apiUsageBoardTenant, apiUsageBoardRevision,
  ["client", "string", "用户 ID。", "query"]
];

const apiReferenceUsageBoard = [
  apiReferenceEntry("GET", "/v0/usage-board/options", "查询 usage_board 可见范围", [],
    [["revision", "string", "看板范围版本。"],
      ["providers", "object[]", "只包含允许监控的提供商。每项含 id、name、enabled、status，unit 可省略。"],
      ["tenants", "object[]", "获授权的租户。每项含 id、name。"]]),
  apiReferenceEntry("GET", "/v0/usage-board/clients", "查询 usage_board 租户用户", [apiUsageBoardTenant, apiUsageBoardRevision],
    [["clients", "object[]", "每项含 id、display_name、tenant_id。"]], {query: "tenant=union_staff"}),
  apiReferenceEntry("GET", "/v0/usage-board/usage-history/summary", "查询 usage_board 用量汇总", apiUsageBoardHistoryQuery,
    [["totals", "object", apiHistoryTallies],
      ["timeline", "object[]", "按时间桶 at 聚合。"], ["billing", "object[]", "按计费单位汇总。"],
      ["tenant_clients", "object[]", "租户内按用户和提供商汇总。"], ["tenant_totals", "object[]", "按租户和提供商汇总。"]],
    {query: "tenant=union_staff&provider=deepseek&bucket=hour", errors: "403 租户未授权或指定的提供商不允许监控。省略 provider 时只统计允许监控的提供商。"}),
  apiReferenceEntry("GET", "/v0/usage-board/usage-history/requests", "查询 usage_board 请求明细", apiUsageBoardHistoryQuery,
    [...apiUsageRows, ["rows[].billing", "object[]", "计费快照，可省略。"]],
    {query: "tenant=union_staff&provider=deepseek&limit=20", errors: "403 租户未授权或指定的提供商不允许监控。"})
];

const apiReferenceManagement = [
  apiReferenceEntry("GET", apiManagementPrefix + "/provider-quota-policies/:provider", "查询提供商配额和官方费率状态",
    [["provider", "string", "提供商 ID，例如 deepseek 或命名的 Codex 额度池。", "path", true]],
    [["policy", "object", "已保存的配额策略。DeepSeek 的 calendar-valid-from 和 calendar-valid-until 为计费日历的覆盖范围。"],
      ["active", "boolean", "配额控制是否已生效。"], ["reason, reason_code", "string", "配额未就绪原因及错误码。"],
      ["saved_revision, applied_revision", "string", "已保存及已生效的配置版本。"],
      ["official_rates.profile, official_rates.snapshot", "string, object", "Codex、GLM 或 DeepSeek 当前官方费率类型及已验证快照。"],
      ["official_rates.snapshot.last_checked_at, official_rates.snapshot.last_success_at", "RFC3339", "最近检查时间和最近验证成功时间，可省略。"],
      ["official_rates.snapshot.last_error", "string", "最近一次同步失败的原因，可省略。"],
      ["official_rates.missing_rates", "string[]", "Codex 或 DeepSeek 缺少已验证费率的已配置模型。"],
      ["official_rates.models", "object[]", "GLM 已配置模型的费率和配置就绪状态。"]],
    {params: {provider: "deepseek"}}),
  apiReferenceEntry("POST", apiManagementPrefix + "/provider-quota-policies/:provider/setup", "手动同步 Codex、GLM 或 DeepSeek 官方费率",
    [["provider", "string", "提供商 ID，例如 deepseek 或命名的 Codex 额度池。", "path", true],
      ["operation", "string", "固定为 sync-official-rates。", "body", true]],
    [["synced", "boolean", "本次检查是否成功。"], ["snapshot", "object", "当前费率快照和最近检查状态。"],
      ["error", "string", "最近同步失败的说明，可省略。"]],
    {params: {provider: "deepseek"}, body: {operation: "sync-official-rates"},
      errors: "本地网关启动时检查官方费率，此后每 24 小时检查一次。同步失败时保留上一次通过验证的快照。"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/provider-quota-policies/glm-coding-plan/rates", "查询 GLM 官方积分费率", [], apiGLMRateFields),
  apiReferenceEntry("POST", apiManagementPrefix + "/provider-quota-policies/glm-coding-plan/rates/sync", "同步 GLM 官方积分费率", [], apiGLMRateFields,
    {body: {}, errors: "401 管理密钥无效。503 费率目录不可用。文档同步失败返回 synced=false，保留原有效目录；没有有效费率的新模型不会转发。"}),
  apiReferenceEntry("POST", apiManagementPrefix + "/api-call", "管理端发起 HTTP 请求",
    [["method", "string", "请求上游的 HTTP 方法。", "body", true],
      ["url", "string", "包含 scheme 与 host 的绝对 URL。", "body", true],
      ["auth_index", "string", "认证文件索引。也接受 authIndex、AuthIndex，取首个非空值。", "body"],
      ["proxy_url", "string", "支持 HTTP、HTTPS、SOCKS5、SOCKS5H、direct 和 none。优先级为请求指定代理、认证项代理、全局代理。", "body"],
      ["header", "object<string, string>", "上游请求头，可指定 Host。值中的 $TOKEN$ 会替换为选中凭据的令牌。", "body"],
      ["data", "string", "原始上游请求体，支持 $TOKEN$ 替换。", "body"]],
    [["status_code", "integer", "上游 HTTP 状态。网关转发成功时外层为 HTTP 200，此字段可为上游 4xx 或 5xx。"],
      ["header", "object<string, string[]>", "上游响应头。"], ["body", "string", "上游响应正文，JSON 正文也以字符串返回。"]],
    {body: {method: "GET", url: "@ORIGIN@/healthz", proxy_url: "direct"},
      response: {status_code: 200, header: {"Content-Type": ["application/json; charset=utf-8"]}, body: '{"status":"ok"}'},
      errors: "400 请求体、请求方法、URL、代理或令牌解析有误。502 上游传输失败或无法读取响应。"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/usage-history/requests", "查询请求明细", apiAdminHistoryQuery,
    [...apiUsageRows,
      ["rows[].client_id", "string", "发起请求的用户 ID。"],
      ["rows[].tenant_id", "string | null", "租户 ID。"], ["rows[].tenant_name", "string", "租户名称。"],
      ["rows[].user_name", "string", "用户名。"], ["rows[].attribution", "string", "记录的身份归属状态。"],
      ["rows[].identity_conflict", "boolean", "身份归属冲突，可省略。"], ["rows[].usage_only", "boolean", "只有用量观测，可省略。"],
      ["rows[].trace_id", "string", "链路追踪 ID，可省略。"], ["rows[].billing", "object[]", "计费快照，可省略。"], ...apiHistoryCoverage],
    {query: "client=demo-alice&provider=codex&limit=20"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/usage-history/summary", "查询用量汇总", apiAdminHistoryQuery,
    [["totals", "object", apiHistoryTallies],
      ["clients", "object[]", "按 client_id、provider 聚合。"],
      ["timeline", "object[]", "按时间桶 at 聚合。"],
      ["timeline[].charged_by_unit", "object", "时间段内按单位汇总的已记账金额。金额为十进制字符串，无记录时省略。"],
      ["billing", "object[]", "计费汇总，含 provider、client_id、unit、charged、reserved、pending。"],
      ["tenant_clients", "object[]", "租户内按用户和提供商汇总。查询命名额度池时已按额度池筛选，记录仍保留原提供商值，例如 codex。"],
      ["tenant_clients[].charged_by_unit", "object", "按用户、历史归属和单位汇总的已记账金额。实际记账为零时对应值是字符串 0。"],
      ["tenant_totals", "object[]", "按租户和提供商汇总。"],
      ["identity_coverage", "object", "身份归属的覆盖情况。"],
      ["token_coverage", "object", "Token 记录的覆盖情况。"], ...apiHistoryCoverage], {query: "bucket=hour&provider=codex"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/usage-history/clients", "查询用量用户范围",
    [...apiAdminHistoryQuery, ["q", "string", "搜索用户名或用户 ID。", "query"], ["selected_client", "string", "单独返回已选用户。", "query"]],
    [["rows", "object[]", "可选用户。每项含 client_id、user_name。"], ...apiPagination,
      ["selected", "object | null", "已选用户的 client_id、user_name。"],
      ["selected_in_scope", "boolean | null", "已选用户是否在范围内。"],
      ["tenant_options", "object[]", "租户选项，含 id、name、attribution。"]], {query: "q=alice&limit=20"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/usage-board/providers", "查询 usage_board 监控开关", [], apiUsageBoardProviders,
    {errors: "用量看板服务使用现有 Management Key 读取此接口。看板只展示和汇总允许监控的提供商。看板的 /api/usage 指定已关闭的提供商时返回 400。读取监控范围失败时，看板返回 502。"}),
  apiReferenceEntry("PATCH", apiManagementPrefix + "/usage-board/providers", "更新 usage_board 提供商监控开关",
    [["expected_revision", "string", "从查询监控开关的响应取得。", "body", true],
      ["provider", "string", "稳定的提供商 ID。", "body", true],
      ["enabled", "boolean", "是否允许 usage_board 监控。", "body", true]],
    apiUsageBoardProviders,
    {body: {expected_revision: "YOUR_CONFIG_REVISION", provider: "deepseek", enabled: false},
      errors: "409 配置版本已变更，请重新查询后再保存。管理员可以继续查询所有提供商的历史用量。"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/provider-overview", "查看已配置的提供商和模型", [],
    [["providers", "object[]", "当前注册的提供商。管理台使用此清单生成提供商选择项。"],
      ["providers[].id, providers[].name, providers[].protocol, providers[].status", "string", "提供商 ID、名称、上游协议和注册状态。状态为 active、configured 或 disabled。"],
      ["providers[].unit", "string", "中转站的受管计费单位。points 表示积分，credits 表示 Credits，CNY 表示人民币，AFP 表示方舟套餐额度，空字符串表示无受管计费单位。"],
      ["providers[].monitored", "boolean", "受管计费标记。用量看板的可见范围由 /v0/management/usage-board/providers 返回的 enabled 决定。"],
      ["providers[].credentials", "object[]", "凭据摘要，含 kind、name、disabled、models。"],
      ["clients", "object[]", "用户和额度，含 id、quotas。"],
      ["legacy_api_key_count", "integer", "旧式 API Key 数量。"], ["model_count", "integer", "可用模型数。"]]),
  apiReferenceEntry("GET", apiManagementPrefix + "/codex-oauth-providers", "列出命名的 Codex OAuth 提供商", [],
    [...apiCodexOAuthProviderFields,
      ["connections", "object[]", "可用于命名的普通 Codex OAuth 连接，不包含 API Key 或独立 Plan 连接。"],
      ["connections[].id, label", "string", "认证文件 ID 与显示名称。"],
      ["connections[].models", "string[]", "该连接注册的模型名称。"],
      ["connections[].disabled, selected", "boolean", "连接禁用状态、是否绑定旧 Codex 额度池。"]]),
  apiReferenceEntry("POST", apiManagementPrefix + "/codex-oauth-providers", "为 OAuth 工作区创建命名额度池",
    [apiCodexOAuthRevision, ["connection_id", "string", "GET /provider-quota-policies/codex/connections 返回的普通 Codex OAuth 连接 ID。", "body", true], apiCodexOAuthName],
    apiCodexOAuthProviderSaved,
    {body: {expected_revision: "YOUR_CONFIG_REVISION", connection_id: "YOUR_OAUTH_CONNECTION_ID", name: "Codex Business"},
      errors: "409 版本已变化、名称重复或连接不可用。绑定已有旧额度池时保留原账本和分配。新池须另行设置预算和用户额度。"}),
  apiReferenceEntry("PATCH", apiManagementPrefix + "/codex-oauth-providers/:id", "重命名 Codex OAuth 提供商",
    [["id", "string", "稳定的提供商 ID。", "path", true], apiCodexOAuthRevision, apiCodexOAuthName], apiCodexOAuthProviderSaved,
    {params: {id: "codex-pool-EXAMPLE"}, body: {expected_revision: "YOUR_CONFIG_REVISION", name: "Codex Personal"},
      errors: "404 额度池不存在。409 版本冲突或名称重复。此接口不会更换账号、账本、预算、周期或用户额度。"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/config", "读取生效配置",
    [], [["响应正文", "object", "配置对象。字段与 config.yaml 配置项对应。"]],
    {source: "https://help.router-for.me/cn/configuration/options"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/config.yaml", "下载 YAML 配置", [],
    [["响应正文", "YAML", "原始配置文件。"]], {source: "https://help.router-for.me/cn/configuration/options"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/usage-queue", "取出用量队列记录",
    [["count", "integer", "正整数，默认 1。读取会从队列移除对应记录。", "query"]],
    [["响应正文", "array", "元素为统计事件 JSON 或原始字符串。空队列返回 []。"]], {query: "count=1"}),
  apiReferenceEntry("GET", apiManagementPrefix + "/clients", "查询租户用户", [],
    [["clients", "object[]", apiClientShape + "。"], ["revision", "string", "变更时用作 expected_revision。"]]),
  apiReferenceEntry("POST", apiManagementPrefix + "/clients", "创建用户并生成 Key",
    [["id", "string", "1–64 字符，字母或数字开头，可含点、短横线和下划线。", "body", true], ...apiClientEdit],
    [...apiClientResult, apiIssuedKey],
    {status: 201, body: {id: "example-user", display_name: "Example user", expected_revision: "YOUR_CONFIG_REVISION"}}),
  apiReferenceEntry("PATCH", apiManagementPrefix + "/clients/:id", "更新用户",
    [["id", "string", "用户 ID。", "path", true], ...apiClientEdit],
    apiClientResult,
    {params: {id: "example-user"}, body: {display_name: "New name", expected_revision: "YOUR_CONFIG_REVISION"}}),
  apiReferenceEntry("POST", apiManagementPrefix + "/clients/:id/rotate", "轮换用户 Key",
    [["id", "string", "用户 ID。", "path", true], apiClientEdit[0]],
    [...apiClientResult, apiIssuedKey],
    {params: {id: "example-user"}, body: {expected_revision: "YOUR_CONFIG_REVISION"}}),
  apiReferenceEntry("GET", apiManagementPrefix + "/tenants", "查询租户", [],
    [apiTenantFields, ["revision", "string", "变更时用作 expected_revision。"]]),
  apiReferenceEntry("POST", apiManagementPrefix + "/tenants", "创建租户",
    [["id", "string", "租户 ID。", "body", true], apiTenantName, apiTenantRevision],
    [apiTenantFields, ...apiSavedRevisions],
    {status: 201, body: {id: "example-tenant", name: "Example tenant", expected_revision: "YOUR_CONFIG_REVISION"}}),
  apiReferenceEntry("PATCH", apiManagementPrefix + "/tenants/:id", "重命名租户",
    [["id", "string", "租户 ID。", "path", true], apiTenantName, apiTenantRevision],
    [apiTenantFields, ...apiSavedRevisions],
    {params: {id: "example-tenant"}, body: {name: "New name", expected_revision: "YOUR_CONFIG_REVISION"}})
];

const apiReferencePlugins = [
  apiReferenceEntry("GET", apiManagementPrefix + "/plugins", "列出已安装插件", [],
    [["plugins_enabled", "boolean", "是否启用全局插件支持。"], ["plugins_dir", "string", "插件目录。"],
      ["plugins", "object[]", "插件列表。"],
      ["plugins[].id, path", "string", "插件 ID、文件路径。"],
      ["plugins[].configured, registered, enabled, effective_enabled", "boolean", "是否已配置、已注册、已启用、实际生效。"],
      ["plugins[].supports_oauth, supports_quota", "boolean", "是否支持 OAuth 或额度查询。"],
      ["plugins[].oauth_provider, quota_provider, logo", "string", "OAuth 提供商、额度提供商、图标。quota_provider 可省略。"],
      ["plugins[].config_fields", "object[]", "配置项。每项含 name、type、enum_values、description。"],
      ["plugins[].menus", "object[]", "菜单项。每项含 path、menu、description。"],
      ["plugins[].metadata", "object | null", "插件元数据.含 name、version、author、github_repository、logo、config_fields。"]]),
  apiReferenceEntry("GET", apiManagementPrefix + "/plugin-store", "读取插件目录", [],
    [["plugins_enabled", "boolean", "是否启用全局插件支持。"], ["plugins_dir", "string", "插件目录。"],
      ["sources", "object[]", "目录源。每项含 id、name、url。"],
      ["source_errors", "object[]", "各源的错误。每项含 source_id、source_name、source_url、message，可省略。"],
      ["plugins", "object[]", "目录插件列表。"],
      ["plugins[].store_id, source_id, source_name, source_url", "string", "目录标识及来源。"],
      ["plugins[].id, name, description, author, version", "string", "插件标识及说明。"],
      ["plugins[].repository, install_type, logo, homepage, license", "string", "项目仓库、安装类型、图标、主页及许可证。"],
      ["plugins[].platforms", "object[]", "支持的平台，含 goos、goarch。"], ["plugins[].tags", "string[]", "分类标签。"],
      ["plugins[].auth_required, auth_configured", "boolean", "目录源的认证要求和配置状态。"],
      ["plugins[].installed, configured, registered, enabled, effective_enabled, update_available", "boolean", "安装、启用及更新状态。"],
      ["plugins[].installed_version, installed_source_id, install_source_status, path", "string", "本机安装版本、来源及文件路径。"]]),
  apiReferenceEntry("POST", apiManagementPrefix + "/plugin-store/:id/install", "安装或更新插件",
    [apiPluginID, ["source", "string", "目录源 ID。", "query"], ["version", "string", "安装版本，两处都提供时须一致。", "either"]],
    [["status", "string", "安装结果。"], ["source_id", "string", "目录源 ID。"], ["source_name", "string", "目录源名称。"],
      ["source_url", "string", "目录源 URL。"], ["id", "string", "插件 ID。"], ["version", "string", "已安装版本。"],
      ["install_type", "string", "安装类型。"], ["path", "string", "安装路径。"],
      ["plugins_enabled", "boolean", "全局插件开关。"], ["restart_required", "boolean", "是否需要重启。"]],
    {params: {id: "usage-report"}, body: {version: "0.4.0"}}),
  apiReferenceEntry("DELETE", apiManagementPrefix + "/plugins/:id", "卸载插件", [apiPluginID],
    [["status", "string", "卸载结果。"], ["id", "string", "插件 ID。"], ["path", "string", "插件文件路径。"],
      ["file_deleted", "boolean", "是否删除文件。"], ["configured_removed", "boolean", "是否移除配置。"],
      ["restart_required", "boolean", "是否需要重启。"]], {params: {id: "usage-report"}}),
  apiReferenceEntry("PATCH", apiManagementPrefix + "/plugins/:id/enabled", "启用或停用插件",
    [apiPluginID, ["enabled", "boolean", "插件启用状态。", "body", true]],
    apiOK, {params: {id: "usage-report"}, body: {enabled: true}}),
  apiReferenceEntry("GET", apiManagementPrefix + "/plugins/:id/config", "读取插件配置", [apiPluginID],
    [["响应正文", "object", "字段由插件定义。没有配置时可返回 {}。"]], {params: {id: "usage-report"}}),
  apiReferenceEntry("PUT", apiManagementPrefix + "/plugins/:id/config", "替换插件配置",
    [apiPluginID, ["完整配置", "object", "插件配置对象。", "body", true]],
    apiOK, {params: {id: "usage-report"}, body: {enabled: true, db_path: "data/usage-report.sqlite"}}),
  apiReferenceEntry("PATCH", apiManagementPrefix + "/plugins/:id/config", "合并插件配置",
    [apiPluginID, ["待更新配置", "object", "合并顶层字段。值为 null 时删除字段。", "body", true]],
    apiOK, {params: {id: "usage-report"}, body: {db_path: "data/usage-report.sqlite"}}),
  apiReferenceEntry("GET", apiManagementPrefix + "/plugins/:id/quota", "获取插件额度", [apiPluginID, apiPluginAuthIndex("query", "authIndex")],
    apiPluginQuotaResponse, {params: {id: "PLUGIN_ID"}, query: "auth_index=YOUR_AUTH_INDEX"}),
  apiReferenceEntry("POST", apiManagementPrefix + "/plugins/:id/quota", "通过 JSON 获取插件额度", [apiPluginID, apiPluginAuthIndex("body", "authIndex、AuthIndex")],
    apiPluginQuotaResponse, {params: {id: "PLUGIN_ID"}, body: {auth_index: "YOUR_AUTH_INDEX"}}),
  ...[["DELETE", ""], ["POST", "/reset"]].map(([method, suffix]) =>
    apiReferenceEntry(method, apiManagementPrefix + "/plugins/:id/quota" + suffix, "重置插件额度",
      [apiPluginID, apiPluginAuthIndex("either", "authIndex，JSON 也接受 AuthIndex")], apiPluginQuotaReset,
      {params: {id: "PLUGIN_ID"}, query: "auth_index=YOUR_AUTH_INDEX"})),
  ...[["fetch", "获取凭据额度", apiPluginQuotaResponse],
    ["reset", "重置凭据额度", apiPluginQuotaReset]].map(([route, title, output]) =>
    apiReferenceEntry("POST", apiManagementPrefix + "/quota/" + route, title,
      [apiPluginAuthIndex("body", "authIndex、AuthIndex"),
        ["plugin_id", "string", "指定执行操作的插件。", "body"],
        ["provider", "string", "默认使用凭据的提供商。", "body"]],
      output, {body: {auth_index: "YOUR_AUTH_INDEX"}})),
  apiReferenceEntry("GET", apiUsageReportPrefix + "/usage", "Usage Report · 查询用量",
    [["start", "YYYY-MM-DD", "开始日期，按插件运行时区。", "query"],
      ["end", "YYYY-MM-DD", "结束日期，按插件运行时区。", "query"],
      ["bucket", "string", "hour、day 或 month，默认 day。", "query"]],
    [["events", "object[]", "逐条请求数据。"],
      ["events[].ts", "number", "Unix 时间戳（秒）。"],
      ["events[].model, provider", "string", "模型名、提供商。"],
      ["events[].key", "string", "匿名分组。按账户查询自己的用量使用 /v1/usage。"],
      ["events[].input, output, cache, cache_creation, reasoning", "integer", "各类 token 数。"],
      ["events[].failed", "boolean", "请求是否失败。"],
      ["events[].latency_ms, ttft_ms", "number", "请求延迟和首 token 延迟（毫秒）。"],
      ["events[].cost, cost_status, price_version, price_basis", "计价字段", "费用、计价状态、价格版本及依据。"],
      ["buckets", "object[]", "按时间汇总。每项含 label、input、output、cache、requests、cost、unpriced。"],
      ["collected_at", "string", "采集时间。"], ["collect_err", "string", "采集错误。"],
      ["skipped", "integer", "跳过的事件数。"], ["version", "string", "插件版本。"],
      ["configured", "boolean", "插件是否已配置。"], ["timezone", "string", "插件运行时区。"]],
    {query: "bucket=day", source: apiReferencePluginDocs, errors: "400 日期、粒度等参数无效。插件需安装并启用。"}),
  apiReferenceEntry("GET", apiUsageReportPrefix + "/health", "Usage Report · 查看状态", [],
    [["service", "string", "服务名。"], ["version", "string", "插件版本。"], ["pid", "integer", "此进程内插件返回 0。"]],
    {source: apiReferencePluginDocs}),
  apiReferenceEntry("POST", apiUsageReportPrefix + "/collect", "Usage Report · 触发采集", [],
    [["collected_at", "string", "采集时间。"], ["collect_err", "string", "采集错误。"]], {source: apiReferencePluginDocs}),
  apiReferenceEntry("GET", apiUsageReportPrefix + "/pricing", "Usage Report · 查看计价表", [], apiPluginPricingResponse, {source: apiReferencePluginDocs}),
  apiReferenceEntry("POST", apiUsageReportPrefix + "/pricing", "Usage Report · 自定义价格",
    [["model", "string", "模型名。", "body", true], ["provider", "string", "提供商。", "body"],
      ["price", "object | null", "对象需含 input、output，可含 cache_read、cache_write，单位 USD / 百万 token。null 移除自定义价格。", "body"]],
    apiPluginPricingResponse, {body: {model: "gpt-6.2-sol", provider: "codex", price: {input: 1, output: 2}}, source: apiReferencePluginDocs}),
  apiReferenceEntry("POST", apiUsageReportPrefix + "/pricing/refresh", "Usage Report · 刷新公开价格", [], apiPluginPricingResponse, {source: apiReferencePluginDocs}),
  apiReferenceEntry("GET", "/v0/resource/plugins/usage-report/report", "Usage Report · 报表页面", [],
    [["响应正文", "HTML", "报表通过受管理 Key 保护的插件数据 API 加载用量。"]], {auth: "none", source: apiReferencePluginDocs})
];
