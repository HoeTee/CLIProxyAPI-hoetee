const arkProtocol = "ark-agent-plan";
const arkModel = "doubao-seedream-5.0-flash";
const arkBaseURL = "https://ark.cn-beijing.volces.com/api/plan/v3";

function arkText(en, zh) {
  const language = consoleLocale();
  return language.startsWith("zh") ? zh : en;
}

function ArkUpstreamEditor({resource, formId, mutating, onSubmit, onDirtyChange}) {
  useConsoleLocale();
  const create = y.createElement;
  const saved = resource?.raw;
  const plan = saved?.arkPlan;
  const [initial] = y.useState(() => ({
    name: saved?.name || "", base: saved?.baseUrl || arkBaseURL, prefix: saved?.prefix || "",
    model: saved?.models?.[0]?.name || arkModel, alias: saved?.models?.[0]?.alias || "",
    disabled: saved?.disabled || false, account: plan?.["account-id"] || "",
    accessEnv: plan?.["access-key-env"] || "", secretEnv: plan?.["secret-key-env"] || "",
    unknown: plan?.["unknown-quota"] || "deny", ttl: plan?.["snapshot-ttl-seconds"] || "",
    allocations: Object.entries(plan?.["monthly-allocations"] || {}).map(([id, amount]) => id + "=" + amount).join("\n"),
    keys: saved?.apiKeyEntries?.length ? saved.apiKeyEntries : [{apiKey: ""}],
  }));
  const [draft, setDraft] = y.useState(initial);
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
      const allocations = {};
      for (const line of draft.allocations.split("\n").map(line => line.trim()).filter(Boolean)) {
        const [id, amount, extra] = line.split("=").map(value => value.trim());
        if (!id || !amount || extra !== undefined || Object.hasOwn(allocations, id) || id === "__proto__") {
          throw new Error(arkText("Enter one unique client-id=AFP allocation per line.", "每行填写一个唯一的 用户ID=AFP额度。"));
        }
        allocations[id] = amount;
      }
      await onSubmit({
        protocol: arkProtocol, name: draft.name, prefix: draft.prefix, disabled: draft.disabled,
        "base-url": draft.base,
        "api-key-entries": draft.keys.map(key => ({"api-key": key.apiKey, "proxy-url": key.proxyUrl, weight: key.weight})),
        models: [{...saved?.models?.[0], name: draft.model, alias: draft.alias, operations: ["image-generation"]}],
        "ark-plan": {
          "account-id": draft.account, "access-key-env": draft.accessEnv, "secret-key-env": draft.secretEnv,
          "unknown-quota": draft.unknown, "snapshot-ttl-seconds": Number(draft.ttl), "monthly-allocations": allocations,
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
    input("model", consoleText("providers.rawModel"), {required: true}),
    input("alias", arkText("Model alias", "模型别名")),
    create("label", {className: "console-field"}, arkText("Operation", "操作"),
      create("select", {className: "input", value: "image-generation", onChange() {}},
        create("option", {value: "image-generation"}, arkText("Image generation", "图片生成")))),
    create("p", {className: "console-help"}, consoleText("providers.publicModel") + " " +
      [draft.prefix.trim(), draft.alias.trim() || draft.model.trim()].filter(Boolean).join("-")),
    input("account", arkText("Account binding ID", "账号绑定 ID"), {required: true}),
    input("accessEnv", arkText("Read-only AK environment variable", "只读 AK 环境变量")),
    input("secretEnv", arkText("Read-only SK environment variable", "只读 SK 环境变量")),
    input("ttl", arkText("Quota snapshot TTL in seconds", "额度快照有效秒数"), {type: "number", min: 0, max: 3600, placeholder: "300"}),
    create("label", {className: "console-field"}, arkText("Missing or stale quota", "额度未知或过期"),
      create("select", {className: "input", disabled: mutating, value: draft.unknown, onChange: event => set("unknown", event.target.value)},
        create("option", {value: "deny"}, arkText("Block generation", "阻止生图")),
        create("option", {value: "allow"}, arkText("Allow generation with local allocation", "按本地分配允许生图")))),
    create("label", {className: "console-field"}, arkText("Monthly allocations in AFP", "月度 AFP 分配"),
      create("textarea", {className: "input", rows: 3, placeholder: "client-id=120", value: draft.allocations,
        disabled: mutating, onChange: event => set("allocations", event.target.value)})),
    create("label", null, create("input", {type: "checkbox", checked: draft.disabled, disabled: mutating,
      onChange: event => set("disabled", event.target.checked)}), " ", arkText("Disabled", "停用")),
    error && create("p", {role: "alert"}, error));
}

function ArkUpstreamStatus({resource}) {
  useConsoleLocale();
  const create = y.createElement;
  const entry = resource.raw;
  const directory = usePanelRead("/openai-compatibility", !entry.providerID);
  const providerID = entry.providerID || directory.data?.["openai-compatibility"]?.find(row => row.name === entry.name)?.["provider-id"];
  const path = "/ark-upstreams/" + encodeURIComponent(providerID || "");
  const {data, refresh} = usePanelRead(path, !!providerID);
  const [probe, setProbe] = y.useState({});
  const [keyIndex, setKeyIndex] = y.useState(0);
  const [prompt, setPrompt] = y.useState("");
  const [busy, setBusy] = y.useState("");
  const observation = data?.observation || {};
  const run = async (operation, body = {}) => {
    setBusy(operation);
    try {
      const result = await op.post(path + "/" + operation, body);
      setProbe(old => ({...old, [operation]: result}));
      if (operation === "sync-official-rates" || operation === "refresh-quota") await refresh();
    } catch (error) {
      setProbe(old => ({...old, [operation]: {error: error.message}}));
    } finally {
      setBusy("");
    }
  };
  const button = (operation, label, body, disabled = false) => create("button", {className: "btn", type: "button",
    disabled: !providerID || !!busy || entry.disabled || disabled, onClick: () => run(operation, body)}, label);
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
    create("p", null, consoleText("providers.rawModel") + " " + entry.models?.[0]?.name),
    create("p", null, consoleText("providers.publicModel") + " " +
      [entry.prefix, entry.models?.[0]?.alias || entry.models?.[0]?.name].filter(Boolean).join("-")),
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
    create("p", {role: "status"}, [arkText("Quota", "额度"), data?.state === "fresh" ? arkText("Fresh", "有效") :
      data?.state === "stale" ? arkText("Stale", "已过期") : arkText("Unknown", "未知"),
    observation.tier, observation.collected_at && quotaTime.format(new Date(observation.collected_at))].filter(Boolean).join(" · ")),
    observation.last_error && create("p", null, observation.last_error),
    create("ul", null, [["daily", arkText("Daily", "日")], ["monthly", arkText("Monthly", "月")],
      ["weekly", arkText("Weekly", "周")], ["five_hour", arkText("Five hours", "五小时")]].map(([key, label]) => {
      const window = observation[key];
      const remaining = window?.Quota == null || window?.Used == null ? "—" : quotaAmount.format(Math.max(0, Number(window.Quota) - Number(window.Used)));
      return create("li", {key}, label + " · " + remaining + " AFP" + (window?.ResetTime ? " · " + quotaTime.format(new Date(window.ResetTime)) : ""));
    })),
    create("p", null, arkText("Monthly allocations", "月度分配") + " · " +
      (Object.entries(data?.allocations || {}).map(([id, amount]) => id + " " + amount + " AFP").join(", ") || "—")),
    button("refresh-quota", arkText("Refresh quota", "刷新额度")),
    create("p", {role: "status"}, data?.rate ? data.rate.afp_per_output + " AFP / " + arkText("image", "张") + " · " +
      arkText("Verified until", "核验有效期至") + " " + quotaTime.format(new Date(data.rate.valid_until)) : consoleText("rates.pending")),
    probe["sync-official-rates"]?.error && create("p", null, probe["sync-official-rates"].error),
    button("sync-official-rates", consoleText("rates.sync")));
}
