const arkModel = "doubao-seedream-5.0-flash";
const arkBaseURL = "https://ark.cn-beijing.volces.com/api/plan/v3";
const arkModelSuggestions = "ark-upstream-model-suggestions";
const arkConnectionsTab = "connections";
const arkVolcengineIAMURL = "https://console.volcengine.com/iam/keymanage";

function arkText(en, zh) {
  const language = consoleLocale();
  return language.startsWith("zh") ? zh : en;
}

const compatibilityOperations = [
  ["chat", "Chat", "聊天"],
  ["image-generation", "Image generation", "图片生成"],
  ["image-edit", "Image editing", "图片编辑"],
];

function modelOperations(model) {
  if (model?.operations?.length) return model.operations;
  return model?.image === true ? ["image-generation", "image-edit"] : ["chat"];
}

function CompatibilityOperationLabel({model}) {
  useConsoleLocale();
  return y.createElement("small", {className: "console-help"}, compatibilityOperations
    .filter(([id]) => modelOperations(model).includes(id)).map(([,en,zh]) => arkText(en, zh)).join(" · "));
}

function CompatibilityOperationSelect({model, disabled, onChange}) {
  useConsoleLocale();
  const create = y.createElement;
  const selected = modelOperations(model);
  return create("fieldset", {className: "console-form"},
    create("legend", null, arkText("Model operations", "模型操作")),
    compatibilityOperations.map(([id, en, zh]) => create("label", {key: id},
      create("input", {type: "checkbox", checked: selected.includes(id),
        disabled: disabled || (selected.length === 1 && selected[0] === id),
        onChange: event => onChange(event.target.checked ? [...selected, id] : selected.filter(item => item !== id))}),
      " ", arkText(en, zh))));
}

function arkFamilyName() {
  return arkText("Volcengine Ark", "火山方舟 Ark");
}

function providerFamilyName(id, translate) {
  return id === arkProtocol ? arkFamilyName() : translate("providersPage.providerNames." + id);
}

function upstreamProviderLogo(id) {
  return id === arkProtocol ? {src: arkProviderIcon} : yS[id];
}

function arkSheetTitle({mode, modelIndex}) {
  if (modelIndex === -1) return arkText("Add Ark model", "添加 Ark 模型");
  if (modelIndex !== undefined) return mode === "detail" ? arkText("Test Ark model", "测试 Ark 模型") :
    arkText("Edit Ark model", "编辑 Ark 模型");
  return mode === "create" ? arkText("Add Ark connection", "添加 Ark 连接") : arkText("Edit Ark connection", "编辑 Ark 连接");
}

function arkWorkbenchFocus({resource, modelIndex}) {
  if (modelIndex === -1 && resource) {
    const rowAdd = document.querySelector(`[data-ark-connection-id="${CSS.escape(resource.id)}"] [data-ark-add-model]:enabled`);
    if (rowAdd) return rowAdd;
  }
  return document.querySelector("[data-ark-toolbar] button[aria-pressed=true]");
}

function upstreamWorkbenchGroups(groups) {
  return groups.flatMap(group => {
    if (group.id !== "openaiCompatibility") return [group];
    const ark = group.resources.filter(resource => isArkProtocol(resource.raw.protocol))
      .map(resource => ({...resource, id: resource.raw.providerID || resource.id}));
    return [
      {...group, resources: group.resources.filter(resource => !isArkProtocol(resource.raw.protocol))},
      {id: arkProtocol, resources: ark},
    ];
  });
}

function modelPublicName(prefix, model) {
  return [prefix?.trim(), model?.alias?.trim() || model?.name?.trim()].filter(Boolean).join("-");
}

function arkQuotaLink(id) {
  return quotaProviderURL(id);
}

const arkChatOperation = {
  id: "chat", family: "chat", label: () => arkText("Text chat", "文本对话"),
  familyLabel: () => arkText("Text", "文本"), model: "doubao-seed-2.1-pro",
  models: ["doubao-seed-2.1-pro", "doubao-seed-evolving", "doubao-seed-2.1-lite", "doubao-seed-2.0-mini",
    "deepseek-v4.1-flash", "deepseek-v4.1-flash-economy", "deepseek-v4-flash", "deepseek-v4-pro",
    "glm-5.3", "glm-5.3-flash", "glm-5.4", "kimi-k3.1-pro", "kimi-k2.8-preview", "kimi-k3"],
  Probe: ArkChatProbe,
};

// Every descriptor lists the official upstream IDs of its operation so the form can suggest them.
const arkOperations = [arkChatOperation, {
  id: "image-generation", family: "image", label: () => arkText("Image generation", "图片生成"),
  familyLabel: () => arkText("Image", "图片"), model: arkModel,
  models: [arkModel, "doubao-seedream-5.0-pro", "doubao-seedream-5.5"],
  Probe: ArkImageProbe,
}, ...arkEmbeddingOperations, arkVideoOperation, ...arkAudioOperations];

const arkFamilies = [...new Map(arkOperations.map(operation => [operation.family, operation.familyLabel]))];
const arkProtocolFor = operation => operation?.protocol || arkProtocol;

function ArkCategoryPicker({family, onChange, disabled, emptyLabel, connectionsLabel, toolbar = false}) {
  const create = y.createElement;
  const categories = [
    ...(emptyLabel ? [["", emptyLabel]] : []),
    ...arkFamilies,
    ...(connectionsLabel ? [[arkConnectionsTab, connectionsLabel]] : []),
  ];
  const label = arkText("Model category", "模型类别");
  return create(toolbar ? "div" : "fieldset",
    {className: "ark-category-picker", role: toolbar ? "group" : undefined, "aria-label": toolbar ? label : undefined},
    !toolbar && create("legend", null, label),
    categories.map(([id, name]) => create("button", {key: id, type: "button", className: "ark-category-btn",
      "data-ark-category": id, "aria-pressed": family === id, disabled, onClick: () => onChange(id)}, name())));
}

function arkBillingLabel(protocol) {
  return protocol === arkPAYG ? arkText("Pay as you go (CNY)", "按量（CNY）") : arkText("Plan (AFP)", "套餐（AFP）");
}

// arkProbeKeySlots lists the saved inference keys a probe may use, labelled by slot and masked suffix.
function arkProbeKeySlots(entries) {
  if (!Array.isArray(entries)) return [];
  return entries.flatMap((entry, index) => {
    const key = String(entry?.["api-key"] ?? "").trim();
    if (!key || (entry.weight != null && entry.weight <= 0)) return [];
    return [{index, label: "API Key #" + (index + 1) + (key.length > 4 ? " · ****" + key.slice(-4) : "")}];
  });
}

function saveArkWorkbench(value, expectedModels, resource) {
  if (!resource) return op.post("/openai-compatibility", value);
  return op.patch("/openai-compatibility", {provider_id: resource.raw.providerID, expected_models: expectedModels, value});
}

function ArkResourceToolbar({family, onFamilyChange, disabled, onAdd}) {
  useConsoleLocale();
  const create = y.createElement;
  const isConnections = family === arkConnectionsTab;
  return create("div", {className: "ark-resource-toolbar", "data-ark-toolbar": true},
    create(ArkCategoryPicker, {family, onChange: onFamilyChange, toolbar: true,
      emptyLabel: () => arkText("All models", "全部模型"),
      connectionsLabel: () => arkText("Connections", "连接配置")}),
    create("button", {type: "button", className: jw.emptyActionButton + " ark-toolbar-action", disabled,
      onClick: event => onAdd(event.currentTarget)},
      create(ks, {size: 14}), isConnections ? arkText("Add connection", "添加连接") : arkText("Add model", "添加模型")));
}

function ArkConnectionCard({resource, disabled, onEdit, onDelete, onToggle}) {
  const create = y.createElement;
  const {raw: entry} = resource;
  const modelCount = (entry.arkModels || []).length;
  const action = (label, Icon, run, extraClass = "") => create("button", {type: "button",
    className: [Sw.iconBtn, extraClass].filter(Boolean).join(" "),
    disabled, "aria-label": label, title: label, onClick: run}, create(Icon, {size: 16}));
  return create(dw, {"data-ark-connection-id": resource.id, "data-ark-connection-card": true},
    create(pw, null,
      create("div", {className: Sw.primaryCell},
        create("span", {className: Sw.primaryName}, entry.name),
        create("span", {className: Sw.primarySub},
          entry.arkPrimaryKeySaved ? arkText("API key saved", "已配置 API Key") : arkText("API key missing", "未配置 API Key")))),
    create(pw, null,
      create("span", {className: Sw.baseUrl, title: entry.baseUrl}, entry.baseUrl)),
    create(pw, null,
      create("div", {className: Sw.metricsCell},
        create("span", {className: Sw.flagTag}, arkBillingLabel(entry.protocol)),
        create("span", {className: Sw.metric},
          create("span", {className: Sw.metricLabel}, arkText("Models", "模型")),
          create("span", {className: Sw.metricValue}, modelCount)),
        entry.protocol === arkProtocol && create("span", {className: Sw.chip},
          entry.arkManagementKeySaved ? arkText("IAM AK/SK saved", "已配置 IAM") : arkText("Local allocations", "仅本地限额")),
        entry.providerID && create(Yi, {className: "ark-quota-link", to: arkQuotaLink(entry.providerID)},
          arkText("Manage allocations", "管理额度分配")))),
    create(pw, null,
      create("div", {className: Sw.statusCell},
        create("span", {role: "status", className: Sw.statusBadge + " " + (entry.disabled ? Sw.statusDisabled : Sw.statusActive)},
          create(entry.disabled ? js : Ms, {size: 14}),
          entry.disabled ? arkText("Disabled", "已停用") : arkText("Active", "已启用")))),
    create(pw, {alignRight: true, className: Sw.actionsCell},
      create("div", {className: Sw.actions},
        create("span", {className: Sw.toggleWrap},
          create(hw, {checked: !entry.disabled, disabled, onChange: checked => onToggle(resource, !checked),
            ariaLabel: entry.disabled ? arkText("Enable connection", "启用连接") : arkText("Disable connection", "停用连接")})),
        action(arkText("Edit connection", "编辑连接"), As, () => onEdit(resource)),
        action(arkText("Delete connection", "删除连接"), Es, () => onDelete(resource), Sw.iconBtnDanger))));
}

function ArkResourceList({resources, family, filter, disabled, onEdit, onModel, onDelete, onToggle, onAdd, onRefresh}) {
  useConsoleLocale();
  const create = y.createElement;
  const [rowError, setRowError] = y.useState("");
  const term = filter.trim().toLowerCase();
  // Connection settings (API Key, Base URL, IAM AK/SK, quota link) live in the dedicated Connections tab.
  if (family === arkConnectionsTab) {
    const connections = resources.filter(resource => {
      const {raw: entry} = resource;
      return !term || [entry.name, entry.baseUrl, arkBillingLabel(entry.protocol)].some(value => value?.toLowerCase().includes(term));
    });
    if (!connections.length) {
      return create("div", {className: jw.empty, "data-ark-resources": true},
        term ? arkText("No matching connections.", "没有匹配的连接。") :
          arkText("No Volcengine Ark connections yet. Click Add connection to save an API key.",
            "尚未配置火山方舟连接，点击右上角「添加连接」保存推理 API Key。"));
    }
    const cols = ["20%", "28%", "28%", "12%", "176px"].map((width, index) => create("col", {key: index, style: {width}}));
    return create("div", {"data-ark-resources": true},
      create(cw, {className: "ark-resource-table", cols},
        create(lw, null, create(dw, null,
          create(fw, null, arkText("Connection", "名称")),
          create(fw, null, arkText("Base URL", "服务地址")),
          create(fw, null, arkText("Configuration", "配置")),
          create(fw, null, arkText("Status", "状态")),
          create(fw, {alignRight: true, className: Sw.actionsHead}, arkText("Actions", "操作")))),
        create(uw, null, connections.map(resource =>
          create(ArkConnectionCard, {key: resource.id, resource, disabled, onEdit, onDelete, onToggle})))));
  }
  const rows = resources.map(resource => {
    const {raw: entry} = resource;
    const matchesConnection = [entry.name, entry.baseUrl].some(value => value?.toLowerCase().includes(term));
    const models = (entry.arkModels || []).flatMap((model, index) => {
      const operations = arkOperationsFor(entry.protocol).filter(operation => modelOperations(model).includes(operation.id));
      const alias = modelPublicName(entry.prefix, model);
      if ((!matchesConnection && ![model.name, alias].some(value => value.toLowerCase().includes(term))) ||
          !operations.some(operation => !family || operation.family === family)) return [];
      return [{model, index, alias, operations}];
    });
    return {resource, models};
  }).filter(row => row.models.length > 0);
  if (!rows.length) {
    const hasCompatible = resources.some(resource => !resource.raw.disabled &&
      (!family || arkOperationsFor(resource.raw.protocol).some(operation => operation.family === family)));
    return create("div", {className: jw.empty, "data-ark-resources": true},
      term ? arkText("No matching models.", "没有匹配的模型。") :
        hasCompatible ?
          arkText("No models in this category yet. Click Add model to use your configured connection.",
            "尚未配置此类模型，点击右上角「添加模型」即可默认使用已配置的连接添加。") :
          arkText("No compatible connection yet. Configure one under Connections or click Add model.",
            "尚未配置可用连接，请先在「连接配置」中添加连接，或点击右上角「添加模型」一并配置。"));
  }
  const showConnection = resources.length > 1;
  const cols = ["24%", "16%", "28%", "14%", "176px"].map((width, index) => create("col", {key: index, style: {width}}));
  return create("div", {"data-ark-resources": true},
    rowError && create(PanelNote, {error: true}, rowError),
    create(cw, {className: "ark-resource-table", cols},
      create(lw, null, create(dw, null,
        create(fw, null, arkText("Model", "模型")),
        create(fw, null, arkText("Type", "类型")),
        create(fw, null, arkText("Rate", "费率")),
        create(fw, null, arkText("Status", "状态")),
        create(fw, {alignRight: true, className: Sw.actionsHead}, arkText("Actions", "操作")))),
      create(uw, null, rows.map(({resource, models}) =>
        create(ArkConnectionResources, {key: resource.id, resource, models, showConnection, disabled, onModel, onRefresh, onError: setRowError})))));
}

