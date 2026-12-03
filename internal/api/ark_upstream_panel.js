const arkModel = "doubao-seedream-5.0-flash";
const arkBaseURL = "https://ark.cn-beijing.volces.com/api/plan/v3";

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

function arkSheetTitle({mode, modelIndex}) {
  if (modelIndex === -1) return arkText("Add Ark model", "添加 Ark 模型");
  if (modelIndex !== undefined) return mode === "detail" ? arkText("Test Ark model", "测试 Ark 模型") :
    arkText("Edit Ark model", "编辑 Ark 模型");
  return mode === "create" ? arkText("Add Ark connection", "添加 Ark 连接") : arkText("Edit Ark connection", "编辑 Ark 连接");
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

const arkOperations = [{
  id: "image-generation", family: "image", label: () => arkText("Image generation", "图片生成"),
  familyLabel: () => arkText("Image", "图片"), model: arkModel,
  Probe: ArkImageProbe,
}, ...arkEmbeddingOperations, arkVideoOperation, ...arkAudioOperations];

function ArkResourceList({resources, disabled, onCreate, onEdit, onModel, onDelete, onToggle}) {
  useConsoleLocale();
  const create = y.createElement;
  const [family, setFamily] = y.useState("");
  const families = new Map(arkOperations.map(item => [item.family, item.familyLabel()]));
  return create("div", {className: "console-form ark-resources", "data-ark-resources": true},
    create("div", {className: "console-toolbar"},
      create("button", {type: "button", className: "btn", disabled, onClick: onCreate},
        arkText("Add Ark connection", "添加 Ark 连接")),
      resources.length > 0 && create("label", {className: "console-field"}, arkText("Capability", "能力"),
        create("select", {className: "input", value: family, onChange: event => setFamily(event.target.value)},
          create("option", {value: ""}, arkText("All capabilities", "全部能力")),
          [...families].map(([id, label]) => create("option", {key: id, value: id}, label))))),
    resources.length === 0 && create(PanelNote, null, arkText("No Ark connections to display.", "没有可显示的 Ark 连接。")),
    resources.map(resource => create(ArkConnectionResources, {key: resource.id, resource, family, disabled, onEdit, onModel, onDelete, onToggle})));
}

function ArkConnectionResources({resource, family, disabled, onEdit, onModel, onDelete, onToggle}) {
  const create = y.createElement;
  const {raw: entry} = resource;
  const payg = entry.protocol === arkPAYG;
  const {data} = usePanelRead("/ark-upstreams/" + encodeURIComponent(resource.id), !!entry.providerID && !entry.disabled);
  const action = (label, run, blocked = false) => create("button", {type: "button", className: "btn",
    disabled: disabled || blocked, onClick: run}, label);
  return create(PanelSection, {title: entry.name,
    action: create("div", {className: "console-toolbar"},
      action(arkText("Edit connection", "编辑连接"), () => onEdit(resource)),
      action(arkText("Add model", "添加模型"), () => onModel(resource, -1, "edit")),
      action(entry.disabled ? arkText("Enable", "启用") : arkText("Disable", "停用"), () => onToggle(resource, !entry.disabled)),
      action(arkText("Delete connection", "删除连接"), () => onDelete(resource)))},
    create("div", {className: "console-toolbar"},
      create("span", {className: "console-help"}, entry.disabled ? arkText("Disabled", "已停用") : arkText("Enabled", "已启用")),
      payg && create("span", {className: "console-help"}, arkText("PAYG / CNY", "按量 / CNY")),
      entry.providerID && create(Yi, {to: arkQuotaLink(entry.providerID)}, payg ?
        arkText("Manage CNY allocations", "管理 CNY 分配") : arkText("Manage AFP allocations", "管理 AFP 分配"))),
    !entry.arkModels?.length && create(PanelNote, null, arkText("No models configured.", "尚未配置模型。")),
    entry.arkModels?.map((model, index) => {
      const operations = arkOperations.filter(operation => (!family || operation.family === family) &&
        modelOperations(model).includes(operation.id));
      if (!operations.length) return null;
      const image = operations.some(operation => operation.id === "image-generation");
      const audio = operations.some(operation => operation.family === "audio");
      const video = operations.some(operation => operation.id === "video-generation");
      return create("div", {key: index, className: "ark-model-row", "data-ark-model": modelPublicName(entry.prefix, model)},
        create("div", null,
          create("strong", null, modelPublicName(entry.prefix, model)),
          create("div", {className: "console-help"}, consoleText("providers.rawModel") + " " + model.name),
          create("div", {className: "console-help"}, operations.map(operation => operation.label()).join(" · "))),
        create("span", {className: "console-help"}, entry.disabled ? arkText("Disabled", "已停用") :
          payg && data ? arkEmbeddingRateText(data.rate) : image && data ? arkRateText(data.rate) : video && data ? arkVideoRateText(data.video_rate, model.name) : audio && data ? arkAudioRateText(data.audio_rates?.[model.name], model.name) : arkText("Configured", "已配置")),
        create("div", {className: "console-toolbar"},
          action(arkText("Edit model", "编辑模型"), () => onModel(resource, index, "edit")),
          action(arkText("Test model", "测试模型"), () => onModel(resource, index, "detail"), entry.disabled)));
    }));
}

function ArkConnectionEditor({resource, formId, mutating, onSubmit, onDirtyChange}) {
  useConsoleLocale();
  const create = y.createElement;
  const saved = resource?.raw;
  const plan = saved?.arkPlan;
  const billing = saved?.arkPAYG;
  const [initial] = y.useState(() => ({
    name: saved?.name || "", base: saved?.baseUrl || arkBaseURL, prefix: saved?.prefix || "",
    disabled: saved?.disabled || false, protocol: saved?.protocol || arkProtocol,
    account: billing?.["account-id"] || plan?.["account-id"] || "",
    accessEnv: plan?.["access-key-env"] || "", secretEnv: plan?.["secret-key-env"] || "",
    unknown: plan?.["unknown-quota"] || "deny", ttl: plan?.["snapshot-ttl-seconds"] || "",
    keys: saved?.apiKeyEntries?.length ? saved.apiKeyEntries : [{apiKey: ""}],
  }));
  const [draft, setDraft] = y.useState(initial);
  const payg = draft.protocol === arkPAYG;
  const [error, setError] = y.useState("");
  const dirty = draft !== initial;
  y.useEffect(() => { onDirtyChange?.(dirty); }, [dirty, onDirtyChange]);
  const set = (key, value) => setDraft(old => ({...old, [key]: value}));
  const input = (key, title, props = {}) => create("label", {className: "console-field"},
    title, create("input", {className: "input", value: draft[key], disabled: mutating,
      onChange: event => set(key, event.target.value), ...props}));
  const submit = async event => {
    event.preventDefault();
    setError("");
    try {
      await onSubmit({
        protocol: draft.protocol, name: draft.name, prefix: draft.prefix, disabled: draft.disabled,
        "base-url": draft.base,
        "api-key-entries": draft.keys.map(key => ({"api-key": key.apiKey, "proxy-url": key.proxyUrl, weight: key.weight})),
        ...(payg ? {"ark-payg": {"account-id": draft.account}} : {"ark-plan": {
          "account-id": draft.account, "access-key-env": draft.accessEnv, "secret-key-env": draft.secretEnv,
          "unknown-quota": draft.unknown, "snapshot-ttl-seconds": Number(draft.ttl),
        }}),
      });
    } catch (error) {
      setError(error.message || arkText("Could not save connection", "保存连接失败"));
    }
  };
  return create("form", {id: formId, className: "console-provider-editor console-form", onSubmit: submit},
    input("name", arkText("Connection name", "连接名称"), {required: true}),
    create("label", {className: "console-field"}, arkText("Billing mode", "计费方式"),
      create("select", {className: "input", value: draft.protocol, disabled: mutating || !!saved,
        onChange: event => {
          const protocol = event.target.value;
          setDraft(old => ({...old, protocol, base: protocol === arkPAYG ? arkEmbeddingBase : arkBaseURL,
            account: "", keys: [{apiKey: ""}]}));
        }},
        create("option", {value: arkProtocol}, "Agent Plan / AFP"),
        create("option", {value: arkPAYG}, arkText("PAYG / CNY", "按量 / CNY")))),
    input("base", "Base URL", {required: true, type: "url"}),
    create("p", {className: "console-help"}, arkText(
      "Voice requests use openspeech.bytedance.com with the same Agent Plan API key.",
      "语音请求使用 openspeech.bytedance.com 和同一 Agent Plan 专属 API Key。")),
    input("prefix", consoleText("providers.prefix")),
    ...draft.keys.map((key, index) => create("div", {className: "console-form", key: index},
      create("label", {className: "console-field"}, (payg ? arkText("Standard Ark API key", "Ark 标准 API Key") : arkText("Agent Plan API key", "Agent Plan 专属 API Key")) + " " + (index + 1),
        create("input", {className: "input", type: "password", value: key.apiKey, required: true, disabled: mutating,
          autoComplete: "new-password", onChange: event => {
            const value = event.target.value;
            setDraft(old => ({...old, keys: old.keys.map((key, i) => i === index ? {...key, apiKey: value} : key)}));
          }})),
      draft.keys.length > 1 && create("button", {type: "button", className: "btn", disabled: mutating,
        onClick: () => set("keys", draft.keys.filter((_, i) => i !== index))}, arkText("Remove key", "移除凭据")))),
    create("button", {type: "button", className: "btn", disabled: mutating,
      onClick: () => set("keys", [...draft.keys, {apiKey: ""}])}, arkText("Add key", "添加凭据")),
    create("fieldset", {className: "console-form"},
      create("legend", null, payg ? arkText("Ark PAYG / CNY", "Ark 按量 / CNY") : "Ark Agent Plan · Personal Large"),
      input("account", arkText("Account binding ID", "账号绑定 ID"), {required: true, disabled: mutating || (payg && !!saved)}),
      !payg && input("accessEnv", arkText("Read-only AK environment variable", "只读 AK 环境变量")),
      !payg && input("secretEnv", arkText("Read-only SK environment variable", "只读 SK 环境变量")),
      !payg && input("ttl", arkText("Quota snapshot TTL in seconds", "额度快照有效秒数"), {type: "number", min: 0, max: 3600, placeholder: "300"}),
      !payg && create("label", {className: "console-field"}, arkText("Missing or stale quota", "额度未知或过期"),
        create("select", {className: "input", disabled: mutating, value: draft.unknown, onChange: event => set("unknown", event.target.value)},
          create("option", {value: "deny"}, arkText("Block requests", "阻止调用")),
          create("option", {value: "allow"}, arkText("Allow requests within local allocation", "按本地分配允许调用"))))),
    create("label", null, create("input", {type: "checkbox", checked: draft.disabled, disabled: mutating,
      onChange: event => set("disabled", event.target.checked)}), " ", arkText("Disabled", "停用")),
    error && create("p", {role: "alert"}, error));
}

function ArkModelEditor({resource, modelIndex, formId, mutating, onSubmit, onDirtyChange}) {
  useConsoleLocale();
  const create = y.createElement;
  const entry = resource.raw;
  const models = entry.arkModels || [];
  const saved = models[modelIndex];
  const choices = arkOperationsFor(entry.protocol);
  const [operationID, setOperation] = y.useState(() => saved ? modelOperations(saved)[0] : choices[0].id);
  const operation = choices.find(item => item.id === operationID);
  const [name, setName] = y.useState(saved?.name || operation?.model || "");
  const [alias, setAlias] = y.useState(saved?.alias || "");
  const [remove, setRemove] = y.useState(false);
  const [error, setError] = y.useState("");
  const dirty = !saved ? Boolean(alias || name !== choices[0].model || operationID !== choices[0].id) :
    remove || name !== saved.name || alias !== saved.alias || operationID !== modelOperations(saved)[0];
  y.useEffect(() => { onDirtyChange?.(dirty); }, [dirty, onDirtyChange]);
  const submit = async event => {
    event.preventDefault();
    setError("");
    const model = {...saved, name: name.trim(), alias: alias.trim(), operations: [operationID]};
    const next = saved ? (remove ? models.filter((_, index) => index !== modelIndex) :
      models.map((old, index) => index === modelIndex ? model : old)) : [...models, model];
    try {
      await onSubmit({models: next}, models);
    } catch (error) {
      setError(error.message || arkText("Could not save model", "保存模型失败"));
    }
  };
  return create("form", {id: formId, className: "console-provider-editor console-form", onSubmit: submit, "data-ark-model-editor": true},
    create("strong", null, entry.name),
    create("label", {className: "console-field"}, arkText("Operation", "操作"),
      create("select", {className: "input", value: operationID, disabled: mutating || remove, onChange: event => {
        setOperation(event.target.value);
        setName(choices.find(item => item.id === event.target.value)?.model || "");
      }}, choices.map(item => create("option", {key: item.id, value: item.id}, item.label())))),
    create("label", {className: "console-field"}, consoleText("providers.rawModel"),
      create("input", {className: "input", value: name, disabled: mutating || remove, required: true, onChange: event => setName(event.target.value)})),
    create("label", {className: "console-field"}, arkText("Model alias", "模型别名"),
      create("input", {className: "input", value: alias, disabled: mutating || remove, onChange: event => setAlias(event.target.value)})),
    create("p", {className: "console-help"}, consoleText("providers.publicModel") + " " + modelPublicName(entry.prefix, {name, alias})),
    !remove && operation && create(ArkModelProbe, {key: operationID, resource, operation,
      disabled: mutating, onDiscovered: setName}),
    saved && create("label", null, create("input", {type: "checkbox", checked: remove, disabled: mutating,
      onChange: event => setRemove(event.target.checked)}), " ", arkText("Remove model on save", "保存时移除模型")),
    error && create("p", {role: "alert"}, error));
}

function ArkModelProbe({resource, model, operation, disabled, onDiscovered}) {
  useConsoleLocale();
  const create = y.createElement;
  const [results, setResults] = y.useState({});
  const [keyIndex, setKeyIndex] = y.useState(0);
  const [busy, setBusy] = y.useState("");
  const entry = resource.raw;
  if (!operation) return null;
  const blocked = disabled || !!busy || entry.disabled || !entry.providerID || !entry.apiKeyEntries.length;
  const run = async (id, body = {}) => {
    setBusy(id);
    try {
      const result = await op.post("/ark-upstreams/" + encodeURIComponent(entry.providerID) + "/" + id,
        {...body, key_index: keyIndex, ...(id === "catalog" ? {} : {model: model.name})});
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
  return create("section", {className: "console-form", "data-ark-model-probe": true},
    create("label", {className: "console-field"}, arkText("Test credential", "测试凭据"),
      create("select", {className: "input", value: keyIndex, disabled: blocked, onChange: event => {
        setKeyIndex(Number(event.target.value)); setResults({});
      }}, entry.apiKeyEntries.map((_, index) => create("option", {key: index, value: index}, "#" + (index + 1))))),
    create("p", {role: "status"}, arkText("Catalog", "目录") + " · " + result("catalog")),
    create("button", {className: "btn", type: "button", disabled: blocked, onClick: () => run("catalog")},
      arkText("Check catalog", "查询目录")),
    onDiscovered && results.catalog?.models?.includes(operation.model) && create("button", {className: "btn", type: "button",
      disabled: blocked, onClick: () => onDiscovered(operation.model)}, operation.model),
    model && create(y.Fragment, null,
      create("p", null, modelPublicName(entry.prefix, model)),
      create("p", {role: "status"}, operation.label() + " · " + result(operation.id)),
      create(operation.Probe, {disabled: blocked, result: results[operation.id], run: body => run(operation.id, body)})));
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

function ArkModelDetails({resource, modelIndex}) {
  const model = resource.raw.arkModels?.[modelIndex];
  const operation = arkOperations.find(item => model && modelOperations(model).includes(item.id));
  return y.createElement(ArkModelProbe, {resource, model, operation});
}

function arkRateText(rate) {
  return rate ? quotaPretty(rate.afp_per_output) + " AFP / " + arkText("image", "张") + " · " +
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
    return {key, title, reason: admission ? arkText("Used for image admission", "用于生图准入") : arkText("Reference only", "仅供参考"),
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
      arkText("The configured policy blocks generation if either admission window is unknown or expired.",
        "任一准入窗口未知或过期时，当前策略阻止生图。")),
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
  const [rateResult, setRateResult] = y.useState("");
  const data = state.data;
  const payg = provider.kind === arkPAYG;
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
    setRateResult("");
    try {
      const result = await op.post(path + "/sync-official-rates", {});
      setRateResult(result?.synced ? "rates.synced" : "rates.syncFailed");
    } catch {
      setRateResult("rates.syncFailed");
    } finally {
      await state.refresh();
      setSyncingRate(false);
    }
  }
  return create(y.Fragment, null,
    create(PanelSection, {title: provider.name + " · " + (payg ? arkText("PAYG / CNY", "按量 / CNY") : arkText("Upstream AFP quota", "上游 AFP 额度")),
      action: create("div", {className: "console-toolbar"},
        create(Yi, {to: "/usage-history?" + new URLSearchParams({provider: provider.id})}, consoleText("nav.usageHistory")),
        !payg && create("button", {type: "button", className: "console-button", disabled: checking || !connected || !data || data.disabled,
          onClick: refreshQuota}, arkText("Refresh quota", "刷新额度")),
        create("button", {type: "button", className: "console-button", disabled: syncingRate || !connected || !data || data.disabled,
          onClick: syncRate}, consoleText(syncingRate ? "rates.syncing" : "rates.sync")))},
      checking && create(PanelNote, null, arkText("Refreshing Ark quota…", "正在刷新 Ark 额度…")),
      rateResult && create(PanelNote, {error: rateResult === "rates.syncFailed"}, consoleText(rateResult)),
      refreshResult && create(PanelNote, {error: refreshResult.state === "failed"},
        refreshResult.state === "succeeded" ? arkText("This refresh succeeded", "本次刷新成功") :
          arkText("This refresh failed", "本次刷新失败") + " · " + refreshResult.error),
      state.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
      !data && state.pending && create(PanelNote, null, consoleText("quota.loading_quota_status")),
      data && (payg ? create(PanelNote, null, arkEmbeddingRateText(data.rate)) : create(ArkQuotaWindows, {data}))),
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
