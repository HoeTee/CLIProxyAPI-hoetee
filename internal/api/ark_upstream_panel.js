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

function UpstreamImageEntry({groups, onCreate, onEdit, disabled}) {
  useConsoleLocale();
  const create = y.createElement;
  const compatible = groups.find(group => group.id === "openaiCompatibility")?.resources || [];
  const imageResources = compatible.filter(resource => resource.raw?.protocol === arkProtocol ||
    resource.raw?.models?.some(model => modelOperations(model).some(operation => operation !== "chat")));
  return create(PanelSection, {title: arkText("Image generation", "图片生成"),
    action: create("button", {type: "button", className: "console-button", disabled, onClick: onCreate},
      arkText("Add Ark Seedream", "添加 Ark Seedream"))},
    imageResources.length > 0 && create("ul", null, imageResources.map(resource =>
      create("li", {key: resource.id},
        create("button", {type: "button", className: "console-button", disabled, onClick: () => onEdit(resource)},
          arkText("Edit models", "编辑模型") + " · " + resource.raw.name),
        resource.raw.models?.map((model, index) => modelOperations(model).some(operation => operation !== "chat") &&
          create("p", {key: index, className: "console-help"},
            [modelPublicName(resource.raw.prefix, model), model.name].filter((value, i, all) => value && all.indexOf(value) === i).join(" · "),
            " · ", create(CompatibilityOperationLabel, {model})))))),
    create(PanelNote, null, arkText(
      "Image editing is available on compatible upstreams that support it. Embeddings, video, and speech have no configuration entry here.",
      "图片编辑适用于支持该接口的兼容上游。向量、视频和语音暂未开放配置入口。")));
}

function modelPublicName(prefix, model) {
  return [prefix?.trim(), model?.alias?.trim() || model?.name?.trim()].filter(Boolean).join("-");
}

function arkQuotaLink(id) {
  return "/quota?" + new URLSearchParams({provider: id});
}