function ArkConnectionResources({resource, models, showConnection = false, disabled, onModel, onRefresh, onError}) {
  const create = y.createElement;
  const {raw: entry} = resource;
  const {data} = usePanelRead("/ark-upstreams/" + encodeURIComponent(resource.id), !!entry.providerID && !entry.disabled);
  const [savingModel, setSavingModel] = y.useState(false);
  const changeModelState = async index => {
    if (disabled || savingModel) return;
    const expected = entry.arkModels;
    const next = expected.map((model, i) => i === index ? {...model, disabled: !model.disabled} : model);
    setSavingModel(true);
    onError?.("");
    let failed = "";
    try {
      await saveArkWorkbench({models: next}, expected, resource);
    } catch (err) {
      failed = err.message || arkText("Could not update the model", "更新模型失败");
      onError?.(failed);
    }
    try {
      await onRefresh();
    } catch (err) {
      if (!failed) onError?.(err.message || arkText("Could not refresh models", "刷新模型失败"));
    } finally {
      setSavingModel(false);
    }
  };
  return create(y.Fragment, null, models.map(({model, index, alias, operations}) => {
    const operation = operations[0];
    const ready = data && ({
      chat: () => arkChatRateText(data.chat_rates?.[model.name]),
      image: () => arkRateText(data.image_rates?.[model.name] || data.rate),
      embedding: () => entry.protocol === arkPAYG ? arkEmbeddingRateText(data.rate) : arkChatRateText(data.chat_rates?.[model.name]),
      video: () => arkVideoRateText(data.video_rate, model.name),
      audio: () => arkAudioRateText(data.audio_rates?.[model.name], model.name),
    })[operation.family]();
    const blocked = entry.disabled || model.disabled;
    return create(dw, {key: index, "data-ark-model": alias, "data-ark-connection-id": resource.id},
      create(pw, null,
        create("div", {className: Sw.primaryCell + " ark-model-identity"},
          create("span", {className: Sw.primaryName}, alias),
          // The upstream ID repeats the public alias when no custom alias is saved, so it is shown only when it differs.
          alias !== model.name && create("span", {className: Sw.primarySub, title: arkText("Upstream model ID", "上游模型 ID")}, model.name))),
      create(pw, null,
        create("div", {className: Sw.metricsCell},
          operations.map(item => create("span", {key: item.id, className: Sw.chip}, item.label())),
          showConnection && create("span", {className: Sw.flagTag}, entry.name))),
      create(pw, null,
        create("span", {className: "ark-rate-cell", "data-ark-model-rate": true}, ready || consoleText("rates.pending"))),
      create(pw, null,
        create("div", {className: Sw.statusCell, "data-ark-model-status": true},
          create("span", {role: "status", className: Sw.statusBadge + " " + (blocked ? Sw.statusDisabled : Sw.statusActive)},
            create(blocked ? js : Ms, {size: 14}), model.disabled ? arkText("Disabled", "已停用") :
              entry.disabled ? arkText("Connection disabled", "连接已停用") : arkText("Configured", "已配置")))),
      create(pw, {alignRight: true, className: Sw.actionsCell},
        create("div", {className: Sw.actions},
          create("span", {className: Sw.toggleWrap},
            create(hw, {checked: !model.disabled, disabled: disabled || savingModel,
              onChange: () => changeModelState(index),
              ariaLabel: model.disabled ? arkText("Enable model", "启用模型") : arkText("Disable model", "停用模型")})),
          create("button", {type: "button", className: Sw.iconBtn, disabled: disabled || blocked || savingModel,
            "aria-label": arkText("Test model", "测试模型"), title: arkText("Test model", "测试模型"),
            onClick: event => onModel(resource, index, "detail", event.currentTarget)}, create(Vs, {size: 16})),
          create("button", {type: "button", className: Sw.iconBtn, disabled: disabled || savingModel,
            "aria-label": arkText("Edit model", "编辑模型"), title: arkText("Edit model", "编辑模型"),
            onClick: event => onModel(resource, index, "edit", event.currentTarget)}, create(As, {size: 16})))));
  }));
}

function arkConnectionDraft(protocol, entry) {
  return {
    name: entry?.name || "",
    base: entry?.baseUrl || (protocol === arkPAYG ? arkEmbeddingBase : arkBaseURL),
    prefix: entry?.prefix || "",
    disabled: entry?.disabled || false,
    key: "",
    // IAM management credentials are optional and write-only; only their presence and a masked key are ever read back.
    accessKey: "", secretKey: "",
    accessKeyEnv: entry?.arkPlan?.["access-key-env"] || "", secretKeyEnv: entry?.arkPlan?.["secret-key-env"] || "",
    managementSaved: Boolean(entry?.arkManagementKeySaved),
    explicitQuota: entry?.arkPlan?.["unknown-quota"] || "",
    unknownQuota: entry?.arkPlan?.["unknown-quota"] || (entry?.arkManagementKeySaved ? "deny" : "allow"),
    replaceManagement: false, clearManagement: false,
  };
}

function arkConnectionFields(draft) {
  return {name: draft.name.trim(), "base-url": draft.base.trim(), prefix: draft.prefix.trim(), disabled: draft.disabled};
}

function arkConnectionPatch(original, draft) {
  const previous = arkConnectionFields(original);
  const patch = Object.fromEntries(Object.entries(arkConnectionFields(draft)).filter(([key, value]) => previous[key] !== value));
  const key = draft.key.trim();
  if (key) patch["primary-api-key"] = key;
  return patch;
}

function arkPlanHasIAM(original, draft) {
  return !draft.clearManagement && Boolean(original.managementSaved ||
    draft.accessKey.trim() && draft.secretKey.trim() || draft.accessKeyEnv.trim() && draft.secretKeyEnv.trim());
}

function arkPlanQuotaShown(original, draft) {
  return arkPlanHasIAM(original, draft) ? draft.unknownQuota : "allow";
}

// arkPlanPatch writes only the edited management settings of an Agent Plan connection. The account binding
// and monthly allocations never travel through this patch.
function arkPlanPatch(original, draft) {
  const patch = {};
  const accessKey = draft.clearManagement ? "" : draft.accessKey.trim();
  const secretKey = draft.clearManagement ? "" : draft.secretKey.trim();
  const accessKeyEnv = draft.clearManagement ? "" : draft.accessKeyEnv.trim();
  const secretKeyEnv = draft.clearManagement ? "" : draft.secretKeyEnv.trim();
  if (accessKey || secretKey) {
    patch["access-key"] = accessKey;
    patch["secret-key"] = secretKey;
  }
  if (draft.clearManagement) patch["clear-management-keys"] = true;
  if (accessKeyEnv !== original.accessKeyEnv) patch["access-key-env"] = accessKeyEnv;
  if (secretKeyEnv !== original.secretKeyEnv) patch["secret-key-env"] = secretKeyEnv;
  // A changed credential set saves the displayed policy explicitly, so the server default cannot silently replace it.
  const writesCredentials = "access-key" in patch || "clear-management-keys" in patch || "access-key-env" in patch || "secret-key-env" in patch;
  const policy = arkPlanQuotaShown(original, draft);
  if (policy !== original.unknownQuota || (writesCredentials && policy !== original.explicitQuota)) {
    patch["unknown-quota"] = policy;
  }
  return patch;
}

function arkPlanIncomplete(draft) {
  return !draft.clearManagement && Boolean(draft.accessKey.trim()) !== Boolean(draft.secretKey.trim());
}

// arkDuplicateModel reports whether another row already publishes the alias for the same operation.
function arkDuplicateModel(models, editingIndex, row, operationID) {
  const alias = row.alias || row.name;
  return models.some((other, index) => index !== editingIndex && modelOperations(other).includes(operationID) &&
    (other.alias?.trim() || other.name) === alias);
}

// arkClassifyModelOperations resolves the supported operations for a discovered upstream model ID.
function arkClassifyModelOperations(id, officialMap) {
  const raw = String(id ?? "").trim();
  if (!raw) return [];
  const official = officialMap?.get(raw) || officialMap?.get(raw.toLowerCase());
  if (Array.isArray(official) && official.length) return official;
  const lower = raw.toLowerCase();
  if (lower.includes("seedream")) return ["image-generation"];
  if (lower.includes("seedance")) return ["video-generation"];
  if (lower.includes("embedding")) return ["embeddings", "multimodal-embeddings"];
  if (lower.includes("tts")) return ["speech"];
  if (lower.includes("asr")) return ["transcription", "realtime-audio"];
  return ["chat"];
}

// arkDiscoverOperationModels builds the deduplicated candidate model list for one Ark operation
// by merging live upstream /models, verified official_models from /catalog, and built-in suggestions.
function arkDiscoverOperationModels(operation, catalog, configuredModels = []) {
  if (!operation) return [];
  const opID = operation.id;
  const officialMap = new Map();
  const officialList = Array.isArray(catalog?.official_models) ? catalog.official_models : [];
  for (const item of officialList) {
    const id = String(item?.id ?? "").trim();
    const ops = Array.isArray(item?.operations) ? item.operations : [];
    if (!id || !ops.length) continue;
    officialMap.set(id, ops);
    officialMap.set(id.toLowerCase(), ops);
  }
  const seen = new Set();
  const results = [];
  const add = (rawID, source) => {
    const id = String(typeof rawID === "string" ? rawID : rawID?.id ?? "").trim();
    if (!id || seen.has(id)) return;
    seen.add(id);
    results.push({
      id,
      source,
      configured: arkDuplicateModel(configuredModels, -1, {name: id, alias: ""}, opID),
    });
  };
  const upstreamList = Array.isArray(catalog?.models) ? catalog.models : [];
  for (const rawID of upstreamList) {
    const id = String(typeof rawID === "string" ? rawID : rawID?.id ?? "").trim();
    if (!id) continue;
    if (arkClassifyModelOperations(id, officialMap).includes(opID)) add(id, "upstream");
  }
  for (const item of officialList) {
    const id = String(item?.id ?? "").trim();
    const ops = Array.isArray(item?.operations) ? item.operations : [];
    if (id && ops.includes(opID)) add(id, "official");
  }
  for (const rawID of (operation.models || [operation.model])) {
    add(rawID, "builtin");
  }
  return results;
}

// arkUsableConnections lists saved connections of one billing protocol that hold at least one probe-able key.
function arkUsableConnections(resources, protocol) {
  return resources.filter(item => item.raw.protocol === protocol && !item.raw.disabled && item.raw.arkProbeKeySlots?.length);
}

function arkDefaultBilling(resources, family) {
  if (family === "embedding" && !arkUsableConnections(resources, arkProtocol).length && arkUsableConnections(resources, arkPAYG).length) {
    return arkPAYG;
  }
  return arkProtocol;
}

