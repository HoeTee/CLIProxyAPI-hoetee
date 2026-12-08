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
  return "/quota?" + new URLSearchParams({provider: id});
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

// arkPlanQuotaShown is the policy that applies after the save: clearing management keys without an explicit
// policy falls back to allow, exactly like the server does when no management credential is configured.
function arkPlanQuotaShown(original, draft) {
  return draft.clearManagement ? original.explicitQuota || "allow" : draft.unknownQuota;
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
  if (draft.unknownQuota !== original.unknownQuota || (writesCredentials && arkPlanQuotaShown(original, draft) !== original.explicitQuota)) {
    patch["unknown-quota"] = arkPlanQuotaShown(original, draft);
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

function ArkUpstreamEditor({resource, resources = [], family: initialFamily, modelIndex, formId, mutating, onSubmit, onDirtyChange}) {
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
  const original = arkConnectionDraft(protocol, settings ? entry : undefined);
  const draft = drafts[protocol] || original;
  const plan = protocol === arkProtocol ? arkPlanPatch(original, draft) : {};
  const connectionPatch = settings && {...arkConnectionPatch(original, draft),
    ...(Object.keys(plan).length ? {"ark-plan": plan} : {})};
  const model = modelDrafts[operation?.id] || {
    name: operation?.id === savedOperation?.id ? saved?.name || "" : operation?.model || "",
    alias: saved?.alias || "",
  };
  const dirty = Object.keys(settings ? connectionPatch : drafts).length > 0 || Object.keys(modelDrafts).length > 0 || remove ||
    (editing && operation?.id !== savedOperation?.id);
  y.useEffect(() => { onDirtyChange?.(dirty); }, [dirty, onDirtyChange]);
  y.useEffect(() => { modelError.current?.scrollIntoView({block: "nearest"}); }, [error]);

  const field = (title, value, onChange, props = {}) => create("label", {className: "console-field"},
    title, create("input", {className: "input", value, disabled: mutating,
      onChange: event => onChange(event.target.value), ...props}));
  const set = (key, value) => setDrafts(old => ({...old, [protocol]: {...(old[protocol] || original), [key]: value}}));
  const setModel = (key, value) => {
    setError("");
    setModelDrafts(old => ({...old, [operation.id]: {...model, [key]: value}}));
  };
  const billingChoice = create("label", {className: "console-field"}, arkText("Billing mode", "计费方式"),
    create("select", {className: "input", value: mode, disabled: mutating, "data-ark-billing": true,
      "aria-label": arkText("Billing mode", "计费方式"), onChange: event => {setMode(event.target.value); setError("");}},
      [arkProtocol, arkPAYG].map(id => create("option", {key: id, value: id}, arkBillingLabel(id)))));
  const keySaved = settings && entry.arkPrimaryKeySaved;
  const managementSaved = settings && entry.arkManagementKeySaved;
  const secretField = (title, value, onChange, attributes) => create("label", {className: "console-field"}, title,
    create("input", {className: "input", type: "password", value, disabled: mutating, autoComplete: "new-password",
      onChange: event => onChange(event.target.value), ...attributes}));
  const toggleManagement = (key, value) => setDrafts(old => ({
    ...old, [protocol]: {...(old[protocol] || original), [key]: value, ...(key === "replaceManagement" && !value ? {accessKey: "", secretKey: ""} : {})},
  }));
  // Upstream quota settings are optional: the inference key alone runs every model under local allocations.
  const management = protocol === arkProtocol && create("details", {className: "console-form", "data-ark-management": true},
    create("summary", null, arkText("Upstream quota settings (optional)", "上游额度查询设置（可选）")),
    create("p", {className: "console-help"},
      arkText(
        "The inference API key alone runs every model under the local monthly AFP allocations. To monitor live upstream AFP quota in Quotas and Allocations, create a read-only Volcengine AK/SK (separate from Ark's sidebar \"API Key 管理\") at ",
        "仅填写推理 API Key 即可正常调用所有模型（按本地月度 AFP 分配限额）。如需在「额度与分配」监测上游 AFP 额度，需使用火山引擎账号的 AK/SK（不在火山方舟左侧「API Key 管理」中），请前往 "),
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
        create("option", {value: "deny"}, arkText("Block calls", "阻止调用")))));
  const submit = async event => {
    event.preventDefault();
    setError("");
    try {
      const models = reused?.raw.arkModels || [];
      const row = operation && {...saved, name: model.name.trim(), alias: model.alias.trim(),
        operations: saved && operation.id === savedOperation?.id ? saved.operations : [operation.id]};
      if (operation && !remove && arkDuplicateModel(models, modelIndex, row, operation.id)) {
        setError(arkText("This connection already publishes this public alias for the same operation.",
          "此连接已为相同操作发布相同的公开别名。"));
        return;
      }
      if (arkPlanIncomplete(draft)) {
        setError(arkText("Enter both the IAM Access Key and Secret Key, or leave both empty.", "请同时填写 IAM Access Key 和 Secret Key，或两者均留空。"));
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

  return create("form", {id: formId, className: "console-provider-editor console-form", onSubmit: submit,
    "data-ark-model-editor": operation ? true : undefined},
    !settings && !editing && create(ArkCategoryPicker, {family, disabled: mutating,
      emptyLabel: modelIndex === undefined ? () => arkText("Connection only", "仅连接") : undefined,
      onChange: id => { setFamily(id); setError(""); }}),
    operation && create("label", {className: "console-field"}, arkText("Operation", "操作"),
      create("select", {className: "input", value: operation.id, disabled: mutating || remove, "data-ark-operation": true,
        "aria-label": arkText("Operation", "操作"),
        onChange: event => {
          setOperationIDs(old => ({...old, [family]: event.target.value}));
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
      create("datalist", {id: arkModelSuggestions},
        (operation.models || [operation.model]).map(name => create("option", {key: name, value: name}))),
      field(consoleText("providers.rawModel"), model.name, value => setModel("name", value),
        {required: true, pattern: ".*\\S.*", disabled: mutating || remove, "data-ark-upstream-id": true, list: arkModelSuggestions}),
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

function ArkQuotaWindows({data}) {
  const create = y.createElement;
  const observation = data.observation;
  const state = {
    fresh: arkText("Valid", "有效"), stale: arkText("Expired", "已过期"),
    unknown: arkText("Unknown", "未知"),
    inactive: arkText("Plan unavailable", "套餐不可用"),
  }[data.state];
  const windows = [
    ["daily", arkText("Upstream daily AFP", "上游日额度"), true],
    ["monthly", arkText("Upstream monthly AFP", "上游月额度"), true],
    ["weekly", arkText("Upstream weekly AFP", "上游周额度"), false],
    ["five_hour", arkText("Upstream five-hour AFP", "上游五小时额度"), false],
  ];
  const cards = windows.map(([key, title, admission]) => {
    const window = observation[key];
    const quota = window?.Quota == null ? null : quotaNano(window.Quota);
    const used = window?.Used == null ? null : quotaNano(window.Used);
    const remaining = quota == null || used == null ? null : quotaDecimal(quota > used ? quota - used : 0n);
    return {key, title, reason: admission ? arkText("Used for admission", "用于调用准入") : arkText("Reference only", "仅供参考"),
      rows: [
        {id: "used", label: "ark.used", value: arkAFP(window?.Used)},
        {id: "remaining", label: "ark.remaining", value: arkAFP(remaining)},
        {id: "total", label: "ark.total", value: arkAFP(window?.Quota)},
        {id: "reset", label: "quota.card.reset", value: arkStamp(window?.ResetTime)},
      ]};
  });
  const latest = data.latest_refresh;
  return create(y.Fragment, null,
    create("p", {role: "status", "data-ark-snapshot": data.state},
      [state, data.disabled && arkText("Provider disabled", "供应商已停用"),
        observation.tier && arkText("Personal ", "个人版 ") + observation.tier, observation.plan_status,
        arkText("Plan ends", "套餐到期") + " " + arkStamp(observation.plan_ends_at),
        arkText("Snapshot collected (Beijing time)", "快照采集时间（北京时间）") + " " + arkStamp(observation.collected_at)].filter(Boolean).join(" · ")),
    latest?.state === "failed" ? create(PanelNote, {error: true},
      arkText("Latest refresh failed", "最近刷新失败") + " · " + arkStamp(latest.checked_at) + " · " + latest.error) :
      create("p", {className: "console-help"}, latest?.state === "succeeded" ?
        arkText("Latest refresh succeeded", "最近刷新成功") + " · " + arkStamp(latest.checked_at) :
        arkText("Quota has not been refreshed yet", "尚未刷新额度")),
    create(PanelNote, null, data.unknown_quota === "allow" ?
      arkText("If an admission window is unknown or expired, the local allocation and any valid admission windows still apply.",
        "准入窗口未知或过期时，仍按本地分配和其他有效准入窗口限额。") :
      arkText("The configured policy blocks calls if either admission window is unknown or expired.",
        "任一准入窗口未知或过期时，当前策略阻止调用。")),
    create(QuotaCards, {cards}),
    create("p", {className: "console-help"}, arkRateText(data.rate)));
}

consoleRegisterRows({
  "ark.used": ["Upstream used", "上游已用", "上游已用", "Использовано"],
  "ark.remaining": ["Remaining", "剩余", "剩餘", "Осталось"],
  "ark.total": ["Total", "总额", "總額", "Всего"],
});

function ArkAllocationEditor({provider, client, current, refresh, onClose}) {
  const create = y.createElement;
  const [value, setValue] = y.useState(current ?? "");
  const [error, setError] = y.useState("");
  const [busy, setBusy] = y.useState(false);
  const orphan = client.missing;
  const unit = provider.billingUnit || "AFP";
  async function save(event) {
    event.preventDefault();
    const input = value.trim();
    const amount = quotaNano(input);
    if (input && amount == null) {
      setError(arkText("Enter a non-negative decimal with at most nine fractional digits.", "请输入最多九位小数的非负额度。"));
      return;
    }
    setBusy(true);
    setError("");
    try {
      await op.patch("/ark-upstreams/" + encodeURIComponent(provider.id) + "/allocations/" + encodeURIComponent(client.id),
        {expected_allocation: current ?? null, allocation: input ? quotaDecimal(amount) : null});
      await refresh();
      onClose();
    } catch (error) {
      setError(error.message || consoleText("quota.saveFailed"));
      await refresh();
    } finally {
      setBusy(false);
    }
  }
  return create("form", {className: "console-form", onSubmit: save, "data-ark-allocation-editor": client.id},
    create("label", {className: "console-field"}, (client.display_name || client.id) + " · " +
      (unit === "CNY" ? arkText("Monthly CNY allocation", "月度 CNY 分配") : arkText("Monthly AFP allocation", "月度 AFP 分配")),
      create("input", {className: "input", inputMode: "decimal", value: value === "" || orphan ? "" : value,
        autoFocus: true, disabled: busy || orphan, onChange: event => setValue(event.target.value)})),
    create("p", {className: "console-help"}, arkText("Leave empty to unset. A saved zero blocks paid requests.",
      "留空表示未分配。保存 0 将阻止有费用的请求。")),
    create("div", {className: "console-toolbar"},
      create("button", {type: "submit", className: "console-button", disabled: busy}, arkText("Save allocation", "保存分配")),
      create("button", {type: "button", className: "console-button", disabled: busy, onClick: onClose}, arkText("Cancel", "取消"))),
    error && create(PanelNote, {error: true}, error));
}

function ArkQuotaPage({provider, connected, selection, select}) {
  const create = y.createElement;
  const path = "/ark-upstreams/" + encodeURIComponent(provider.id);
  const state = usePanelRead(path, connected, 10000);
  const directory = usePanelRead("/clients", connected, 10000);
  const [search, setSearch] = y.useState("");
  const [page, setPage] = y.useState(0);
  const [editing, setEditing] = y.useState(null);
  const [checking, setChecking] = y.useState(false);
  const [refreshResult, setRefreshResult] = y.useState(null);
  const [syncingRate, setSyncingRate] = y.useState(false);
  const [rateResult, setRateResult] = y.useState(null);
  const data = state.data;
  const payg = provider.kind === arkPAYG;
  // Without management credentials the connection runs on local allocations only, so there is no upstream quota to refresh.
  const noManagementKeys = !payg && !!data && !data.management_credentials_configured;
  const unit = provider.billingUnit || (payg ? "CNY" : "AFP");
  const allocations = data?.allocations || {};
  const clients = directory.data?.clients || [];
  const clientIDs = new Set(clients.map(client => client.id));
  const former = arkText("Removed users", "已移除用户");
  const rows = directory.data ? clients.concat(Object.keys(allocations).filter(id => !clientIDs.has(id))
    .map(id => ({id, missing: true, tenant_id: "__removed__", tenant_name: former}))) : [];
  const tenants = new Map(rows.map(client => [client.tenant_id, client.tenant_name || client.tenant_id]));
  const term = search.trim().toLowerCase();
  const filtered = rows.filter(client => (!selection.tenant || client.tenant_id === selection.tenant) &&
    [client.id, client.display_name].join(" ").toLowerCase().includes(term));
  const currentPage = Math.min(page, Math.max(0, Math.ceil(filtered.length / 20) - 1));
  const columns = [consoleText("quota.user"), consoleText("quota.tenant"),
    arkText("Monthly allocation", "月度分配"), consoleText("quota.actions")];
  const activeClient = rows.find(client => client.id === selection.client);
  const edit = client => {
    setEditing({id: client.id, expected: Object.hasOwn(allocations, client.id) ? allocations[client.id] : null});
    select({client: client.id});
  };
  const close = () => {setEditing(null); select({client: ""});};
  async function refreshQuota() {
    setChecking(true);
    setRefreshResult(null);
    try {
      const response = await op.post(path + "/refresh-quota", {});
      setRefreshResult(response.refresh);
    } catch (error) {
      setRefreshResult({state: "failed", error: error.message});
    } finally {
      await state.refresh();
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
      await state.refresh();
      setSyncingRate(false);
    }
  }
  return create(y.Fragment, null,
    create(PanelSection, {title: provider.name + " · " + (payg ? arkText("PAYG / CNY", "按量 / CNY") : arkText("Upstream AFP quota", "上游 AFP 额度")),
      action: create("div", {className: "console-toolbar"},
        !payg && create("button", {type: "button", className: "console-button",
          disabled: checking || !connected || !data || data.disabled || noManagementKeys,
          title: noManagementKeys ? arkText("Add read-only IAM AK/SK to the connection to refresh upstream quota.", "请在连接上填写只读 IAM AK/SK 后刷新上游额度。") : undefined,
          onClick: refreshQuota}, arkText("Refresh quota", "刷新额度")),
        create("button", {type: "button", className: "console-button", disabled: syncingRate || !connected || !data || data.disabled,
          onClick: syncRate}, consoleText(syncingRate ? "rates.syncing" : "rates.sync")))},
      noManagementKeys && create(PanelNote, null,
        arkText(
          "This connection has no Volcengine AK/SK, so live upstream quota cannot be monitored (the Ark inference API key alone cannot query subscription usage). Calls work normally under the local monthly AFP allocations. To monitor upstream AFP quota, create a read-only AK/SK at ",
          "此连接未配置火山引擎 AK/SK，暂无法监测上游 AFP 额度（火山方舟推理 API Key 无法查询套餐余额）。模型调用不受影响，本地月度 AFP 分配限额仍然生效。如需监测上游 AFP 额度，请前往 "),
        create("a", {href: arkVolcengineIAMURL, target: "_blank", rel: "noopener noreferrer"},
          arkText("Volcengine Console · API Access Keys", "火山引擎控制台 · API 访问密钥")),
        arkText(
          " (account avatar menu → API Access Keys, not Ark's sidebar \"API Key 管理\") and enter it under API Upstreams → Volcengine Ark → Connections → Edit connection.",
          "（不在火山方舟左侧「API Key 管理」中，也可点击右上角账号头像 →「API 访问密钥」）创建只读 AK/SK，再填入「API 上游配置 → 火山方舟 Ark → 连接配置 → 编辑连接」。")),
      checking && create(PanelNote, null, arkText("Refreshing Ark quota…", "正在刷新 Ark 额度…")),
      rateResult && create(PanelNote, {error: rateResult.key === "rates.syncFailed"},
        consoleText(rateResult.key) + (rateResult.detail ? " · " + rateResult.detail : "")),
      refreshResult && create(PanelNote, {error: refreshResult.state === "failed"},
        refreshResult.state === "succeeded" ? arkText("This refresh succeeded", "本次刷新成功") :
          arkText("This refresh failed", "本次刷新失败") + " · " + refreshResult.error),
      state.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
      !data && state.pending && create(PanelNote, null, consoleText("quota.loading_quota_status")),
      data && (payg ? create(PanelNote, null, arkEmbeddingRateText(data.rate)) :
        noManagementKeys ? create("p", {className: "console-help"}, arkRateText(data.rate)) :
          create(ArkQuotaWindows, {data}))),
    create(PanelSection, {title: payg ? arkText("Monthly CNY allocations", "月度 CNY 分配") : arkText("Monthly AFP allocations", "月度 AFP 分配"),
      action: create(Yi, {to: "/clients"}, consoleText("quota.manage_tenants_and_users"))},
      create("p", {className: "console-help"}, arkText("Local user allocations reset on the first day of each calendar month (Beijing time).",
        "本地用户额度按北京时间自然月计算，每月 1 日重置。")),
      directory.error && create(PanelNote, {error: true}, consoleText("users.providerReadFailed")),
      directory.data && data && create(y.Fragment, null,
        create("div", {className: "console-toolbar"},
          create("label", {className: "console-field"}, consoleText("quota.tenant"),
            create("select", {className: "input", value: selection.tenant, onChange: event => {
              setPage(0); setEditing(null); select({tenant: event.target.value, client: ""});
            }}, create("option", {value: ""}, consoleText("quota.all_tenants")),
            [...tenants].map(([id, name]) => create("option", {key: id, value: id}, name)))),
          create("label", {className: "console-field"}, consoleText("quota.search_users"),
            create("input", {className: "input", value: search, onChange: event => {setSearch(event.target.value); setPage(0);},
              placeholder: consoleText("quota.name_or_client_id")}))),
        activeClient && editing?.id === activeClient.id && create(ArkAllocationEditor, {key: activeClient.id,
          provider, client: activeClient, current: editing.expected, refresh: state.refresh, onClose: close}),
        !filtered.length ? create(PanelNote, null, consoleText("quota.no_users_match_change_the_tenant_or_search_criteria")) :
          create("div", {className: "console-table-wrap"}, create("table", {className: "console-table",
            "aria-label": consoleText("quota.providerLabel", {provider: provider.name})},
            create("thead", null, create("tr", null, columns.map(label => create("th", {key: label, scope: "col"}, label)))),
            create("tbody", null, filtered.slice(currentPage * 20, currentPage * 20 + 20).map(client => create("tr", {key: client.id, "data-client": client.id},
              create("td", {"data-label": columns[0]}, create("strong", null, client.display_name || client.id),
                client.display_name && client.display_name !== client.id && create("small", null, client.id),
                client.disabled && create("small", null, arkText("User disabled", "用户已停用")),
                client.allowed_providers?.length > 0 && !client.allowed_providers.includes(provider.id) &&
                  create("small", null, arkText("Provider access denied", "无此供应商调用权限"))),
              create("td", {"data-label": columns[1]}, client.tenant_name || client.tenant_id),
              create("td", {"data-label": columns[2]}, Object.hasOwn(allocations, client.id) ? arkAFP(allocations[client.id], unit) : arkText("Unallocated", "未分配")),
              create("td", {"data-label": columns[3]}, create("button", {type: "button", className: "console-button", disabled: !connected || state.error,
                onClick: () => edit(client)}, arkText("Edit allocation", "编辑分配")))))))),
        create(ConsolePagination, {page: currentPage, total: filtered.length, onChange: setPage}))));
}
