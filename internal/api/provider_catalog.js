consoleRegisterRows({
  "providers.catalogFailed": ["Could not load custom providers.", "无法读取自定义供应商。", "無法讀取自訂供應商。", "Не удалось загрузить пользовательских поставщиков."],
  "providers.catalogLoading": ["Loading custom providers…", "正在读取自定义供应商。", "正在讀取自訂供應商。", "Загрузка пользовательских поставщиков…"],
  "providers.configuredModels": ["Configured models ({{count}})", "配置的模型（{{count}}）", "設定的模型（{{count}}）", "Настроенные модели ({{count}})"],
  "providers.loadedConnections": ["Loaded connections {{live}} / {{total}}", "已加载连接 {{live}} / {{total}}", "已載入連線 {{live}} / {{total}}", "Загружено подключений {{live}} / {{total}}"]
});

function normalizedProviderID(name) {
  // Go lowercases each rune independently and maps U+0130 to i.
  return Array.from(name.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, ""),
    char => char === "İ" ? "i" : char.toLowerCase()).join("");
}

function compatAccessProviderID(name) {
  const key = normalizedProviderID(name);
  if (!key || key === "openai-compatibility") return "openai-compatibility";
  const id = key.startsWith("openai-compatible-") ? key : "openai-compatible-" + key;
  if (id === "openai-compatible-deepseek") return "deepseek";
  if (id === "openai-compatible-glm-coding-plan") return "glm-coding-plan";
  return id;
}

function historyProviderID(id) {
  const key = normalizedProviderID(id).replace(/^openai-compatible-/, "");
  return key === "glm-coding-plan" ? "glm" : key;
}

function buildProviderCatalog(compatibility, planConnections = [], oauthProviders = [], runtime = []) {
  if (!Array.isArray(runtime)) return [];
  const providers = new Map(quotaProviders.map(provider => [provider.id, {...provider, kind: provider.id, historyId: historyProviderID(provider.id), entries: []}]));
  if (planConnections.length) providers.get("codex").planConnections = planConnections;
  for (const pool of oauthProviders ?? []) {
    if (!pool.id || !pool.name || pool.kind !== "codex") continue;
    const defaults = quotaProviders.find(provider => provider.id === "codex");
    providers.set(pool.id, {...defaults, ...providers.get(pool.id), id: pool.id, kind: "codex", name: pool.name,
      historyId: pool.id, connectionId: pool.connection_id, isOAuthPool: true, entries: []});
  }
  for (const entry of compatibility ?? []) {
    if (!entry["base-url"]?.trim()) continue;
    const base = entry["base-url"].trim().replace(/\/+$/, "");
    const isArk = isArkProtocol(entry.protocol);
    const kind = isArk ? entry.protocol : panelGLMCodingPlan(base) ? "glm-coding-plan" : /^https:\/\/api\.deepseek\.com(?:\/v1)?$/.test(base) ? "deepseek" : null;
    const id = (isArk && entry["provider-id"]) || runtime.find(provider => (provider.id.startsWith("openai-compatible-") || provider.id === kind) &&
      normalizedProviderID(provider.name || "") === normalizedProviderID(entry.name || ""))?.id || compatAccessProviderID(entry.name ?? "");
    if (!providers.has(id)) {
      const name = entry.name || id;
      const icon = Array.from(name)[0].toUpperCase();
      const defaults = quotaProviders.find(provider => provider.id === kind);
      providers.set(id, {...defaults, id, name, icon, kind, historyId: kind && id !== kind ? id : historyProviderID(id), fields: defaults?.fields || [], canAssign: !id.includes(","), entries: []});
    }
    const keys = entry["api-key-entries"] ?? [];
    if (entry.name?.trim()) providers.get(id).name = entry.name.trim();
    providers.get(id).entries.push({
      disabled: entry.disabled, prefix: entry.prefix || "", configuredModels: entry.models || [],
      models: [...new Set((entry.models ?? []).map(model => model.alias?.trim() || model.name?.trim()).filter(Boolean)
        .map(routeID => entry.prefix?.trim() ? entry.prefix.trim() + "-" + routeID : routeID))],
      connections: keys.length ? keys.map(key => Boolean(key["auth-index"])) : [Boolean(entry["auth-index"])]
    });
  }
  return runtime.map(provider => {
    const saved = providers.get(provider.id);
    const defaults = quotaProviders.find(item => item.id === provider.protocol);
    return {...defaults, ...saved, id: provider.id, status: provider.status, name: provider.name || saved?.name || provider.id,
      kind: provider.protocol || saved?.kind, historyId: isArkProtocol(provider.protocol) ? provider.id : saved?.historyId ?? historyProviderID(provider.id),
      billingUnit: provider.unit || "", fields: saved?.fields ?? defaults?.fields ?? [], entries: saved?.entries ?? []};
  });
}

function useProviderCatalog(connected) {
  const {data, pending, error, refresh} = usePanelRead("/openai-compatibility", connected);
  const plan = usePanelRead("/codex-plan/status", connected);
  const oauth = usePanelRead("/codex-oauth-providers", connected, 10000);
  const runtime = usePanelRead(panelOverviewPath, connected, 10000);
  const entries = data?.["openai-compatibility"];
  const connections = plan.data?.connections;
  const pools = oauth.data?.providers;
  const providers = y.useMemo(() => buildProviderCatalog(entries, connections, pools, runtime.data?.providers), [entries, connections, pools, runtime.data]);
  const refreshCatalog = y.useCallback(() => Promise.all([refresh(), plan.refresh(), oauth.refresh(), runtime.refresh()]), [refresh, plan.refresh, oauth.refresh, runtime.refresh]);
  return {providers, pending: pending || plan.pending || oauth.pending || runtime.pending, error: error || oauth.error || runtime.error, refresh: refreshCatalog, plan, oauth, runtime};
}