function ArkUpstreamEditor({resource, resources = [], family: initialFamily, modelIndex, formId, mutating, onSubmit, onDirtyChange, iamOnly = false}) {
  useConsoleLocale();
  const create = y.createElement;
  const entry = resource?.raw;
  const editing = modelIndex >= 0;
  const settings = !!entry && modelIndex === undefined;
  const saved = editing ? entry.arkModels[modelIndex] : undefined;
  const savedOperation = saved && arkOperationsFor(entry.protocol).find(operation => modelOperations(saved).includes(operation.id));
  const [family, setFamily] = y.useState(savedOperation?.family || initialFamily ||
    (modelIndex === -1 ? arkOperationsFor(entry?.protocol || arkProtocol)[0].family : ""));
  const [mode, setMode] = y.useState(entry?.protocol || arkDefaultBilling(resources, initialFamily));
  const [drafts, setDrafts] = y.useState({});
  const [picked, setPicked] = y.useState({});
  const [operationIDs, setOperationIDs] = y.useState({});
  const [modelDrafts, setModelDrafts] = y.useState({});
  const [batchSelected, setBatchSelected] = y.useState({});
  const [modelQuery, setModelQuery] = y.useState("");
  const [catalogs, setCatalogs] = y.useState({});
  const [fetchingCatalog, setFetchingCatalog] = y.useState(false);
  const [remove, setRemove] = y.useState(false);
  const [error, setError] = y.useState("");
  const modelError = y.useRef(null);
  const [replaceKey, setReplaceKey] = y.useState(false);
  // Embeddings exist for both billing protocols, so their descriptors follow the selected billing mode.
  const choices = arkOperations.filter(operation => operation.family === family &&
    (family !== "embedding" || arkProtocolFor(operation) === mode));
  const operation = choices.find(operation => operation.id === operationIDs[family]) || savedOperation || choices[0];
  const protocol = settings ? entry.protocol : operation ? arkProtocolFor(operation) : mode;
  const matching = arkUsableConnections(resources, protocol);
  const preferred = matching.find(item => item.id === resource?.id) || matching[0];
  const source = operation ? picked[protocol] ?? preferred?.id ?? "" : "";
  const reused = editing ? resource : matching.find(item => item.id === source);
  const reusedModels = reused?.raw.arkModels || [];
  const original = arkConnectionDraft(protocol, settings ? entry : undefined);
  const draft = drafts[protocol] || original;
  const plan = protocol === arkProtocol ? arkPlanPatch(original, draft) : {};
  const connectionPatch = settings && {...arkConnectionPatch(original, draft),
    ...(Object.keys(plan).length ? {"ark-plan": plan} : {})};
  const selectionKey = opID => protocol + ":" + (reused?.id || "new") + ":" + opID;
  const modelKey = selectionKey(operation?.id);
  const model = modelDrafts[modelKey] || {
    name: saved?.name || "",
    alias: saved?.alias || "",
  };
  const catalogEntry = reused ? catalogs[reused.id] : null;
  const fetchedCatalog = catalogEntry?.data || null;
  const catalogError = catalogEntry?.error || "";
  const candidates = !editing && operation ? arkDiscoverOperationModels(operation, fetchedCatalog, reusedModels) : [];
  const queryTerm = modelQuery.trim().toLowerCase();
  const visibleCandidates = candidates.filter(item => !queryTerm || item.id.toLowerCase().includes(queryTerm));
  const computeBatchRows = existingModels => {
    if (editing || !operation) return [];
    const combined = [...existingModels];
    const rows = [];
    for (const {id: opID} of arkOperationsFor(protocol)) {
      const ids = batchSelected[selectionKey(opID)];
      if (!ids) continue;
      for (const rawID of ids) {
        const id = String(rawID ?? "").trim();
        if (!id) continue;
        const candidate = {name: id, alias: "", operations: [opID]};
        if (arkDuplicateModel(combined, -1, candidate, opID)) continue;
        combined.push(candidate);
        rows.push(candidate);
      }
    }
    return rows;
  };
  const batchRows = computeBatchRows(reusedModels);
  const totalBatchSelected = batchRows.length;
  const hasBatchSelected = totalBatchSelected > 0;
  const selectedForOp = (!editing && operation && batchSelected[modelKey] ? batchSelected[modelKey] : [])
    .filter(id => !arkDuplicateModel(reusedModels, -1, {name: id, alias: ""}, operation.id));
  const selectedSet = new Set(selectedForOp);
  const selectableVisible = visibleCandidates.filter(item => !item.configured);
  const allVisibleSelected = selectableVisible.length > 0 && selectableVisible.every(item => selectedSet.has(item.id));
  const dirty = Object.keys(settings ? connectionPatch : drafts).length > 0 || Object.keys(modelDrafts).length > 0 ||
    Object.keys(batchSelected).length > 0 || remove || (editing && operation?.id !== savedOperation?.id);
  y.useEffect(() => { onDirtyChange?.(dirty); }, [dirty, onDirtyChange]);
  y.useEffect(() => { modelError.current?.scrollIntoView({block: "nearest"}); }, [error]);

  const field = (title, value, onChange, props = {}) => create("label", {className: "console-field"},
    title, create("input", {className: "input", value, disabled: mutating,
      onChange: event => onChange(event.target.value), ...props}));
  const set = (key, value) => setDrafts(old => ({...old, [protocol]: {...(old[protocol] || original), [key]: value}}));
  const setModel = (key, value) => {
    setError("");
    setModelDrafts(old => ({...old, [modelKey]: {...model, [key]: value}}));
  };
  const toggleBatchModel = (modelID, checked) => {
    setError("");
    setBatchSelected(old => {
      const current = old[modelKey] || [];
      const nextList = checked
        ? (current.includes(modelID) ? current : [...current, modelID])
        : current.filter(item => item !== modelID);
      const next = {...old};
      if (nextList.length) next[modelKey] = nextList; else delete next[modelKey];
      return next;
    });
  };
  const selectAllVisible = () => {
    if (!operation || !selectableVisible.length) return;
    setError("");
    setBatchSelected(old => {
      const current = old[modelKey] || [];
      const merged = [...current];
      for (const item of selectableVisible) {
        if (!merged.includes(item.id)) merged.push(item.id);
      }
      return {...old, [modelKey]: merged};
    });
  };
  const clearOperationSelection = () => {
    if (!operation) return;
    setError("");
    setBatchSelected(old => {
      if (!old[modelKey]?.length) return old;
      const next = {...old};
      delete next[modelKey];
      return next;
    });
  };
  const fetchCatalog = async () => {
    if (!reused || fetchingCatalog || mutating) return;
    const targetID = reused.id;
    const keyIndex = reused.raw.arkProbeKeySlots?.[0]?.index ?? 0;
    setFetchingCatalog(true);
    setCatalogs(old => ({...old, [targetID]: {...old[targetID], error: ""}}));
    try {
      const result = await op.post("/ark-upstreams/" + encodeURIComponent(targetID) + "/catalog", {key_index: keyIndex});
      setCatalogs(old => ({...old, [targetID]: {data: result || {}, error: ""}}));
    } catch (err) {
      const message = err?.data?.error || err?.response?.data?.error || err?.message ||
        arkText("Could not fetch remote models; showing built-in suggestions.", "拉取远端模型失败，已显示内置官方模型列表。");
      setCatalogs(old => ({...old, [targetID]: {data: old[targetID]?.data || null, error: message}}));
    } finally {
      setFetchingCatalog(false);
    }
  };
  const catalogStatus = (() => {
    if (catalogError) return {tone: "error", text: catalogError};
    if (!fetchedCatalog) return null;
    if (fetchedCatalog.state === "available" && Array.isArray(fetchedCatalog.models) && fetchedCatalog.models.length > 0) {
      const count = fetchedCatalog.models.length;
      return {tone: "info", text: arkText("Fetched " + count + " models from upstream /models.",
        "已从远端 /models 拉取 " + count + " 个模型。")};
    }
    const {state, status, official_models} = fetchedCatalog;
    const reason = state === "network_error" ? "quota.catalogNetwork" :
      state === "quota_error" || status === 429 ? "quota.catalogQuota" :
      state === "catalog_restricted" ? "quota.catalogRestricted" :
      state === "auth_error" || state === "authentication_error" || status === 401 || status === 403 ? "quota.catalogAuth" :
      state === "invalid_response" ? "quota.catalogInvalid" :
      state === "available" ? "quota.catalogEmpty" : "quota.catalogFailed";
    const count = Array.isArray(official_models) ? official_models.length : 0;
    const fallback = consoleText(count ? "quota.catalogOfficial" : "quota.catalogBuiltin", {count});
    return {tone: state === "available" ? "info" : "error",
      text: [consoleText(reason), status && "HTTP " + status, fallback].filter(Boolean).join(" · ")};
  })();
  const billingChoice = create("label", {className: "console-field"}, arkText("Billing mode", "计费方式"),
    create("select", {className: "input", value: mode, disabled: mutating, "data-ark-billing": true,
      "aria-label": arkText("Billing mode", "计费方式"), onChange: event => {setMode(event.target.value); setModelQuery(""); setError("");}},
      [arkProtocol, arkPAYG].map(id => create("option", {key: id, value: id}, arkBillingLabel(id)))));
  const keySaved = settings && entry.arkPrimaryKeySaved;
  const managementSaved = settings && entry.arkManagementKeySaved;
  const needsPolicyRepair = settings && !managementSaved && original.explicitQuota === "deny";
  const secretField = (title, value, onChange, attributes) => create("label", {className: "console-field"}, title,
    create("input", {className: "input", type: "password", value, disabled: mutating, autoComplete: "new-password",
      onChange: event => onChange(event.target.value), ...attributes}));
  const toggleManagement = (key, value) => setDrafts(old => ({
    ...old, [protocol]: {...(old[protocol] || original), [key]: value, ...(key === "replaceManagement" && !value ? {accessKey: "", secretKey: ""} : {})},
  }));
  // Upstream quota settings are optional: the inference key alone runs every model under local allocations.
  const management = protocol === arkProtocol && create("details", {className: "console-form", "data-ark-management": true, open: needsPolicyRepair || undefined},
    create("summary", null, arkText("Upstream quota settings (optional)", "上游额度查询设置（可选）")),
    needsPolicyRepair && create("div", {className: "console-status", "data-tone": "error", role: "alert"},
      consoleText("quota.arkBlockedHelp")),
    create("p", {className: "console-help"},
      arkText(
        "To monitor live upstream AFP quota in Quotas and Allocations, create a read-only Volcengine AK/SK (separate from Ark's sidebar \"API Key 管理\") at ",
        "如需在「额度与分配」监测上游 AFP 额度，需使用火山引擎账号的 AK/SK（不在火山方舟左侧「API Key 管理」中），请前往 "),
      create("a", {href: arkVolcengineIAMURL, target: "_blank", rel: "noopener noreferrer"},
        arkText("Volcengine Console · API Access Keys", "火山引擎控制台 · API 访问密钥")),
      arkText(
        " (account avatar menu → API Access Keys) and enter it here.",
        "（或点击火山引擎页面右上角账号头像 →「API 访问密钥」）创建只读 AK/SK 后填入此处。")),
    draft.clearManagement ?
      create("p", {role: "status"}, arkText("The saved IAM keys are removed on save.", "保存时将移除已保存的 IAM 密钥。")) :
      managementSaved && !draft.replaceManagement ?
        create(y.Fragment, null,
          create("label", {className: "console-field"}, "Access Key (AK)",
            create("input", {className: "input", type: "text", value: entry.arkAccessKeyPreview || "••••••••", readOnly: true, disabled: mutating})),
          create("label", {className: "console-field"}, "Secret Key (SK)",
            create("input", {className: "input", type: "password", value: "••••••••", readOnly: true, disabled: mutating}))) :
        create(y.Fragment, null,
          secretField("Access Key (AK)", draft.accessKey, value => set("accessKey", value), {"data-ark-access-key": true}),
          secretField("Secret Key (SK)", draft.secretKey, value => set("secretKey", value), {"data-ark-secret-key": true})),
    managementSaved && create("div", {className: "console-toolbar"},
      !draft.clearManagement && create("button", {type: "button", className: "btn", disabled: mutating,
        onClick: () => toggleManagement("replaceManagement", !draft.replaceManagement)},
        draft.replaceManagement ? arkText("Keep saved IAM keys", "保留已保存的 IAM 密钥") : arkText("Replace IAM keys", "替换 IAM 密钥")),
      create("button", {type: "button", className: "btn", disabled: mutating,
        onClick: () => toggleManagement("clearManagement", !draft.clearManagement)},
        draft.clearManagement ? arkText("Keep IAM keys", "保留 IAM 密钥") : arkText("Clear IAM keys", "清除 IAM 密钥"))),
    create("label", {className: "console-field"}, arkText("Policy when upstream quota is unknown or expired", "上游额度未知或过期时策略"),
      create("select", {className: "input", value: arkPlanQuotaShown(original, draft), disabled: mutating, "data-ark-unknown-quota": true,
        onChange: event => set("unknownQuota", event.target.value)},
        create("option", {value: "allow"}, arkText("Allow, limited by local allocations", "放行，按本地分配限额")),
        create("option", {value: "deny", disabled: !arkPlanHasIAM(original, draft)}, arkText("Block calls", "阻止调用")))));
  const submit = async event => {
    event.preventDefault();
    setError("");
    try {
      const models = reused?.raw.arkModels || [];
      const toAddBatch = computeBatchRows(models);
      if (!reused && protocol === arkProtocol && arkPlanIncomplete(draft)) {
        setError(arkText("Enter both the IAM Access Key and Secret Key, or leave both empty.", "请同时填写 IAM Access Key 和 Secret Key，或两者均留空。"));
        return;
      }
      if (iamOnly) {
        if (draft.accessKey.trim() && draft.secretKey.trim()) await onSubmit({"ark-plan": plan});
        return;
      }
      if (operation && !remove && !toAddBatch.length && !model.name.trim()) {
        setError(consoleText("quota.arkModelRequired"));
        return;
      }
      if (toAddBatch.length > 0) {
        const toAdd = [...toAddBatch];
        if (model.name.trim()) {
          const manualRow = {name: model.name.trim(), alias: model.alias.trim(), operations: [operation.id]};
          if (arkDuplicateModel(models, -1, manualRow, operation.id)) {
            setError(arkText("This connection already publishes this public alias for the same operation.",
              "此连接已为相同操作发布相同的公开别名。"));
            return;
          }
          if (!arkDuplicateModel(toAdd, -1, manualRow, operation.id)) toAdd.push(manualRow);
        }
        if (reused) {
          await onSubmit({models: [...models, ...toAdd]}, models, reused);
        } else {
          const fields = arkConnectionFields(draft);
          if (!fields.name || !fields["base-url"]) {
            setError(arkText("Enter a name and service URL.", "请填写名称和服务地址。"));
            return;
          }
          if (!draft.key.trim()) {
            setError(arkText("Enter an API key.", "请填写 API Key。"));
            return;
          }
          await onSubmit({...fields, protocol, "api-key-entries": [{"api-key": draft.key.trim()}],
            ...(Object.keys(plan).length ? {"ark-plan": plan} : {}),
            models: toAdd});
        }
        return;
      }
      const row = operation && {...saved, name: model.name.trim(), alias: model.alias.trim(),
        operations: saved && operation.id === savedOperation?.id ? saved.operations : [operation.id]};
      if (operation && !remove && arkDuplicateModel(models, modelIndex, row, operation.id)) {
        setError(arkText("This connection already publishes this public alias for the same operation.",
          "此连接已为相同操作发布相同的公开别名。"));
        return;
      }
      if (reused) {
        const next = remove ? models.filter((_, index) => index !== modelIndex) :
          editing ? models.map((old, index) => index === modelIndex ? row : old) : [...models, row];
        await onSubmit({models: next}, models, reused);
      } else {
        const fields = arkConnectionFields(draft);
        if (!fields.name || !fields["base-url"]) {
          setError(arkText("Enter a name and service URL.", "请填写名称和服务地址。"));
          return;
        }
        if ((!settings || replaceKey) && !draft.key.trim()) {
          setError(arkText("Enter an API key.", "请填写 API Key。"));
          return;
        }
        if (settings) {
          await onSubmit(connectionPatch);
        } else {
          await onSubmit({...fields, protocol, "api-key-entries": [{"api-key": draft.key.trim()}],
            ...(Object.keys(plan).length ? {"ark-plan": plan} : {}),
            ...(operation ? {models: [row]} : {})});
        }
      }
    } catch (error) {
      setError(error.message || arkText("Could not save Ark configuration", "保存 Ark 配置失败"));
    }
  };

  if (iamOnly) return create("form", {id: formId, className: "console-editor-form", onSubmit: submit},
    management,
    error && create(PanelNote, {error: true}, error),
    create("div", {className: "console-editor-actions"},
      create("button", {type: "submit", className: "console-primary",
        disabled: mutating || !draft.accessKey.trim() || !draft.secretKey.trim()}, consoleText("quota.saveIAM"))));

  return create("form", {id: formId, className: "console-provider-editor console-form", onSubmit: submit,
    "data-ark-model-editor": operation ? true : undefined},
    !settings && !editing && create(ArkCategoryPicker, {family, disabled: mutating,
      emptyLabel: modelIndex === undefined ? () => arkText("Connection only", "仅连接") : undefined,
      onChange: id => { setFamily(id); setModelQuery(""); setError(""); }}),
    operation && create("label", {className: "console-field"}, arkText("Operation", "操作"),
      create("select", {className: "input", value: operation.id, disabled: mutating || remove, "data-ark-operation": true,
        "aria-label": arkText("Operation", "操作"),
        onChange: event => {
          setOperationIDs(old => ({...old, [family]: event.target.value}));
          setModelQuery("");
          setError("");
        }},
        choices.map(item => create("option", {key: item.id, value: item.id}, item.label())))),
    !settings && !editing && (!operation || family === "embedding") && billingChoice,
    !editing && operation && matching.length > 0 &&
      create(y.Fragment, null,
        create("label", {className: "console-field"}, arkText("Connection", "连接") + " · " + arkBillingLabel(protocol),
          create("select", {className: "input", value: reused?.id || "", disabled: mutating,
            "aria-label": arkText("Connection", "连接") + " · " + arkBillingLabel(protocol),
            onChange: event => {
              setPicked(old => ({...old, [protocol]: event.target.value}));
              setError("");
            }},
            matching.map(item => create("option", {key: item.id, value: item.id}, item.raw.name)),
            create("option", {value: ""}, arkText("New connection", "新连接")))),
        reused && create("p", {className: "console-help"},
          arkText("Uses the saved connection and API key by default. Manage connections under Connections.",
            "默认使用已配置的连接与 API Key，可在「连接配置」中修改。"))),
    editing && create("p", {className: "console-help"},
      arkText("Connection", "连接") + " · " + entry.name),
    operation && create("section", {className: "console-form", "aria-label": operation.familyLabel()},
      !editing && create("div", {className: "ark-model-discovery", "data-ark-model-discovery": "true"},
        create("div", {className: "ark-model-discovery-head"},
          create("div", {className: "ark-model-discovery-title"},
            create("h4", null, arkText("Select models (multi-select)", "选择模型（支持多选）")),
            totalBatchSelected > 0 && create("span", {className: "console-chip", "data-ark-selected-count": totalBatchSelected},
              arkText(totalBatchSelected + " selected", "已选 " + totalBatchSelected + " 个"))),
          reused && create("button", {type: "button", className: "console-button ark-fetch-button", "data-ark-fetch-models": true,
            disabled: mutating || fetchingCatalog, onClick: fetchCatalog},
            fetchingCatalog ? arkText("Fetching…", "拉取中…") : arkText("Fetch models", "拉取远端模型"))),
        catalogStatus && create("p", {className: "console-help ark-model-discovery-status", role: "status",
          "data-ark-catalog-status": catalogStatus.tone}, catalogStatus.text),
        create("div", {className: "ark-model-picker-toolbar"},
          create("input", {type: "search", className: "input", value: modelQuery, disabled: mutating,
            "data-ark-model-search": true, "aria-label": arkText("Filter models", "筛选模型"),
            placeholder: arkText("Filter models…", "搜索模型 ID…"),
            onChange: event => setModelQuery(event.target.value)}),
          create("div", {className: "ark-model-picker-actions"},
            create("button", {type: "button", className: "console-button ark-picker-action", "data-ark-select-all": true,
              disabled: mutating || selectableVisible.length === 0 || allVisibleSelected, onClick: selectAllVisible},
              arkText("Select all", "全选未配置")),
            create("button", {type: "button", className: "console-button ark-picker-action", "data-ark-clear-selection": true,
              disabled: mutating || selectedForOp.length === 0, onClick: clearOperationSelection},
              arkText("Clear", "清空选择")))),
        create("div", {className: "ark-model-picker-list", role: "group", "aria-label": arkText("Available models", "可选模型")},
          visibleCandidates.length > 0 ? visibleCandidates.map(item => {
            const checked = item.configured || selectedSet.has(item.id);
            return create("label", {key: item.id, className: "ark-model-picker-item" + (item.configured ? " is-configured" : "")},
              create("input", {type: "checkbox", "data-ark-model-option": item.id, checked,
                disabled: mutating || item.configured,
                onChange: event => toggleBatchModel(item.id, event.target.checked)}),
              create("code", {className: "ark-model-picker-id"}, item.id),
              item.configured
                ? create("span", {className: "console-chip ark-model-picker-tag", "data-ark-option-tag": "configured"},
                    arkText("Configured", "已配置"))
                : item.source === "upstream"
                  ? create("span", {className: "console-chip ark-model-picker-tag", "data-ark-option-tag": "upstream"},
                      arkText("Upstream", "远端"))
                  : null);
          }) : create("p", {className: "console-help ark-model-picker-empty"},
            arkText("No matching models.", "没有匹配的模型。")))),
      !editing && create("p", {className: "ark-manual-model-heading"},
        arkText("Manual model / custom alias", "手动填写模型 ID / 公开别名")),
      create("datalist", {id: arkModelSuggestions},
        (candidates.length ? candidates.map(item => item.id) : (operation.models || [operation.model]))
          .map(name => create("option", {key: name, value: name}))),
      field(consoleText("providers.rawModel"), model.name, value => setModel("name", value),
        {placeholder: editing ? undefined : operation.model, required: !hasBatchSelected, pattern: hasBatchSelected ? undefined : ".*\\S.*", disabled: mutating || remove, "data-ark-upstream-id": true, list: arkModelSuggestions}),
      field(arkText("Public alias", "公开别名"), model.alias, value => setModel("alias", value),
        {disabled: mutating || remove, "data-ark-alias": true}),
      create("p", {className: "console-help"}, consoleText("providers.publicModel") + " " +
        modelPublicName(reused?.raw.prefix ?? draft.prefix, model))),
    operation && !reused && create("p", {className: "console-help"},
      arkText("Add a connection for this operation.", "请为此操作添加连接。")),
    !reused && create("div", {className: "console-form", "data-ark-connection-fields": true},
      field(arkText("Name", "名称"), draft.name, value => set("name", value), {required: true, placeholder: arkText("e.g. Volcengine Ark", "例如：火山方舟 Ark")}),
      field(arkText("Base URL", "服务地址"), draft.base, value => set("base", value), {required: true, type: "url"}),
      keySaved && !replaceKey ?
        create("label", {className: "console-field"}, "API Key",
          create("input", {className: "input", type: "password", value: "••••••••", readOnly: true, disabled: mutating})) :
        field("API Key", draft.key, value => set("key", value), {
          key: replaceKey ? "replacement" : "new-key", type: "password", required: !settings || replaceKey,
          autoComplete: "new-password", autoFocus: replaceKey,
        }),
      keySaved && create("button", {type: "button", className: "btn", disabled: mutating, onClick: () => {
        setReplaceKey(!replaceKey);
        if (replaceKey) set("key", "");
      }}, replaceKey ? arkText("Keep saved API key", "保留已保存的 API Key") : arkText("Replace API key", "替换 API Key")),
      field(consoleText("providers.prefix"), draft.prefix, value => set("prefix", value)),
      create("label", null, create("input", {type: "checkbox", checked: draft.disabled, disabled: mutating,
        onChange: event => set("disabled", event.target.checked)}), " ", arkText("Disabled", "停用")),
      management),
    saved && create("label", null, create("input", {type: "checkbox", checked: remove, disabled: mutating,
      onChange: event => setRemove(event.target.checked)}), " ", arkText("Remove model on save", "保存时移除模型")),
    error && create("p", {role: "alert", ref: operation ? modelError : undefined}, error));
}