function ArkUpstreamEditor({resource, formId, mutating, onSubmit, onDirtyChange}) {
  useConsoleLocale();
  const create = y.createElement;
  const saved = resource?.raw;
  const plan = saved?.arkPlan;
  const [initial] = y.useState(() => ({
    name: saved?.name || "", base: saved?.baseUrl || arkBaseURL, prefix: saved?.prefix || "",
    models: saved?.models?.length ? saved.models : [{name: arkModel, alias: ""}],
    disabled: saved?.disabled || false, account: plan?.["account-id"] || "",
    accessEnv: plan?.["access-key-env"] || "", secretEnv: plan?.["secret-key-env"] || "",
    unknown: plan?.["unknown-quota"] || "deny", ttl: plan?.["snapshot-ttl-seconds"] || "",
    keys: saved?.apiKeyEntries?.length ? saved.apiKeyEntries : [{apiKey: ""}],
  }));
  const [draft, setDraft] = y.useState(initial);
  const [error, setError] = y.useState("");
  const dirty = draft !== initial;
  y.useEffect(() => { onDirtyChange?.(dirty); }, [dirty, onDirtyChange]);
  const set = (key, value) => setDraft(old => ({...old, [key]: value}));
  const setModel = (index, field, value) => setDraft(old => ({...old,
    models: old.models.map((model, i) => i === index ? {...model, [field]: value} : model)}));
  const input = (key, title, props = {}) => create("label", {className: "console-field"},
    title, create("input", {className: "input", value: draft[key], disabled: mutating,
      onChange: event => set(key, event.target.value), ...props}));
  const submit = async event => {
    event.preventDefault();
    setError("");
    try {
      await onSubmit({
        protocol: arkProtocol, name: draft.name, prefix: draft.prefix, disabled: draft.disabled,
        "base-url": draft.base,
        "api-key-entries": draft.keys.map(key => ({"api-key": key.apiKey, "proxy-url": key.proxyUrl, weight: key.weight})),
        models: draft.models.map(({testModel, ...model}) => ({...model, "test-model": testModel,
          name: model.name.trim(), alias: model.alias?.trim(), operations: ["image-generation"]})),
        "ark-plan": {
          "account-id": draft.account, "access-key-env": draft.accessEnv, "secret-key-env": draft.secretEnv,
          "unknown-quota": draft.unknown, "snapshot-ttl-seconds": Number(draft.ttl),
        },
      });
    } catch (error) {
      setError(error.message || arkText("Could not save provider", "保存提供商失败"));
    }
  };
  return create("form", {id: formId, className: "console-provider-editor console-form", onSubmit: submit},
    create("div", {className: "console-toolbar"}, "Ark Agent Plan · Personal Large"),
    input("name", arkText("Provider name", "提供商名称"), {required: true}),
    input("base", "Base URL", {required: true, type: "url"}),
    input("prefix", consoleText("providers.prefix")),
    ...draft.keys.map((key, index) => create("label", {className: "console-field", key: index},
      arkText("Agent Plan API key", "Agent Plan 专属 API Key") + " " + (index + 1),
      create("input", {className: "input", type: "password", value: key.apiKey, required: true, disabled: mutating,
        autoComplete: "new-password", onChange: event => {
          const value = event.target.value;
          setDraft(old => ({...old, keys: old.keys.map((key, i) => i === index ? {...key, apiKey: value} : key)}));
        }}),
      draft.keys.length > 1 && create("button", {type: "button", className: "btn", disabled: mutating,
        onClick: () => set("keys", draft.keys.filter((_, i) => i !== index))}, arkText("Remove key", "移除凭据")))),
    create("button", {type: "button", className: "btn", disabled: mutating,
      onClick: () => set("keys", [...draft.keys, {apiKey: ""}])}, arkText("Add key", "添加凭据")),
    create("fieldset", {className: "console-form"},
      create("legend", null, arkText("Image generation", "图片生成")),
      draft.models.map((model, index) => create("div", {className: "console-form", key: index},
        ...[["name", consoleText("providers.rawModel")], ["alias", arkText("Model alias", "模型别名")]].map(([key, title]) =>
          create("label", {key, className: "console-field"}, title,
            create("input", {className: "input", value: model[key] || "", disabled: mutating, required: key === "name",
              onChange: event => setModel(index, key, event.target.value)}))),
        create("p", {className: "console-help"}, consoleText("providers.publicModel") + " " + modelPublicName(draft.prefix, model)),
        draft.models.length > 1 && create("button", {type: "button", className: "btn", disabled: mutating,
          onClick: () => set("models", draft.models.filter((_, i) => i !== index))}, arkText("Remove model", "移除模型")))),
      create("button", {type: "button", className: "btn", disabled: mutating,
        onClick: () => set("models", [...draft.models, {name: arkModel, alias: ""}])}, arkText("Add model alias", "添加模型别名")),
      saved ? create(ArkUpstreamStatus, {resource, showRate: false, disableTest: dirty || mutating}) :
        create(PanelNote, null, arkText("Save the model and credential to run a test.", "保存模型及凭据后即可测试。"))),
    input("account", arkText("Account binding ID", "账号绑定 ID"), {required: true}),
    input("accessEnv", arkText("Read-only AK environment variable", "只读 AK 环境变量")),
    input("secretEnv", arkText("Read-only SK environment variable", "只读 SK 环境变量")),
    input("ttl", arkText("Quota snapshot TTL in seconds", "额度快照有效秒数"), {type: "number", min: 0, max: 3600, placeholder: "300"}),
    create("label", {className: "console-field"}, arkText("Missing or stale quota", "额度未知或过期"),
      create("select", {className: "input", disabled: mutating, value: draft.unknown, onChange: event => set("unknown", event.target.value)},
        create("option", {value: "deny"}, arkText("Block generation", "阻止生图")),
        create("option", {value: "allow"}, arkText("Allow generation with local allocation", "按本地分配允许生图")))),
    saved?.providerID && create(Yi, {to: arkQuotaLink(saved.providerID)}, arkText("Manage AFP allocations and upstream quota", "管理 AFP 分配和上游额度")),
    create("label", null, create("input", {type: "checkbox", checked: draft.disabled, disabled: mutating,
      onChange: event => set("disabled", event.target.checked)}), " ", arkText("Disabled", "停用")),
    error && create("p", {role: "alert"}, error));
}

