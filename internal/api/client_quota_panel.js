const arkProtocol = "ark-agent-plan";
const arkPAYG = "ark-payg";

function isArkProtocol(protocol) {
  return protocol === arkProtocol || protocol === arkPAYG;
}
const quotaProviders = [
  {id: "codex", tab: "codex", name: "Codex", icon: "C", unit: "Credits", fields: [["weekly-credits", "weekly-credits", "quota.weekly_limit_credits"]]},
  {id: "deepseek", tab: "DeepSeek", name: "DeepSeek", icon: "D", unit: "CNY", fields: [["limit-cny", "limit-cny", "quota.lifetime_limit_cny"]]},
  {id: "glm-coding-plan", tab: "GLM", name: "GLM", icon: "G", unit: "quota.points", fields: [["five-hour-points", "five-hour-points", "quota.5_hour_limit_points"], ["weekly-points", "weekly-points", "quota.weekly_limit_points"]]}
];
function localizedQuotaProvider(provider) {
  return {...provider, unit: quotaProviderKind(provider) === "glm-coding-plan" ? consoleText(provider.unit) : provider.unit,
    fields:provider.fields.map(([field, policy, label]) => [field, policy, consoleText(label)])};
}
const quotaNumber = {format: value => consoleNumber(value, {maximumFractionDigits: 2})};
const quotaAmount = {format: value => consoleNumber(value, {maximumFractionDigits: 8})};
const quotaTime = {format: value => consoleDate(value, {month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", timeZone: "Asia/Shanghai"})};
const quotaControls = {display: "flex", alignItems: "center", flexWrap: "wrap", gap: 8};
const quotaProviderKind = provider => provider.kind || provider.id;
const quotaPolicyKey = provider => provider.historyId || provider.tab?.toLowerCase() || provider.id;
function codexQuotaSnapshot(state, selectedConnectionID, connectionID) {
  const upstream = state.upstream, policy = state.policy;
  if (!connectionID || selectedConnectionID !== connectionID || !policy?.["account-id"] || !upstream?.source ||
    policy["account-id"] !== connectionID ||
    upstream.account_id !== policy["account-id"] || upstream.pool_id !== policy["pool-id"] || !upstream.observed_at) return null;
  return {...upstream, connection_id: connectionID, verified: true};
}
const panelOverviewPath = "/provider-overview";

const panelGLMCodingBase = "https://open.bigmodel.cn/api/coding/paas/v4";

function panelGLMCodingPlan(base) {
  return base.trim().replace(/\/+$/, "").replace(/\/(models|chat\/completions)$/i, "") === panelGLMCodingBase;
}

consoleRegisterRows({
  "providers.capabilityUnknown": ["Quota and rate adapter capability is unconfirmed for this connection.", "此连接的额度与费率适配能力尚未确认。", "此連線的額度與費率適配能力尚未確認。", "Поддержка квот и тарифов для этого подключения не подтверждена."],
  "providers.rawUnknown": ["Not provided by registry", "注册表未提供", "註冊表未提供", "Не предоставлено реестром"],
  "providers.modelRange": ["Excluded upstream models (optional)", "排除的上游模型（可选）", "排除的上游模型（選填）", "Исключённые модели (необязательно)"],
  "providers.modelRangeHelp": ["Comma-separated upstream names. Leave unchanged to preserve the connection model range.", "填写逗号分隔的上游模型名。未编辑时保留连接的现有模型范围。", "填寫逗號分隔的上游模型名稱。未編輯時保留連線的現有模型範圍。", "Имена моделей через запятую. Без изменений сохраняется текущий список."],
  "providers.rawModel": ["Upstream model", "原始模型", "原始模型", "Исходная модель"],
  "providers.model": ["Model", "模型", "模型", "Модель"],
  "providers.publicModel": ["Public model", "对外模型", "對外模型", "Публичная модель"],
  "providers.noPrefix": ["None", "无", "無", "Нет"],
  "providers.unavailableShort": ["Unavailable", "读取失败", "讀取失敗", "Недоступно"],
  "providers.loadingShort": ["Loading", "读取中", "讀取中", "Загрузка"],
  "providers.prefixLabel": ["Prefix", "前缀", "前綴", "Префикс"],
  "providers.advanced": ["Advanced settings", "高级设置", "進階設定", "Дополнительные настройки"],
  "providers.cancel": ["Cancel", "取消", "取消", "Отмена"],
  "providers.modelMapping": ["Upstream and public model mapping", "原始与公开模型对应关系", "原始與公開模型對應關係", "Соответствие исходных и публичных моделей"],
  "providers.modelSources": ["Connection and registry model lists", "连接与注册表模型清单", "連線與註冊表模型清單", "Списки моделей подключения и реестра"],
  "providers.modelDetails": ["Models", "模型清单", "模型清單", "Модели"],
  "providers.prefix": ["Model prefix (optional)", "模型前缀（可选）", "模型前綴（選填）", "Префикс модели (необязательно)"],
  "providers.prefixHelp": ["Only prefix-model is published when a prefix is set.", "填写前缀后，仅发布 前缀-模型名。", "填寫前綴後，僅發布 前綴-模型名。", "С префиксом публикуется только префикс-модель."],
  "providers.manage": ["Manage providers", "管理提供商", "管理提供商", "Управление провайдерами"],
  "providers.boundConnection": ["Bound connection. Create another provider to use another account.", "已绑定连接。使用其他账号请建立独立提供商。", "已綁定連線。使用其他帳號請建立獨立提供商。", "Подключение закреплено. Для другого аккаунта создайте провайдера."],
  "providers.clearPrefix": ["Clear prefix", "清空前缀", "清空前綴", "Очистить префикс"],
  "providers.save": ["Save provider", "保存提供商", "儲存提供商", "Сохранить провайдера"],
  "providers.connectionFieldsLoading": ["Loading saved connection settings", "正在读取已保存的连接设置", "正在讀取已儲存的連線設定", "Загрузка сохранённых настроек подключения"],
  "providers.connectionFieldsFailed": ["Saved connection settings could not be read. Refresh to retry.", "无法读取已保存的连接设置，请刷新重试。", "無法讀取已儲存的連線設定，請重新整理重試。", "Не удалось прочитать настройки подключения. Повторите обновление."],
  "providers.connectionSaved": ["Connection settings saved. Provider name was not saved. Retry to finish.", "连接设置已保存，提供商名称未保存。请重试以完成设置。", "連線設定已儲存，提供商名稱未儲存。請重試完成設定。", "Настройки подключения сохранены. Имя провайдера не сохранено. Повторите попытку."],
  "providers.planUnknown": ["Plan type not provided", "套餐类型未提供", "套餐類型未提供", "Тип плана не предоставлен"],
  "providers.seatUnknown": ["Seat tier not provided", "席位档位未提供", "席位等級未提供", "Уровень места не предоставлен"],
  "quota.codexLocalWeek": ["The upstream account reports no weekly window. The local budget still resets weekly.", "上游未报告周窗口，本地预算仍按周重置。", "上游未回報週視窗，本地預算仍按週重設。", "Провайдер не сообщает недельное окно. Локальный бюджет по-прежнему сбрасывается еженедельно."],
  "providers.modelSource": ["Registered runtime models", "来源为运行时已注册模型", "來源為執行時已註冊模型", "Модели из реестра сервера"],
  "rates.sync": ["Sync official rates", "同步官方费率", "同步官方費率", "Синхронизировать тарифы"],
  "rates.title": ["Official rates", "官方费率", "官方費率", "Официальные тарифы"],
  "rates.syncing": ["Syncing rates…", "正在同步费率…", "正在同步費率…", "Синхронизация тарифов…"],
  "rates.synced": ["Official rates synchronized", "官方费率已同步", "官方費率已同步", "Официальные тарифы обновлены"],
  "rates.syncConnection": ["Save the upstream connection to select its official rate card.", "请先保存上游连接，以确定适用的官方费率表。", "請先儲存上游連線，以確認適用的官方費率表。", "Сохраните подключение, чтобы выбрать официальный тариф."],
  "rates.publishedAt": ["Local publication time", "本地发布时间", "本機發佈時間", "Время публикации"],
  "rates.lastCheckedAt": ["Last check", "最近检查", "最近檢查", "Последняя проверка"],
  "rates.lastSuccessAt": ["Last successful check", "最近成功", "最近成功", "Последняя успешная проверка"],
  "rates.holidayCalendarUntil": ["Holiday calendar coverage ends", "节假日日历覆盖至", "假日日曆涵蓋至", "Срок действия производственного календаря"],
  "rates.syncFailed": ["Rate sync failed. Existing verified rates remain active; new models without rates stay unavailable.", "费率同步失败，旧模型沿用有效费率；缺少费率的新模型暂不可用。", "費率同步失敗，舊模型沿用有效費率；缺少費率的新模型暫不可用。", "Сбой синхронизации. Проверенные тарифы сохранены; новые модели без тарифа недоступны."],
  "rates.extractorAuthFailed": [
    "Optional AI rate-parser helper (DEEPSEEK_EXTRACTOR_API_KEY in .env) failed authentication (HTTP {{status}}). This helper is unrelated to the current provider; update or clear DEEPSEEK_EXTRACTOR_API_KEY in .env.",
    "可选辅助费率解析器（.env 中的 DEEPSEEK_EXTRACTOR_API_KEY）鉴权失败（HTTP {{status}}）。该配置仅用于官方网页改版时的辅助解析，与当前供应商账号无关；请更新或清空 .env 中的 DEEPSEEK_EXTRACTOR_API_KEY。",
    "可選輔助費率解析器（.env 中的 DEEPSEEK_EXTRACTOR_API_KEY）驗證失敗（HTTP {{status}}）。此設定僅用於官方網頁改版時的輔助解析，與目前供應商帳號無關；請更新或清空 .env 中的 DEEPSEEK_EXTRACTOR_API_KEY。",
    "Ошибка аутентификации опционального ИИ-парсера тарифов (DEEPSEEK_EXTRACTOR_API_KEY в .env, HTTP {{status}}). Этот ключ не относится к текущему провайдеру; обновите или очистите DEEPSEEK_EXTRACTOR_API_KEY в .env."
  ],
  "rates.documentModels": ["The upstream has no model list. Showing models from the official rate document.", "上游未提供模型列表，现显示官方费率文档中的模型。", "上游未提供模型列表，現顯示官方費率文件中的模型。", "Список моделей получен из официальной документации тарифов."],
  "rates.pending": ["Waiting for verified rate", "费率待同步", "費率待同步", "Ожидание тарифа"],
  "rates.available": ["Rate verified", "费率已核验", "費率已核驗", "Тариф проверен"],
  "rates.configured": ["Configured", "已配置", "已設定", "Настроена"],
  "rates.enabled": ["Enabled", "已启用", "已啟用", "Включена"],
  "rates.disabled": ["Not enabled", "未启用", "未啟用", "Не включена"],
  "rates.ready": ["Configuration ready", "配置就绪", "設定就緒", "Конфигурация готова"],
  "rates.unavailable": ["Temporarily unavailable", "暂不可调用", "暫不可呼叫", "Временно недоступна"],
  "rates.rate_unverified": ["Verified rate not ready", "费率未就绪", "費率未就緒", "Тариф не проверен"],
  "rates.model_disabled": ["Model is not enabled", "模型未启用", "模型未啟用", "Модель не включена"],
  "rates.policy_unconfigured": ["Package not connected", "尚未连接套餐", "尚未連接套餐", "Тарифный план не подключён"],
  "rates.policy_disabled": ["Quota policy is disabled", "额度策略已停用", "額度策略已停用", "Политика квот отключена"],
  "rates.provider_disabled": ["Provider is disabled", "提供商已停用", "提供商已停用", "Провайдер отключён"],
  "rates.credential_unavailable": ["No enabled upstream credential", "没有可用的上游凭证", "沒有可用的上游憑證", "Нет доступных учётных данных"],
  "rates.unknownReadiness": ["Readiness could not be confirmed", "尚无法确认配置状态", "尚無法確認設定狀態", "Готовность не подтверждена"],
  "rates.readinessScope": ["Configuration readiness does not override user permissions, quotas, or upstream availability.", "配置就绪仍受用户权限、用户额度及上游实时状态限制。", "設定就緒仍受使用者權限、使用者額度及上游即時狀態限制。", "Готовность конфигурации не отменяет права пользователя, квоты и доступность сервиса."],
  "rates.enableNeedsRate": ["Sync verified rates before enabling this model.", "请先同步有效费率，再启用该模型。", "請先同步有效費率，再啟用該模型。", "Перед включением модели синхронизируйте тариф."],
  "rates.inherited": ["Models follow the AI provider settings. Manage model access there.", "模型沿用 AI 提供商设置，请在 AI 提供商中管理模型启停。", "模型沿用 AI 提供商設定，請在 AI 提供商中管理模型啟停。", "Доступ к моделям настраивается у провайдера ИИ."],
  "rates.setupFirst": ["Connect the package before changing model access.", "连接套餐后可在此管理模型启停。", "連接套餐後可在此管理模型啟停。", "Сначала подключите тарифный план."],
  "rates.manageModels": ["Manage models in AI Providers", "前往 AI 提供商管理模型", "前往 AI 提供商管理模型", "Настроить модели у провайдера ИИ"],
  "rates.source": ["Rate source", "费率来源", "費率來源", "Источник тарифов"],
  "rates.editSource": ["Source URL", "配置源地址", "設定來源網址", "Настроить источник"],
  "rates.sourceSheetTitle": ["Official rate source URLs", "配置官方费率源地址", "設定官方費率來源網址", "Источники официальных тарифов"],
  "rates.sourceSheetDesc": [
    "Override the official pricing page URL used for rate syncing. Leave empty to use the built-in default.",
    "自定义费率同步时抓取的官方定价页面地址，留空即使用内置默认地址。",
    "自訂費率同步時擷取的官方定價頁面網址，留空即使用內建預設網址。",
    "Укажите адрес официальной страницы тарифов для синхронизации. Оставьте пустым для адреса по умолчанию."
  ],
  "rates.sourceSectionTitle": ["Provider rate sources", "官方费率源地址", "官方費率來源網址", "Адреса страниц тарифов"],
  "rates.sourceCodexPersonal": ["Codex Personal pricing page URL", "Codex 个人版费率源地址", "Codex 個人版費率來源網址", "URL тарифов Codex (Личный)"],
  "rates.sourceCodexBusiness": ["Codex Business / Enterprise pricing page URL", "Codex 商业版 / 企业版费率源地址", "Codex 商務版 / 企業版費率來源網址", "URL тарифов Codex (Бизнес / Корпоративный)"],
  "rates.sourceGLM": ["GLM Coding Plan pricing page URL", "GLM Coding Plan 费率源地址", "GLM Coding Plan 費率來源網址", "URL тарифов GLM Coding Plan"],
  "rates.sourceDeepSeek": ["DeepSeek pricing page URL", "DeepSeek 费率源地址", "DeepSeek 費率來源網址", "URL тарифов DeepSeek"],
  "rates.sourceArkAgentPlan": ["Ark Agent Plan pricing page URL", "火山方舟 Ark 套餐（AFP）费率源地址", "火山方舟 Ark 方案（AFP）費率來源網址", "URL тарифов Ark Agent Plan (AFP)"],
  "rates.sourceArkPAYG": ["Ark Pay-as-you-go pricing page URL", "火山方舟 Ark 按量（CNY）费率源地址", "火山方舟 Ark 按量（CNY）費率來源網址", "URL тарифов Ark PAYG (CNY)"],
  "rates.extractorAdvanced": ["Advanced: AI rate-parser helper endpoint", "高级：AI 辅助解析器地址", "進階：AI 輔助解析器位址", "Дополнительно: адрес ИИ-парсера тарифов"],
  "rates.extractorUrlLabel": ["AI rate-parser Chat Completions endpoint", "AI 辅助解析器接口地址（Chat Completions）", "AI 輔助解析器介面位址（Chat Completions）", "Конечная точка ИИ-парсера (Chat Completions)"],
  "rates.sourceDefault": ["Default: {{url}}", "默认：{{url}}", "預設：{{url}}", "По умолчанию: {{url}}"],
  "rates.sourceReset": ["Reset to default", "恢复默认", "還原預設", "Сбросить по умолчанию"],
  "rates.sourceInvalidUrl": [
    "Enter a valid URL starting with https:// or http://, or leave empty to use the default.",
    "请输入以 https:// 或 http:// 开头的有效地址，或留空以使用默认地址。",
    "請輸入以 https:// 或 http:// 開頭的有效網址，或留空以使用預設網址。",
    "Введите корректный URL, начинающийся с https:// или http://, либо оставьте поле пустым."
  ],
  "rates.sourceLoading": ["Loading configured rate sources…", "正在读取当前费率源配置…", "正在讀取目前費率來源設定…", "Загрузка настроек источников тарифов…"],
  "rates.sourceLoadFailed": ["Could not load rate source settings.", "无法读取费率源配置，请重试。", "無法讀取費率來源設定，請重試。", "Не удалось загрузить настройки источников тарифов."],
  "rates.sourceSave": ["Save sources", "保存配置", "儲存設定", "Сохранить"],
  "rates.sourceSaved": ["Official rate source URLs saved.", "官方费率源地址已保存。", "官方費率來源網址已儲存。", "Источники официальных тарифов сохранены."],
  "rates.sourceSaveFailed": ["Could not save rate source settings.", "保存费率源配置失败。", "儲存費率來源設定失敗。", "Не удалось сохранить настройки источников тарифов."],
  "rates.bootstrap": ["Using the previously verified built-in rates", "使用此前核验的内置费率", "使用先前核驗的內建費率", "Используются ранее проверенные тарифы"],
  "quota.editPlanLimits": ["Edit limits & policy", "编辑上限与策略", "編輯上限與策略", "Изменить лимиты и политику"],
  "quota.connectionUnbound": ["Configured · pending quota binding", "已配置凭证 · 待绑定额度", "已設定憑證 · 待綁定額度", "Настроено · ожидает привязки квоты"],
  "quota.bindAndEnable": ["Bind & enable quota", "绑定并启用额度", "綁定並啟用額度", "Привязать и включить квоту"],
  "quota.readyToBindHelp": ["An upstream connection is already configured. Click \"Bind & enable quota\" to verify its package/balance and activate quota control.", "已检测到已配置的上游连接，点击「绑定并启用额度」读取套餐/余额并启用额度控制。", "已偵測到已設定的上游連線，點擊「綁定並啟用額度」讀取方案/餘額並啟用額度控制。", "Подключение уже настроено. Нажмите «Привязать и включить квоту» для проверки тарифа и включения квот."],
  "quota.codexBudgetRequired": ["OAuth connection is ready. Click \"Edit limits & policy\" to set a weekly Credits budget and enable quota control.", "OAuth 连接已就绪，请点击「编辑上限与策略」设置每周预算（Credits）以启用额度控制。", "OAuth 連線已就緒，請點擊「編輯上限與策略」設定每週預算（Credits）以啟用額度控制。", "Подключение OAuth готово. Нажмите «Изменить лимиты и политику», чтобы задать недельный бюджет Credits."],
  "quota.deepseekCalendarMissing": ["DeepSeek peak/off-peak holiday calendar does not cover the current date. Open \"Edit limits & policy\" and save to apply the built-in 2026 holiday calendar.", "DeepSeek 峰谷节假日日历未覆盖当前时间，请点击「编辑上限与策略」重新保存以自动写入 2026 法定节假日日历。", "DeepSeek 尖離峰假日日曆未涵蓋目前時間，請點擊「編輯上限與策略」重新儲存以自動寫入 2026 法定假日日曆。", "Календарь праздников DeepSeek не покрывает текущую дату. Откройте «Изменить лимиты и политику» и сохраните, чтобы применить календарь 2026 года."],
  "quota.planSummaryTitle": ["Plan & policy", "套餐与策略", "方案與策略", "Тариф и политика"],
  "quota.allocationAndUsage": ["Allocation & usage", "额度与当期已用", "額度與當期已用", "Лимит и расход"],
  "quota.allocated": ["Allocated", "已分配", "已分配", "Выделено"],
  "quota.unallocated": ["Unallocated", "未分配", "未分配", "Не назначено"],
  "quota.noAccess": ["No provider access", "无调用权限", "無呼叫權限", "Нет доступа"],
  "quota.usedShort": ["Used", "已用", "已用", "Использовано"],
  "quota.pendingShort": ["Pending", "待结算", "待結算", "В обработке"],
  "quota.manageConnection": ["Manage connection", "管理连接", "管理連線", "Управление подключением"],
  "quota.localOnlyMode": ["Local allocations only", "仅本地限额", "僅本機限額", "Только локальные лимиты"],
  "quota.localCeilingShort": ["Local ceiling", "本地上限", "本機上限", "Локальный лимит"],
  "quota.quotaWindows": ["Quota windows", "额度窗口", "額度視窗", "Окна квот"],
  "quota.localMonthlyQuota": ["Local monthly quota", "本地月度额度", "本機月度額度", "Локальная месячная квота"],
  "quota.totalAllocated": ["Total allocated", "用户已分配总量", "使用者已分配總量", "Всего выделено"],
  "quota.monthlyUsed": ["Used this month", "当月本地已用", "當月本機已用", "Использовано за месяц"],
  "quota.monthlyPending": ["Pending this month", "当月待结算", "當月待結算", "В обработке за месяц"],
  "quota.monthlyReset": ["Next reset (Beijing time)", "下次重置（北京时间）", "下次重置（北京時間）", "Следующий сброс (Пекин)"],
  "quota.monthlyResetDefault": ["1st of each month 00:00", "每月 1 日 00:00", "每月 1 日 00:00", "1-го числа каждого месяца 00:00"],
  "quota.editorSectionConnection": ["Upstream connection & status", "上游连接与套餐状态", "上游連線與方案狀態", "Подключение и статус тарифа"],
  "quota.editorSectionLimits": ["Local budget & limits", "本地预算与上限", "本機預算與上限", "Локальный бюджет и лимиты"],
  "quota.followUpstreamDefault": ["When unchecked, calls follow the upstream package/balance and per-user allocations.", "未勾选时，调用沿用上游套餐/余额及各用户分配限额。", "未勾選時，呼叫沿用上游方案/餘額與各使用者分配限額。", "Если не отмечено, вызовы следуют тарифу/балансу провайдера и лимитам пользователей."],
  "quota.verifyPackageForLimits": ["Verify the upstream package/balance above to configure an optional custom local ceiling.", "请先在上方读取并核验上游套餐/余额，之后可按需设置本地上限。", "請先在上方讀取並核驗上游方案/餘額，之後可按需設定本機上限。", "Сначала проверьте тариф или баланс выше, чтобы задать необязательный локальный лимит."],
  "rates.rulesTitle": ["Model billing rules", "模型计费规则", "模型計費規則", "Правила тарификации моделей"],
  "rates.model": ["Model", "模型", "模型", "Модель"],
  "rates.input": ["Input", "输入", "輸入", "Ввод"],
  "rates.cachedInput": ["Cached input", "缓存命中", "快取命中", "Кэш ввода"],
  "rates.output": ["Output", "输出", "輸出", "Вывод"],
  "rates.peakNote": ["Peak / Note", "高峰 / 说明", "高峰 / 說明", "Пик / Примечание"],
  "rates.unitLabel": ["Billing unit", "计费单位", "計費單位", "Единица расчёта"],
  "rates.unitPerMillion": ["{{unit}} / 1M tokens", "{{unit}} / 百万 Token", "{{unit}} / 百萬 Token", "{{unit}} / 1M токенов"],
  "rates.unitPer10k": ["{{unit}} / 10k tokens", "{{unit}} / 万 Token", "{{unit}} / 萬 Token", "{{unit}} / 10 тыс. токенов"],
  "rates.unitPerRequest": ["{{unit}} / request", "{{unit}} / 次", "{{unit}} / 次", "{{unit}} / запрос"],
  "rates.unitMultiplier": ["Multiplier (×)", "计费倍率（×）", "計費倍率（×）", "Множитель (×)"],
  "rates.peakPrefix": ["Peak: ", "高峰：", "高峰：", "Пик: "],
  "rates.peakInputShort": ["In ", "入 ", "入 ", "Вх "],
  "rates.peakCachedShort": ["Cache ", "缓存 ", "快取 ", "Кэш "],
  "rates.peakOutputShort": ["Out ", "出 ", "出 ", "Вых "],
  "providers.runtimeModels": ["{{count}} configured models", "已配置 {{count}} 个模型", "已設定 {{count}} 個模型", "Настроено моделей: {{count}}"],
  "providers.runtimeModelsMissingRate": ["{{ready}} active · {{unavailable}} missing rates", "已配置 {{ready}} 个可用 · {{unavailable}} 个缺少费率", "已設定 {{ready}} 個可用 · {{unavailable}} 個缺少費率", "Активно: {{ready}} · без тарифа: {{unavailable}}"],
  "providers.runtimeModelsUnavailable": ["{{ready}} active · {{unavailable}} unavailable", "已配置 {{ready}} 个可用 · {{unavailable}} 个暂不可用", "已設定 {{ready}} 個可用 · {{unavailable}} 個暫不可用", "Активно: {{ready}} · недоступно: {{unavailable}}"],
  "providers.modelsMissingRateOnly": ["0 active · {{unavailable}} missing rates", "0 个可用 · {{unavailable}} 个缺少费率", "0 個可用 · {{unavailable}} 個缺少費率", "Активно: 0 · без тарифа: {{unavailable}}"],
  "providers.modelsUnavailableOnly": ["0 active · {{unavailable}} unavailable", "0 个可用 · {{unavailable}} 个暂不可用", "0 個可用 · {{unavailable}} 個暫不可用", "Активно: 0 · недоступно: {{unavailable}}"],
  "providers.unavailableTitle": ["Configured models currently unavailable", "以下已配置模型暂不可用", "以下已設定模型暫不可用", "Настроенные модели временно недоступны"],
  "providers.unavailableMissingRate": ["Missing verified official rate", "缺少已核验官方费率", "缺少已核驗官方費率", "Нет проверенного официального тарифа"],
  "providers.unavailableNotRegistered": ["Not registered in runtime", "运行时未注册", "執行時未註冊", "Не зарегистрирована в рантайме"],
  "providers.checkOfficialRates": ["Check official rates", "查看官方费率", "查看官方費率", "Проверить официальные тарифы"],
  "providers.manageModels": ["Manage models", "管理模型", "管理模型", "Управление моделями"],
  "providers.op.chat": ["Chat", "对话", "對話", "Чат"],
  "providers.op.embeddings": ["Embedding", "向量", "向量", "Эмбеддинг"],
  "providers.op.multimodal-embeddings": ["Multimodal embedding", "多模态向量", "多模態向量", "Мультимодальный эмбеддинг"],
  "providers.op.image-generation": ["Image", "图片", "圖片", "Изображение"],
  "providers.op.image-edit": ["Image edit", "图片编辑", "圖片編輯", "Редактирование"],
  "providers.op.video-generation": ["Video", "视频", "影片", "Видео"],
  "providers.op.speech": ["TTS", "语音合成", "語音合成", "Синтез речи"],
  "providers.op.transcription": ["ASR", "语音转写", "語音轉寫", "Распознавание речи"],
  "providers.op.realtime-audio": ["Realtime", "实时语音", "即時語音", "Реальное время"]
});
const panelGLMRatePath = "/provider-quota-policies/glm-coding-plan/rates";
async function panelGLMModelSuggestions() {
  const rates = await op.get(panelGLMRatePath).catch(() => null);
  if (!rates?.available_models?.length) throw new Error(consoleText("rates.pending"));
  consoleNotify("rates.documentModels", {}, "info");
  return rates.available_models.map(name => ({name, suggested: true, source: rates.snapshot?.catalog?.source}));
}
function GLMProviderModelReadiness({models}) {
  const create = y.createElement;
  return create("div", {className: "console-glm-model-access", "data-glm-model-access": true},
    create("p", {className: "console-help"}, consoleText("rates.inherited")),
    create(Yi, {to: "/ai-providers"}, consoleText("rates.manageModels")),
    create("p", {className: "console-help"}, consoleText("rates.readinessScope")),
    create("ul", null, models.map(model => {
      const reason = model.unavailable_reason || (!model.priced ? "rate_unverified" : !model.enabled ? "model_disabled" : "");
      const knownReason = ["rate_unverified", "model_disabled", "policy_unconfigured", "policy_disabled", "provider_disabled", "credential_unavailable"].includes(reason);
      return create("li", {key: model.name},
        create("div", {className: "console-toolbar"},
          create("span", null, model.alias ? model.alias + " · " + model.name : model.name),
          create("span", {className: "console-help"}, consoleText("rates.configured") + " · " + consoleText(model.enabled ? "rates.enabled" : "rates.disabled"))),
        create("p", {className: "console-help", "data-model-readiness": model.callable === true ? "ready" : "unavailable"},
          model.callable === true ? consoleText("rates.ready") : consoleText("rates.unavailable") + "：" + consoleText(knownReason ? "rates." + reason : "rates.unknownReadiness")));
    })));
}

function panelProviderDraft(draft, glmPreset) {
  return glmPreset ? {...draft, name: "glm-coding-plan", baseUrl: panelGLMCodingBase} : draft;
}

function ProviderCreatePicker({groups, onChoose, text}) {
  useConsoleLocale();
  const create = y.createElement;
  return create("label", {className: "console-field console-provider-picker"},
    consoleText("providers.chooseNewType"),
    create("select", {className: "input", value: "", autoFocus: true, onChange: event => {
      if (event.target.value) onChoose(event.target.value);
    }},
    create("option", {value: ""}, consoleText("providers.chooseNewType")),
    create("option", {value: "glm-coding-plan"}, "GLM Coding Plan"),
    groups.map(group => create("option", {key: group.id, value: group.id}, providerFamilyName(group.id, text)))));
}

function notifyQuotaChanged() {
  if (typeof window !== "undefined" && typeof window.dispatchEvent === "function" && typeof CustomEvent !== "undefined") {
    window.dispatchEvent(new CustomEvent("console:quota-updated"));
  }
}

function usePanelRead(path, enabled, interval) {
  const scope = Om(state => state.managementKey);
  const base = Om(state => state.apiBase);
  const identity = JSON.stringify([base, scope, path]);
  const [result, setResult] = y.useState({identity: null, data: null, error: false, pending: true});
  const active = y.useRef(null);
  const refresh = y.useCallback(async () => {
    if (!enabled) return;
    active.current?.abort();
    const request = new AbortController();
    active.current = request;
    setResult(old => ({...old, pending: true}));
    try {
      const data = await op.get(path, {signal: request.signal});
      if (request === active.current) {
        setResult({identity, data, error: false, pending: false});
        return data;
      }
    } catch (error) {
      if (request === active.current) setResult(old => ({identity, data: old.identity === identity ? old.data : null,
        error: true, status: error?.status, timedOut: ["ECONNABORTED", "ETIMEDOUT"].includes(error?.code), pending: false}));
    } finally {
      if (request === active.current) active.current = null;
    }
  }, [path, enabled, identity]);
  y.useEffect(() => {
    setResult({identity, data: null, error: false, pending: Boolean(enabled)});
    void refresh();
    const timer = enabled && interval ? window.setInterval(() => {if (!active.current) void refresh();}, interval) : null;
    const isOverview = typeof path === "string" && (path === panelOverviewPath || path.startsWith(panelOverviewPath + "?"));
    const trackQuota = enabled && typeof path === "string" &&
      (path.startsWith("/provider-quota-policies/") || path.startsWith("/ark-upstreams/") || isOverview);
    const trackProviders = enabled && isOverview;
    const onQuotaUpdated = () => { if (!active.current) void refresh(); };
    const onProvidersUpdated = () => { if (!active.current) void refresh(); };
    const onReturn = () => {
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
      if (!active.current) void refresh();
    };
    const canListen = enabled && typeof window !== "undefined" && typeof window.addEventListener === "function";
    if (canListen && trackQuota) window.addEventListener("console:quota-updated", onQuotaUpdated);
    if (canListen && trackProviders) window.addEventListener("console:providers-updated", onProvidersUpdated);
    if (canListen) window.addEventListener("focus", onReturn);
    const canListenDoc = enabled && typeof document !== "undefined" && typeof document.addEventListener === "function";
    if (canListenDoc) document.addEventListener("visibilitychange", onReturn);
    return () => {
      active.current?.abort();
      active.current = null;
      if (timer !== null) window.clearInterval(timer);
      if (canListen && trackQuota) window.removeEventListener("console:quota-updated", onQuotaUpdated);
      if (canListen && trackProviders) window.removeEventListener("console:providers-updated", onProvidersUpdated);
      if (canListen) window.removeEventListener("focus", onReturn);
      if (canListenDoc) document.removeEventListener("visibilitychange", onReturn);
    };
  }, [refresh, enabled, interval, path]);
  const current = enabled && result.identity === identity;
  return {...(current ? result : {data: null, error: false, pending: Boolean(enabled)}), refresh};
}

function PanelNote({children, error}) {
  return y.createElement("p", {className: "console-status", "data-tone": error ? "error" : "neutral", role: "status"}, children);
}

function PanelCard({title, icon, children, actions, wrapTitle}) {
  const create = y.createElement;
  return create("article", {className: eN.card},
    create("header", {className: eN.head},
      create("span", {className: eN.iconWrap, "aria-hidden": true}, create("span", {className: eN.iconFallback}, icon)),
      create("span", {className: eN.fileName, title, style: wrapTitle ? {whiteSpace: "normal", overflowWrap: "anywhere"} : undefined}, title)),
    create("div", {className: eN.body}, children),
    actions && create("footer", {className: eN.actionRow}, actions));
}

function PanelSection({title, name, children, action}) {
  const create = y.createElement;
  return create("section", {className: "console-section", "aria-label": name ?? title},
    create("div", {className: "console-section-head"}, create("h2", null, title), action), children);
}

function PanelRefresh({onClick, disabled}) {
  return y.createElement("button", {type: "button", className: "console-button", onClick, disabled}, consoleText("quota.refresh_quota"));
}

function CodexPlanQuotaStatus({connections}) {
  const create = y.createElement;
  return create(PanelSection, {title: consoleText("quota.codexPlanConnections"),
    action: create(Yi, {to: "/auth-files?setup=codex"}, consoleText("codex.openPlanSettings"))},
    connections.map(connection => create("p", {key: connection.registration_id, className: "console-help"},
      create("strong", null, connection.email || connection.registration_id), " · ",
      consoleText("codex.state." + (["ready", "revoked", "permission_required", "deployment_pending", "expired", "registration_incomplete", "reauthorization_required"].includes(connection.state) ? connection.state : "unknown")))),
    connections.some(connection => connection.state !== "ready") && create(PanelNote, null, consoleText("quota.codexConnectionPending")));
}

function ProviderInventory({overview, catalog}) {
  useConsoleLocale();
  const create = y.createElement;
  const refresh = consoleText("users.refresh");
  const runtime = overview.data?.providers ?? [];
  const providers = catalog?.providers ?? buildProviderCatalog([], [], [], runtime);
  async function refreshInventory() {
    try {
      await op.get(panelOverviewPath + "?refresh=codex");
    } catch {
      consoleNotify("quota.could_not_refresh_the_provider_overview", {}, "warning");
    } finally {
      if (catalog) void catalog.refresh();
      else void overview.refresh();
    }
  }
  return create(PanelSection, {title: consoleText("providers.inventoryTitle"), action:
    create("button", {type: "button", className: "console-inventory-refresh", "aria-label": refresh, title: refresh,
      disabled: overview.pending || catalog?.pending, onClick: refreshInventory},
      create("svg", {width: 16, height: 16, viewBox: "0 0 24 24", fill: "none", stroke: "currentColor",
        strokeWidth: 2, strokeLinecap: "round", strokeLinejoin: "round", "aria-hidden": true},
        create("path", {d: "M20 11a8 8 0 1 0-2.3 5.7M20 4v7h-7"})))},
    overview.error && create(PanelNote, {error: true}, consoleText("quota.could_not_refresh_the_provider_overview")),
    catalog?.error && create(PanelNote, {error: true}, consoleText("providers.catalogFailed")),
    !overview.data && overview.pending && create(PanelNote, null, consoleText("quota.loading_runtime_status")),
    overview.data && !catalog?.pending && providers.length === 0 && create(PanelNote, null, consoleText("providers.noRunning")),
    providers.length > 0 && create("div", {className: "console-inventory"}, providers.map(provider => {
      const runtimeProvider = runtime.find(item => item.id === provider.id);
      const credentials = (runtimeProvider?.credentials ?? []).filter(item => !item.disabled);
      const models = [...new Set(credentials.flatMap(item => item.models))].sort();
      const unavailable = Array.isArray(runtimeProvider?.unavailable_models) ? runtimeProvider.unavailable_models : [];
      const modelOps = new Map();
      for (const cred of credentials) {
        for (const route of cred.model_routes || []) {
          const pub = route?.public;
          if (!pub || !Array.isArray(route.operations) || !route.operations.length) continue;
          const set = modelOps.get(pub) || new Set();
          for (const opName of route.operations) {
            if (opName) set.add(opName);
          }
          modelOps.set(pub, set);
        }
      }
      const isOAuthOnly = Boolean(provider.isOAuthPool) || (credentials.length > 0 && credentials.every(item => item.kind === "oauth"));
      if (!models.length && !unavailable.length) return create("div", {key: provider.id, className: "console-inventory-row"},
        create("div", {className: "console-inventory-inactive"}, create("strong", null, provider.name),
          create("span", null, consoleText(provider.entries?.length && provider.entries.every(entry => entry.disabled)
            ? "quota.disabled" : "providers.noRegisteredModels"))));
      const allMissingRate = unavailable.length > 0 && unavailable.every(entry => entry?.reason === "missing_verified_rate");
      const summaryText = !unavailable.length
        ? consoleText("providers.runtimeModels", {count: models.length})
        : models.length > 0
          ? consoleText(allMissingRate ? "providers.runtimeModelsMissingRate" : "providers.runtimeModelsUnavailable", {ready: models.length, unavailable: unavailable.length})
          : consoleText(allMissingRate ? "providers.modelsMissingRateOnly" : "providers.modelsUnavailableOnly", {unavailable: unavailable.length});
      return create("details", {key: provider.id, className: "console-inventory-row"},
        create("summary", null, create("strong", null, provider.name || provider.id),
          create("span", null, summaryText)),
        models.length > 0 && create(ProviderModelTable, {models, modelOps}),
        unavailable.length > 0 && create("div", {className: "console-status", "data-tone": "warning", "data-unavailable-models": provider.id, role: "status", style: {marginTop: models.length > 0 ? 8 : 0}},
          create("div", {style: {fontWeight: 500, marginBottom: 4}}, consoleText("providers.unavailableTitle")),
          create("ul", {style: {margin: "4px 0", paddingInlineStart: 18}}, unavailable.map((entry, idx) => {
            const pubName = entry?.public || entry?.upstream || "";
            const showUpstream = Boolean(entry?.upstream && entry?.public && entry.upstream !== entry.public);
            const reasonKey = entry?.reason === "missing_verified_rate" ? "providers.unavailableMissingRate" : "providers.unavailableNotRegistered";
            return create("li", {key: (pubName || "model") + "-" + idx, "data-unavailable-reason": entry?.reason || "not_registered"},
              create("code", null, pubName),
              showUpstream && (" (" + entry.upstream + ")"),
              " — ",
              consoleText(reasonKey));
          })),
          typeof Yi !== "undefined" && create("div", {style: {marginTop: 6}},
            create(Yi, {to: quotaProviderURL(provider.id), className: "ark-quota-link"}, consoleText("providers.checkOfficialRates")))),
        typeof Yi !== "undefined" && create("div", {className: "console-inventory-footer", style: {marginTop: 8}},
          create(Yi, {to: isOAuthOnly ? "/auth-files" : "/ai-providers", className: "ark-quota-link"}, consoleText("providers.manageModels"))),
        !provider.fields?.length && !runtimeProvider?.monitored && create(PanelNote, null, consoleText("providers.capabilityUnknown")));
    })));
}

const providerOpKeyMap = {
  chat: "providers.op.chat",
  embeddings: "providers.op.embeddings",
  "multimodal-embeddings": "providers.op.multimodal-embeddings",
  "image-generation": "providers.op.image-generation",
  "image-edit": "providers.op.image-edit",
  "video-generation": "providers.op.video-generation",
  speech: "providers.op.speech",
  transcription: "providers.op.transcription",
  transcriptions: "providers.op.transcription",
  "realtime-audio": "providers.op.realtime-audio",
  realtime: "providers.op.realtime-audio"
};

function providerOperationLabel(op) {
  const key = providerOpKeyMap[op];
  return key ? consoleText(key) : String(op);
}

function ProviderModelTable({models, modelOps}) {
  const create = y.createElement;
  const label = consoleText("providers.model");
  return create("div", {className: "console-table-wrap"}, create("table", {className: "console-table", "aria-label": consoleText("providers.modelDetails")},
    create("thead", null, create("tr", null, create("th", {scope: "col"}, label))),
    create("tbody", null, models.map(id => {
      const ops = modelOps?.get(id) ? [...modelOps.get(id)] : [];
      return create("tr", {key: id}, create("td", {"data-label": label}, id,
        ops.length > 0 && create("span", {className: "console-inventory-ops", style: {display: "inline-flex", flexWrap: "wrap", gap: 4, marginInlineStart: 8}},
          ops.map(op => create("span", {key: op, className: "console-chip", "data-model-op": op}, providerOperationLabel(op))))));
    }))));
}

function OAuthProviderModelLists({rawModels, publicModels}) {
  const create = y.createElement;
  const list = models => models?.length ? create("ul", null, [...new Set(models)].sort().map(model => create("li", {key: model}, model))) : consoleText("providers.rawUnknown");
  return create("div", {className: "console-table-wrap"}, create("table", {className: "console-table", "data-oauth-model-sources": true, "aria-label": consoleText("providers.modelSources")},
    create("thead", null, create("tr", null, create("th", null, consoleText("providers.rawModel")), create("th", null, consoleText("providers.publicModel")))),
    create("tbody", null, create("tr", null, create("td", {"data-model-source": "connection", "data-label": consoleText("providers.rawModel")}, list(rawModels)), create("td", {"data-model-source": "registry", "data-label": consoleText("providers.publicModel")}, list(publicModels))))));
}

function PanelUsageBars({rows, label, onSelect, metric = "tokens", unit}) {
  const create = y.createElement;
  const [hovered, setHovered] = y.useState(null);
  const [focused, setFocused] = y.useState(null);
  const id = y.useId();
  const active = rows.find(row => row.id === (hovered ?? focused));
  const chargeMetric = metric === "charged";
  const availableSeries = chargeMetric ? [["charged", consoleText("history.charged") + " (" + unit + ")", "var(--primary-color, #4f77e8)"]] :
    metric === "calls" ? [["calls", consoleText("quota.requests"), "var(--primary-color, #4f77e8)"]] :
    historySeries.map(([field,key,color]) => [field, consoleText(key), color]);
  const series = availableSeries.filter(([field]) => rows.some(row => row.values[field] != null));
  const peak = rows.reduce((max, row) => Math.max(max, row.total), chargeMetric ? 0 : 1) || 1;
  const step = 10 ** Math.floor(Math.log10(peak / 4));
  const top = Math.max(chargeMetric ? 0 : 4, Math.ceil(peak / (4 * step)) * 4 * step);
  const ticks = [top, top * .75, top * .5, top * .25, 0];
  const axisFormat = new Intl.NumberFormat(consoleLocale(), chargeMetric ? {maximumFractionDigits: 12} : {notation: "compact", maximumFractionDigits: 1});
  const plotHeight = 138;
  const describe = (row, separator) => chargeMetric
    ? row.charge == null ? consoleText("history.noChargeRecorded") : consoleText("history.charge", {amount: quotaPretty(quotaDecimal(row.charge)), unit})
    : historyMetrics(row.metrics).join(separator);
  if (chargeMetric && !series.length) return create(PanelNote, null, consoleText("history.noChargesInScope"));
  if (!rows.length) return create(PanelNote, null, consoleText("quota.no_usage_details_in_this_scope"));
  return create("figure", {style: {margin: 0}, "aria-label": label},
      create("div", {id, className: "usage-chart-tooltip", role: active ? "tooltip" : undefined,
        style: {minHeight: "5em", marginBottom: 8, fontSize: "0.8rem", overflowWrap: "anywhere"}},
        active ? create(y.Fragment, null, create("strong", null, active.label), create("div", null, describe(active, " · ")))
          : create("span", {className: tN.quotaAmount}, consoleText("quota.hover_or_focus_a_bar_to_see_usage"))),
      create("div", {style: {display: "flex", gap: 8}},
        create("div", {className: "usage-chart-axis", "aria-hidden": true, style: {height: plotHeight, display: "flex", flexDirection: "column", justifyContent: "space-between", textAlign: "right", fontSize: "0.72rem", color: "var(--text-secondary)"}},
          ticks.map(tick => create("span", {key: tick}, axisFormat.format(tick)))),
        create("div", {className: "usage-chart-scroll"},
          create("div", {className: "usage-chart-bars", style: {gridTemplateColumns: "repeat(" + rows.length + ", minmax(60px, 1fr))"}},
            rows.map(row => {
              const zero = row.total === 0 && (!chargeMetric || row.charge != null);
              return create("button", {type: "button", key: row.id, className: "usage-chart-item", "aria-label": row.label + "：" + describe(row, "，"),
                "aria-describedby": active?.id === row.id ? id : undefined,
                onPointerEnter: () => setHovered(row.id), onPointerLeave: () => setHovered(null),
                onFocus: () => setFocused(row.id), onBlur: () => setFocused(null),
                onKeyDown: event => { if (event.key === "Escape") { setHovered(null); setFocused(null); } },
                onClick: () => { setFocused(row.id); onSelect?.(row.id); },
                style: {background: "transparent", color: "inherit", border: 0, padding: "0 0 4px", minWidth: 0, cursor: "pointer", font: "inherit"}},
                create("span", {className: "usage-chart-track", style: {display: "flex", height: plotHeight, alignItems: "flex-end", justifyContent: "center",
                  borderBottom: "1px solid var(--border-hover)", background: "repeating-linear-gradient(to top, transparent 0 calc(25% - 1px), var(--border-color) calc(25% - 1px) 25%)"}},
                  create("span", {className: "usage-chart-stack", "aria-hidden": true, style: {"--usage-fill": (row.total / top * 100) + "%",
                    display: "flex", flexDirection: "column-reverse", width: "min(52%, 44px)", height: "var(--usage-fill)",
                    minHeight: zero ? 2 : 0, background: zero ? "var(--border-hover)" : undefined, borderRadius: "4px 4px 0 0",
                    overflow: "hidden", opacity: active && active.id !== row.id ? .55 : 1}},
                    series.map(([field, , color]) => create("span", {key: field,
                      style: {background: color, flexGrow: row.values[field] ?? 0, flexBasis: 0}})))),
                create("span", {className: "usage-chart-label", style: {display: "block", marginTop: 6, paddingInline: 4, fontSize: "0.75rem", overflowWrap: "anywhere"}}, row.label));
            })))),
      create("figcaption", {className: tN.quotaAmount + " usage-chart-legend", style: {...quotaControls, marginTop: 10}},
        series.map(([field, label, color]) => create("span", {key: field}, create("span", {style: {color}, "aria-hidden": true}, "■ "), label))));
}

// Decimal strings stay exact through editing and allocation previews.
function quotaNano(value) {
  const text = String(value ?? "0");
  if (!/^(0|[1-9]\d*)(\.\d{1,9})?$/.test(text)) return null;
  const [whole, fraction = ""] = text.split(".");
  const result = BigInt(whole) * 1000000000n + BigInt(fraction.padEnd(9, "0"));
  return result <= 9223372036854775807n ? result : null;
}

function quotaDecimal(value) {
  const whole = value / 1000000000n;
  const fraction = (value % 1000000000n).toString().padStart(9, "0").replace(/0+$/, "");
  return whole.toString() + (fraction ? "." + fraction : "");
}

function quotaPretty(value) {
  if (value == null) return consoleText("quota.unverified");
  const [whole, fraction] = String(value).split(".");
  if (!/^\d+$/.test(whole)) return String(value);
  const formatter = new Intl.NumberFormat(consoleLocale());
  const decimal = formatter.formatToParts(1.1).find(part => part.type === "decimal")?.value ?? ".";
  return formatter.format(BigInt(whole)) + (fraction ? decimal + fraction : "");
}

function quotaDisplay(value) {
  return value == null ? consoleText("quota.unverified") : String(value);
}

function quotaUsageText(usage) {
  if ([usage.used, usage.reserved, usage.pending].every(value => value == null)) return consoleText("quota.ledger_usage_is_unverified");
  return consoleText("quota.used") + (usage.used ?? consoleText("quota.not_reported")) + consoleText("quota.reserved") + (usage.reserved ?? consoleText("quota.not_reported")) + consoleText("quota.pending") + (usage.pending ?? consoleText("quota.not_reported"));
}

function quotaProviderURL(id, extra = {}) {
  return "/quota?" + new URLSearchParams({provider: id, ...extra});
}

function quotaSelection(search) {
  const params = new URLSearchParams(search);
  return {provider: params.get("provider") ?? "", view: params.get("view") ?? "overall", client: params.get("client") ?? "", tenant: params.get("tenant") ?? ""};
}

function quotaExclusion(client, providerID, includeDisabled) {
  if (!client || client.missing) return "quota.bulkMissing";
  if (client.allowed_providers?.length && !client.allowed_providers.includes(providerID)) return "quota.bulkNoPermission";
  if (client.disabled && !includeDisabled) return "quota.bulkDisabled";
  return "";
}

function quotaSelectionBreakdown(rows, checked, providerID, includeDisabled) {
  const requested = new Map(rows.filter(row => checked.has(row.id)).map(row => [row.id, row]));
  const selected = new Set();
  const excluded = [];
  for (const id of checked) {
    const client = requested.get(id);
    const reason = quotaExclusion(client, providerID, includeDisabled);
    if (reason) excluded.push({id, name: client?.display_name, reason});
    else selected.add(id);
  }
  return {selected, excluded};
}

function QuotaAccessNotice({client, provider, restricted = Boolean(quotaExclusion(client, provider.id, true))}) {
  if (!client || client.missing) return null;
  if (!restricted && !client.disabled) return null;
  const create = y.createElement;
  return create("div", {className: "console-status", "data-tone": "warning", role: "status"},
    create("div", null,
      restricted && create("p", null, consoleText("quota.preallocateRestricted", {provider: provider.name || provider.id})),
      client.disabled && create("p", null, consoleText("quota.preallocateDisabled"))));
}

// A poll can update untouched values, but it must not silently advance the revision of an edit.
function useQuotaDraft(revision, stored) {
  const [draft, setDraft] = y.useState(null);
  const stale = draft !== null && draft.revision !== revision;
  function change(field, value, related) {
    setDraft(previous => {
      const changes = {...previous?.changes, ...related, [field]: value};
      if (value === stored[field]) delete changes[field];
      return Object.keys(changes).some(key => changes[key] !== stored[key]) ? {revision: previous ? previous.revision : revision, changes} : null;
    });
  }
  return {
    values: {...stored, ...draft?.changes}, change, stale,
    revision: draft ? draft.revision : revision,
    keep: () => setDraft({...draft, revision}), reload: () => setDraft(null)
  };
}

function QuotaDraftConflict({draft, latest, busy, clearError}) {
  if (!draft.stale) return null;
  const create = y.createElement;
  return create("div", {className: "console-status", "data-tone": "warning", role: "alert"},
    create("div", null,
      create("strong", null, consoleText("quota.draftChanged")),
      create("p", null, consoleText("quota.draftLatest", {latest})),
      create("div", {className: "console-toolbar"},
        create("button", {type: "button", className: "console-button", disabled: busy, onClick: () => {clearError(); draft.keep();}}, consoleText("quota.draftKeep")),
        create("button", {type: "button", className: "console-button", disabled: busy, onClick: () => {clearError(); draft.reload();}}, consoleText("quota.draftReload")))));
}

function quotaMessage(reason, code) {
  const text = String(reason || "").toLowerCase();
  if (/holiday|calendar/.test(text)) return consoleText("quota.deepseekCalendarMissing");
  if (code === "quota.not_ready" && /adapter|unverified|expired|status|boundary/.test(text)) {
    return consoleText("quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection");
  }
  const known = {
    "quota.runtime_unavailable": "quota.could_not_verify_service_status_see_diagnostics_for_details",
    "quota.upstream_unverified": "quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection",
    "quota.binding_conflict": "quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests",
    "quota.not_ready": "quota.finish_package_setup_to_enable_quota_enforcement",
    "quota.revision_conflict": "quota.conflict"
  }[code];
  if (known) return consoleText(known);
  if (/not configured|policy is unavailable/.test(text)) return consoleText("quota.select_a_configured_connection_and_read_its_package_to_set_up_quotas");
  if (/legacy|migration|liability|binding|journal/.test(text)) return consoleText("quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests");
  if (/adapter|unverified|expired|status|boundary/.test(text)) return consoleText("quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection");
  if (/disabled|plugin/.test(text)) return consoleText("quota.finish_package_setup_to_enable_quota_enforcement");
  if (/revision|configuration changed|conflict/.test(text)) return consoleText("quota.configuration_changed_refresh_and_review_your_changes");
  if (/model/.test(text)) return consoleText("quota.the_selected_models_do_not_match_this_connection_reload_the_package_and_select_models_again");
  if (/capacity|limit|exceed|allocation/.test(text)) return consoleText("quota.check_the_limits_and_allocation_totals");
  return consoleText("quota.could_not_verify_service_status_see_diagnostics_for_details");
}

function ConsolePageHeader({eyebrow, title, description, action}) {
  const create = y.createElement;
  return create("header", {className: "console-page-header"},
    create("div", null, eyebrow && create("p", {className: "console-eyebrow"}, eyebrow), create("h1", null, title),
      create("p", {className: "console-subtitle"}, description)), action);
}

function ConsolePagination({page, total, size = 20, onChange}) {
  const create = y.createElement;
  const pages = Math.max(1, Math.ceil(total / size));
  if (total <= size) return null;
  return create("nav", {className: "console-toolbar", "aria-label": consoleText("quota.pagination")},
    create("span", {className: "console-help", role: "status"}, consoleText("quota.pageCount", {total:consoleNumber(total),page:consoleNumber(page+1),pages:consoleNumber(pages)})),
    create("button", {className: "console-button", type: "button", disabled: page <= 0, onClick: () => onChange(page - 1)}, consoleText("quota.previous_page")),
    create("button", {className: "console-button", type: "button", disabled: page >= pages - 1, onClick: () => onChange(page + 1)}, consoleText("quota.next_page")));
}

function quotaResourcePrimitives() {
  const create = y.createElement;
  const hasNative = typeof cw !== "undefined" && typeof lw !== "undefined" && typeof uw !== "undefined" &&
    typeof dw !== "undefined" && typeof fw !== "undefined" && typeof pw !== "undefined" && typeof Sw !== "undefined";
  if (hasNative) {
    return {
      native: true, Table: cw, Thead: lw, Tbody: uw, Row: dw, Th: fw, Td: pw, styles: Sw,
      EditIcon: typeof As !== "undefined" ? As : null,
      ActiveIcon: typeof Ms !== "undefined" ? Ms : null,
      DisabledIcon: typeof js !== "undefined" ? js : null,
      ViewIcon: typeof Vs !== "undefined" ? Vs : null
    };
  }
  const FallbackTable = ({className, cols, children, ...rest}) => create("div", {className: "console-table-wrap"},
    create("table", {className: ["console-table", className].filter(Boolean).join(" "), ...rest},
      cols && create("colgroup", null, cols), children));
  const FallbackRow = ({children, ...rest}) => create("tr", rest, children);
  const FallbackTh = ({alignRight, className, children, ...rest}) => create("th", {scope: "col", className, ...rest}, children);
  const FallbackTd = ({alignRight, className, children, ...rest}) => create("td", {className, ...rest}, children);
  return {
    native: false,
    Table: FallbackTable,
    Thead: ({children, ...rest}) => create("thead", rest, children),
    Tbody: ({children, ...rest}) => create("tbody", rest, children),
    Row: FallbackRow, Th: FallbackTh, Td: FallbackTd,
    styles: {
      primaryCell: "console-quota-primary-cell", primaryName: "console-quota-primary-name", primarySub: "console-quota-primary-sub",
      metricsCell: "console-quota-metrics-cell", metric: "console-quota-metric-pill", metricLabel: "console-quota-metric-label",
      metricValue: "console-quota-metric-value", chip: "console-chip", flagTag: "console-chip",
      statusCell: "console-quota-status-cell", statusBadge: "console-chip", statusActive: "console-quota-status-active",
      statusDisabled: "console-quota-status-disabled", actionsHead: "console-quota-actions-head",
      actionsCell: "console-quota-actions-cell", actions: "console-quota-actions", iconBtn: "console-button"
    },
    EditIcon: null, ActiveIcon: null, DisabledIcon: null, ViewIcon: null
  };
}

function QuotaEditorSheet({open, onClose, title, description, closeDisabled = false, fallbackFocus, footer, children}) {
  const create = y.createElement;
  // The native Sheet restarts its close animation if its callback changes during a poll.
  const closeRef = y.useRef(onClose);
  closeRef.current = onClose;
  const close = y.useCallback(() => closeRef.current(), []);
  if (typeof yT !== "undefined") {
    return create(yT, {open, onClose: close, closeDisabled, returnFocus: () => fallbackFocus?.current,
      fallbackFocus: () => document.querySelector(".console-page .console-tabs button[aria-pressed=true]"),
      className: "console-editor-sheet", title, description, footer}, children);
  }
  if (!open) return null;
  return create("div", {role: "dialog", "aria-label": title, className: "console-editor-sheet console-section"},
    create("div", {className: "console-section-head"},
      create("h2", null, title),
      create("button", {type: "button", className: "console-button", disabled: closeDisabled, onClick: onClose}, consoleText("providers.cancel"))),
    description && create("p", {className: "console-help"}, description),
    children,
    footer && create("div", {className: "console-editor-actions"}, footer));
}

function QuotaSummaryBar({statusLabel, statusTone = "neutral", modeLabel, connectionLabel, connectionTo, connectionLinkLabel, policySummary, actions, alert}) {
  const create = y.createElement;
  const ui = quotaResourcePrimitives();
  const s = ui.styles;
  const badgeClass = s.statusBadge + " console-quota-status-badge " + (statusTone === "success" ? s.statusActive : s.statusDisabled) +
    (statusTone === "warning" ? " console-quota-badge-warning" : statusTone === "error" ? " console-quota-badge-error" : "");
  const StatusIcon = statusTone === "success" ? ui.ActiveIcon : ui.DisabledIcon;
  return create("section", {className: "console-section console-quota-summary-bar", "aria-label": consoleText("quota.planSummaryTitle")},
    create("div", {className: "console-quota-summary-row"},
      create("div", {className: "console-quota-summary-meta"},
        create("span", {role: "status", className: badgeClass, "data-tone": statusTone},
          StatusIcon && create(StatusIcon, {size: 14}), statusLabel),
        modeLabel && create("span", {className: s.flagTag + " console-quota-mode-pill"}, modeLabel),
        connectionLabel && create("span", {className: "console-quota-connection-pill"},
          create("span", {className: "console-quota-connection-name"}, connectionLabel),
          connectionTo && create(Yi, {to: connectionTo, className: "ark-quota-link"}, connectionLinkLabel || consoleText("quota.manageConnection"))),
        policySummary && create("span", {className: "console-chip console-quota-policy-brief"}, policySummary)),
      actions && create("div", {className: "console-quota-summary-actions"}, actions)),
    alert && create("div", {className: "console-quota-summary-alert"}, alert));
}

function quotaHasGLMWindows(provider) {
  return quotaProviderKind(provider) === "glm-coding-plan" ||
    ["five-hour-points", "weekly-points"].every(key => provider.fields.some(([field]) => field === key));
}

function quotaAllocationStatus(provider, policy) {
  const positive = field => (quotaNano(policy?.[field]) ?? 0n) > 0n;
  const windows = ["five-hour-points", "weekly-points"];
  if (quotaHasGLMWindows(provider)) {
    if (windows.every(positive)) return "allocated";
    return windows.some(positive) ? "incomplete" : "unallocated";
  }
  const ark = isArkProtocol(provider.kind);
  const allocated = provider.fields.some(([field]) => ark ? policy?.[field] != null && policy[field] !== "" : positive(field));
  return allocated ? "allocated" : "unallocated";
}

function quotaAllocationBadge(status) {
  const ui = quotaResourcePrimitives();
  const s = ui.styles;
  const active = status === "allocated";
  const warning = status === "incomplete";
  const icon = active ? ui.ActiveIcon : ui.DisabledIcon;
  const tone = warning ? "console-quota-badge-warning" : active ? s.statusActive : s.statusDisabled;
  const labels = {allocated: "quota.allocated", incomplete: "quota.incomplete", unallocated: "quota.unallocated",
    disabled: "quota.disabled", noAccess: "quota.noAccess"};
  return y.createElement("span", {role: "status", className: s.statusBadge + " " + tone},
    icon && y.createElement(icon, {size: 14}), consoleText(labels[status]));
}

function quotaGLMWarning() {
  return y.createElement("div", {className: "console-status", "data-tone": "warning", role: "alert"},
    consoleText("quota.glmBothRequired"));
}

function ManagedClientTable({provider, clients, onEdit, checked, toggle, canSelect = () => true}) {
  const create = y.createElement;
  const ui = quotaResourcePrimitives();
  const s = ui.styles;
  const isArk = isArkProtocol(provider?.kind);
  const unit = provider.billingUnit || provider.unit || "";
  const historyKey = isArk ? provider.id : quotaPolicyKey(provider);
  const cols = ["44px", "24%", "38%", "14%", "128px"].map((width, index) => create("col", {key: index, style: {width}}));
  const fieldShortLabel = (field, label) => {
    if (isArk) return provider.fields.length === 1 ? consoleText("quota.allocated") : label;
    if (field === "five-hour-points") return consoleText("quota.card.rolling5h");
    if (field === "weekly-credits" || field === "weekly-points") return consoleText("quota.card.weekly");
    if (field === "limit-cny") return consoleText("quota.lifetime_usage");
    return label;
  };
  return create("div", {"data-quota-user-resources": provider.id},
    create(ui.Table, {className: "ark-resource-table console-quota-resource-table", cols,
      "aria-label": consoleText("quota.providerLabel", {provider: provider.name})},
      create(ui.Thead, null, create(ui.Row, null,
        create(ui.Th, null, create("span", {className: "console-sr-only"}, consoleText("quota.selectUser"))),
        create(ui.Th, null, consoleText("quota.user")),
        create(ui.Th, null, consoleText("quota.allocationAndUsage")),
        create(ui.Th, null, consoleText("quota.card.status")),
        create(ui.Th, {alignRight: true, className: s.actionsHead}, consoleText("quota.actions")))),
      create(ui.Tbody, null, clients.map(client => {
        const tenantName = client.tenant_name || client.tenant_id || consoleText("quota.default_tenant");
        const noAccess = client.allowed_providers?.length > 0 && !client.allowed_providers.includes(provider.id);
        const status = client.disabled ? "disabled" : noAccess ? "noAccess" : quotaAllocationStatus(provider, client.policy);
        const editLabel = consoleText("quota.allocate_quota_to") + (client.display_name || client.id);
        const historyLabel = consoleText("quota.view_this_user_s_request_history");
        return create(ui.Row, {key: client.id, "data-client": client.id},
          create(ui.Td, {"data-label": consoleText("quota.selectUser")},
            create("input", {type: "checkbox", checked: checked.has(client.id),
              disabled: !canSelect(client),
              "aria-label": consoleText("quota.selectNamed", {name: client.display_name || client.id}),
              onChange: event => toggle(client.id, event.target.checked)})),
          create(ui.Td, {"data-label": consoleText("quota.user")},
            create("div", {className: s.primaryCell},
              create("span", {className: s.primaryName}, client.display_name || client.id),
              create("span", {className: s.primarySub},
                [client.display_name && client.display_name !== client.id ? client.id : (!client.display_name ? "" : ""), tenantName].filter(Boolean).join(" · ") || tenantName))),
          create(ui.Td, {"data-label": consoleText("quota.allocationAndUsage")},
            create("div", {className: s.metricsCell},
              provider.fields.map(([field, , label]) => {
                const rawVal = client.policy?.[field];
                const allocText = isArk && rawVal == null ? consoleText("quota.unallocated") :
                  quotaPretty(rawVal ?? "0") + (unit ? " " + unit : "");
                const usedVal = client.usage?.[field]?.used;
                const pendingVal = client.usage?.[field]?.pending;
                const pendingNano = pendingVal != null ? (quotaNano(pendingVal) ?? 0n) : 0n;
                return create(y.Fragment, {key: field},
                  create("span", {className: s.metric},
                    create("span", {className: s.metricLabel}, fieldShortLabel(field, label)),
                    create("span", {className: s.metricValue}, allocText)),
                  create("span", {className: s.chip},
                    isArk && usedVal == null ? consoleText("quota.usageUnavailable") :
                    consoleText("quota.usedShort") + " " + (usedVal != null ? quotaPretty(usedVal) + (unit ? " " + unit : "") : consoleText("quota.pending_confirmation"))),
                  pendingNano > 0n && create("span", {className: s.chip},
                    consoleText("quota.pendingShort") + " " + quotaPretty(pendingVal) + (unit ? " " + unit : "")));
              }))),
          create(ui.Td, {"data-label": consoleText("quota.card.status")},
            create("div", {className: s.statusCell}, quotaAllocationBadge(status))),
          create(ui.Td, {alignRight: true, className: s.actionsCell, "data-label": consoleText("quota.actions")},
            create("div", {className: s.actions},
              create("button", {type: "button", className: s.iconBtn, "aria-label": editLabel, title: editLabel,
                onClick: event => onEdit(client, event.currentTarget)},
                ui.EditIcon ? create(ui.EditIcon, {size: 16}) : consoleText("quota.edit_quota")),
              !client.missing && create(Yi, {className: s.iconBtn + " console-quota-icon-link",
                to: "/usage-history?provider=" + encodeURIComponent(historyKey) + "&client=" + encodeURIComponent(client.id),
                "aria-label": historyLabel, title: historyLabel},
                ui.ViewIcon ? create(ui.ViewIcon, {size: 16}) : historyLabel))));
      }))));
}

function resolveQuotaConnection(provider, data) {
  const configuredList = data?.configured_connections || [];
  const selectedConn = configuredList.find(c => c.selected);
  const availableConn = configuredList.find(c => !c.disabled);
  const hasCatalogConn = Boolean(provider?.entries?.some(entry => !entry.disabled && entry.connections?.some(Boolean)));
  const isBound = Boolean(provider?.connectionId || data?.policy?.["account-id"]);
  const connectionDisplay = isBound
    ? (selectedConn?.label || provider?.connectionId || data?.policy?.["account-id"] || data?.upstream?.account_id)
    : availableConn
      ? availableConn.label + " · " + consoleText("quota.connectionUnbound")
      : hasCatalogConn
        ? (provider?.name || provider?.id) + " · " + consoleText("quota.connectionUnbound")
        : consoleText("quota.not_provided");
  return {configuredList, selectedConn, availableConn, hasCatalogConn, isBound, connectionDisplay};
}

function toggleSelectedID(setChecked, id, on) {
  setChecked(current => {
    const next = new Set(current);
    if (on) next.add(id); else next.delete(id);
    return next;
  });
}

function selectionToggle(eligible, checked, setChecked, clear, disabled = false) {
  const complete = eligible.length ? eligible.every(row => checked.has(row.id)) : checked.size > 0;
  return y.createElement("button", {type: "button", className: "console-button console-select-all",
    disabled: disabled || (!eligible.length && !checked.size),
    onClick: complete ? clear : () => setChecked(new Set(eligible.map(row => row.id)))},
  consoleText(complete ? "selection.deselectAll" : "selection.selectAll"));
}

function selectionCount(count, total) {
  return y.createElement("span", {className: "console-help", role: "status"},
    consoleText("selection.count", {count: consoleNumber(count), total: consoleNumber(total)}));
}

function useQuotaBulkSelection(providerID, selection, carriedClients, filtered, loaded = true) {
  const create = y.createElement;
  const [checked, setChecked] = y.useState(() => new Set());
  const [includeDisabled, setIncludeDisabled] = y.useState(false);
  const [expanded, setExpanded] = y.useState(false);
  const bulkOpener = y.useRef(null);
  const closeBulk = () => setExpanded(false);
  function clearSelection() {setChecked(new Set()); closeBulk();}
  // Consume a handoff when entering the list, never when returning from an individual editor.
  y.useEffect(() => {
    setIncludeDisabled(false);
    if (loaded && providerID && providerID === selection?.provider && selection.view === "users" && Array.isArray(carriedClients) && carriedClients.length) {
      const carried = new Set(carriedClients);
      setChecked(carried);
      setExpanded(quotaSelectionBreakdown(filtered, carried, providerID, false).selected.size > 0);
    } else clearSelection();
  }, [providerID, selection?.tenant, selection?.view === "overall", loaded]);
  const canSelect = client => !quotaExclusion(client, providerID, includeDisabled);
  const {selected, excluded} = quotaSelectionBreakdown(filtered, checked, providerID, includeDisabled);
  const eligible = filtered.filter(canSelect);
  function toggleUser(id, on) {
    toggleSelectedID(setChecked, id, on);
  }
  const showBulk = expanded && selected.size > 0 && selection?.view === "users";
  const selectionControls = create(y.Fragment, null,
    create("label", {className: "console-include-disabled"}, create("input", {type: "checkbox", checked: includeDisabled,
      onChange: event => setIncludeDisabled(event.target.checked)}), consoleText("quota.includeDisabled")),
    selectionCount(selected.size, eligible.length),
    selectionToggle(eligible, checked, setChecked, clearSelection));
  const toolbar = checked.size > 0 && create(y.Fragment, null,
    create("div", {className: "console-toolbar console-bulk-toolbar"},
      selected.size > 0
        ? create("button", {type: "button", className: "console-primary", ref: bulkOpener, "aria-haspopup": "dialog",
            onClick: () => setExpanded(true)}, consoleText("quota.bulkTitle"))
        : create("button", {type: "button", className: "console-button", onClick: clearSelection}, consoleText("quota.clearSelection"))),
    !showBulk && excluded.length > 0 && create(QuotaSelectionNotice, {selected, excluded}));
  return {selected, excluded, canSelect, toggleUser, clearSelection, selectionControls, toolbar, showBulk, closeBulk, bulkOpener};
}

function PanelManagedQuotaPage() {
  const create = y.createElement;
  useConsoleLocale();
  const connected = Om(state => state.connectionStatus) === "connected";
  const catalog = useProviderCatalog(connected);
  const overview = catalog.runtime;
  const location = dr();
  const selection = quotaSelection(location.search);
  const navigate = mr();
  const [search, setSearch] = y.useState("");
  const [page, setPage] = y.useState(0);
  const [policySheetOpen, setPolicySheetOpen] = y.useState(false);
  const [refreshingUpstream, setRefreshingUpstream] = y.useState(false);
  const [upstreamNotice, setUpstreamNotice] = y.useState(null);
  const sheetOpener = y.useRef(null);
  const activeProviderRef = y.useRef("");
  const providers = catalog.providers;
  const item = selection.provider ? providers.find(provider => provider.id === selection.provider) : providers[0];
  const providerID = item?.id || "";
  activeProviderRef.current = providerID;
  const carriedClients = location.state?.quotaClients;
  y.useEffect(() => {setUpstreamNotice(null);}, [providerID]);
  y.useEffect(() => {
    setPage(0); setPolicySheetOpen(false);
  }, [providerID, selection.tenant, selection.view === "overall"]);
  function select(next) {
    const closing = selection.view === "detail" && next.view === "users" && !next.client;
    if (closing && location.state?.quotaReturn) {
      navigate(-1);
      return;
    }
    const {provider, ...params} = {...selection, provider: providerID, ...next};
    const fromList = selection.view === "users" && next.view === "detail";
    navigate(quotaProviderURL(provider, params), {replace: closing, state: fromList ? {quotaReturn: "users"} : null});
  }
  const provider = item ? localizedQuotaProvider(item) : null;
  const ark = isArkProtocol(provider?.kind);
  const managed = Boolean(provider?.fields.length);
  const result = usePanelRead(managed ? "/provider-quota-policies/" + encodeURIComponent(provider.id) : "", connected && managed, 10000);
  const state = {...result, data: managed && result.data?.provider === provider.id ? result.data : null};
  useConsoleReadNotice(state.error, "quota.readFailed");
  const refresh = y.useCallback(() => {void state.refresh(); void catalog.refresh();}, [state.refresh, catalog.refresh]);
  const refreshAndNotify = y.useCallback(async () => {
    const pending = state.refresh();
    notifyQuotaChanged();
    return pending;
  }, [state.refresh]);
  ng(refresh, connected);
  const clients = state.data?.clients ?? [];
  const tenantOptions = [...new Map(clients.map(client => [client.tenant_id || "default", client.tenant_name || client.tenant_id || consoleText("quota.default_tenant")])).entries()];
  const filtered = clients.filter(client => (!selection.tenant || (client.tenant_id || "default") === selection.tenant) && [client.id, client.display_name].join(" ").toLowerCase().includes(search.toLowerCase()));
  const selectedClient = selection.view === "detail" && clients.find(client => client.id === selection.client);
  const currentPage = Math.min(page, Math.max(0, Math.ceil(filtered.length / 20) - 1));
  const pageRows = filtered.slice(currentPage * 20, currentPage * 20 + 20);
  const {selected, excluded, canSelect, toggleUser, clearSelection, selectionControls, toolbar, showBulk, closeBulk, bulkOpener} =
    useQuotaBulkSelection(providerID, selection, ark ? null : carriedClients, filtered, Boolean(state.data));
  const button = (label, active, onClick) => create("button", {type: "button", className: "console-button", onClick, "aria-pressed": active}, label);
  const memberFilters = create("div", {className: "console-toolbar console-list-filters"},
    create("label", {className: "console-field"}, consoleText("quota.tenant"), create("select", {className: "input", value: selection.tenant, "aria-label": consoleText("quota.tenant_for_quota_users"), onChange: event => select({tenant: event.target.value, client: ""})},
      create("option", {value: ""}, consoleText("quota.all_tenants")), tenantOptions.map(([id,name]) => create("option", {key:id,value:id}, name)))),
    create("label", {className: "console-field"}, consoleText("quota.search_users"), create("input", {className: "input", value: search, onChange: event => {setSearch(event.target.value); setPage(0); clearSelection();}, placeholder: consoleText("quota.name_or_client_id")})),
    selectionControls);
  const kind = provider ? quotaProviderKind(provider) : "";
  const modeLabel = kind === "codex" ? consoleText("quota.local_allocation") :
    kind === "deepseek" ? consoleText("quota.account_balance") : consoleText("quota.shared_plan");
  const {availableConn, hasCatalogConn, isBound, connectionDisplay} = resolveQuotaConnection(provider, state.data);
  const needsBind = Boolean(state.data && !state.data.active && !isBound && (availableConn || hasCatalogConn));
  const codexNeedsBudget = Boolean(state.data && !state.data.active && kind === "codex" && isBound && (quotaNano(state.data.policy?.["weekly-credits"] ?? "0") ?? 0n) <= 0n);
  async function refreshQuota() {
    if (!provider || !isBound) {
      refresh();
      return;
    }
    if (refreshingUpstream) return;
    const targetID = provider.id;
    setRefreshingUpstream(true);
    setUpstreamNotice(null);
    try {
      const res = await op.post("/provider-quota-policies/" + encodeURIComponent(targetID) + "/setup", {operation: "refresh-upstream"});
      if (activeProviderRef.current === targetID) {
        if (res?.refreshed === false) {
          setUpstreamNotice({tone: "warning", message: res.refresh_error || consoleText("quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection")});
        } else if (res?.refreshed === true) {
          setUpstreamNotice(null);
        }
      }
      await refreshAndNotify();
      void catalog.refresh();
    } catch (err) {
      if (activeProviderRef.current === targetID) {
        setUpstreamNotice({tone: "error", message: err?.data?.error || err?.response?.data?.error || err?.message || consoleText("quota.readFailed")});
      }
    } finally {
      setRefreshingUpstream(false);
    }
  }
  const policyBrief = state.data && provider?.fields?.length ? (() => {
    if (kind === "deepseek") {
      const parts = [];
      const balance = state.data.upstream?.capacity?.["balance-cny"] ?? state.data.upstream?.remaining;
      if (state.data.assessment?.upstream_verified !== false && balance != null && balance !== "") {
        parts.push(consoleText("quota.card.remaining", {amount: quotaPretty(balance) + " " + provider.unit}));
      }
      const limit = state.data.policy?.["limit-cny"];
      if (limit != null && limit !== "" && (quotaNano(limit) ?? 0n) > 0n) {
        parts.push(consoleText("quota.localCeilingShort") + ": " + quotaPretty(limit) + " " + provider.unit);
      }
      return parts.join(" · ");
    }
    return provider.fields.map(([field, , label]) => state.data.policy?.[field] != null ? label + ": " + quotaPretty(state.data.policy[field]) + " " + provider.unit : null).filter(Boolean).join(" · ");
  })() : "";
  const summaryAlerts = [];
  if (upstreamNotice?.message) {
    summaryAlerts.push(create("div", {key: "upstream-refresh", className: "console-status", "data-tone": upstreamNotice.tone === "warning" ? "warning" : "error", role: "status"}, upstreamNotice.message));
  }
  let inactiveAlert;
  if (state.data && !state.data.active) {
    const inactiveMessage = needsBind
      ? consoleText("quota.readyToBindHelp")
      : codexNeedsBudget
        ? consoleText("quota.codexBudgetRequired")
        : quotaMessage(Object.keys(state.data.policy || {}).length ? state.data.reason : "quota policy is not configured", state.data.reason_code);
    inactiveAlert = create("div", {key: "inactive", className: "console-status", "data-tone": "warning", role: "status"}, inactiveMessage);
    summaryAlerts.push(inactiveAlert);
  }
  if (state.data?.assessment?.warnings?.length) {
    summaryAlerts.push(create(ProviderQuotaWarnings, {key: "warnings", provider, warnings: state.data.assessment.warnings}));
  }
  if (state.data?.policy?.["local-weekly-window"]) {
    summaryAlerts.push(create(PanelNote, {key: "local-window"}, consoleText("quota.codexLocalWindow")));
  }
  const openEditUser = (client, opener) => {
    if (opener) sheetOpener.current = opener;
    select({view: "detail", client: client.id});
  };
  const closeEditUser = () => select({view: "users", client: ""});
  return create("div", {className: E9.page + " console-page", "data-managed-quota": providerID},
    create(ConsolePageHeader, {title: consoleText("quota.quota_allocation")}),
    catalog.error && create(PanelNote, {error: true}, consoleText("users.providerReadFailed")),
    catalog.plan?.error && create(PanelNote, {error: true}, consoleText("codex.unavailable")),
    overview.error && create(PanelNote, {error: true}, consoleText("quota.could_not_refresh_the_provider_overview")),
    providers.length > 0 && create("nav", {className: "console-tabs", "aria-label": consoleText("quota.model_services")},
      providers.map(item => create(y.Fragment, {key: item.id}, button(item.name, providerID === item.id, () => select({provider: item.id, view: "overall", client: "", tenant: ""}))))),
    provider?.id === "codex" && provider.planConnections?.some(conn => conn.state !== "ready") && create(CodexPlanQuotaStatus, {connections: provider.planConnections}),
    selection.provider === "other" ? create(Dee, {}) : ark ? create(ArkQuotaPage, {key: provider.id, provider, connected, selection, select, carriedClients}) : !managed ?
      ((catalog.pending || overview.pending) && !item ? create(PanelNote, null, consoleText("quota.loading_quota_status")) :
        !provider ? create(PanelNote, null, consoleText(selection.provider ? "quota.providerUnavailable" : "quota.noConfiguredProviders")) :
        create(PanelSection, {title: provider.name},
          create(PanelNote, null, consoleText("quota.unmanagedProvider")),
          create(Yi, {to: "/usage-history?provider=" + encodeURIComponent(provider.id)}, consoleText("nav.usageHistory")))) :
      create(y.Fragment, null,
      create("nav", {className: "console-tabs", "aria-label": consoleText("quota.viewLabel",{provider:provider.name})},
        button(consoleText("quota.plan_limits"), selection.view === "overall", () => select({view: "overall", client: ""})),
        button(consoleText("quota.user_allocation"), selection.view !== "overall", () => select({view: "users", client: ""}))),
      state.pending && !state.data && create(PanelNote, null, consoleText("quota.loading_quota_status")),
      state.error && create(PanelNote, {error: true}, consoleText("quota.could_not_read_quota_status_refresh_and_retry")),
      state.data && create(y.Fragment, null,
        selection.view === "overall" && create(y.Fragment, null,
          create(QuotaSummaryBar, {
            statusLabel: state.data.active ? consoleText("quota.card.active") : consoleText("quota.card.pending"),
            statusTone: state.data.active ? "success" : "warning",
            modeLabel,
            connectionLabel: connectionDisplay,
            connectionTo: kind === "codex" ? "/auth-files?setup=codex" : "/ai-providers",
            policySummary: policyBrief,
            actions: create(y.Fragment, null,
              create(PanelRefresh, {onClick: refreshQuota, disabled: refreshingUpstream || state.pending || catalog.pending || !connected}),
              create("button", {type: "button", className: "console-primary", disabled: !connected,
                onClick: event => {sheetOpener.current = event.currentTarget; setPolicySheetOpen(true);}},
                consoleText(needsBind ? "quota.bindAndEnable" : "quota.editPlanLimits"))),
            alert: summaryAlerts.length ? summaryAlerts : null
          }),
          create(ManagedQuotaSummary, {provider, state: state.data}),
          state.data.official_rates && create(OfficialProviderRatesCard, {key: "rates-" + provider.id, provider, rates: state.data.official_rates,
            calendarValidUntil: kind === "deepseek" ? state.data.policy?.["calendar-valid-until"] : null,
            refresh: state.refresh, onSourceSaved: refresh, disabled: !connected}),
          create(QuotaEditorSheet, {
            open: policySheetOpen,
            onClose: () => setPolicySheetOpen(false),
            fallbackFocus: sheetOpener,
            title: (kind === "codex" ? consoleText("quota.codex_local_weekly_budget") : consoleText("quota.connect_package")) + " · " + provider.name
          }, policySheetOpen && create(ManagedPolicyEditor, {key: provider.id + ":sheet", provider, state: state.data, refresh: state.refresh, disabled: !connected,
            inSheet: true, onClose: () => setPolicySheetOpen(false)}))),
        selection.view !== "overall" && create(PanelSection, {title: consoleText("quota.user_allocation"), action: create(Yi, {to: "/clients"}, consoleText("quota.manage_tenants_and_users"))},
          inactiveAlert && create("div", {className: "console-quota-setup"}, inactiveAlert,
            create(Yi, {to: quotaProviderURL(provider.id)}, consoleText("quota.plan_limits"))),
          memberFilters,
          toolbar,
          create("p", {className: "console-help"}, consoleText("quota.zero_or_missing_quota_prevents_requests_disabled_users_retain_their_allocation_until_it_is_lowered")),
          selection.view === "detail" && !selectedClient && create(PanelNote, {error: true}, consoleText("quota.clientNotFound")),
          !filtered.length ? create("div", {className: "console-empty"}, consoleText("quota.no_users_match_change_the_tenant_or_search_criteria")) :
            create(ManagedClientTable, {provider, clients: pageRows, checked:selected, toggle:toggleUser, canSelect, onEdit: openEditUser}),
          create(ConsolePagination, {page: currentPage, total: filtered.length, onChange: setPage}),
          create(QuotaEditorSheet, {
            open: selection.view === "detail" && Boolean(selectedClient),
            onClose: closeEditUser,
            fallbackFocus: sheetOpener,
            title: selectedClient ? consoleText("quota.edit") + (selectedClient.display_name || selectedClient.id) : consoleText("quota.edit_user_allocation")
          }, selectedClient && create(ManagedClientPolicyEditor, {
            key: provider.id + ":" + selectedClient.id,
            provider, client: selectedClient, state: state.data, refresh: state.refresh, disabled: !connected || state.error,
            inSheet: true, onClose: closeEditUser
          })),
          create(QuotaEditorSheet, {
            open: showBulk,
            onClose: closeBulk,
            fallbackFocus: bulkOpener,
            title: consoleText("quota.bulkTitle") + " · " + provider.name
          }, showBulk && create(BulkQuotaEditor, {
            key: provider.id + ":" + selection.tenant + ":" + search, provider, clients,
            selected, excluded, state: state.data, refresh: refreshAndNotify, clearSelection, disabled: !connected || state.error,
            inSheet: true, onClose: closeBulk
          }))),
        create("details", {className: "console-diagnostics"}, create("summary", null, consoleText("quota.diagnostics")),
          create("p", null, consoleText("quota.saved_revision") + (state.data.saved_revision || state.data.revision || consoleText("quota.not_saved"))),
          create("p", null, consoleText("quota.applied_revision") + (state.data.applied_revision || consoleText("quota.unconfirmed"))), state.data.reason && create("p", null, state.data.reason)))));
}

consoleRegisterRows({
  "quota.card.provider": ["Provider", "提供商", "提供商", "Провайдер"],
  "quota.card.connection": ["Connection", "连接身份", "連線身分", "Подключение"],
  "quota.card.pendingUsage": ["Pending usage", "待处理用量", "待處理用量", "Ожидающий расход"],
  "quota.card.source": ["Status source", "状态来源", "狀態來源", "Источник состояния"],
  "quota.card.overview": ["Provider quotas", "供应商额度", "供應商額度", "Квоты поставщиков"],
  "quota.card.status": ["Status", "状态", "狀態", "Состояние"],
  "quota.card.active": ["Active", "已就绪", "已就緒", "Готово"],
  "quota.card.pending": ["Not ready", "未就绪", "未就緒", "Не готово"],
  "quota.card.verified": ["Verified", "已核验", "已核驗", "Проверено"],
  "quota.card.restricted": ["Restricted", "受限", "受限", "Ограничено"],
  "quota.card.upstream": ["Upstream capacity / remaining", "上游总量 / 剩余", "上游總量 / 剩餘", "Квота / остаток поставщика"],
  "quota.card.local": ["Local limit", "本地上限", "本機上限", "Локальный лимит"],
  "quota.card.allocated": ["Allocated to users", "用户已分配", "使用者已分配", "Выделено пользователям"],
  "quota.card.used": ["Local usage", "本地已用", "本機已用", "Локальный расход"],
  "quota.card.period": ["Period", "额度周期", "額度週期", "Период"],
  "quota.card.weekly": ["Weekly", "每周", "每週", "Неделя"],
  "quota.card.rolling5h": ["Rolling 5 hours", "滚动 5 小时", "滾動 5 小時", "Скользящие 5 часов"],
  "quota.card.noReset": ["No automatic reset", "无自动重置", "無自動重置", "Без автоматического сброса"],
  "quota.card.rollingRecovery": ["As usage leaves the 5-hour window", "用量移出 5 小时窗口后恢复", "用量移出 5 小時視窗後恢復", "По выходу расхода из окна 5 часов"],
  "quota.card.reset": ["Next reset (Beijing time)", "下次重置（北京时间）", "下次重置（北京時間）", "Следующий сброс (Пекин)"],
  "quota.card.updated": ["Observed (Beijing time)", "采集时间（北京时间）", "採集時間（北京時間）", "Получено (Пекин)"],
  "quota.card.total": ["Total: {{amount}}", "总量：{{amount}}", "總量：{{amount}}", "Всего: {{amount}}"],
  "quota.card.remaining": ["Remaining: {{amount}}", "剩余：{{amount}}", "剩餘：{{amount}}", "Осталось: {{amount}}"]
});

function quotaCardAmount(value, unit) {
  return value == null || value === "" ? consoleText("quota.not_provided") : quotaPretty(value) + (unit === "%" ? "%" : " " + unit);
}

function quotaCardStamp(value) {
  return value && Number.isFinite(Date.parse(value)) && Date.parse(value) > 0 ? y.createElement("time", {dateTime: value}, historyStamp(value)) : consoleText("quota.not_provided");
}

function quotaCardPeriod(provider, field) {
  return consoleText(quotaProviderKind(provider) === "deepseek" ? "quota.lifetime_usage" : field === "five-hour-points" ? "quota.card.rolling5h" : "quota.card.weekly");
}

function quotaCardUpstream(provider, field, upstream, assessment) {
  if (quotaProviderKind(provider) === "codex") {
    const used = upstream?.weekly_used_percent;
    const percent = used == null || used === "" ? NaN : Number(used);
    return Number.isFinite(percent) && percent >= 0 && percent <= 100 ? consoleText("quota.card.remaining", {amount: quotaCardAmount(100 - percent, "%")}) : consoleText("quota.not_provided");
  }
  if (quotaProviderKind(provider) === "deepseek") {
    const balance = upstream?.capacity?.["balance-cny"] ?? upstream?.remaining;
    return balance == null ? consoleText("quota.not_provided") : consoleText("quota.card.remaining", {amount: quotaCardAmount(balance, provider.unit)});
  }
  const capacity = assessment?.upstream_capacity ?? upstream?.capacity?.[field] ??
    upstream?.[field === "five-hour-points" ? "five_hour_capacity" : "weekly_capacity"];
  return capacity == null ? consoleText("quota.not_provided") : consoleText("quota.card.total", {amount: quotaCardAmount(capacity, provider.unit)});
}

function QuotaDetailCard({title, badge, badgeTone, rows, reason}) {
  const create = y.createElement;
  return create("article", {className: "console-quota-card"},
    create("header", {className: "console-quota-card-head"},
      create("h3", null, title),
      badge && create("span", {className: "console-chip console-quota-role-tag", "data-tone": badgeTone || "neutral"}, badge)),
    create("dl", null, rows.map(row => create("div", {key: row.id, "data-quota-row": row.id},
      create("dt", null, consoleText(row.label)), create("dd", {"data-tone": row.tone}, ["upstream", "limit"].includes(row.id) ? create("strong", null, row.value) : row.value)))),
    reason && create("p", {className: "console-help"}, reason));
}

function quotaLocalCards(provider, state) {
  const conn = resolveQuotaConnection(provider, state);
  const connectionValue = conn.isBound || conn.availableConn || conn.hasCatalogConn ? conn.connectionDisplay : (state.upstream?.account_id || consoleText("quota.not_provided"));
  return provider.fields.map(([field, , title]) => {
    const allocated = (state.clients || []).reduce((sum, client) => sum + (quotaNano(client.policy?.[field]) ?? 0n), 0n);
    const rawLimit = state.policy?.[field];
    const noSharedCeiling = quotaProviderKind(provider) === "deepseek" && (quotaNano(rawLimit) ?? 0n) <= 0n;
    const usage = state.summary?.[field] ?? {};
    const assessed = state.assessment?.dimensions?.find(row => row.dimension === field);
    const reset = quotaProviderKind(provider) === "deepseek" ? consoleText("quota.card.noReset") : field === "five-hour-points" ?
      consoleText("quota.card.rollingRecovery") : quotaCardStamp(usage.reset_at ?? state.upstream?.weekly_reset);
    return {key: field, title, reason: !state.active && state.reason ? quotaMessage(state.reason, state.reason_code) : null,
      rows: [
        {id: "provider", label: "quota.card.provider", value: provider.name || provider.id},
        {id: "connection", label: "quota.card.connection", value: connectionValue},
        {id: "status", label: "quota.card.status", value: consoleText(state.active === true ? "quota.card.active" : "quota.card.pending"), tone: state.active === true ? "success" : "warning"},
        {id: "upstream", label: "quota.card.upstream", value: state.assessment?.upstream_verified === false ? consoleText("quota.not_provided") : quotaCardUpstream(provider, field, state.upstream, assessed)},
        {id: "limit", label: "quota.card.local", value: noSharedCeiling ? consoleText("quota.noSharedCeiling") : quotaCardAmount(rawLimit, provider.unit)},
        {id: "allocated", label: "quota.card.allocated", value: quotaCardAmount(quotaDecimal(allocated), provider.unit)},
        {id: "used", label: "quota.card.used", value: quotaCardAmount(usage.used, provider.unit)},
        {id: "pending", label: "quota.card.pendingUsage", value: quotaCardAmount(usage.pending, provider.unit)},
        {id: "period", label: "quota.card.period", value: quotaCardPeriod(provider, field)},
        {id: "reset", label: "quota.card.reset", value: reset},
        {id: "updated", label: "quota.card.updated", value: quotaCardStamp(state.upstream?.observed_at)},
        {id: "source", label: "quota.card.source", value: state.upstream?.source || consoleText("quota.not_provided")}
      ]};
  });
}

function QuotaCards({cards}) {
  return y.createElement("div", {className: "console-quota-cards", "data-count": cards.length}, cards.map(card => y.createElement(QuotaDetailCard, {...card, key: card.key})));
}

function quotaUpstreamCards(provider, upstream) {
  return provider.fields.map(([field, , title]) => ({key: field, title, rows: [
    {id: "provider", label: "quota.card.provider", value: provider.name || provider.id},
    {id: "connection", label: "quota.card.connection", value: upstream?.connection_id || provider.connectionId || upstream?.account_id || consoleText("quota.not_provided")},
    {id: "status", label: "quota.card.status", value: consoleText(upstream?.verified ? upstream.allowed === false ? "quota.card.restricted" : "quota.card.verified" : "quota.card.pending"),
      tone: upstream?.verified && upstream.allowed !== false ? "success" : "warning"},
    {id: "upstream", label: "quota.card.upstream", value: quotaCardUpstream(provider, field, upstream)},
    {id: "period", label: "quota.card.period", value: upstream?.codex_no_weekly_window ? consoleText("quota.not_provided") : quotaCardPeriod(provider, field)},
    {id: "reset", label: "quota.card.reset", value: quotaProviderKind(provider) === "deepseek" ? consoleText("quota.card.noReset") : field === "five-hour-points" ? consoleText("quota.card.rollingRecovery") : quotaCardStamp(upstream?.weekly_reset)},
    {id: "updated", label: "quota.card.updated", value: quotaCardStamp(upstream?.observed_at)},
    {id: "source", label: "quota.card.source", value: upstream?.source || consoleText("quota.not_provided")}
  ]}));
}

function ProviderQuotaOverviewEntry({provider}) {
  const connected = Om(state => state.connectionStatus) === "connected";
  const state = usePanelRead("/provider-quota-policies/" + encodeURIComponent(provider.id), connected, 10000);
  const create = y.createElement, localized = localizedQuotaProvider(provider);
  return create("section", {className: "console-quota-provider", "aria-label": provider.name},
    create("header", null, create("h3", null, provider.name), create(Yi, {to: quotaProviderURL(provider.id)}, consoleText("nav.quota"))),
    state.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
    state.pending && !state.data ? create(PanelNote, null, consoleText("quota.loading_quota_status")) :
      create(QuotaCards, {cards: quotaLocalCards(localized, state.data || {})}));
}

function ArkQuotaOverviewEntry({provider}) {
  const connected = Om(state => state.connectionStatus) === "connected";
  const state = usePanelRead("/ark-upstreams/" + encodeURIComponent(provider.id), connected, 10000);
  const create = y.createElement;
  const data = state.data;
  const payg = provider.kind === arkPAYG;
  const unit = provider.billingUnit || data?.unit || (payg ? "CNY" : "AFP");
  const hasUpstream = !payg && Boolean(data?.management_credentials_configured);
  const allocatedTotal = (() => {
    let total = 0n;
    for (const val of Object.values(data?.allocations || {})) {
      const parsed = quotaNano(val);
      if (parsed != null) total += parsed;
    }
    return quotaDecimal(total);
  })();
  const formatAmount = value => value == null ? consoleText("quota.not_provided") : quotaPretty(value) + " " + unit;
  const monthlyUsage = data?.monthly_usage_unavailable ? null : data?.monthly_usage;
  const resetText = monthlyUsage?.month_reset
    ? (typeof arkStamp === "function" ? arkStamp(monthlyUsage.month_reset) : quotaCardStamp(monthlyUsage.month_reset))
    : consoleText("quota.monthlyResetDefault");
  return create("section", {className: "console-quota-provider", "data-ark-quota-overview": provider.id, "aria-label": provider.name},
    create("header", null,
      create("h3", null, provider.name),
      create(Yi, {to: quotaProviderURL(provider.id)}, consoleText("nav.quota"))),
    state.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
    state.pending && !data ? create(PanelNote, null, consoleText("quota.loading_quota_status")) :
      data && hasUpstream && typeof ArkQuotaWindows === "function"
        ? create(ArkQuotaWindows, {data, unit})
        : data && create("div", {className: "console-metrics"},
            create("div", {className: "console-metric"},
              create("span", {className: "console-help"}, consoleText("quota.totalAllocated")),
              create("strong", null, formatAmount(allocatedTotal))),
            create("div", {className: "console-metric"},
              create("span", {className: "console-help"}, consoleText("quota.monthlyUsed")),
              create("strong", null, monthlyUsage ? formatAmount(monthlyUsage.total?.used ?? "0") : consoleText("quota.usageUnavailable"))),
            create("div", {className: "console-metric"},
              create("span", {className: "console-help"}, consoleText("quota.monthlyPending")),
              create("strong", null, monthlyUsage ? formatAmount(monthlyUsage.total?.pending ?? "0") : consoleText("quota.usageUnavailable"))),
            create("div", {className: "console-metric"},
              create("span", {className: "console-help"}, consoleText("quota.monthlyReset")),
              create("time", {dateTime: monthlyUsage?.month_reset || undefined}, resetText))));
}

function ProviderQuotaOverview({catalog}) {
  useConsoleLocale();
  const providers = catalog.providers.filter(provider => provider.fields?.length || isArkProtocol(provider.kind));
  const create = y.createElement;
  if (!providers.length) return null;
  return create("div", {className: "console-page console-quota-overview"},
    create(PanelSection, {title: consoleText("quota.card.overview")}, providers.map(provider =>
      isArkProtocol(provider.kind)
        ? create(ArkQuotaOverviewEntry, {key: provider.id, provider})
        : create(ProviderQuotaOverviewEntry, {key: provider.id, provider}))));
}

function ManagedQuotaSummary({provider, state}) {
  const create = y.createElement;
  const kind = quotaProviderKind(provider);
  const upstream = state?.upstream;
  const weeklyPercent = kind === "codex" && upstream?.weekly_used_percent != null && upstream.weekly_used_percent !== ""
    ? Number(upstream.weekly_used_percent) : NaN;
  const otherUsedPercent = kind === "codex" && upstream?.used_percent != null && upstream.used_percent !== ""
    ? Number(upstream.used_percent) : NaN;
  const otherWindowPercent = Number.isFinite(otherUsedPercent) && Number.isFinite(weeklyPercent) &&
    otherUsedPercent > weeklyPercent && otherUsedPercent <= 100 ? otherUsedPercent : null;
  return create(PanelSection, {title: consoleText("quota.current_local_quotas"), action: create(Yi, {to: quotaProviderURL(provider.id, {view: "users"})}, consoleText("quota.allocate_to_users"))},
    create(QuotaCards, {cards: quotaLocalCards(provider, state)}),
    upstream?.codex_no_weekly_window && create(PanelNote, null, consoleText("quota.codexLocalWeek")),
    otherWindowPercent !== null && create("p", {className: "console-help"}, consoleText("quota.codexOtherWindow") + ": " + consoleText("quota.codexUsedPct", {percent: quotaAmount.format(otherWindowPercent)})),
    upstream?.allowed === false && otherWindowPercent === null && create(PanelNote, {error: true}, consoleText("quota.upstream_is_unavailable_or_exhausted_local_changes_cannot_restore_upstream_capacity")),
    upstream?.allowed === false && otherWindowPercent !== null && create(PanelNote, {error: true},
      consoleText("quota.codexOtherWindowBlocked", {percent: quotaAmount.format(otherWindowPercent)})));
}

function RateCheckStatus({snapshot}) {
  const create = y.createElement;
  return create(y.Fragment, null,
    snapshot?.last_checked_at && create("span", {className: "console-help"}, consoleText("rates.lastCheckedAt"), " ", quotaCardStamp(snapshot.last_checked_at)),
    snapshot?.last_success_at && create("span", {className: "console-help"}, consoleText("rates.lastSuccessAt"), " ", quotaCardStamp(snapshot.last_success_at)));
}

function formatRateNumber(value) {
  if (value == null || value === "") return "—";
  return typeof consoleLocale === "function" ? quotaPretty(value) : String(value);
}

function formatRateUnit(rule, provider) {
  const rawUnit = rule?.unit || provider?.unit || "";
  const unit = rawUnit === "points" ? consoleText("quota.points") : rawUnit;
  if (rule?.basis === "multiplier") return consoleText("rates.unitMultiplier");
  if (!unit) return "";
  if (rule?.basis === "per_10k_tokens") return consoleText("rates.unitPer10k", {unit});
  if (rule?.basis === "per_request") return consoleText("rates.unitPerRequest", {unit});
  return consoleText("rates.unitPerMillion", {unit});
}

function formatRateCell(value, rule) {
  if (value == null || value === "") return "—";
  const formatted = formatRateNumber(value);
  if (rule?.basis === "multiplier") return formatted.endsWith("×") || formatted.endsWith("x") ? formatted : formatted + "×";
  return formatted;
}

function formatRatePeakNote(rule) {
  const peakParts = [];
  if (rule.peak_input != null && rule.peak_input !== "") peakParts.push(consoleText("rates.peakInputShort") + formatRateCell(rule.peak_input, rule));
  if (rule.peak_cached_input != null && rule.peak_cached_input !== "") peakParts.push(consoleText("rates.peakCachedShort") + formatRateCell(rule.peak_cached_input, rule));
  if (rule.peak_output != null && rule.peak_output !== "") peakParts.push(consoleText("rates.peakOutputShort") + formatRateCell(rule.peak_output, rule));
  const parts = [];
  if (peakParts.length) parts.push(consoleText("rates.peakPrefix") + peakParts.join(" / "));
  if (rule.note) parts.push(rule.note);
  return parts.join(" · ") || "—";
}

function formatOfficialRateError(raw) {
  const text = String(raw || "").trim();
  if (!text) return "";
  const isExtractor = text.includes("DEEPSEEK_EXTRACTOR_API_KEY") ||
    /DeepSeek (?:official )?rate extract/i.test(text);
  const authMatch = text.match(/HTTP\s*(401|403)\b/i);
  if (isExtractor && authMatch) {
    return consoleText("rates.extractorAuthFailed", {status: authMatch[1]});
  }
  return text;
}

function officialRateSourceProfiles(provider, rates) {
  const kind = provider ? quotaProviderKind(provider) : "";
  const profile = rates?.profile || "";
  if (kind === "codex" || kind.startsWith("codex-") || profile === "codex-personal" || profile === "codex-business") {
    return [
      {key: "codex-personal", label: consoleText("rates.sourceCodexPersonal")},
      {key: "codex-business", label: consoleText("rates.sourceCodexBusiness")}
    ];
  }
  if (kind === "glm-coding-plan" || profile === "glm-coding-plan") {
    return [{key: "glm-coding-plan", label: consoleText("rates.sourceGLM")}];
  }
  if (kind === "deepseek" || profile === "deepseek") {
    return [{key: "deepseek", label: consoleText("rates.sourceDeepSeek")}];
  }
  if (kind === arkProtocol || profile === arkProtocol) {
    return [{key: "ark-agent-plan", label: consoleText("rates.sourceArkAgentPlan")}];
  }
  if (kind === arkPAYG || profile === arkPAYG) {
    return [{key: "ark-payg", label: consoleText("rates.sourceArkPAYG")}];
  }
  return [];
}

const defaultExtractorEndpoint = "https://api.deepseek.com/chat/completions";

function OfficialRateSourceEditorForm({profiles, onClose, onSaved}) {
  useConsoleLocale();
  const create = y.createElement;
  const list = Array.isArray(profiles) ? profiles : [];
  const profileKeyList = list.map(item => item.key).join(",");
  const [loading, setLoading] = y.useState(true);
  const [saving, setSaving] = y.useState(false);
  const [loadError, setLoadError] = y.useState("");
  const [saveError, setSaveError] = y.useState("");
  const [fieldErrors, setFieldErrors] = y.useState({});
  const [draft, setDraft] = y.useState({});
  const [defaults, setDefaults] = y.useState({});
  const [reloadTick, setReloadTick] = y.useState(0);

  y.useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError("");
    setSaveError("");
    setFieldErrors({});
    Promise.resolve(op.get("/official-rate-sources")).then(res => {
      if (cancelled) return;
      const sources = res?.sources || {};
      const nextDefaults = res?.defaults || {};
      const nextDraft = {};
      for (const item of list) {
        nextDraft[item.key] = String(sources[item.key] ?? "");
      }
      nextDraft["extractor-url"] = String(sources["extractor-url"] ?? "");
      setDraft(nextDraft);
      setDefaults(nextDefaults);
      setLoading(false);
    }).catch(err => {
      if (cancelled) return;
      setLoadError(err?.data?.error || err?.response?.data?.error || err?.message || consoleText("rates.sourceLoadFailed"));
      setLoading(false);
    });
    return () => { cancelled = true; };
  }, [profileKeyList, reloadTick]);

  function updateField(key, value) {
    setDraft(old => ({...old, [key]: value}));
    setFieldErrors(old => {
      if (!old[key]) return old;
      const next = {...old};
      delete next[key];
      return next;
    });
    setSaveError("");
  }

  function resetField(key) {
    updateField(key, "");
  }

  async function submit(event) {
    event.preventDefault();
    if (loading || saving || loadError) return;
    const keys = [...new Set([...list.map(item => item.key), "extractor-url"])];
    const nextErrors = {};
    const payload = {};
    for (const key of keys) {
      const value = String(draft[key] ?? "").trim();
      if (value && !/^https?:\/\//i.test(value)) {
        nextErrors[key] = consoleText("rates.sourceInvalidUrl");
      } else {
        payload[key] = value;
      }
    }
    setFieldErrors(nextErrors);
    if (Object.keys(nextErrors).length) return;
    setSaving(true);
    setSaveError("");
    try {
      await op.put("/official-rate-sources", payload);
      consoleNotify("rates.sourceSaved", {}, "success");
      await onSaved?.();
      onClose?.();
    } catch (err) {
      setSaveError(err?.data?.error || err?.response?.data?.error || err?.message || consoleText("rates.sourceSaveFailed"));
    } finally {
      setSaving(false);
    }
  }

  const extractorDefault = defaults["extractor-url"] || defaultExtractorEndpoint;
  const resetBtnStyle = {minHeight: 28, padding: "2px 10px", fontSize: "0.8125rem"};
  const hintRowStyle = {display: "flex", flexWrap: "wrap", alignItems: "center", gap: "6px 10px"};
  const fieldsDisabled = loading || saving || Boolean(loadError);

  return create("form", {className: "console-editor-form", onSubmit: submit, noValidate: true, "data-rate-source-editor": true},
    loading && create(PanelNote, null, consoleText("rates.sourceLoading")),
    loadError && create("div", {className: "console-editor-hints"},
      create(PanelNote, {error: true}, loadError),
      create("button", {type: "button", className: "console-button", disabled: loading, style: {justifySelf: "start"},
        onClick: () => setReloadTick(tick => tick + 1)}, consoleText("users.refresh"))),
    create("section", {className: "console-editor-section", "data-editor-section": "rate-sources"},
      create("div", {className: "console-editor-section-head"},
        create("h3", null, consoleText("rates.sourceSectionTitle"))),
      create("div", {className: "console-form-grid"}, list.map(item => {
        const value = draft[item.key] ?? "";
        const defaultUrl = defaults[item.key] || "";
        return create("div", {key: item.key, style: {display: "grid", gap: 6}},
          create("label", {className: "console-field"}, item.label,
            create("input", {
              className: "input",
              type: "url",
              name: item.key,
              value,
              placeholder: defaultUrl,
              spellCheck: false,
              disabled: fieldsDisabled,
              "aria-invalid": Boolean(fieldErrors[item.key]),
              onChange: event => updateField(item.key, event.target.value)
            }),
            fieldErrors[item.key] && create("span", {className: "console-inline-error", role: "alert"}, fieldErrors[item.key])),
          (defaultUrl || value) && create("div", {className: "console-editor-hints"},
            create("p", {className: "console-help", style: hintRowStyle},
              defaultUrl && create("span", {style: {overflowWrap: "anywhere"}}, consoleText("rates.sourceDefault", {url: defaultUrl})),
              value && create("button", {
                type: "button",
                className: "console-button",
                "data-rate-source-reset": item.key,
                disabled: fieldsDisabled,
                style: resetBtnStyle,
                onClick: () => resetField(item.key)
              }, consoleText("rates.sourceReset")))));
      }))),
    create("details", {className: "console-diagnostics", "data-editor-section": "extractor-url"},
      create("summary", null, consoleText("rates.extractorAdvanced")),
      create("div", {className: "console-editor-section", style: {marginTop: 8}},
        create("div", {className: "console-form-grid"},
          create("div", {style: {display: "grid", gap: 6}},
            create("label", {className: "console-field"}, consoleText("rates.extractorUrlLabel"),
              create("input", {
                className: "input",
                type: "url",
                name: "extractor-url",
                value: draft["extractor-url"] ?? "",
                placeholder: extractorDefault,
                spellCheck: false,
                disabled: fieldsDisabled,
                "aria-invalid": Boolean(fieldErrors["extractor-url"]),
                onChange: event => updateField("extractor-url", event.target.value)
              }),
              fieldErrors["extractor-url"] && create("span", {className: "console-inline-error", role: "alert"}, fieldErrors["extractor-url"])),
            create("div", {className: "console-editor-hints"},
              create("p", {className: "console-help", style: hintRowStyle},
                create("span", {style: {overflowWrap: "anywhere"}}, consoleText("rates.sourceDefault", {url: extractorDefault})),
                (draft["extractor-url"] ?? "") && create("button", {
                  type: "button",
                  className: "console-button",
                  "data-rate-source-reset": "extractor-url",
                  disabled: fieldsDisabled,
                  style: resetBtnStyle,
                  onClick: () => resetField("extractor-url")
                }, consoleText("rates.sourceReset")))))))),
    saveError && create(PanelNote, {error: true}, saveError),
    create("div", {className: "console-editor-actions"},
      create("button", {type: "button", className: "console-button", disabled: saving, onClick: onClose}, consoleText("providers.cancel")),
      create("button", {type: "submit", className: "console-primary", disabled: fieldsDisabled}, saving ? consoleText("quota.saving") : consoleText("rates.sourceSave"))));
}

function OfficialRateSourceEditorSheet({open, onClose, profiles, title, onSaved, fallbackFocus}) {
  if (!open) return null;
  const create = y.createElement;
  return create(QuotaEditorSheet, {
    open,
    onClose,
    fallbackFocus,
    title: title || consoleText("rates.sourceSheetTitle"),
    description: consoleText("rates.sourceSheetDesc")
  }, create(OfficialRateSourceEditorForm, {profiles, onClose, onSaved}));
}

function OfficialProviderRatesCard({provider, rates, calendarValidUntil, refresh, syncing, result, disabled, onSync, onSourceSaved}) {
  const create = y.createElement;
  const [busy, setBusy] = y.useState(false);
  const [rateResult, setRateResult] = y.useState(null);
  const [sourceSheetOpen, setSourceSheetOpen] = y.useState(false);
  const sourceOpener = y.useRef ? y.useRef(null) : {current: null};
  async function sync() {
    setBusy(true);
    setRateResult(null);
    try {
      const syncResp = await op.post("/provider-quota-policies/" + encodeURIComponent(provider.id) + "/setup", {operation: "sync-official-rates"});
      setRateResult({
        key: syncResp?.synced ? "rates.synced" : "rates.syncFailed",
        detail: syncResp?.synced ? "" : (syncResp?.snapshot?.last_error || syncResp?.detail || "")
      });
      const pending = refresh?.();
      notifyQuotaChanged();
      await pending;
    } catch (err) {
      setRateResult({
        key: "rates.syncFailed",
        detail: err?.data?.error || err?.response?.data?.error || err?.message || ""
      });
    } finally {
      setBusy(false);
    }
  }
  const isBusy = Boolean(syncing || busy);
  const effectiveResult = result ?? rateResult;
  const handleSync = typeof onSync === "function" ? onSync : sync;
  const snapshot = rates.snapshot;
  const note = effectiveResult?.key || (snapshot?.last_error ? "rates.syncFailed" : "");
  const rawDetail = note === "rates.syncFailed" ? (effectiveResult?.detail || snapshot?.last_error || "") : "";
  const formattedDetail = rawDetail ? formatOfficialRateError(rawDetail) : "";
  const rules = Array.isArray(rates.rules) ? rates.rules : [];
  const units = [...new Set(rules.map(rule => formatRateUnit(rule, provider)).filter(Boolean))];
  const sharedUnit = units.length === 1 ? units[0] : "";
  const showPeakNote = rules.some(rule =>
    (rule.peak_input != null && rule.peak_input !== "") ||
    (rule.peak_cached_input != null && rule.peak_cached_input !== "") ||
    (rule.peak_output != null && rule.peak_output !== "") ||
    Boolean(rule.note));
  const sourceProfiles = officialRateSourceProfiles(provider, rates);
  // Keep PanelSection.action as the bare sync button in minimal legacy unit tests where neither onSourceSaved nor op.get/put exist.
  const canEditSources = Boolean(
    sourceProfiles.length > 0 &&
    (typeof onSourceSaved === "function" || (typeof op !== "undefined" && typeof op?.get === "function" && typeof op?.put === "function"))
  );
  const syncButton = create("button", {type: "button", className: "console-button", onClick: handleSync, disabled: disabled || isBusy || !rates.can_sync},
    consoleText(isBusy ? "rates.syncing" : "rates.sync"));
  const action = canEditSources
    ? create("div", {className: "console-rate-actions", style: quotaControls},
        create("button", {
          type: "button",
          className: "console-button",
          "data-rate-source-edit": true,
          disabled: Boolean(disabled),
          onClick: event => {
            sourceOpener.current = event?.currentTarget || null;
            setSourceSheetOpen(true);
          }
        }, consoleText("rates.editSource")),
        syncButton)
    : syncButton;
  return create(PanelSection, {title: consoleText("rates.title"), action},
    !rates.profile && create(PanelNote, null, consoleText("rates.syncConnection")),
    rates.profile && (rates.bootstrap || !snapshot?.version) && create(PanelNote, null, consoleText("rates.bootstrap")),
    (snapshot?.source || snapshot?.version || calendarValidUntil) && create("div", {className: "console-toolbar"},
      snapshot?.source && create("a", {href: snapshot.source, target: "_blank", rel: "noopener noreferrer"}, consoleText("rates.source")),
      snapshot?.version && create("span", {style: {overflowWrap: "anywhere"}}, snapshot.version),
      snapshot?.updated_at && create("span", null, consoleText("rates.publishedAt"), " ", quotaCardStamp(snapshot.updated_at)),
      calendarValidUntil && create("span", null, consoleText("rates.holidayCalendarUntil"), " ", quotaCardStamp(calendarValidUntil)),
      create(RateCheckStatus, {snapshot})),
    note && create(PanelNote, {error: note === "rates.syncFailed"}, consoleText(note), formattedDetail ? " " + formattedDetail : ""),
    rules.length > 0 && create(y.Fragment, null,
      sharedUnit && create("p", {className: "console-help console-rate-rules-unit"}, consoleText("rates.unitLabel") + " · " + sharedUnit),
      create("div", {className: "console-table-wrap console-rate-rules-wrap", "data-official-rate-rules": true},
        create("table", {className: "console-table console-rate-rules-table", "aria-label": consoleText("rates.rulesTitle")},
          create("thead", null, create("tr", null,
            create("th", {scope: "col"}, consoleText("rates.model")),
            create("th", {scope: "col"}, consoleText("rates.input")),
            create("th", {scope: "col"}, consoleText("rates.cachedInput")),
            create("th", {scope: "col"}, consoleText("rates.output")),
            showPeakNote && create("th", {scope: "col"}, consoleText("rates.peakNote")))),
          create("tbody", null, rules.map((rule, index) => {
            const rowUnit = !sharedUnit ? formatRateUnit(rule, provider) : "";
            return create("tr", {key: (rule.model || "rule") + "-" + index},
              create("td", {"data-label": consoleText("rates.model")},
                create("code", null, rule.model || "—"),
                rowUnit && create("small", null, rowUnit)),
              create("td", {"data-label": consoleText("rates.input")}, formatRateCell(rule.input, rule)),
              create("td", {"data-label": consoleText("rates.cachedInput")}, formatRateCell(rule.cached_input, rule)),
              create("td", {"data-label": consoleText("rates.output")}, formatRateCell(rule.output, rule)),
              showPeakNote && create("td", {"data-label": consoleText("rates.peakNote")}, formatRatePeakNote(rule)));
          }))))),
    rates.missing_rates?.length > 0 && create("details", {className: "console-diagnostics"},
      create("summary", null, consoleText("rates.unavailable"), " · ", consoleText("rates.pending")),
      create("ul", null, rates.missing_rates.map(model => create("li", {key: model}, model)))),
    rates.models?.length > 0 && create(GLMProviderModelReadiness, {models: rates.models}),
    canEditSources && create(OfficialRateSourceEditorSheet, {
      open: sourceSheetOpen,
      onClose: () => setSourceSheetOpen(false),
      fallbackFocus: sourceOpener,
      profiles: sourceProfiles,
      title: consoleText("rates.sourceSheetTitle") + (provider?.name ? " · " + provider.name : ""),
      onSaved: () => (onSourceSaved || refresh)?.()
    }));
}

function ManagedPolicyEditor({provider, state, refresh, disabled, inSheet = false, onClose}) {
  const create = y.createElement;
  const kind = quotaProviderKind(provider);
  const manualBudget = kind === "codex";
  const sources = usePanelRead("/provider-quota-policies/" + provider.id + "/connections", !disabled);
  const [connectionID, setConnectionID] = y.useState("");
  const [preview, setPreview] = y.useState({status: "idle", data: null});
  const existing = connectionID && sources.data?.selected_connection_id === connectionID;
  const capacity = preview.capacity || {};
  const stored = Object.fromEntries(provider.fields.map(([field]) => {
    const saved = existing ? state.policy?.[field] : null;
    if (kind === "deepseek") return [field, quotaNano(saved) > 0n ? saved : capacity["balance-cny"] ?? ""];
    return [field, saved ?? capacity[field] ?? ""];
  }));
  stored.customLimit = Boolean(existing && !manualBudget && provider.fields.some(([field]) => {
    const saved = quotaNano(state.policy?.[field]);
    return saved > 0n && (kind === "deepseek" || saved !== quotaNano(capacity[field]));
  }));
  const draft = useQuotaDraft(state.revision, stored);
  const limits = draft.values;
  const customLimit = limits.customLimit;
  const [errors, setErrors] = y.useState({});
  const [notice, setNotice] = y.useState(null);
  const [saving, setSaving] = y.useState(false);
  const sequence = y.useRef(0), selected = y.useRef(""), autoPreviewed = y.useRef("");
  const unavailable = y.useRef(false);
  const scope = y.useRef(provider.id);
  if (scope.current !== provider.id) {scope.current = provider.id; sequence.current++; selected.current = ""; autoPreviewed.current = "";}
  unavailable.current = disabled || saving;
  useConsoleReadNotice(sources.error, "quota.readFailed");
  const connections = sources.data?.connections || [];
  const connection = connections.find(item => item.id === connectionID);
  const selectable = connections.filter(item => !item.disabled);
  const boundConnectionID = provider.connectionId || sources.data?.selected_connection_id || "";
  function choose(id) {
    sequence.current++; selected.current = id; draft.reload();
    setConnectionID(id); setPreview({status: "idle", data: null}); setNotice(null); setErrors({});
  }
  y.useEffect(() => {
    if (!sources.data) return;
    if (connections.some(item => item.id === selected.current && !item.disabled)) return;
    choose(provider.connectionId || sources.data.selected_connection_id || selectable[0]?.id || "");
  }, [sources.data]);
  y.useEffect(() => () => {sequence.current++;}, []);
  y.useEffect(() => {
    if (!manualBudget || !connectionID || disabled || connection?.disabled) return;
    if (!codexQuotaSnapshot(state, sources.data?.selected_connection_id, connectionID)) void readPackage(true);
    return () => {sequence.current++;};
  }, [manualBudget, connectionID, provider.id, disabled, connection?.disabled]);
  y.useEffect(() => {
    if (!inSheet || manualBudget || !connectionID || disabled || !connection || connection.disabled || preview.status !== "idle") return;
    const autoKey = provider.id + ":" + connectionID;
    if (autoPreviewed.current === autoKey) return;
    autoPreviewed.current = autoKey;
    void readPackage(true);
  }, [inSheet, manualBudget, connectionID, provider.id, disabled, Boolean(connection), connection?.disabled, preview.status]);
  async function readPackage(automatic = false) {
    automatic = automatic === true;
    if (!connection || connection.disabled || unavailable.current) return;
    const request = ++sequence.current, id = connection.id, providerID = provider.id;
    setPreview(old => ({...old, status: "loading", data: automatic && old.data?.connection_id === id ? old.data : null}));
    if (!automatic) {setNotice(null); setErrors({});}
    try {
      const data = await op.post("/provider-quota-policies/" + provider.id + "/preview", {connection_id: id});
      if (request !== sequence.current || selected.current !== id || scope.current !== providerID) return;
      if (data.connection_id !== id) throw new Error("connection mismatch");
      setPreview(old => ({status: data.verified ? "ready" : "unavailable", data,
        capacity: data.verified ? data.capacity : old.capacity}));
      if (!data.verified && !automatic) consoleNotify("quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection", {}, "warning");
      // The preview describes upstream capacity. Only the policy read can supply a reviewable revision.
      if (!automatic || data.revision != null && data.revision !== state.revision) await refresh();
    } catch (error) {
      if (request !== sequence.current || selected.current !== id || scope.current !== providerID) return;
      if (!automatic) consoleNotify("quota.readFailed", {}, "error");
      setPreview(old => ({...old, status: "error", data: null}));
      if (!automatic || !manualBudget) setNotice({error: true, key: manualBudget ? "quota.could_not_refresh_upstream_status_you_can_still_save_the_weekly_budget" : "quota.could_not_read_the_package_check_the_upstream_connection_and_retry", detail: error?.data?.error || error?.response?.data?.error || error?.message});
    }
  }
  const matches = preview.status === "ready" && preview.data?.connection_id === connectionID;
  const snapshot = manualBudget && codexQuotaSnapshot(state, sources.data?.selected_connection_id, connectionID);
  const observation = preview.data?.connection_id === connectionID ? preview.data : null;
  const newerPreview = observation && (observation.verified || observation.weekly_used_percent != null) &&
    Date.parse(observation.observed_at) >= Date.parse(snapshot?.observed_at);
  const quotaData = snapshot && !newerPreview ? snapshot : observation;
  const weeklyPercent = manualBudget && quotaData?.weekly_used_percent != null && quotaData.weekly_used_percent !== ""
    ? Number(quotaData.weekly_used_percent) : NaN;
  const hasWeeklyPercent = Number.isFinite(weeklyPercent) && weeklyPercent >= 0 && weeklyPercent <= 100;
  const otherUsedPercent = manualBudget && quotaData?.used_percent != null && quotaData.used_percent !== ""
    ? Number(quotaData.used_percent) : NaN;
  const otherWindowPercent = Number.isFinite(otherUsedPercent) && Number.isFinite(weeklyPercent) &&
    otherUsedPercent > weeklyPercent && otherUsedPercent <= 100 ? otherUsedPercent : null;
  const observed = Date.parse(preview.data?.observed_at || "");
  const fresh = Number.isFinite(observed) && Date.now() - observed <= 60000;
  const ready = Boolean(connection) && !connection.disabled && !draft.stale && (manualBudget || matches && fresh);
  async function submit(event) {
    event.preventDefault();
    if (!ready || disabled || saving) return;
    const nextErrors = {};
    if (manualBudget || customLimit) for (const [field] of provider.fields) {
      const amount = limits[field] === "" ? null : quotaNano(limits[field]);
      if (amount == null || amount <= 0n) nextErrors[field] = "quota.enter_a_positive_amount_with_up_to_9_decimal_places";
    }
    setErrors(nextErrors);
    if (Object.keys(nextErrors).length) {consoleNotify("quota.invalidSetup", {}, "error"); return;}
    const request = ++sequence.current, id = connectionID, providerID = provider.id;
    const current = () => request === sequence.current && selected.current === id && scope.current === providerID;
    setSaving(true); setNotice(null);
    try {
      const submittedLimits = Object.fromEntries(provider.fields.map(([field]) => [field, limits[field] ?? ""]));
      const body = {expected_revision: draft.revision, connection_id: connectionID,
        ...((manualBudget || customLimit) && {limits: submittedLimits})};
      const result = await op.post("/provider-quota-policies/" + provider.id + "/setup", body);
      if (!current()) return;
      draft.reload();
      quotaSaveFeedback(result);
      setNotice({key: manualBudget ? result.active ? "quota.weekly_budget_saved_and_quota_enforcement_is_active" : "quota.weekly_budget_saved_requests_remain_paused_while_upstream_status_is_unavailable" : result.active ? "quota.package_settings_saved_and_quota_enforcement_is_active" : "quota.package_settings_saved_requests_still_depend_on_upstream_status_and_user_allocation"});
      const pending = refresh();
      notifyQuotaChanged();
      await pending;
      if (inSheet && onClose) onClose();
    } catch (error) {
      if (!current()) return;
      const detail = error?.data?.error || error?.response?.data?.error || error?.message;
      const [key,tone] = quotaSaveError(error);
      consoleNotify(key, {}, tone);
      setNotice({error: true, key, detail});
      await refresh();
    } finally {if (current()) setSaving(false);}
  }
  const modeChip = manualBudget ? consoleText("quota.local_allocation") : kind === "deepseek" ? consoleText("quota.account_balance") : consoleText("quota.shared_plan");
  const packageVerified = Boolean(quotaData?.verified || hasWeeklyPercent);
  const supportsCustomCeiling = ["glm-coding-plan", "deepseek"].includes(kind);
  const hasConfiguredLocalLimit = supportsCustomCeiling && existing &&
    provider.fields.some(([field]) => state.policy?.[field] != null && state.policy[field] !== "" && (quotaNano(state.policy[field]) ?? 0n) > 0n);
  const showCustomToggle = supportsCustomCeiling && (packageVerified || customLimit || hasConfiguredLocalLimit);
  const formBody = create("form", {onSubmit: submit, className: "console-editor-form"},
    create("section", {className: "console-editor-section", "data-editor-section": "connection"},
      create("div", {className: "console-editor-section-head"},
        create("h3", null, consoleText("quota.editorSectionConnection")),
        create("span", {className: "console-chip"}, modeChip)),
      create("div", {className: "console-editor-connection-row"},
        create("label", {className: "console-field"}, consoleText("quota.upstream_connection"),
          create("select", {className: "input", value: connectionID, disabled: Boolean(boundConnectionID) || disabled || saving || sources.pending && !sources.data,
            onChange: event => {if (!boundConnectionID || event.target.value === boundConnectionID) choose(event.target.value);}},
            create("option", {value: ""}, selectable.length ? consoleText("quota.select_a_configured_connection") : consoleText("quota.no_connections_available")),
            connections.map(item => create("option", {key: item.id, value: item.id, disabled: item.disabled}, item.label + (item.disabled ? consoleText("quota.copy_16") : ""))))),
        create("button", {type: "button", className: "console-button", disabled: !connection || connection.disabled || disabled || saving || preview.status === "loading", onClick: readPackage},
          preview.status === "loading" ? consoleText("quota.reading") : manualBudget ? consoleText("quota.refresh_upstream_status") : consoleText("quota.read_package"))),
      boundConnectionID && create("p", {className: "console-help"}, consoleText("providers.boundConnection"), " ", connection?.label || boundConnectionID, " · ",
        create(Yi, {to: manualBudget ? "/auth-files?setup=codex" : "/ai-providers"}, consoleText("providers.manage"))),
      sources.pending && !sources.data && create(PanelNote, null, consoleText("quota.loading_configured_upstream_connections")),
      sources.error && create(PanelNote, {error: true}, consoleText("quota.could_not_load_connections_refresh_and_retry")),
      sources.data && !selectable.length && create("div", {className: "console-empty"}, consoleText("quota.no_enabled_upstream_connections"), create(Yi, {to: "/ai-providers"}, consoleText("quota.configure_a_provider"))),
      preview.status === "idle" && connection && !packageVerified && create("p", {className: "console-help"},
        manualBudget ? consoleText("quota.you_can_save_the_budget_before_refreshing_account_status_and_weekly_reset_time") : consoleText("quota.read_the_package_to_see_its_actual_capacity_and_reset_time")),
      preview.status === "unavailable" && create("div", {className: "console-status", "data-tone": "warning", role: "status"},
        manualBudget ? consoleText("quota.weekly_budget_can_be_saved_requests_remain_paused_until_upstream_status_is_verified") : consoleText("quota.quota_enforcement_requires_a_verified_package_for_this_connection"),
        preview.data?.reason && create("p", null, quotaMessage(preview.data.reason))),
      manualBudget && !quotaData && create(PanelNote, {error: preview.status === "error"}, consoleText(preview.status === "error" ? "quota.codexQuotaUnavailable" : "quota.codexQuotaLoading")),
      packageVerified && create(y.Fragment, null,
        create("div", {"aria-label": consoleText("quota.upstream_package_details")}, create(QuotaCards, {cards: quotaUpstreamCards(provider, quotaData)})),
        quotaData.codex_no_weekly_window && create(PanelNote, null, consoleText("quota.codexLocalWeek")),
        otherWindowPercent !== null && create("p", {className: "console-help"}, consoleText("quota.codexOtherWindow") + ": " + consoleText("quota.codexUsedPct", {percent: quotaAmount.format(otherWindowPercent)})),
        quotaData.allowed === false && otherWindowPercent === null && create(PanelNote, {error: true}, consoleText("quota.upstream_is_unavailable_or_exhausted_local_changes_cannot_restore_upstream_capacity")),
        quotaData.allowed === false && otherWindowPercent !== null && create(PanelNote, {error: true},
          consoleText("quota.codexOtherWindowBlocked", {percent: quotaAmount.format(otherWindowPercent)})),
        kind === "glm-coding-plan" && !inSheet && create("div", {className: "console-models", "data-inherited-models": true},
          create("p", {className: "console-help"}, consoleText("rates.inherited")),
          create(Yi, {to: "/ai-providers"}, consoleText("rates.manageModels")),
          create("p", null, (connection?.models || []).join(" · "))),
        !manualBudget && matches && !fresh && create(PanelNote, {error: true}, consoleText("quota.package_information_expired_read_it_again_before_saving")))),
    draft.stale && !saving && create(QuotaDraftConflict, {draft, busy: saving, clearError: () => {setNotice(null); setErrors({});},
      latest: provider.fields.map(([field,,label]) => {
        const saved = state.policy?.[field];
        const value = kind === "deepseek" && !(quotaNano(saved) > 0n) ? consoleText("quota.noSharedCeiling") :
          saved == null ? consoleText("quota.not_provided") : quotaPretty(saved) + " " + provider.unit;
        return label + " " + value;
      }).join(" · ")}),
    create("section", {className: "console-editor-section", "data-editor-section": "limits"},
      create("div", {className: "console-editor-section-head"},
        create("h3", null, consoleText("quota.editorSectionLimits"))),
      manualBudget ? create(y.Fragment, null,
        create("div", {className: "console-form-grid"},
          create("label", {className: "console-field"}, consoleText("quota.local_weekly_budget_credits"),
            create("input", {className: "input", name: "weekly-credits", required: true, value: limits["weekly-credits"] || "", inputMode: "decimal", disabled: saving || disabled,
              "aria-invalid": Boolean(errors["weekly-credits"]), "aria-describedby": errors["weekly-credits"] ? "quota-error-weekly-credits" : "codex-weekly-budget-help",
              onChange: event => draft.change("weekly-credits", event.target.value)}),
            errors["weekly-credits"] && create("span", {id: "quota-error-weekly-credits", className: "console-inline-error"}, consoleText(errors["weekly-credits"])))),
        create("div", {className: "console-editor-hints"},
          create("p", {id: "codex-weekly-budget-help", className: "console-help"}, consoleText("quota.set_your_own_weekly_budget_in_credits_the_subscription_price_and_usage_percentage_do_not_determine_this_amount")),
          create("p", {className: "console-help"}, consoleText("quota.codexStarterCredits")),
          create("a", {href: "https://help.openai.com/en/articles/20001625-understanding-chatgpt-and-codex-usage-limits", target: "_blank", rel: "noopener noreferrer", className: "console-help"}, consoleText("quota.codexOfficialLimitsSource"))))
        : showCustomToggle ? create(y.Fragment, null,
          create("label", {className: "console-editor-toggle"},
            create("input", {type: "checkbox", checked: customLimit, disabled: saving || !packageVerified,
              onChange: event => {draft.change("customLimit", event.target.checked); setErrors({});}}),
            consoleText("quota.set_a_custom_local_ceiling")),
          customLimit
            ? create("div", {className: "console-form-grid"}, provider.fields.map(([field, , label]) =>
                create("label", {key: field, className: "console-field"}, consoleText("quota.local") + label,
                  create("input", {className: "input", value: limits[field] || "", inputMode: "decimal", disabled: saving,
                    "aria-invalid": Boolean(errors[field]), "aria-describedby": errors[field] ? "quota-error-" + field : undefined,
                    onChange: event => draft.change(field, event.target.value, {customLimit: true})}),
                  errors[field] && create("span", {id: "quota-error-" + field, className: "console-inline-error"}, consoleText(errors[field])))))
            : create("div", {className: "console-editor-hints"},
                create("p", {className: "console-help"}, consoleText(packageVerified ? "quota.followUpstreamDefault" : "quota.verifyPackageForLimits"))))
        : create("div", {className: "console-editor-hints"},
            create("p", {className: "console-help"}, consoleText("quota.verifyPackageForLimits")))),
    create("div", {className: inSheet ? "console-editor-actions" : "console-toolbar"},
      inSheet && onClose && create("button", {type: "button", className: "console-button", disabled: saving, onClick: onClose}, consoleText("providers.cancel")),
      create("button", {type: "submit", className: "console-primary", disabled: !ready || disabled || saving}, saving ? consoleText("quota.saving") : manualBudget ? consoleText("quota.save_weekly_budget") : consoleText("quota.save_package_settings")),
      !inSheet && create("span", {className: "console-help"}, consoleText("quota.after_saving_set_individual_limits_in_user_allocation"))),
    notice && create(PanelNote, {error: notice.error}, (notice.key ? consoleText(notice.key) : notice.text || "") + (notice.error && notice.detail ? " · " + notice.detail : "")),
    (notice?.detail || preview.data?.reason) && create("details", {className: "console-diagnostics"}, create("summary", null, consoleText("quota.view_read_details")), create("p", null, notice?.detail || preview.data.reason)));
  return inSheet ? formBody : create(PanelSection, {title: manualBudget ? consoleText("quota.codex_local_weekly_budget") : consoleText("quota.connect_package"),
    action: create("span", {className: "console-chip"}, modeChip)}, formBody);
}

function ManagedClientPolicyEditor({provider, client, state, refresh, disabled, inSheet = false, onClose}) {
  const create = y.createElement;
  const [notice, setNotice] = y.useState("");
  const [busy, setBusy] = y.useState(false);
  const stored = Object.fromEntries(provider.fields.map(([field]) => [field, String(client.policy?.[field] ?? "0")]));
  const draft = useQuotaDraft(state.revision, stored);
  const limits = Object.fromEntries(provider.fields.map(([field]) => {
    const rawBudget = state.policy?.[field];
    const budget = quotaProviderKind(provider) === "deepseek"
      ? (rawBudget != null && rawBudget !== "" && (quotaNano(rawBudget) ?? 0n) > 0n ? quotaNano(rawBudget) : null)
      : quotaNano(rawBudget);
    const other = state.clients.reduce((sum, row) => row.id === client.id ? sum : sum + (quotaNano(row.policy?.[field]) ?? 0n), 0n);
    return [field, budget === null ? null : budget > other ? budget - other : 0n];
  }));
  async function submit(event) {
    event.preventDefault();
    if (disabled || busy || draft.stale) return;
    const submitted = event.currentTarget;
    const policy = {};
    for (const [field] of provider.fields) {
      const value = String(draft.values[field] || "0");
      if (quotaNano(value) == null) {setNotice(consoleText("quota.enter_a_nonnegative_amount_with_up_to_9_decimal_places")); return;}
      policy[field] = value;
    }
    setBusy(true);
    try {
      const result = await op.patch("/provider-quota-policies/" + encodeURIComponent(provider.id), {expected_revision: draft.revision, clients: [{id: client.id, policy}]});
      quotaSaveFeedback(result);
      setNotice("");
      const pending = refresh();
      notifyQuotaChanged();
      await pending;
      // Browser Back may already have closed the editor while the save was in flight.
      if (inSheet && submitted?.isConnected !== false) onClose?.();
    } catch (error) {
      const [key] = quotaSaveError(error);
      setNotice(error?.data?.error || error?.response?.data?.error || consoleText(key));
      await refresh();
    }
    finally {setBusy(false);}
  }
  const allocation = quotaAllocationStatus(provider, draft.values);
  const usageSummary = create("div", {className: "console-quota-sheet-meta"},
    create("span", {className: "console-help"}, [client.id, client.tenant_name || client.tenant_id || consoleText("quota.default_tenant")].filter(Boolean).join(" · ")),
    provider.fields.map(([field, , label]) => {
      const usedVal = client.usage?.[field]?.used;
      const pendingVal = client.usage?.[field]?.pending;
      return create("span", {key: field, className: "console-chip"},
        label + " · " + consoleText("quota.usedShort") + " " + (usedVal != null ? quotaPretty(usedVal) + " " + provider.unit : consoleText("quota.pending_confirmation")) +
        (pendingVal != null && (quotaNano(pendingVal) ?? 0n) > 0n ? " · " + consoleText("quota.pendingShort") + " " + quotaPretty(pendingVal) + " " + provider.unit : ""));
    }));
  const form = create("form", {onSubmit: submit, className: inSheet ? "console-editor-form" : undefined, style: inSheet ? undefined : {...quotaControls, alignItems: "end"}},
    inSheet && usageSummary,
    quotaHasGLMWindows(provider) && quotaAllocationBadge(allocation),
    allocation === "incomplete" && quotaGLMWarning(),
    create(QuotaAccessNotice, {client, provider}),
    provider.fields.map(([field, , label]) => create("label", {key: field, className: "console-field"}, label,
      create("input", {className: "input", name: field, value: draft.values[field], inputMode: "decimal", disabled: disabled || busy,
        onChange: event => {draft.change(field, event.target.value); setNotice("");},
        style: inSheet ? undefined : {display: "block", width: "11em"}}),
      limits[field] !== null && create("small", {className: "console-help"}, consoleText("quota.maxForUser", {amount: quotaPretty(quotaDecimal(limits[field])), unit: provider.unit})))),
    draft.stale && !busy && create(QuotaDraftConflict, {draft, busy, clearError: () => setNotice(""), latest: provider.fields.map(([field,,label]) =>
      label + " " + quotaPretty(stored[field]) + " " + provider.unit).join(" · ")}),
    notice && !draft.stale && create(PanelNote, {error:true}, notice),
    create("div", {className: inSheet ? "console-editor-actions" : undefined},
      inSheet && onClose && create("button", {className: "console-button", type: "button", disabled: busy, onClick: onClose}, consoleText("providers.cancel")),
      create("button", {className: "console-primary", type: "submit", disabled: disabled || busy || draft.stale}, busy ? consoleText("quota.copy_137") : consoleText("quota.save_user_quota"))),
    inSheet && create("div", {className: "console-quota-navigation"},
      create(Yi, {to: "/usage-history?" + new URLSearchParams({provider: quotaPolicyKey(provider), client: client.id})}, consoleText("quota.view_this_user_s_request_history"))));
  return inSheet ? form : create(PanelSection, {title: consoleText("quota.edit_user_allocation")}, form);
}