function ArkModelProbe({resource, model, operation, disabled}) {
  useConsoleLocale();
  const create = y.createElement;
  const [results, setResults] = y.useState({});
  const [selectedSlot, setSelectedSlot] = y.useState();
  const [busy, setBusy] = y.useState("");
  const entry = resource.raw;
  if (!operation) return null;
  const slots = entry.arkProbeKeySlots || [];
  const keyIndex = slots.some(slot => slot.index === selectedSlot) ? selectedSlot : slots[0]?.index;
  const blocked = disabled || !!busy || entry.disabled || !entry.providerID || keyIndex === undefined;
  const run = async (id, body = {}) => {
    setBusy(id);
    try {
      const result = await op.post("/ark-upstreams/" + encodeURIComponent(entry.providerID) + "/" + id,
        {...body, key_index: keyIndex, ...(id === "catalog" ? {} : {model: model.name, model_alias: modelPublicName(entry.prefix, model)})});
      setResults(old => ({...old, [id]: result}));
    } catch (error) {
      setResults(old => ({...old, [id]: {error: error.message}}));
    } finally {
      setBusy("");
    }
  };
  const result = id => {
    const row = results[id];
    if (!row) return arkText("Untested", "未测试");
    if (row.error) return row.error;
    const labels = {
      available: arkText("Available", "可用"), authentication_error: arkText("Authentication failed", "鉴权失败"),
      quota_error: arkText("Quota or rate limit", "额度或频率限制"), invalid_response: arkText("Invalid response", "响应格式不正确"),
      network_error: arkText("Connection failed", "连接失败"), upstream_error: arkText("Upstream error", "上游错误"),
    };
    return (labels[row.state] || row.state) + (row.status ? " · HTTP " + row.status : "");
  };
  const inference = results[operation.id];
  // Agent Plan inference keys usually cannot read the catalog, so a catalog 401 only decides
  // authentication for PAYG keys; inference always decides it first.
  const catalogState = entry.protocol !== arkProtocol || results.catalog?.state === "available" ? results.catalog?.state : undefined;
  const authState = inference?.state || catalogState;
  const unverified = arkText("Not verified", "未核验");
  const authentication = authState === "authentication_error" ? arkText("Rejected", "鉴权失败") :
    authState === "available" ? arkText("Accepted", "鉴权通过") : unverified;
  const quota = inference?.state === "quota_error" ? arkText("Quota or rate limit", "额度或频率限制") :
    inference?.state === "available" ? arkText("Upstream accepted this probe", "上游已接受本次测试") : unverified;
  // The inference test leads. A single saved key is used silently, and the catalog is an optional secondary check.
  return create("section", {className: "console-form", "data-ark-model-probe": true},
    slots.length > 1 && create("label", {className: "console-field"}, arkText("Test credential", "测试凭据"),
      create("select", {className: "input", value: keyIndex ?? "", disabled: blocked, "data-ark-probe-key": true, onChange: event => {
        setSelectedSlot(Number(event.target.value)); setResults({});
      }}, slots.map(slot => create("option", {key: slot.index, value: slot.index}, slot.label)))),
    model && create(y.Fragment, null,
      create("p", null, modelPublicName(entry.prefix, model)),
      create("p", {role: "status"}, arkText("Upstream quota", "上游额度") + " · " + quota),
      create("p", {role: "status"}, arkText("Inference", "推理") + " · " + operation.label() + " · " + result(operation.id)),
      create(operation.Probe, {disabled: blocked, result: results[operation.id], protocol: entry.protocol, run: body => run(operation.id, body)})),
    create("details", {className: "console-form", "data-ark-catalog": true},
      create("summary", null, arkText("Model catalog (optional)", "模型目录（可选）")),
      entry.protocol === arkProtocol && create("p", {className: "console-help"}, arkText(
        "Agent Plan inference keys usually do not open the /models catalog. A catalog 401 does not mean the model is unavailable.",
        "Agent Plan 推理 Key 通常不开放 /models 目录接口，目录 401 不代表模型不可用。")),
      create("p", {role: "status"}, arkText("Catalog", "目录") + " · " + result("catalog")),
      create("p", {role: "status"}, arkText("Authentication", "鉴权") + " · " + authentication),
      create("button", {className: "btn", type: "button", disabled: blocked, onClick: () => run("catalog")},
        arkText("Check catalog", "查询目录"))));
}