function ArkUpstreamStatus({resource, showRate = true, disableTest = false}) {
  useConsoleLocale();
  const create = y.createElement;
  const entry = resource.raw;
  const directory = usePanelRead("/openai-compatibility", !entry.providerID);
  const providerID = entry.providerID || directory.data?.["openai-compatibility"]?.find(row => row.name === entry.name)?.["provider-id"];
  const path = "/ark-upstreams/" + encodeURIComponent(providerID || "");
  const {data, refresh} = usePanelRead(path, !!providerID && showRate);
  const [probe, setProbe] = y.useState({});
  const [keyIndex, setKeyIndex] = y.useState(0);
  const [prompt, setPrompt] = y.useState("");
  const [busy, setBusy] = y.useState("");
  const run = async (operation, body = {}) => {
    setBusy(operation);
    try {
      const result = await op.post(path + "/" + operation, body);
      setProbe(old => ({...old, [operation]: result}));
      if (operation === "sync-official-rates") await refresh();
    } catch (error) {
      setProbe(old => ({...old, [operation]: {error: error.message}}));
    } finally {
      setBusy("");
    }
  };
  const button = (operation, label, body, disabled = false) => create("button", {className: "btn", type: "button",
    disabled: !providerID || !!busy || entry.disabled || disableTest || disabled, onClick: () => run(operation, body)}, label);
  const result = operation => {
    const row = probe[operation];
    if (!row) return arkText("Untested", "未测试");
    if (row.error) return row.error;
    const labels = {
      available: arkText("Available", "可用"), authentication_error: arkText("Authentication failed", "鉴权失败"),
      quota_error: arkText("Quota or rate limit", "额度或频率限制"), invalid_response: arkText("Invalid response", "响应格式不正确"),
      network_error: arkText("Connection failed", "连接失败"), upstream_error: arkText("Upstream error", "上游错误"),
    };
    return (labels[row.state] || row.state) + (row.status ? " · HTTP " + row.status : "");
  };
  return create("section", {className: "console-form"},
    showRate && entry.models?.map((model, index) => create("p", {key: index},
      modelPublicName(entry.prefix, model) + " · " + model.name + " · " + arkText("Image generation", "图片生成"))),
    showRate && providerID && create(Yi, {to: arkQuotaLink(providerID)}, arkText("Manage AFP allocations and upstream quota", "管理 AFP 分配和上游额度")),
    create("label", {className: "console-field"}, arkText("Test credential", "测试凭据"),
      create("select", {className: "input", value: keyIndex, onChange: event => {
        setKeyIndex(Number(event.target.value)); setProbe({});
      }}, entry.apiKeyEntries.map((_, index) => create("option", {key: index, value: index}, "#" + (index + 1))))),
    create("p", {role: "status"}, arkText("Catalog", "目录") + " · " + result("catalog")),
    button("catalog", arkText("Check catalog", "查询目录"), {key_index: keyIndex}, !entry.apiKeyEntries.length),
    create("p", {role: "status"}, arkText("Image generation", "图片生成") + " · " + result("image-generation")),
    create("label", {className: "console-field"}, arkText("Test prompt", "测试提示词"),
      create("input", {className: "input", value: prompt, onChange: event => setPrompt(event.target.value)})),
    button("image-generation", arkText("Generate test image (uses AFP)", "测试生图（消耗 AFP）"),
      {model: entry.models?.[0]?.name, key_index: keyIndex, prompt}, !entry.apiKeyEntries.length || !prompt.trim()),
    showRate && create(y.Fragment, null,
      create("p", {role: "status"}, arkRateText(data?.rate)),
      probe["sync-official-rates"]?.error && create(PanelNote, {error: true}, probe["sync-official-rates"].error),
      button("sync-official-rates", consoleText("rates.sync"))));
}

function arkRateText(rate) {
  return rate ? quotaPretty(rate.afp_per_output) + " AFP / " + arkText("image", "张") + " · " +
    arkText("Verified until", "核验有效期至") + " " + arkStamp(rate.valid_until) : consoleText("rates.pending");
}

function arkStamp(value) {
  return value ? consoleDate(new Date(value), {year: "numeric", month: "numeric", day: "numeric",
    hour: "2-digit", minute: "2-digit", second: "2-digit", timeZone: "Asia/Shanghai"}) : arkText("Unknown", "未知");
}

function arkAFP(value) {
  return value == null ? arkText("Unknown", "未知") : quotaPretty(value) + " AFP";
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
  async function save(event) {
    event.preventDefault();
    const input = value.trim();
    const amount = quotaNano(input);
    if (input && amount == null) {
      setError(arkText("Enter a non-negative AFP decimal with at most nine fractional digits.", "请输入最多九位小数的非负 AFP 额度。"));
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
    create("label", {className: "console-field"}, (client.display_name || client.id) + " · " + arkText("Monthly AFP allocation", "月度 AFP 分配"),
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
  const data = state.data;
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
  return create(y.Fragment, null,
    create(PanelSection, {title: provider.name + " · " + arkText("Upstream AFP quota", "上游 AFP 额度"),
      action: create("div", {className: "console-toolbar"},
        create(Yi, {to: "/usage-history?" + new URLSearchParams({provider: provider.id})}, consoleText("nav.usageHistory")),
        create("button", {type: "button", className: "console-button", disabled: checking || !connected || !data || data.disabled,
          onClick: refreshQuota}, arkText("Refresh quota", "刷新额度")))},
      checking && create(PanelNote, null, arkText("Refreshing Ark quota…", "正在刷新 Ark 额度…")),
      refreshResult && create(PanelNote, {error: refreshResult.state === "failed"},
        refreshResult.state === "succeeded" ? arkText("This refresh succeeded", "本次刷新成功") :
          arkText("This refresh failed", "本次刷新失败") + " · " + refreshResult.error),
      state.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
      !data && state.pending && create(PanelNote, null, consoleText("quota.loading_quota_status")),
      data && create(ArkQuotaWindows, {data})),
    create(PanelSection, {title: arkText("Monthly AFP allocations", "月度 AFP 分配"),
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
              create("td", {"data-label": columns[2]}, Object.hasOwn(allocations, client.id) ? arkAFP(allocations[client.id]) : arkText("Unallocated", "未分配")),
              create("td", {"data-label": columns[3]}, create("button", {type: "button", className: "console-button", disabled: !connected || state.error,
                onClick: () => edit(client)}, arkText("Edit allocation", "编辑分配")))))))),
        create(ConsolePagination, {page: currentPage, total: filtered.length, onChange: setPage}))));
}
