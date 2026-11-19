const historyProviders = quotaProviders.map(provider => ({...provider, id: quotaPolicyKey(provider)}));
const historySeries = [
  ["cached", "history.cached", "var(--viz-high, #16a34a)"],
  ["otherInput", "history.otherInput", "#4f77e8"],
  ["output", "history.output", "#a061dd"]
];
const historyPresets = [["today", "history.today"], ["7d", "history.days7"], ["30d", "history.days30"], ["24h", "history.hours24"], ["6m", "history.months6"], ["1y", "history.year1"], ["custom", "history.custom"]];
const historyOutcomes = {succeeded: "history.succeeded", failed: "history.failed", rejected: "history.rejected", canceled: "history.canceled", imported: "history.imported"};
const historyBillingStates = {reserved: "history.reserved", dispatched: "history.dispatched", settled: "history.settled", pending: "history.pending", released: "history.released"};
const historyDateOptions = {year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23", timeZone: "Asia/Shanghai"};
const historyDay = 86400000;
const historyLimit = 50;
const historyValue = value => value == null ? consoleText("history.unreported") : quotaNumber.format(value);
const historyStamp = value => value && Number.isFinite(Date.parse(value)) ? consoleDate(new Date(value), historyDateOptions) : "—";
const historyTitle = id => historyProviders.find(provider => provider.id === id)?.name ?? (id || consoleText("history.unassigned"));

function historyRange(filter, now = new Date()) {
  const end = new Date(now);
  const start = new Date(now);
  const {preset, startDate, endDate} = filter;
  if (preset === "custom") {
    if (!startDate || !endDate || endDate < startDate) return null;
    start.setTime(Date.parse(startDate + "T00:00:00+08:00"));
    end.setTime(Date.parse(endDate + "T00:00:00+08:00") + historyDay);
  } else if (preset === "today") {
    const date = new Date(now.getTime() + 8 * 3600000).toISOString().slice(0, 10);
    start.setTime(Date.parse(date + "T00:00:00+08:00"));
  } else if (preset === "6m" || preset === "1y") {
    start.setTime(start.getTime() + 8 * 3600000);
    const day = start.getUTCDate();
    start.setUTCDate(1);
    start.setUTCMonth(start.getUTCMonth() - (preset === "6m" ? 6 : 12));
    const lastDay = new Date(Date.UTC(start.getUTCFullYear(), start.getUTCMonth() + 1, 0)).getUTCDate();
    start.setUTCDate(Math.min(day, lastDay));
    start.setTime(start.getTime() - 8 * 3600000);
  } else {
    start.setTime(end.getTime() - ({ "24h": 1, "7d": 7, "30d": 30 }[preset] ?? 1) * historyDay);
  }
  const days = (end - start) / historyDay;
  if (!Number.isFinite(days) || days <= 0 || days > 400) return null;
  return {from: start.toISOString(), to: end.toISOString(), bucket: days <= 1 ? "hour" : days <= 31 ? "day" : "month"};
}

function historyQuery(filter, frozen) {
  const range = frozen || historyRange(filter);
  if (!range) return null;
  const params = new URLSearchParams({from: range.from, to: range.to});
  for (const field of ["provider", "tenant", "attribution", "client", "model", "outcome", "request_id", "billing_status", "unit"]) {
    if (String(filter[field] ?? "").trim()) params.set(field, String(filter[field]).trim());
  }
  return {...range, params: params.toString()};
}

function historyMetrics(row, callsKnown = true) {
  return [
    !callsKnown || (!row.calls && row.imported) ? consoleText("history.unknownCalls") : consoleText("history.callCount", {count: quotaNumber.format(row.calls ?? 0)}),
    consoleText("history.inputCount", {count: historyValue(row.input_tokens)}),
    consoleText("history.outputCount", {count: historyValue(row.output_tokens)}),
    consoleText("history.cachedCount", {count: historyValue(row.cached_tokens)}),
    row.imported ? consoleText("history.importCount", {count: quotaNumber.format(row.imported)}) : null
  ].filter(Boolean);
}

function historyBars(rows, label, identify, metric = "tokens") {
  return rows.map(metrics => {
    if (metric === "calls") {
      const calls = historyRankValue(metrics, "calls");
      return {id: identify(metrics), label: label(metrics), metrics, values: {calls}, total: calls ?? 0};
    }
    const cached = metrics.cached_tokens == null ? null : Math.min(metrics.cached_tokens, metrics.input_tokens ?? metrics.cached_tokens);
    const otherInput = metrics.input_tokens == null ? null : Math.max(0, metrics.input_tokens - (cached ?? 0));
    return {
      id: identify(metrics), label: label(metrics), metrics,
      values: {cached, otherInput, output: metrics.output_tokens},
      total: (cached ?? 0) + (otherInput ?? 0) + (metrics.output_tokens ?? 0)
    };
  });
}

function historyScopeParams(query, selected = "") {
  const params = new URLSearchParams(query.params);
  params.delete("client"); params.delete("limit"); params.delete("offset");
  params.set("limit", "50");
  if (selected) params.set("selected_client", selected);
  return params;
}

function historyRankValue(row, metric) {
  if (metric === "calls") return !row.calls && row.imported ? null : (row.calls ?? 0);
  return row.input_tokens == null && row.output_tokens == null ? null : (row.input_tokens ?? 0) + (row.output_tokens ?? 0);
}

function historyRankIncomplete(row, metric) {
  return historyRankValue(row, metric) == null || (metric === "tokens" && (row.input_tokens == null || row.output_tokens == null ||
    (row.token_coverage?.requests_without_observation ?? 0) > 0 ||
    (row.token_coverage?.input_reported ?? 0) < (row.token_coverage?.observations ?? 0) ||
    (row.token_coverage?.output_reported ?? 0) < (row.token_coverage?.observations ?? 0)));
}

function HistoryUserRanking({rows, provider, metric, rangeLabel, rangeKey, onSelect}) {
  useConsoleLocale();
  const create = y.createElement;
  const [search, setSearch] = y.useState("");
  const [all, setAll] = y.useState(false);
  const [active, setActive] = y.useState(null);
  const [pinned, setPinned] = y.useState(false);
  const [position, setPosition] = y.useState({left: 8, top: 8});
  const anchor = y.useRef(null), tip = y.useRef(null);
  const tooltipID = y.useId();
  const entries = rows.map(row => ({...row, key: JSON.stringify([row.attribution, row.tenant_id, row.client_id]),
    value: historyRankValue(row, metric)})).sort((a, b) => (b.value ?? -1) - (a.value ?? -1) || a.key.localeCompare(b.key));
  const filtered = entries.filter(row => [row.user_name, row.client_id, row.tenant_name, row.tenant_id].join(" ").toLowerCase().includes(search.toLowerCase()));
  const total = filtered.reduce((sum, row) => sum + (row.value ?? 0), 0);
  const tenantTotals = new Map();
  for (const row of entries) {
    const key = JSON.stringify([row.attribution, row.tenant_id]);
    if (!tenantTotals.has(key)) tenantTotals.set(key, {name: row.tenant_name || row.tenant_id || consoleText("history.unknownIdentity"), value: 0, unknown: false});
    const sum = tenantTotals.get(key); sum.value += row.value ?? 0; sum.unknown ||= historyRankIncomplete(row, metric);
  }
  const peak = Math.max(1, ...entries.map(row => row.value ?? 0));
  const visible = all ? filtered : filtered.slice(0, 10);
  const rest = all ? [] : filtered.slice(10);
  const current = filtered.find(row => row.key === active);
  const unit = metric === "tokens" ? "Token" : consoleText("history.callsUnit");
  function close() {setActive(null); setPinned(false); anchor.current = null;}
  function locate() {
    if (!anchor.current?.isConnected || !tip.current) return;
    const rect = (anchor.current.querySelector("[data-rank-fill]") || anchor.current).getBoundingClientRect();
    const box = tip.current.getBoundingClientRect();
    const clip = anchor.current.closest(".tenant-rank-scroll")?.getBoundingClientRect();
    if (rect.bottom < 0 || rect.top > window.innerHeight || (clip && (rect.bottom <= clip.top || rect.top >= clip.bottom))) {close(); return;}
    const next = {left: Math.max(8, Math.min(window.innerWidth - box.width - 8, rect.left + rect.width / 2 - box.width / 2)),
      top: Math.max(8, rect.top - box.height - 12)};
    setPosition(old => old.left === next.left && old.top === next.top ? old : next);
  }
  y.useLayoutEffect(locate);
  y.useEffect(close, [rangeKey, metric]);
  y.useEffect(() => {
    if (!active) return;
    const key = event => {if (event.key === "Escape") close();};
    const outside = event => {if (!anchor.current?.contains(event.target) && !tip.current?.contains(event.target)) close();};
    window.addEventListener("resize", locate); document.addEventListener("scroll", locate, true);
    document.addEventListener("keydown", key); document.addEventListener("pointerdown", outside);
    return () => {window.removeEventListener("resize", locate); document.removeEventListener("scroll", locate, true);
      document.removeEventListener("keydown", key); document.removeEventListener("pointerdown", outside);};
  }, [active]);
  const partial = row => historyRankIncomplete(row, metric);
  const color = row => row.attribution !== "captured" ? "#8791a5" :
    ["#4f77e8", "#a061dd", "#249c82", "#bd8c52"][Array.from(row.tenant_id || "").reduce((sum, c) => sum + c.charCodeAt(0), 0) % 4];
  return create(PanelSection, {title: consoleText("history.providerUsage", {provider: provider.name})}, create("div", {className: "tenant-rank"},
    create("div", {className: "tenant-rank-totals", "aria-label": consoleText("history.tenantTotals")}, ...Array.from(tenantTotals, ([key, row]) =>
      create("span", {key}, row.name + ": " + quotaNumber.format(row.value) + " " + unit + (row.unknown ? " (" + consoleText("history.knownSubtotal") + ")" : "")))),
    create("div", {className: "tenant-rank-toolbar"},
      create("label", null, consoleText("history.searchRank"), create("input", {className: "input", type: "search", value: search,
        "aria-label": consoleText("history.searchProviderRank", {provider: provider.name}), placeholder: consoleText("history.searchRankPlaceholder"),
        onChange: event => {setSearch(event.target.value); close();}})),
      create("button", {type: "button", className: eN.actionPill, "aria-expanded": all, onClick: () => {setAll(!all); close();}},
        all ? consoleText("history.showTop") : consoleText("history.showAllWithCount", {count: consoleNumber(filtered.length)}))),
    create(PanelNote, null, rangeLabel + " · " + consoleText("history.rankingSummary", {users: consoleNumber(new Set(filtered.map(row => row.client_id)).size), groups: consoleNumber(filtered.length)}) + " · " + (all ? consoleText("history.showingAll") : consoleText("history.showingTop")) + " · " + consoleText(filtered.some(partial) ? "history.matchSubtotal" : "history.matchTotal") + " " + quotaNumber.format(total) + " " + unit),
    filtered.length === 0 && create(PanelNote, null, consoleText("history.noMatchingHistory")),
    create("ol", {className: "tenant-rank-list" + (all ? " tenant-rank-scroll" : ""), "aria-label": consoleText("history.userRanking", {provider: provider.name})},
      visible.map((row, index) => create("li", {key: row.key, className: "tenant-rank-row"},
        create("span", {className: "tenant-rank-position"}, index + 1),
        create("details", {className: "tenant-rank-identity"}, create("summary", {"aria-label": consoleText("history.expandNamed", {user: row.user_name || row.client_id})},
          create("strong", null, row.user_name || row.client_id), create("span", null, row.client_id), create("small", null, consoleText("history.expandName"))),
          create("p", null, row.user_name || row.client_id, " · ", row.tenant_name || row.tenant_id || consoleText("history.unknownIdentity"))),
        create("div", {className: "tenant-rank-chart"},
          create("div", null, create("strong", null, row.value == null ? metric === "calls" ? consoleText("history.unknownCalls") : consoleText("history.unreported") : quotaNumber.format(row.value)), row.value == null ? "" : " " + unit,
            partial(row) && create("small", null, " · " + consoleText("history.knownSubtotal"))),
          create("button", {type: "button", className: "tenant-rank-track", "data-rank-tooltip-button": true,
            "aria-label": consoleText("history.openUsageTip", {user: (row.user_name || row.client_id) + " · " + row.client_id}),
            "aria-describedby": active === row.key ? tooltipID : undefined,
            onPointerEnter: event => {if (!pinned) {anchor.current = event.currentTarget; setActive(row.key);}},
            onPointerLeave: event => {if (!pinned && document.activeElement !== event.currentTarget) close();},
            onFocus: event => {anchor.current = event.currentTarget; setActive(row.key);},
            onBlur: () => {if (!pinned) close();},
            onClick: event => {anchor.current = event.currentTarget; setActive(row.key); setPinned(true);}},
            create("span", {"data-rank-fill": true, style: {width: Math.max(row.value === 0 ? .3 : 0, (row.value ?? 0) / peak * 100) + "%", background: color(row)}})),
          create("div", {className: "tenant-rank-meta"}, create("span", null, row.tenant_name || row.tenant_id || consoleText("history.unknownIdentity")),
            create("button", {type: "button", className: eN.actionPill, onClick: () => onSelect?.(row)}, consoleText("history.viewDetails"))))))),
    rest.length > 0 && create("div", {className: "tenant-rank-other"}, consoleText("history.otherGroups", {count: consoleNumber(rest.length),
      total: quotaNumber.format(rest.reduce((sum, row) => sum + (row.value ?? 0), 0)), unit}) + (rest.some(partial) ? " · " + consoleText("history.knownSubtotal") : "") + " · " + consoleText("history.groupedUsers")),
    create(PanelNote, null, consoleText("history.rankingHelp")),
    current && S.createPortal(create("div", {id: tooltipID, ref: tip, role: "tooltip", className: "tenant-rank-tooltip", style: position},
      create("strong", null, current.user_name || current.client_id),
      create("span", null, (current.tenant_name || current.tenant_id || consoleText("history.unknownIdentity")) + " · " + current.client_id),
      create("span", null, (current.value == null ? metric === "calls" ? consoleText("history.unknownCalls") : consoleText("history.unknownTokens") : quotaNumber.format(current.value) + " " + unit) + (partial(current) ? " · " + consoleText("history.knownSubtotal") : "")),
      create("small", null, rangeLabel + " · " + consoleText("history.pinTip"))), document.body)));
}

function HistoryProviderCharts({state, providerId, onSelect, metric = "calls", rangeLabel = "", rangeKey = "", dashboard = false, from}) {
  useConsoleLocale();
  const create = y.createElement;
  if (state.pending && !state.data) return create(PanelNote, null, consoleText("history.loadingUsage"));
  if (!state.data) return create(PanelNote, {error: state.error}, consoleText("history.usageUnavailable"));
  const rows = state.data.tenant_clients || (state.data.clients || []).map(row => ({...row, attribution: "unknown", tenant_id: null, user_name: row.client_id}));
  const providers = providerId ? historyProviders.filter(row => row.id === providerId) : [...historyProviders];
  if (!providerId && rows.some(row => !row.provider)) providers.push({id: "", name: consoleText("history.unknownProvider")});
  return create(y.Fragment, null,
    state.error && create(PanelNote, {error: true}, consoleText("history.staleResults")),
    dashboard && (state.data.incomplete_since || (state.data.coverage_start && Date.parse(from) < Date.parse(state.data.coverage_start))) &&
      create(PanelNote, null, consoleText("history.partialCoverage")),
    providers.map(provider => create(HistoryUserRanking, {key: provider.id, provider, metric, rangeLabel, rangeKey,
      rows: rows.filter(row => (row.provider || "") === provider.id), onSelect: row => onSelect?.(provider.id, row)})));
}

function ProviderUsageOverview() {
  useConsoleLocale();
  const create = y.createElement;
  const connected = Om(state => state.connectionStatus) === "connected";
  const [range, setRange] = y.useState(() => historyRange({preset: "24h"}));
  const refresh = y.useCallback(() => setRange(historyRange({preset: "24h"})), []);
  ng(refresh, connected);
  y.useEffect(() => {if (!connected) return; const timer = window.setInterval(refresh, 60000); return () => window.clearInterval(timer);}, [connected]);
  const state = usePanelRead("/usage-history/summary?from=" + encodeURIComponent(range.from) + "&to=" + encodeURIComponent(range.to), connected);
  return create(PanelSection, {title: consoleText("history.dashboardTitle")},
    create(PanelNote, null, consoleText("history.dashboardPeriod")),
    create(HistoryProviderCharts, {state, dashboard: true, from: range.from, rangeKey: range.from, rangeLabel: consoleText("history.dashboardRange")}));
}

function PanelHistoryPage() {
  const search = dr().search;
  return y.createElement(PanelHistory, {key: search, search});
}

function PanelHistory({search}) {
  useConsoleLocale();
  const create = y.createElement, initial = new URLSearchParams(search);
  const connected = Om(state => state.connectionStatus) === "connected";
  const [filter, setFilter] = y.useState(() => ({
    preset: historyPresets.some(([value]) => value === initial.get("preset")) ? initial.get("preset") : "7d",
    startDate: initial.get("startDate") || "", endDate: initial.get("endDate") || "",
    provider: initial.get("provider") || "", tenant: initial.get("tenant") || "", attribution: initial.get("attribution") || "",
    client: initial.get("client") || "", model: initial.get("model") || "", outcome: initial.get("outcome") || "",
    request_id: initial.get("request_id") || "", billing_status: initial.get("billing_status") || "", unit: initial.get("unit") || ""
  }));
  const [draft, setDraft] = y.useState(filter);
  const [query, setQuery] = y.useState(() => {
    const from = initial.get("from"), to = initial.get("to"), days = (Date.parse(to) - Date.parse(from)) / historyDay;
    return historyQuery(filter, from && to && days > 0 && days <= 400 ?
      {from, to, bucket: days <= 1 ? "hour" : days <= 31 ? "day" : "month"} : undefined);
  });
  const [page, setPage] = y.useState(0), [notice, setNotice] = y.useState("");
  const [view, setView] = y.useState("clients");
  const [metric, setMetric] = y.useState(initial.get("metric") === "tokens" ? "tokens" : "calls");
  const metricRef = y.useRef(metric); metricRef.current = metric;
  const version = y.useRef(0);
  const summary = usePanelRead("/usage-history/summary?" + query.params + "&bucket=" + query.bucket, connected);
  const detail = usePanelRead("/usage-history/requests?" + query.params + "&limit=" + historyLimit + "&offset=" + page * historyLimit, connected);
  const directory = usePanelRead("/tenants", connected);
  const scopeParams = historyScopeParams(query, filter.client);
  const scope = usePanelRead("/usage-history/clients?" + scopeParams, connected);
  const refresh = y.useCallback(() => {void summary.refresh(); void detail.refresh(); void scope.refresh();}, [summary.refresh, detail.refresh, scope.refresh]);
  ng(refresh, connected);
  useConsoleReadNotice(scope.error, "history.scopeError");
  useConsoleReadNotice(directory.error, "history.tenantsUnavailable");
  useConsoleReadNotice(summary.error, "history.usageUnavailable");
  useConsoleReadNotice(detail.error, "history.detailsError");
  const tenantMap = new Map((directory.data?.tenants || []).map(row => [row.id, row.name]));
  for (const row of scope.data?.tenant_options || []) if (row.id != null && !tenantMap.has(row.id)) tenantMap.set(row.id, row.name || row.id);
  const tenants = [{value: "", label: consoleText("users.allTenants")}, ...Array.from(tenantMap, ([value, label]) => ({value, label})),
    {value: "__unknown__", label: consoleText("history.unknownIdentity")}];
  const scopeKeyParams = historyScopeParams(query); scopeKeyParams.delete("selected_client");
  const scopeKey = scopeKeyParams.toString();
  const loadUsers = async q => {const params = new URLSearchParams(scopeKey); params.set("q", q); return op.get("/usage-history/clients?" + params);};
  function showNotice(key, tone = "error") {
    setNotice(key);
    consoleNotify(key, {}, tone);
  }
  function saveURL(next, nextQuery, nextMetric = metricRef.current) {
    const address = new URLSearchParams(nextQuery.params);
    for (const field of ["preset", "startDate", "endDate"]) if (next[field]) address.set(field, next[field]);
    address.set("metric", nextMetric);
    window.history.replaceState(null, "", "#/usage-history?" + address);
  }
  async function apply(next, keepRange = false) {
    const call = ++version.current;
    let nextQuery = historyQuery(next, keepRange ? {from: query.from, to: query.to, bucket: query.bucket} : undefined);
    if (!nextQuery) {showNotice("history.invalidDates"); return;}
    const changedScope = ["provider", "tenant", "attribution", "preset", "startDate", "endDate", "model", "outcome", "request_id", "billing_status", "unit"].some(key => next[key] !== filter[key]);
    if (next.client && changedScope) {
      try {
        const check = await op.get("/usage-history/clients?" + historyScopeParams(nextQuery, next.client));
        if (call !== version.current) return;
        if (check.selected_in_scope === false) {next = {...next, client: ""}; nextQuery = historyQuery(next, nextQuery);}
      } catch {if (call === version.current) showNotice("history.scopeCheckFailed"); return;}
    }
    if (call !== version.current) return;
    if (nextQuery.params === query.params && page === 0) refresh();
    setNotice(""); setPage(0); setFilter(next); setDraft(next); setQuery(nextQuery); saveURL(next, nextQuery);
  }
  y.useEffect(() => {
    if (filter.client && scope.data?.selected_in_scope === false) {
      showNotice("history.userOutOfScope", "warning");
      const next = {...filter, client: ""}, nextQuery = historyQuery(next, query);
      setFilter(next); setDraft(next); setQuery(nextQuery); setPage(0); saveURL(next, nextQuery);
    }
  }, [scope.data]);
  y.useEffect(() => () => {version.current++;}, []);
  const bind = field => ({name: field, value: draft[field], onChange: event => setDraft({...draft, [field]: event.target.value})});
  const input = (field, label, props) => create("label", null, label,
    create("input", {className: "input", "aria-label": label, style: {display: "block"}, ...bind(field), ...props}));
  const select = (field, label, options) => create("label", null, label,
    create("select", {className: "input", "aria-label": label, ...bind(field)}, create("option", {value: ""}, consoleText("history.all")),
      options.map(([value, name]) => create("option", {key: value, value}, name))));
  const button = (label, props) => create("button", {type: "button", className: eN.actionPill, ...props}, label);
  const totals = summary.data?.totals, coverage = summary.data?.coverage_start ?? detail.data?.coverage_start;
  const incomplete = summary.data?.incomplete_since ?? detail.data?.incomplete_since;
  const callsKnown = !(coverage && Date.parse(query.to) <= Date.parse(coverage)) && filter.outcome !== "imported";
  const maxPage = Math.max(0, Math.ceil((detail.data?.total ?? 0) / historyLimit) - 1);
  const byTime = historyBars(summary.data?.timeline || [], row => historyStamp(row.at), row => row.at, metric);
  const rangeLabel = consoleText("history.range", {from: historyStamp(query.from), to: historyStamp(query.to)});
  function exportPage() {
    if (!detail.data) return;
    const blob = new Blob([JSON.stringify({filter: {...filter, ...query, metric}, summary: summary.data, page: detail.data}, null, 2)], {type: "application/json;charset=utf-8"});
    const url = URL.createObjectURL(blob), link = document.createElement("a");
    link.href = url; link.download = "cliproxy-usage-page-" + (page + 1) + ".json"; link.click(); window.setTimeout(() => URL.revokeObjectURL(url), 0);
  }
  return create("div", {className: E9.page + " console-page tenant-history-page"},
    create(ConsolePageHeader, {title: consoleText("nav.usageHistory"), description: consoleText("history.description")}),
    create(PanelTenantFilters, {filters: filter, providers: [{value: "", label: consoleText("users.allProviders")}, ...historyProviders.map(row => ({value: row.id, label: row.name}))],
      tenants, selectedUser: scope.data?.selected?.client_id === filter.client ? scope.data.selected : null,
      scopeKey, loadUsers, contextNote: scope.pending ? consoleText("history.checkingUsers") : consoleText("history.searchScope"),
      onChange: patch => apply({...filter, ...patch}, !Object.hasOwn(patch, "preset"))}),
    scope.error && create(PanelNote, {error: true}, consoleText("history.scopeError")),
    directory.error && create(PanelNote, {error: true}, consoleText("history.tenantsUnavailable")),
    create("form", {onSubmit: event => {
      event.preventDefault();
      const keepRange = draft.preset === filter.preset && (draft.preset !== "custom" ||
        (draft.startDate === filter.startDate && draft.endDate === filter.endDate));
      void apply(draft, keepRange);
    }},
      create("details", null, create("summary", null, consoleText("history.moreFilters")),
        create("div", {style: {...quotaControls, alignItems: "end", margin: "12px 0"}},
          create("label", null, consoleText("history.timeRange"), create("select", {className: "input", ...bind("preset")},
            historyPresets.map(([value, key]) => create("option", {key: value, value}, consoleText(key))))),
          draft.preset === "custom" && create(y.Fragment, null, input("startDate", consoleText("history.startDate"), {type: "date", required: true}),
            input("endDate", consoleText("history.endDate"), {type: "date", required: true, min: draft.startDate})),
          input("model", consoleText("history.model"), {placeholder: consoleText("history.allModels")}), select("outcome", consoleText("history.result"), Object.entries(historyOutcomes).map(([id, key]) => [id, consoleText(key)])),
          input("request_id", consoleText("history.requestNumber"), {placeholder: consoleText("history.fullID")}), select("billing_status", consoleText("history.billingState"), Object.entries(historyBillingStates).map(([id, key]) => [id, consoleText(key)])),
          select("unit", consoleText("history.unit"), [["points", consoleText("history.points")], ["credits", "Credits"], ["CNY", "CNY"]]),
          create("button", {type: "submit", className: eN.actionPill}, consoleText("history.apply"))))),
    notice && create(PanelNote, {error: notice !== "history.userOutOfScope"}, consoleText(notice)),
    create(PanelNote, null, rangeLabel),
    coverage && Date.parse(query.from) < Date.parse(coverage) && create(PanelNote, null, consoleText("history.completeFrom", {date: historyStamp(coverage)})),
    incomplete && Date.parse(incomplete) < Date.parse(query.to) && create(PanelNote, {error: true}, consoleText("history.interrupted")),
    summary.data?.identity_coverage?.incomplete_since && create(PanelNote, {error: true}, consoleText("history.identityInterrupted")),
    (summary.data?.identity_coverage?.unknown_calls > 0 || summary.data?.identity_coverage?.unknown_usage) &&
      create(PanelNote, null, consoleText("history.unknownAttribution", {count: consoleNumber(summary.data.identity_coverage.unknown_calls || 0)})),
    summary.data?.billing_projection?.incomplete_since && create(PanelNote, {error: true}, consoleText("history.billingInterrupted")),
    totals && create(PanelNote, null, historyMetrics(totals, callsKnown).join(" · ")),
    summary.data?.billing?.length > 0 && create(PanelSection, {title: consoleText("history.chargedByUnit")}, create("div", {className: PN.grid},
      summary.data.billing.map(row => create(PanelCard, {key: [row.provider, row.client_id, row.unit].join(":"), title: historyTitle(row.provider) + " · " + (row.client_id || consoleText("history.overall")), icon: "¤"},
        create("p", null, consoleText("history.charge", {amount: quotaPretty(row.charged), unit: row.unit === "points" ? consoleText("history.points") : row.unit})), create(PanelNote, null, consoleText("history.reservation", {reserved: quotaPretty(row.reserved), pending: consoleNumber(row.pending)})))))),
    create(PanelSection, {title: consoleText("history.comparison"), action: create("div", {style: quotaControls},
      button(consoleText("history.byUser"), {"aria-pressed": view === "clients", onClick: () => setView("clients")}),
      button(consoleText("history.byTime"), {"aria-pressed": view === "time", onClick: () => setView("time")}),
      ...[["calls", consoleText("history.requests")], ["tokens", consoleText("history.tokens")]].map(([value, label]) => button(label, {"aria-pressed": metric === value,
        onClick: () => {setMetric(value); saveURL(filter, query, value);}})))},
      view === "time" && summary.data ? create(PanelUsageBars, {rows: byTime, metric, label: metric === "calls" ? consoleText("history.requestTrend") : consoleText("history.tokenTrend")}) :
        create(HistoryProviderCharts, {state: summary, providerId: filter.provider, metric, rangeLabel, rangeKey: query.params,
          onSelect: (provider, row) => apply({...filter, provider, client: row.client_id,
            tenant: row.attribution === "captured" ? row.tenant_id || "" : "", attribution: row.attribution === "captured" ? "" : "unknown"}, true)})),
    create(PanelSection, {title: consoleText("history.details"), action: button(consoleText("history.export"), {onClick: exportPage, disabled: !detail.data || detail.pending})},
      detail.error && create(PanelNote, {error: true}, consoleText("history.detailsError")), detail.pending && !detail.data && create(PanelNote, null, consoleText("history.detailsLoading")),
      detail.data && !detail.data.rows?.length && create(PanelNote, null, consoleText("history.noRecords")),
      detail.data?.rows?.length > 0 && create(HistoryTable, {rows: detail.data.rows}),
      detail.data?.total > 0 && create("div", {style: quotaControls},
        button(consoleText("history.prevPage"), {disabled: page === 0 || detail.pending, onClick: () => setPage(page - 1)}),
        create("span", {role: "status"}, consoleText("history.page", {page: consoleNumber(page + 1), pages: consoleNumber(maxPage + 1), total: quotaNumber.format(detail.data.total)})),
        button(consoleText("history.nextPage"), {disabled: page >= maxPage || detail.pending, onClick: () => setPage(page + 1)}))));
}

function HistoryTable({rows}) {
  useConsoleLocale();
  const create = y.createElement;
  const columns = [consoleText("history.beijingTimeLabel"), consoleText("history.userAndTenant"), consoleText("history.provider"), consoleText("history.model"), consoleText("history.result"), consoleText("history.input"), consoleText("history.output"), consoleText("history.cached"), consoleText("history.requestNumber"), "Trace ID", consoleText("history.billingDetails")];
  const cellStyle = {textAlign: "left", padding: "9px 12px", borderBottom: "1px solid var(--border-color)", whiteSpace: "nowrap"};
  return create("div", {className: "console-table-wrap", style: {overflowX: "auto", marginBottom: 12}},
    create("table", {className: "console-table", "aria-label": consoleText("history.details"), style: {width: "100%", borderCollapse: "collapse", fontSize: "0.85rem"}},
      create("thead", null, create("tr", null, columns.map(name => create("th", {key: name, scope: "col", style: cellStyle}, name)))),
      create("tbody", null, rows.map((row, index) => create("tr", {key: (row.request_id || row.at) + ":" + index}, [
        historyStamp(row.at), (row.user_name || row.client_id || "—") + " · " + (row.tenant_name || row.tenant_id || consoleText("history.unknownIdentity")), historyTitle(row.provider), row.model || "—",
        (row.usage_only ? consoleText("history.usageOnly") + " · " : "") + (historyOutcomes[row.outcome] ? consoleText(historyOutcomes[row.outcome]) : row.outcome) + (row.status_code ? " · " + row.status_code : ""),
        historyValue(row.input_tokens), historyValue(row.output_tokens), historyValue(row.cached_tokens), row.request_id || "—", row.trace_id || consoleText("history.noTrace"),
        row.billing?.length ? create("div", null, row.billing.map(attempt => create("details", {key: attempt.attempt_id, style: {maxWidth: "28em", whiteSpace: "normal"}},
          create("summary", null, quotaPretty(attempt.charged) + " " + (attempt.unit === "points" ? consoleText("history.points") : attempt.unit) + " · " + (historyBillingStates[attempt.state] ? consoleText(historyBillingStates[attempt.state]) : attempt.state)),
          create("p", null, consoleText("history.attempt", {id: attempt.attempt_id, reserved: quotaPretty(attempt.reserved)})),
          create("p", null, consoleText("history.billingPool", {account: attempt.account_id, pool: attempt.pool_id, cycle: attempt.cycle_id})),
          create("p", null, consoleText("history.dispatchedAt", {date: historyStamp(attempt.dispatch_at)})),
          attempt.reason && create("p", null, attempt.reason),
          create("pre", {style: {whiteSpace: "pre-wrap", overflowWrap: "anywhere", fontSize: ".75rem"}}, JSON.stringify({usage: attempt.usage, rate_snapshot: attempt.policy?.rates}, null, 2))))) : consoleText("history.unmetered")
      ].map((value, column) => create("td", {key: column, style: cellStyle}, value)))))));
}