function ArkImageProbe({disabled, result, run}) {
  const create = y.createElement;
  const [prompt, setPrompt] = y.useState("");
  return create(y.Fragment, null,
    create("label", {className: "console-field"}, arkText("Test prompt", "测试提示词"),
      create("input", {className: "input", value: prompt, disabled, onChange: event => setPrompt(event.target.value)})),
    create("button", {className: "btn", type: "button", disabled: disabled || !prompt.trim(), onClick: () => run({prompt})},
      arkText("Generate test image (uses AFP)", "测试生图（消耗 AFP）")),
    result?.image_url && create("a", {href: result.image_url, target: "_blank", rel: "noreferrer"},
      arkText("Open generated image", "查看生成图片")));
}

function ArkChatProbe({disabled, result, run}) {
  const create = y.createElement;
  const [prompt, setPrompt] = y.useState("");
  return create(y.Fragment, null,
    create("label", {className: "console-field"}, arkText("Test prompt", "测试提示词"),
      create("input", {className: "input", value: prompt, disabled, onChange: event => setPrompt(event.target.value)})),
    create("button", {className: "btn", type: "button", disabled: disabled || !prompt.trim(), onClick: () => run({prompt: prompt.trim()})},
      arkText("Test chat (uses AFP)", "测试对话（消耗 AFP）")),
    result?.reply != null && create("p", {role: "status"}, arkText("Reply", "回复") + " · " + result.reply),
    result?.usage && create("p", {role: "status"}, arkText("Input", "输入") + " " + result.usage.prompt_tokens + " · " +
      arkText("Output", "输出") + " " + result.usage.completion_tokens + " Token"));
}

function ArkModelDetails({resource, modelIndex}) {
  const model = resource.raw.arkModels?.[modelIndex];
  const operation = arkOperations.find(item => model && modelOperations(model).includes(item.id));
  return y.createElement(ArkModelProbe, {resource, model, operation});
}

function arkRateText(rate) {
  return rate ? quotaPretty(rate.afp_per_output) + " AFP / " + arkText("image", "张") + " · " +
    arkText("Verified until", "核验有效期至") + " " + arkStamp(rate.valid_until) : consoleText("rates.pending");
}

function arkChatRateText(rate) {
  return rate ? arkText("Input ", "输入 ") + quotaPretty(rate.input_afp_per_10k) + " / " + arkText("Output ", "输出 ") +
    quotaPretty(rate.output_afp_per_10k) + " AFP / " + arkText("10k tokens", "万 Token") + " · " +
    arkText("Verified until", "核验有效期至") + " " + arkStamp(rate.valid_until) : consoleText("rates.pending");
}

function arkStamp(value) {
  return value ? consoleDate(new Date(value), {year: "numeric", month: "numeric", day: "numeric",
    hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "Asia/Shanghai"}) : arkText("Unknown", "未知");
}

function arkAFP(value, unit = "AFP") {
  return value == null ? arkText("Unknown", "未知") : quotaPretty(value) + " " + unit;
}

function arkAllocatedTotal(allocations) {
  let total = 0n;
  for (const val of Object.values(allocations || {})) {
    const parsed = quotaNano(val);
    if (parsed != null) total += parsed;
  }
  return quotaDecimal(total);
}

function ArkQuotaWindows({data, unit = "AFP"}) {
  const create = y.createElement;
  const observation = data.observation || {};
  const monthly = data.monthly_usage_unavailable ? null : data.monthly_usage;
  const allocatedTotal = arkAllocatedTotal(data.allocations);
  const state = {
    fresh: arkText("Valid", "有效"), stale: arkText("Expired", "已过期"),
    unknown: arkText("Unknown", "未知"),
    inactive: arkText("Plan unavailable", "套餐不可用"),
  }[data.state];
  const windows = [
    ["five_hour", arkText("Upstream five-hour AFP", "上游五小时额度"), false],
    ["daily", arkText("Upstream daily AFP", "上游日额度"), true],
    ["weekly", arkText("Upstream weekly AFP", "上游周额度"), false],
    ["monthly", arkText("Upstream monthly AFP", "上游月额度"), true],
  ];
  const cards = windows.map(([key, title, admission]) => {
    const window = observation[key];
    const quota = window?.Quota == null ? null : quotaNano(window.Quota);
    const used = window?.Used == null ? null : quotaNano(window.Used);
    const remaining = quota == null || used == null ? null : quotaDecimal(quota > used ? quota - used : 0n);
    const rows = [
      {id: "used", label: "ark.used", value: arkAFP(window?.Used, unit)},
      {id: "remaining", label: "ark.remaining", value: arkAFP(remaining, unit)},
      {id: "total", label: "ark.total", value: arkAFP(window?.Quota, unit)},
    ];
    if (key === "monthly") {
      rows.push(
        {id: "allocated", label: "quota.card.allocated", value: arkAFP(allocatedTotal, unit)},
        {id: "local_used", label: "quota.monthlyUsed", value: monthly ? arkAFP(monthly.total?.used ?? "0", unit) : consoleText("quota.usageUnavailable")},
        {id: "pending", label: "quota.card.pendingUsage", value: monthly ? arkAFP(monthly.total?.pending ?? "0", unit) : consoleText("quota.usageUnavailable")},
      );
    }
    rows.push({id: "reset", label: "quota.card.reset", value: arkStamp(window?.ResetTime)});
    return {
      key, title,
      badge: admission ? arkText("Used for admission", "用于调用准入") : arkText("Reference only", "仅供参考"),
      badgeTone: admission ? "accent" : "neutral",
      rows
    };
  });
  return create(y.Fragment, null,
    create("p", {role: "status", className: "console-help console-quota-snapshot-meta", "data-ark-snapshot": data.state},
      [state, data.disabled && arkText("Provider disabled", "供应商已停用"),
        observation.tier && arkText("Personal ", "个人版 ") + observation.tier, observation.plan_status,
        observation.plan_ends_at && arkText("Plan ends", "套餐到期") + " " + arkStamp(observation.plan_ends_at),
        observation.collected_at && arkText("Snapshot collected (Beijing time)", "快照采集时间（北京时间）") + " " + arkStamp(observation.collected_at)].filter(Boolean).join(" · ")),
    create(QuotaCards, {cards}));
}

consoleRegisterRows({
  "ark.used": ["Upstream used", "上游已用", "上游已用", "Использовано"],
  "ark.remaining": ["Remaining", "剩余", "剩餘", "Осталось"],
  "ark.total": ["Total", "总额", "總額", "Всего"],
});

function ArkPolicyEditor({provider, data, refresh, onClose}) {
  const create = y.createElement;
  const [choice, setPolicy] = y.useState(null);
  const [busy, setBusy] = y.useState(false);
  const [error, setError] = y.useState("");
  const noKeys = !data?.management_credentials_configured;
  const policy = noKeys ? "allow" : choice || data?.unknown_quota || "deny";
  const unit = provider?.billingUnit || data?.unit || "AFP";
  const connectionName = data?.provider_name || provider?.name || provider?.id || "";
  async function save(event) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await op.patch("/ark-upstreams/" + encodeURIComponent(provider.id) + "/policy", {unknown_quota: policy});
      consoleNotify("quota.saved", {}, "success");
      const pending = refresh();
      notifyQuotaChanged();
      await pending;
      onClose?.();
    } catch (err) {
      setError(err?.data?.error || err?.response?.data?.error || err?.message || consoleText("quota.saveFailed"));
    } finally {
      setBusy(false);
    }
  }
  return create("form", {className: "console-editor-form", onSubmit: save, "data-ark-policy-editor": provider.id},
    create("section", {className: "console-editor-section", "data-editor-section": "connection"},
      create("div", {className: "console-editor-section-head"},
        create("h3", null, arkText("Upstream connection & status", "上游连接与状态")),
        create("span", {className: "console-chip"},
          noKeys && data.unknown_quota === "deny" ? consoleText("quota.arkBlocked") : noKeys ? arkText("Local allocations only", "仅本地分配") : arkText("IAM AK/SK configured", "已配置 IAM AK/SK"))),
      create("div", {className: "console-editor-hints"},
        connectionName && create("p", {className: "console-help"},
          arkText("Connection: ", "当前连接："), create("strong", null, connectionName)),
        create("p", {className: "console-help"},
          noKeys && data.unknown_quota === "deny" ? consoleText("quota.arkBlockedHelp") : noKeys
            ? arkText("No Volcengine IAM AK/SK is saved on this connection, so requests run under local monthly allocations only.",
                "当前连接未配置火山引擎 IAM AK/SK，请求仅按本地月度分配限额执行。")
            : arkText("Volcengine IAM AK/SK is configured. Upstream daily and monthly AFP windows are monitored automatically.",
                "当前连接已配置火山引擎 IAM AK/SK，系统会自动监测上游日/月 AFP 准入窗口。")),
        create("p", {className: "console-help"},
          arkText("To edit API keys, models, or IAM AK/SK credentials, open ", "如需修改 API Key、模型清单或 IAM AK/SK 凭证，请前往 "),
          create(Yi, {to: "/ai-providers"}, arkText("API Upstreams → Volcengine Ark → Connections", "API 上游配置 → 火山方舟 Ark → 连接配置")),
          "."))),
    create("section", {className: "console-editor-section", "data-editor-section": "limits"},
      create("div", {className: "console-editor-section-head"},
        create("h3", null, arkText("Local limits & policy", "本地预算与策略"))),
      create("div", {className: "console-form-grid"},
        create("label", {className: "console-field"},
          arkText("When an upstream admission window is unknown or expired", "上游准入窗口未知或过期时的处理策略"),
          create("select", {className: "input", value: policy, disabled: busy, onChange: event => setPolicy(event.target.value)},
            create("option", {value: "deny", disabled: noKeys}, arkText("Block calls (Recommended with IAM AK/SK)", "阻止调用（已配置 AK/SK 时推荐）")),
            create("option", {value: "allow"}, arkText("Allow under local monthly allocations and other valid windows", "仍按本地分配和其他有效窗口限额放行"))))),
      create("div", {className: "console-editor-hints"},
        create("p", {className: "console-help"},
          arkText("Per-user monthly " + unit + " limits are managed in the User allocation tab.",
            "各用户的月度 " + unit + " 额度上限请在「用户分配」标签页中管理。")))),
    error && create(PanelNote, {error: true}, error),
    create("div", {className: "console-editor-actions"},
      create("button", {type: "button", className: "console-button", disabled: busy, onClick: onClose}, arkText("Cancel", "取消")),
      create("button", {type: "submit", className: "console-primary", disabled: busy}, busy ? consoleText("quota.saving") : arkText("Save policy", "保存策略"))));
}

const arkRateModalities = [
  ["chat", () => arkText("Text", "文本")],
  ["embedding", () => arkText("Embedding", "向量")],
  ["image", () => arkText("Image", "图片")],
  ["audio", () => arkText("Audio", "语音")],
  ["video", () => arkText("Video", "视频")],
];

function arkConfiguredModelNames(provider, data) {
  const names = new Set();
  const add = value => {
    const trimmed = String(value ?? "").trim();
    if (trimmed) names.add(trimmed);
  };
  for (const entry of provider?.entries || []) {
    if (entry?.disabled) continue;
    if (Array.isArray(entry.configuredModels) && entry.configuredModels.length) {
      for (const model of entry.configuredModels) {
        if (model?.disabled) continue;
        add(model?.name || model?.alias);
      }
    } else {
      for (const name of entry.models || []) add(name);
    }
  }
  for (const model of provider?.models || []) {
    if (typeof model === "string") add(model);
    else if (model && !model.disabled) add(model.name || model.alias);
  }
  for (const model of data?.models || []) {
    if (typeof model === "string") add(model);
    else if (model && !model.disabled) add(model.name || model.alias);
  }
  return [...names];
}

function arkNormalizeRateModelID(id) {
  return String(id ?? "").trim().toLowerCase().replace(/-\d{6,}$/, "");
}

function arkBuildConfiguredMatcher(configuredModels) {
  const exact = new Set();
  const normalized = new Set();
  for (const model of configuredModels || []) {
    const id = String(model ?? "").trim().toLowerCase();
    if (!id) continue;
    exact.add(id);
    normalized.add(arkNormalizeRateModelID(id));
  }
  return rowModel => {
    const id = String(rowModel ?? "").trim().toLowerCase();
    if (!id || !exact.size) return false;
    if (exact.has(id)) return true;
    const norm = arkNormalizeRateModelID(id);
    return exact.has(norm) || normalized.has(id) || normalized.has(norm);
  };
}

function renderArkModalityTable(key, label, rows, payg, isConfigured) {
  const create = y.createElement;
  const perMillion = arkText("AFP / 1M tokens", "AFP / 百万 Token");
  const per10k = arkText("AFP / 10k tokens", "AFP / 万 Token");
  const tokenUnit = rows.some(row => row.basis === "per_10k_tokens") ? per10k : perMillion;
  const modelCell = (displayText, rawModel) => {
    const configured = Boolean(isConfigured?.(rawModel));
    if (!configured) return create("code", null, displayText || "—");
    return create("span", {style: {display: "inline-flex", alignItems: "center", flexWrap: "wrap", gap: 6}},
      create("code", null, displayText || "—"),
      create("span", {className: "console-chip", "data-ark-model-configured": true}, consoleText("rates.configured")));
  };
  let headings, bodyRows;
  if (key === "chat") {
    headings = [arkText("Model", "模型"), arkText("Input", "输入") + " (" + tokenUnit + ")", arkText("Output", "输出") + " (" + tokenUnit + ")"];
    bodyRows = rows.map((row, index) => ({
      key: (row.model || "chat") + "-" + index,
      configured: Boolean(isConfigured?.(row.model)),
      cells: [modelCell(row.model, row.model), quotaPretty(row.input), quotaPretty(row.output)]
    }));
  } else if (key === "embedding") {
    const isPaygRows = payg || rows.some(row => row.text_per_million != null || row.image_per_million != null);
    if (isPaygRows) {
      const unitLabel = (rows[0]?.unit || "CNY") + " / " + arkText("1M tokens", "百万 Token");
      headings = [arkText("Model", "模型"), arkText("Text", "文本") + " (" + unitLabel + ")", arkText("Image", "图片") + " (" + unitLabel + ")"];
      bodyRows = rows.map((row, index) => ({
        key: (row.model || "embedding") + "-" + index,
        configured: Boolean(isConfigured?.(row.model)),
        cells: [modelCell(row.model, row.model), quotaPretty(row.text_per_million), quotaPretty(row.image_per_million)]
      }));
    } else {
      headings = [arkText("Model", "模型"), arkText("Input", "输入") + " (" + tokenUnit + ")", arkText("Output", "输出") + " (" + tokenUnit + ")"];
      bodyRows = rows.map((row, index) => ({
        key: (row.model || "embedding") + "-" + index,
        configured: Boolean(isConfigured?.(row.model)),
        cells: [modelCell(row.model, row.model), quotaPretty(row.input), quotaPretty(row.output)]
      }));
    }
  } else if (key === "image") {
    headings = [arkText("Model", "模型"), arkText("Rate (AFP / image)", "费率 (AFP / 张)")];
    bodyRows = rows.map((row, index) => ({
      key: (row.model || "image") + "-" + index,
      configured: Boolean(isConfigured?.(row.model)),
      cells: [modelCell(row.model, row.model), quotaPretty(row.per_output) + " AFP / " + arkText("image", "张")]
    }));
  } else if (key === "audio") {
    headings = [arkText("Model", "模型"), arkText("Rate", "费率")];
    bodyRows = rows.map((row, index) => {
      const isHour = row.basis === "per_hour" || (!row.basis && String(row.model || "").includes("asr"));
      const basisLabel = isHour ? arkText("hour", "小时") : arkText("10k chars", "万字符");
      return {
        key: (row.model || "audio") + "-" + index,
        configured: Boolean(isConfigured?.(row.model)),
        cells: [modelCell(row.model, row.model), quotaPretty(row.coefficient) + " AFP / " + basisLabel]
      };
    });
  } else if (key === "video") {
    headings = [
      arkText("Model · Resolution", "模型 · 分辨率"),
      arkText("With video input", "含视频输入") + " (" + perMillion + ")",
      arkText("Without video input", "不含视频输入") + " (" + perMillion + ")"
    ];
    bodyRows = rows.map((row, index) => ({
      key: [row.model, row.resolution, index].filter(Boolean).join("-"),
      configured: Boolean(isConfigured?.(row.model)),
      cells: [
        modelCell([row.model, row.resolution].filter(Boolean).join(" · "), row.model),
        quotaPretty(row.with_video),
        quotaPretty(row.without_video)
      ]
    }));
  } else {
    return null;
  }
  return create("div", {key, className: "console-ark-rate-group", "data-ark-rate-modality": key},
    create("h3", {className: "console-ark-rate-heading"}, label),
    create("div", {className: "console-table-wrap console-rate-rules-wrap"},
      create("table", {className: "console-table console-rate-rules-table", "aria-label": label},
        create("thead", null, create("tr", null, headings.map((text, index) => create("th", {key: index, scope: "col"}, text)))),
        create("tbody", null, bodyRows.map(row => create("tr", {key: row.key, "data-ark-rate-configured": row.configured ? "true" : undefined},
          row.cells.map((cell, index) => create("td", {key: index, "data-label": headings[index]}, cell))))))));
}

function ArkOfficialRatesCard({rate, modalityRates, snapshot, payg, syncing, rateResult, disabled, onSync, onSourceSaved, activeModality = "all", onModalityChange, configuredModels = [], configuredOnly = false, onConfiguredOnlyChange}) {
  const create = y.createElement;
  const [sourceSheetOpen, setSourceSheetOpen] = y.useState(false);
  const sourceOpener = y.useRef ? y.useRef(null) : {current: null};
  const sourceProfiles = payg
    ? [{key: "ark-payg", label: consoleText("rates.sourceArkPAYG")}]
    : [{key: "ark-agent-plan", label: consoleText("rates.sourceArkAgentPlan")}];
  const rateText = payg ? arkEmbeddingRateText(rate) : arkRateText(rate);
  const configuredCount = Array.isArray(configuredModels) ? configuredModels.length : 0;
  const isConfigured = arkBuildConfiguredMatcher(configuredModels);
  const filterConfigured = Boolean(configuredOnly && configuredCount > 0);
  const allModalities = arkRateModalities
    .map(([key, label]) => [key, label(), Array.isArray(modalityRates?.[key]) ? modalityRates[key] : []])
    .filter(([, , rows]) => rows.length > 0);
  const available = filterConfigured
    ? allModalities.map(([key, label, rows]) => [key, label, rows.filter(row => isConfigured(row.model))]).filter(([, , rows]) => rows.length > 0)
    : allModalities;
  const selected = activeModality !== "all" && available.some(([key]) => key === activeModality) ? activeModality : "all";
  const visible = selected === "all" ? available : available.filter(([key]) => key === selected);
  const summaryText = configuredCount > 0
    ? arkText("Official rate catalog · " + configuredCount + " configured models", "官方支持模型费率目录 · 当前已配置 " + configuredCount + " 个模型")
    : arkText("Official rate catalog · No models configured", "官方支持模型费率目录 · 当前尚未配置模型");
  return create(PanelSection, {title: consoleText("rates.title"),
    action: create("div", {className: "console-rate-actions", style: quotaControls},
      create("button", {type: "button", className: "console-button", "data-rate-source-edit": true, disabled: Boolean(disabled),
        onClick: event => { sourceOpener.current = event?.currentTarget || null; setSourceSheetOpen(true); }},
        consoleText("rates.editSource")),
      create("button", {type: "button", className: "console-button", disabled: syncing || disabled, onClick: onSync},
        consoleText(syncing ? "rates.syncing" : "rates.sync")))},
    allModalities.length > 0 && create("div", {className: "console-toolbar", "data-ark-rate-catalog-summary": true},
      create("span", {className: "console-help"}, summaryText),
      typeof Yi !== "undefined" && create(Yi, {to: "/ai-providers", className: "ark-quota-link"}, arkText("Manage models", "去管理模型")),
      configuredCount > 0 && create("div", {className: "ark-category-picker", role: "group", "data-ark-rate-scope-toggle": true, "aria-label": arkText("Model scope", "模型范围")},
        create("button", {type: "button", className: "ark-category-btn", "data-ark-rate-scope": "all",
          "aria-pressed": !filterConfigured, onClick: () => onConfiguredOnlyChange?.(false)}, arkText("All official", "全部官方支持")),
        create("button", {type: "button", className: "ark-category-btn", "data-ark-rate-scope": "configured",
          "aria-pressed": filterConfigured, onClick: () => onConfiguredOnlyChange?.(true)}, arkText("Configured only", "仅看已配置")))),
    allModalities.length > 0 ? create("div", {"data-ark-official-rates": "modalities"},
      available.length > 1 && create("div", {className: "ark-category-picker console-ark-rate-tabs", role: "group", "aria-label": arkText("Modality", "计费模态")},
        create("button", {type: "button", className: "ark-category-btn", "data-ark-rate-tab": "all",
          "aria-pressed": selected === "all", onClick: () => onModalityChange?.("all")}, arkText("All", "全部")),
        available.map(([key, label]) => create("button", {key, type: "button", className: "ark-category-btn",
          "data-ark-rate-tab": key, "aria-pressed": selected === key, onClick: () => onModalityChange?.(key)}, label))),
      visible.length > 0
        ? visible.map(([key, label, rows]) => renderArkModalityTable(key, label, rows, payg, isConfigured))
        : create(PanelNote, null, arkText("None of the configured models match rows in the official rate catalog.", "当前已配置的模型未匹配到官方费率目录中的条目。"))) :
      create("p", {className: "console-help"}, rateText),
    snapshot && create("div", {className: "console-toolbar"},
      snapshot.source && create("a", {href: snapshot.source, target: "_blank", rel: "noopener noreferrer"}, consoleText("rates.source")),
      snapshot.version && create("span", {style: {overflowWrap: "anywhere"}}, snapshot.version),
      snapshot.updated_at && create("span", null, consoleText("rates.publishedAt"), " ", quotaCardStamp(snapshot.updated_at)),
      create(RateCheckStatus, {snapshot})),
    rateResult && create(PanelNote, {error: rateResult.key === "rates.syncFailed"},
      consoleText(rateResult.key) + (rateResult.detail ? " · " + rateResult.detail : "")),
    !rateResult && snapshot?.last_error && create(PanelNote, {error: true},
      consoleText("rates.syncFailed") + " " + snapshot.last_error),
    typeof OfficialRateSourceEditorSheet === "function" && create(OfficialRateSourceEditorSheet, {
      open: sourceSheetOpen,
      onClose: () => setSourceSheetOpen(false),
      fallbackFocus: sourceOpener,
      profiles: sourceProfiles,
      title: consoleText("rates.sourceSheetTitle") + " · " + (payg ? arkText("Ark PAYG", "火山方舟按量（CNY）") : arkText("Ark Agent Plan", "火山方舟套餐（AFP）")),
      onSaved: onSourceSaved
    }));
}

function ArkAllocationEditor({provider, client, current, usage, refresh, onClose, inSheet = false, disabled}) {
  const create = y.createElement;
  const draft = useQuotaDraft(current ?? null, {monthly: current ?? ""});
  const [error, setError] = y.useState("");
  const [busy, setBusy] = y.useState(false);
  const orphan = client.missing;
  const unit = provider.billingUnit || "AFP";
  async function save(event) {
    event.preventDefault();
    if (disabled || busy || draft.stale) return;
    const submitted = event.currentTarget;
    const input = orphan ? "" : draft.values.monthly.trim();
    const amount = quotaNano(input);
    if (input && amount == null) {
      setError(arkText("Enter a non-negative decimal with at most nine fractional digits.", "请输入最多九位小数的非负额度。"));
      return;
    }
    setBusy(true);
    setError("");
    try {
      await op.patch("/ark-upstreams/" + encodeURIComponent(provider.id) + "/allocations/" + encodeURIComponent(client.id),
        {expected_allocation: draft.revision, allocation: input ? quotaDecimal(amount) : null});
      consoleNotify("quota.saved", {}, "success");
      const pending = refresh();
      notifyQuotaChanged();
      await pending;
      if (submitted?.isConnected !== false) onClose();
    } catch (error) {
      setError(error?.data?.error || error?.response?.data?.error || error.message || consoleText("quota.saveFailed"));
      await refresh();
    } finally {
      setBusy(false);
    }
  }
  const pendingNano = usage?.pending != null ? (quotaNano(usage.pending) ?? 0n) : 0n;
  return create("form", {className: inSheet ? "console-editor-form" : "console-form", onSubmit: save, "data-ark-allocation-editor": client.id},
    inSheet && create("div", {className: "console-quota-sheet-meta"},
      create("span", {className: "console-help"}, [client.id, client.tenant_name || client.tenant_id].filter(Boolean).join(" · ")),
      create("span", {className: "console-chip"}, usage ? consoleText("quota.monthlyUsed") + " · " + arkAFP(usage.used ?? "0", unit) : consoleText("quota.usageUnavailable")),
      pendingNano > 0n && create("span", {className: "console-chip"}, consoleText("quota.pendingShort") + " · " + arkAFP(usage.pending, unit))),
    create(QuotaAccessNotice, {client, provider}),
    create("label", {className: "console-field"},
      unit === "CNY" ? arkText("Monthly CNY allocation", "月度 CNY 分配") : arkText("Monthly AFP allocation", "月度 AFP 分配"),
      create("input", {className: "input", inputMode: "decimal", value: orphan ? "" : draft.values.monthly,
        autoFocus: true, disabled: disabled || busy || orphan, onChange: event => {draft.change("monthly", event.target.value); setError("");}})),
    create("p", {className: "console-help"}, arkText("Leave empty to unset. A saved zero blocks paid requests.",
      "留空表示未分配。保存 0 将阻止有费用的请求。")),
    draft.stale && !busy && create(QuotaDraftConflict, {draft, busy, clearError: () => setError(""), latest: current == null ? consoleText("quota.unallocated") : arkAFP(current, unit)}),
    error && !draft.stale && create(PanelNote, {error: true}, error),
    create("div", {className: inSheet ? "console-editor-actions" : "console-toolbar"},
      create("button", {type: "button", className: "console-button", disabled: busy, onClick: onClose}, arkText("Cancel", "取消")),
      create("button", {type: "submit", className: "console-primary", disabled: disabled || busy || draft.stale}, busy ? consoleText("quota.saving") : arkText("Save allocation", "保存分配"))),
    inSheet && !orphan && create("div", {className: "console-quota-navigation"},
      create(Yi, {to: "/usage-history?provider=" + encodeURIComponent(provider.id) + "&client=" + encodeURIComponent(client.id)},
        consoleText("quota.view_this_user_s_request_history"))));
}

function ArkQuotaPage({provider, connected, selection, select, carriedClients}) {
  const create = y.createElement;
  const path = "/ark-upstreams/" + encodeURIComponent(provider.id);
  const state = usePanelRead(path, connected, 10000);
  const directory = usePanelRead("/clients", connected, 10000);
  const [search, setSearch] = y.useState("");
  const [page, setPage] = y.useState(0);
  const [policySheetOpen, setPolicySheetOpen] = y.useState(false);
  const [iamOpen, setIAMOpen] = y.useState(false);
  const [savingIAM, setSavingIAM] = y.useState(false);
  const [checking, setChecking] = y.useState(false);
  const [refreshResult, setRefreshResult] = y.useState(null);
  const [syncingRate, setSyncingRate] = y.useState(false);
  const [rateResult, setRateResult] = y.useState(null);
  const [rateModality, setRateModality] = y.useState("all");
  const [rateConfiguredOnly, setRateConfiguredOnly] = y.useState(false);
  const sheetOpener = y.useRef(null);
  const view = selection?.view || "overall";
  y.useEffect(() => {
    setPage(0); setPolicySheetOpen(false); setIAMOpen(false); setRateModality("all"); setRateConfiguredOnly(false);
  }, [provider.id, selection?.tenant, view === "overall"]);
  const refreshAndNotify = y.useCallback(async () => {
    const pending = state.refresh();
    notifyQuotaChanged();
    return pending;
  }, [state.refresh]);
  const data = state.data;
  const payg = provider.kind === arkPAYG;
  const noManagementKeys = !payg && !!data && !data.management_credentials_configured;
  const blocked = noManagementKeys && data.unknown_quota === "deny";
  const iamResource = blocked && {id: provider.id, raw: {providerID: provider.id, protocol: arkProtocol,
    arkPlan: {"unknown-quota": data.unknown_quota}}};
  const unit = provider.billingUnit || (payg ? "CNY" : "AFP");
  const allocations = data?.allocations || {};
  const monthlyUsage = data?.monthly_usage_unavailable ? null : data?.monthly_usage;
  const monthlyClients = monthlyUsage?.clients || {};
  const allocatedTotal = arkAllocatedTotal(allocations);
  const clients = directory.data?.clients || [];
  const clientIDs = new Set(clients.map(client => client.id));
  const former = arkText("Removed users", "已移除用户");
  const fieldLabel = payg ? arkText("Monthly CNY allocation", "月度 CNY 分配") : arkText("Monthly AFP allocation", "月度 AFP 分配");
  const normalizedProvider = {...provider, unit, billingUnit: unit, fields: [["monthly", "monthly", fieldLabel]]};
  const rawRows = directory.data ? clients.concat(Object.keys(allocations).filter(id => !clientIDs.has(id))
    .map(id => ({id, missing: true, tenant_id: "__removed__", tenant_name: former}))) : [];
  const rows = rawRows.map(client => ({
    ...client,
    policy: Object.hasOwn(allocations, client.id) ? {monthly: allocations[client.id]} : {},
    usage: {monthly: monthlyUsage ? monthlyClients[client.id] ?? {used: "0", pending: "0"} : null}
  }));
  const tenants = new Map(rows.map(client => [client.tenant_id || "default",
    client.tenant_name || client.tenant_id || consoleText("quota.default_tenant")]));
  const term = search.trim().toLowerCase();
  const filtered = rows.filter(client => (!selection?.tenant || (client.tenant_id || "default") === selection.tenant) &&
    [client.id, client.display_name].join(" ").toLowerCase().includes(term));
  const currentPage = Math.min(page, Math.max(0, Math.ceil(filtered.length / 20) - 1));
  const pageRows = filtered.slice(currentPage * 20, currentPage * 20 + 20);
  const {selected, excluded, canSelect, toggleUser, clearSelection, selectionControls, toolbar, showBulk, closeBulk, bulkOpener} =
    useQuotaBulkSelection(provider.id, selection, carriedClients, filtered, Boolean(directory.data));
  const activeClient = view === "detail" && rows.find(client => client.id === selection?.client);
  const edit = (client, opener) => {
    if (opener) sheetOpener.current = opener;
    select({view: "detail", client: client.id});
  };
  const close = () => select({view: "users", client: ""});
  async function refreshQuota() {
    setChecking(true);
    setRefreshResult(null);
    try {
      const response = await op.post(path + "/refresh-quota", {});
      setRefreshResult(response.refresh);
    } catch (error) {
      setRefreshResult({state: "failed", error: error.message});
    } finally {
      const pending = state.refresh();
      notifyQuotaChanged();
      await pending;
      setChecking(false);
    }
  }
  async function syncRate() {
    setSyncingRate(true);
    setRateResult(null);
    try {
      const result = await op.post(path + "/sync-official-rates", {});
      setRateResult(result?.synced ? {key: "rates.synced"} :
        {key: "rates.syncFailed", detail: result?.snapshot?.last_error || result?.error || ""});
    } catch (error) {
      setRateResult({key: "rates.syncFailed", detail: error?.message || ""});
    } finally {
      const pending = state.refresh();
      notifyQuotaChanged();
      await pending;
      setSyncingRate(false);
    }
  }
  const tabButton = (label, active, onClick) => create("button", {type: "button", className: "console-button", onClick, "aria-pressed": active}, label);
  const latest = data?.latest_refresh;
  const statusInfo = (() => {
    if (!data) return {label: consoleText("quota.card.pending"), tone: "warning"};
    if (data.disabled) return {label: consoleText("quota.disabled"), tone: "error"};
    if (blocked) return {label: consoleText("quota.arkBlocked"), tone: "error"};
    if (payg || noManagementKeys) return {label: consoleText("quota.localOnlyMode"), tone: "success"};
    if (data.state === "fresh") return {label: consoleText("quota.card.active"), tone: "success"};
    if (data.state === "inactive") return {label: arkText("Plan unavailable", "套餐不可用"), tone: "error"};
    if (data.state === "stale") return {label: arkText("Expired", "已过期"), tone: "warning"};
    return {label: consoleText("quota.card.pending"), tone: "warning"};
  })();
  const policyBrief = !payg && data ? [
    data.observation?.tier && (arkText("Personal ", "个人版 ") + data.observation.tier),
    data.unknown_quota === "allow"
      ? arkText("Unknown window: local allocations", "未知窗口：按本地分配放行")
      : arkText("Unknown window: block calls", "未知窗口：阻止调用")
  ].filter(Boolean).join(" · ") : "";
  const openPolicy = event => {sheetOpener.current = event.currentTarget; setPolicySheetOpen(true);};
  const summaryAlert = (() => {
    if (blocked) return create("div", {className: "console-status", "data-tone": "error", role: "alert"},
      create("div", null,
        create("strong", null, consoleText("quota.arkBlockedHelp")),
        create("div", {className: "console-toolbar"},
          create("button", {type: "button", className: "console-button", disabled: !connected, onClick: openPolicy},
            consoleText("quota.allowLocal")),
          create("button", {type: "button", className: "console-button", disabled: !connected,
            onClick: event => {sheetOpener.current = event.currentTarget; setIAMOpen(true);}}, consoleText("quota.configureIAM")))));
    if (noManagementKeys) {
      return create(PanelNote, null,
        arkText(
          "This connection has no Volcengine AK/SK, so live upstream quota cannot be monitored (the Ark inference API key alone cannot query subscription usage). Calls work normally under the local monthly AFP allocations. To monitor upstream AFP quota, create a read-only AK/SK at ",
          "此连接未配置火山引擎 AK/SK，暂无法监测上游 AFP 额度（火山方舟推理 API Key 无法查询套餐余额）。模型调用不受影响，本地月度 AFP 分配限额仍然生效。如需监测上游 AFP 额度，请前往 "),
        create("a", {href: arkVolcengineIAMURL, target: "_blank", rel: "noopener noreferrer"},
          arkText("Volcengine Console · API Access Keys", "火山引擎控制台 · API 访问密钥")),
        arkText(
          " (account avatar menu → API Access Keys, not Ark's sidebar \"API Key 管理\") and enter it under API Upstreams → Volcengine Ark → Connections → Edit connection.",
          "（不在火山方舟左侧「API Key 管理」中，也可点击右上角账号头像 →「API 访问密钥」）创建只读 AK/SK，再填入「API 上游配置 → 火山方舟 Ark → 连接配置 → 编辑连接」。"));
    }
    if (checking) return create(PanelNote, null, arkText("Refreshing Ark quota…", "正在刷新 Ark 额度…"));
    if (refreshResult) {
      return create(PanelNote, {error: refreshResult.state === "failed"},
        refreshResult.state === "succeeded" ? arkText("This refresh succeeded", "本次刷新成功") :
          arkText("This refresh failed", "本次刷新失败") + " · " + refreshResult.error);
    }
    if (!payg && latest?.state === "failed") {
      return create(PanelNote, {error: true},
        arkText("Latest refresh failed", "最近刷新失败") + " · " + arkStamp(latest.checked_at) + " · " + latest.error);
    }
    return null;
  })();
  const bulkState = {
    allocations,
    policy: {},
    assessment: {dimensions: [{dimension: "monthly", upstream_capacity: data?.observation?.monthly?.Quota ?? null}]}
  };
  return create(y.Fragment, null,
    create("nav", {className: "console-tabs", "aria-label": consoleText("quota.viewLabel", {provider: provider.name})},
      tabButton(consoleText("quota.plan_limits"), view === "overall", () => select({view: "overall", client: ""})),
      tabButton(consoleText("quota.user_allocation"), view !== "overall", () => select({view: "users", client: ""}))),
    state.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
    !data && state.pending && create(PanelNote, null, consoleText("quota.loading_quota_status")),
    data && view === "overall" && create(y.Fragment, null,
      create(QuotaSummaryBar, {
        statusLabel: statusInfo.label,
        statusTone: statusInfo.tone,
        modeLabel: payg ? arkText("Pay as you go (CNY)", "按量（CNY）") : arkText("Plan (AFP)", "套餐（AFP）"),
        connectionLabel: data.provider_name || provider.name,
        connectionTo: "/ai-providers",
        policySummary: policyBrief,
        actions: !payg ? create(y.Fragment, null,
          create("button", {type: "button", className: "console-button",
            disabled: checking || !connected || !data || data.disabled || noManagementKeys,
            title: noManagementKeys ? arkText("Add read-only IAM AK/SK to the connection to refresh upstream quota.", "请在连接上填写只读 IAM AK/SK 后刷新上游额度。") : undefined,
            onClick: refreshQuota}, consoleText("quota.refresh_quota")),
          create("button", {type: "button", className: "console-primary", disabled: !connected || !data || data.disabled,
            onClick: openPolicy},
            consoleText("quota.editPlanLimits"))) : null,
        alert: summaryAlert
      }),
      !payg && !noManagementKeys
        ? create(PanelSection, {title: consoleText("quota.quotaWindows"),
            action: create(Yi, {to: quotaProviderURL(provider.id, {view: "users"})}, consoleText("quota.allocate_to_users"))},
            create(ArkQuotaWindows, {data, unit}))
        : create(PanelSection, {title: consoleText("quota.localMonthlyQuota"),
            action: create(Yi, {to: quotaProviderURL(provider.id, {view: "users"})}, consoleText("quota.allocate_to_users"))},
            create("div", {className: "console-metrics"},
              create("div", {className: "console-metric"},
                create("span", {className: "console-help"}, consoleText("quota.totalAllocated")),
                create("strong", null, arkAFP(allocatedTotal, unit))),
              create("div", {className: "console-metric"},
                create("span", {className: "console-help"}, consoleText("quota.monthlyUsed")),
                create("strong", null, monthlyUsage ? arkAFP(monthlyUsage.total?.used ?? "0", unit) : consoleText("quota.usageUnavailable"))),
              create("div", {className: "console-metric"},
                create("span", {className: "console-help"}, consoleText("quota.monthlyPending")),
                create("strong", null, monthlyUsage ? arkAFP(monthlyUsage.total?.pending ?? "0", unit) : consoleText("quota.usageUnavailable"))),
              create("div", {className: "console-metric"},
                create("span", {className: "console-help"}, consoleText("quota.monthlyReset")),
                create("time", {dateTime: monthlyUsage?.month_reset || undefined}, monthlyUsage?.month_reset ? arkStamp(monthlyUsage.month_reset) : arkText("1st of each month 00:00", "每月 1 日 00:00"))))),
      create(ArkOfficialRatesCard, {rate: data.rate, modalityRates: data.modality_rates, snapshot: data.latest_rate_check, payg,
        syncing: syncingRate, rateResult, disabled: !connected || !data || data.disabled, onSync: syncRate,
        onSourceSaved: state.refresh,
        activeModality: rateModality, onModalityChange: setRateModality,
        configuredModels: arkConfiguredModelNames(provider, data),
        configuredOnly: rateConfiguredOnly, onConfiguredOnlyChange: setRateConfiguredOnly}),
      create("details", {className: "console-diagnostics"},
        create("summary", null, consoleText("quota.diagnostics")),
        !payg && !noManagementKeys && create("p", null, latest?.state === "succeeded"
          ? arkText("Latest refresh succeeded", "最近刷新成功") + " · " + arkStamp(latest.checked_at)
          : latest?.state === "failed"
            ? arkText("Latest refresh failed", "最近刷新失败") + " · " + arkStamp(latest.checked_at) + " · " + latest.error
            : arkText("Quota has not been refreshed yet", "尚未刷新额度")),
        !payg && create("p", null, data.unknown_quota === "allow"
          ? arkText("If an admission window is unknown or expired, local allocations and other valid windows still apply.", "准入窗口未知或过期时，仍按本地分配和其他有效准入窗口限额。")
          : arkText("Calls are blocked if either admission window is unknown or expired.", "任一准入窗口未知或过期时，当前策略阻止调用。")),
        data.base_url && create("p", null, "Base URL: " + data.base_url)),
      blocked && create(QuotaEditorSheet, {
        open: iamOpen, closeDisabled: savingIAM, onClose: () => setIAMOpen(false), fallbackFocus: sheetOpener,
        title: consoleText("quota.configureIAM") + " · " + provider.name
      }, iamOpen && create(ArkUpstreamEditor, {
        resource: iamResource,
        iamOnly: true, mutating: savingIAM || !connected,
        onSubmit: async patch => {
          if (savingIAM || !connected) return;
          setSavingIAM(true);
          try {
            await saveArkWorkbench(patch, undefined, iamResource);
            setIAMOpen(false);
            consoleNotify("quota.saved", {}, "success");
            await refreshAndNotify();
          } finally {setSavingIAM(false);}
        }
      })),
      !payg && create(QuotaEditorSheet, {
        open: policySheetOpen,
        onClose: () => setPolicySheetOpen(false),
        fallbackFocus: sheetOpener,
        title: consoleText("quota.editPlanLimits") + " · " + provider.name
      }, policySheetOpen && create(ArkPolicyEditor, {provider, data, refresh: state.refresh, onClose: () => setPolicySheetOpen(false)}))),
    data && view !== "overall" && create(PanelSection, {title: consoleText("quota.user_allocation"),
      action: create(Yi, {to: "/clients"}, consoleText("quota.manage_tenants_and_users"))},
      statusInfo.tone !== "success" && create("div", {className: "console-quota-setup"},
        create("div", {className: "console-status", "data-tone": statusInfo.tone, role: "status"}, statusInfo.label),
        create(Yi, {to: quotaProviderURL(provider.id)}, consoleText("quota.plan_limits"))),
      directory.error && create(PanelNote, {error: true}, consoleText("users.providerReadFailed")),
      directory.data && create(y.Fragment, null,
        create("div", {className: "console-toolbar console-list-filters"},
          create("label", {className: "console-field"}, consoleText("quota.tenant"),
            create("select", {className: "input", value: selection?.tenant || "", "aria-label": consoleText("quota.tenant_for_quota_users"), onChange: event => {
              setPage(0); clearSelection(); select({view: "users", tenant: event.target.value, client: ""});
            }}, create("option", {value: ""}, consoleText("quota.all_tenants")),
            [...tenants].map(([id, name]) => create("option", {key: id, value: id}, name)))),
          create("label", {className: "console-field"}, consoleText("quota.search_users"),
            create("input", {className: "input", value: search, onChange: event => {setSearch(event.target.value); setPage(0); clearSelection();},
              placeholder: consoleText("quota.name_or_client_id")})),
          selectionControls),
        toolbar,
        create("p", {className: "console-help"}, arkText("Local user allocations reset on the first day of each calendar month (Beijing time). Leave empty to unset; saving 0 blocks paid requests.",
          "本地用户额度按北京时间自然月计算，每月 1 日重置。留空表示未分配，保存 0 将阻止有费用的请求。")),
        view === "detail" && !activeClient && create(PanelNote, {error: true}, consoleText("quota.clientNotFound")),
        !filtered.length ? create("div", {className: "console-empty"}, consoleText("quota.no_users_match_change_the_tenant_or_search_criteria")) :
          create(ManagedClientTable, {provider: normalizedProvider, clients: pageRows, checked: selected, toggle: toggleUser, canSelect, onEdit: edit}),
        create(ConsolePagination, {page: currentPage, total: filtered.length, onChange: setPage}),
        create(QuotaEditorSheet, {
          open: Boolean(activeClient),
          onClose: close,
          fallbackFocus: sheetOpener,
          title: activeClient ? consoleText("quota.edit") + (activeClient.display_name || activeClient.id) : arkText("Edit allocation", "编辑分配")
        }, activeClient && create(ArkAllocationEditor, {
          key: activeClient.id,
          provider: normalizedProvider,
          client: activeClient,
          current: Object.hasOwn(allocations, activeClient.id) ? allocations[activeClient.id] : null,
          disabled: !connected || state.error || directory.error,
          usage: activeClient.usage.monthly,
          refresh: state.refresh,
          onClose: close,
          inSheet: true
        })),
        create(QuotaEditorSheet, {
          open: showBulk,
          onClose: closeBulk,
          fallbackFocus: bulkOpener,
          title: consoleText("quota.bulkTitle") + " · " + provider.name
        }, showBulk && create(BulkQuotaEditor, {
          key: provider.id + ":" + (selection?.tenant || "") + ":" + search,
          provider: normalizedProvider,
          clients: rows,
          selected, excluded,
          state: bulkState,
          refresh: refreshAndNotify,
          clearSelection,
          disabled: !connected || state.error || directory.error,
          inSheet: true,
          onClose: closeBulk
        })))));
}
