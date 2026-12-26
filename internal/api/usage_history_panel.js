const historyProviders = quotaProviders.map(provider => {
  const id = quotaPolicyKey(provider);
  return {id, historyId: id, name: provider.name};
});
const historySeries = [
  ["cached", "history.cached", "var(--viz-high, #16a34a)"],
  ["otherInput", "history.otherInput", "#4f77e8"],
  ["output", "history.output", "#a061dd"]
];
const historyComparisonMetrics = [
  ["calls", "history.requests", "history.requestTrend"],
  ["tokens", "history.tokens", "history.tokenTrend"],
  ["charged", "history.charged", "history.chargeTrend"]
];
const historyPresets = [
  ["today", "history.today"], ["week", "history.week"], ["month", "history.month"],
  ["7d", "history.days7"], ["30d", "history.days30"], ["24h", "history.hours24"],
  ["6m", "history.months6"], ["1y", "history.year1"], ["custom", "history.custom"]
];
const historyAdvancedFields = {
  model: "history.model", outcome: "history.result", request_id: "history.requestNumber",
  billing_status: "history.billingState", unit: "history.unit"
};
const historyOutcomes = {succeeded: "history.succeeded", failed: "history.failed", rejected: "history.rejected", canceled: "history.canceled", imported: "history.imported"};
const historyBillingStates = {reserved: "history.reserved", dispatched: "history.dispatched", settled: "history.settled", pending: "history.pending", released: "history.released"};
const historyDateOptions = {year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23", timeZone: "Asia/Shanghai"};
const historyDay = 86400000;
const historyLimit = 50;
const historyValue = value => value == null ? consoleText("history.unreported") : quotaNumber.format(value);
const historyStamp = value => value && Number.isFinite(Date.parse(value)) ? consoleDate(new Date(value), historyDateOptions) : "—";
const historyTitle = (id, providers = historyProviders) => providers.find(provider => provider.historyId === id)?.name ?? (id || consoleText("history.unassigned"));

function historyCutoff(value) {
  // The board copies a Beijing timestamp. Preserve any RFC3339 subsecond precision.
  if (typeof value !== "string") return null;
  const match = /^(\d{4}-\d\d-\d\d)[ T]((?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d{1,9})?)(Z|[+-]\d\d:\d\d)?$/.exec(value.trim());
  if (!match) return null;
  const [, date, time, zone] = match;
  const stamp = date + "T" + time + (zone || "+08:00");
  if (!Number.isFinite(Date.parse(stamp)) || new Date(date).toISOString().slice(0, 10) !== date) return null;
  return stamp;
}

function historyRelative(filter) {
  return filter.preset !== "custom" && !filter.fixed && !filter.cutoff;
}

function historyWindow(from, to) {
  const days = (Date.parse(to) - Date.parse(from)) / historyDay;
  if (!Number.isFinite(days) || days <= 0 || days > 400) return null;
  return {from, to, bucket: days <= 1 ? "hour" : days <= 31 ? "day" : "month"};
}

function historyRange(filter, now = new Date()) {
  const {preset, startDate, endDate, cutoff, fixed} = filter;
  if (fixed) return historyWindow(fixed.from, fixed.to);
  const exactEnd = cutoff && historyCutoff(cutoff);
  if (cutoff && !exactEnd) return null;
  const end = new Date(exactEnd || now);
  const start = new Date(end);
  if (preset === "custom") {
    if (cutoff || !startDate || !endDate || endDate < startDate) return null;
    start.setTime(Date.parse(startDate + "T00:00:00+08:00"));
    end.setTime(Date.parse(endDate + "T00:00:00+08:00") + historyDay);
  } else if (["today", "week", "month"].includes(preset)) {
    start.setTime(start.getTime() + 8 * 3600000);
    start.setUTCHours(0, 0, 0, 0);
    if (preset === "week") start.setUTCDate(start.getUTCDate() - (start.getUTCDay() + 6) % 7);
    if (preset === "month") start.setUTCDate(1);
    start.setTime(start.getTime() - 8 * 3600000);
    // The gateway requires a positive interval, even on the first tick of a new day.
    if (!exactEnd && start.getTime() === end.getTime()) end.setTime(end.getTime() + 1);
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
  if (!Number.isFinite(end.getTime()) || !Number.isFinite(start.getTime())) return null;
  return historyWindow(start.toISOString(), exactEnd || end.toISOString());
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

function historyBars(rows, label, identify, metric = "tokens", unit) {
  return rows.map(metrics => {
    if (metric === "charged") {
      const charge = historyRankValue(metrics, metric, unit);
      const amount = charge == null ? null : Number(quotaDecimal(charge));
      return {id: identify(metrics), label: label(metrics), metrics, charge, values: {charged: amount}, total: amount ?? 0};
    }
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

function historyRankValue(row, metric, unit) {
  if (metric === "calls") return !row.calls && row.imported ? null : (row.calls ?? 0);
  if (metric === "charged") {
    const charge = row.charged_by_unit?.[unit];
    return typeof charge === "string" ? quotaNano(charge) : null;
  }
  return row.input_tokens == null && row.output_tokens == null ? null : (row.input_tokens ?? 0) + (row.output_tokens ?? 0);
}

function historyRankIncomplete(row, metric, value) {
  return value == null || (metric === "tokens" && (row.input_tokens == null || row.output_tokens == null ||
    (row.token_coverage?.requests_without_observation ?? 0) > 0 ||
    (row.token_coverage?.input_reported ?? 0) < (row.token_coverage?.observations ?? 0) ||
    (row.token_coverage?.output_reported ?? 0) < (row.token_coverage?.observations ?? 0)));
}

function HistoryUserRanking({rows, provider, metric, unit: billingUnit, rangeLabel, rangeKey, onSelect, standalone = true}) {
  useConsoleLocale();
  const create = y.createElement;
  const [search, setSearch] = y.useState("");
  const [all, setAll] = y.useState(false);
  const [active, setActive] = y.useState(null);
  const [pinned, setPinned] = y.useState(false);
  const [position, setPosition] = y.useState({left: 8, top: 8});
  const anchor = y.useRef(null), tip = y.useRef(null);
  const tooltipID = y.useId();
  const chargeMetric = metric === "charged";
  const zero = chargeMetric ? 0n : 0;
  const formatValue = value => chargeMetric ? quotaPretty(quotaDecimal(value)) : quotaNumber.format(value);
  const groups = new Map();
  for (const row of rows) {
    const key = JSON.stringify([row.attribution, row.tenant_id, row.client_id]);
    const value = historyRankValue(row, metric, billingUnit);
    const incomplete = !chargeMetric && historyRankIncomplete(row, metric, value);
    const group = groups.get(key);
    if (!group) {
      groups.set(key, {...row, key, value, incomplete});
      continue;
    }
    if (value != null) group.value = (group.value ?? zero) + value;
    group.incomplete ||= incomplete;
  }
  const entries = [...groups.values()].sort((a, b) => {
    const av = a.value ?? -1, bv = b.value ?? -1;
    return av > bv ? -1 : av < bv ? 1 : a.key.localeCompare(b.key);
  });
  const filtered = entries.filter(row => [row.user_name, row.client_id, row.tenant_name, row.tenant_id].join(" ").toLowerCase().includes(search.toLowerCase()));
  const total = rows => rows.reduce((sum, row) => row.value == null ? sum : (sum ?? zero) + row.value, null);
  const partial = row => row.incomplete || row.value == null;
  const tenantTotals = new Map();
  for (const row of entries) {
    const key = JSON.stringify([row.attribution, row.tenant_id]);
    if (!tenantTotals.has(key)) tenantTotals.set(key, {name: row.tenant_name || row.tenant_id || consoleText("history.unknownIdentity"), value: null, unknown: false});
    const sum = tenantTotals.get(key);
    if (row.value != null) sum.value = (sum.value ?? zero) + row.value;
    sum.unknown ||= partial(row);
  }
  const peak = entries.reduce((max, row) => Math.max(max, Number(row.value ?? zero)), chargeMetric ? 0 : 1) || 1;
  const visible = all ? filtered : filtered.slice(0, 10);
  const rest = all ? [] : filtered.slice(10);
  const current = filtered.find(row => row.key === active);
  const unit = chargeMetric ? billingUnit : metric === "tokens" ? "Token" : consoleText("history.callsUnit");
  const formatTotal = value => value == null && chargeMetric ? consoleText("history.noChargeRecorded") : formatValue(value ?? zero) + " " + unit;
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
  y.useEffect(close, [rangeKey, metric, unit]);
  y.useEffect(() => {
    if (!active) return;
    const key = event => {if (event.key === "Escape") close();};
    const outside = event => {if (!anchor.current?.contains(event.target) && !tip.current?.contains(event.target)) close();};
    window.addEventListener("resize", locate); document.addEventListener("scroll", locate, true);
    document.addEventListener("keydown", key); document.addEventListener("pointerdown", outside);
    return () => {window.removeEventListener("resize", locate); document.removeEventListener("scroll", locate, true);
      document.removeEventListener("keydown", key); document.removeEventListener("pointerdown", outside);};
  }, [active]);
  const color = row => row.attribution !== "captured" ? "#8791a5" :
    ["#4f77e8", "#a061dd", "#249c82", "#bd8c52"][Array.from(row.tenant_id || "").reduce((sum, c) => sum + c.charCodeAt(0), 0) % 4];
  const ranking = create("div", {className: "tenant-rank history-rank"},
    create("div", {className: "tenant-rank-totals", "aria-label": consoleText("history.tenantTotals")}, ...Array.from(tenantTotals, ([key, row]) =>
      create("span", {key}, row.name + ": " + formatTotal(row.value) + (row.unknown && (!chargeMetric || row.value != null) ? " (" + consoleText("history.knownSubtotal") + ")" : "")))),
    create("div", {className: "tenant-rank-toolbar"},
      create("label", null, consoleText("history.searchRank"), create("input", {className: "input", type: "search", value: search,
        "aria-label": consoleText("history.searchProviderRank", {provider: provider.name}), placeholder: consoleText("history.searchRankPlaceholder"),
        onChange: event => {setSearch(event.target.value); close();}})),
      filtered.length > 10 && create("button", {type: "button", className: "console-button", "aria-expanded": all, onClick: () => {setAll(!all); close();}},
        all ? consoleText("history.showTop") : consoleText("history.showAllWithCount", {count: consoleNumber(filtered.length)}))),
    create("p", {className: "history-range"}, consoleText("history.rankingSummary", {users: consoleNumber(new Set(filtered.map(row => row.client_id)).size), groups: consoleNumber(filtered.length)}) + " · " + consoleText(filtered.some(partial) ? "history.matchSubtotal" : "history.matchTotal") + " " + formatTotal(total(filtered))),
    filtered.length === 0 && create(PanelNote, null, consoleText("history.noMatchingHistory")),
    create("ol", {className: "tenant-rank-list" + (all ? " tenant-rank-scroll" : ""), "aria-label": consoleText("history.userRanking", {provider: provider.name})},
      visible.map((row, index) => create("li", {key: row.key, className: "tenant-rank-row"},
        create("span", {className: "tenant-rank-position"}, index + 1),
        create("div", {className: "tenant-rank-identity"},
          create("strong", null, row.user_name || row.client_id),
          row.user_name && row.user_name !== row.client_id && create("span", null, row.client_id),
          create("span", null, row.tenant_name || row.tenant_id || consoleText("history.unknownIdentity"))),
        create("div", {className: "tenant-rank-chart"},
          create("div", null, create("strong", null, row.value == null ? consoleText(chargeMetric ? "history.noChargeRecorded" : metric === "calls" ? "history.unknownCalls" : "history.unreported") : formatValue(row.value)), row.value == null ? "" : " " + unit,
            row.incomplete && create("small", null, " · " + consoleText("history.knownSubtotal"))),
          create("button", {type: "button", className: "tenant-rank-track", "data-rank-tooltip-button": true,
            "aria-label": consoleText("history.openUsageTip", {user: (row.user_name || row.client_id) + " · " + row.client_id}),
            "aria-describedby": active === row.key ? tooltipID : undefined,
            onPointerEnter: event => {if (!pinned) {anchor.current = event.currentTarget; setActive(row.key);}},
            onPointerLeave: event => {if (!pinned && document.activeElement !== event.currentTarget) close();},
            onFocus: event => {anchor.current = event.currentTarget; setActive(row.key);},
            onBlur: () => {if (!pinned) close();},
            onClick: event => {anchor.current = event.currentTarget; setActive(row.key); setPinned(true);}},
            create("span", {key: metric, "data-rank-fill": true, style: {transform: "scaleX(" + Math.max(row.value === zero ? .003 : 0, Number(row.value ?? zero) / peak) + ")", background: color(row)}})),
          onSelect && row.client_id && create("button", {type: "button", className: "console-button history-rank-details", onClick: () => onSelect(row)}, consoleText("history.loadDetails")))))),
    rest.length > 0 && create("div", {className: "tenant-rank-other"}, consoleText("history.otherGroups", {count: consoleNumber(rest.length),
      total: formatTotal(total(rest))}) + (rest.some(partial) ? " · " + consoleText("history.knownSubtotal") : "") + " · " + consoleText("history.groupedUsers")),
    entries.length > 0 && create("details", {className: "history-rank-help"}, create("summary", null, consoleText("history.tenantTotals")), create("p", null, consoleText("history.rankingHelp"))),
    current && S.createPortal(create("div", {id: tooltipID, ref: tip, role: "tooltip", className: "tenant-rank-tooltip history-rank-tooltip", style: position},
      create("strong", null, current.user_name || current.client_id),
      create("span", null, (current.tenant_name || current.tenant_id || consoleText("history.unknownIdentity")) + " · " + current.client_id),
      create("span", null, (current.value == null ? consoleText(chargeMetric ? "history.noChargeRecorded" : metric === "calls" ? "history.unknownCalls" : "history.unknownTokens") : formatValue(current.value) + " " + unit) + (current.incomplete ? " · " + consoleText("history.knownSubtotal") : "")),
      create("small", null, rangeLabel + " · " + consoleText("history.pinTip"))), document.body));
  return standalone ? create(PanelSection, {title: consoleText("history.providerUsage", {provider: provider.name})}, ranking) : ranking;
}

function historyReadMessage(key, state) {
  const message = consoleText(key);
  if (Number.isInteger(state.status)) return message + " (HTTP " + state.status + ")";
  return state.timedOut ? message + " " + consoleText("history.requestTimedOut") : message;
}

function HistoryProviderCharts({state, provider, catalog = [], onSelect, metric = "calls", rangeLabel = "", rangeKey = "", dashboard = false, from}) {
  useConsoleLocale();
  const create = y.createElement;
  if (state.pending && !state.data) return create(PanelNote, null, consoleText("history.loadingUsage"));
  if (!state.data) return create(PanelNote, {error: state.error}, historyReadMessage("history.usageUnavailable", state));
  const rows = state.data.tenant_clients || (state.data.clients || []).map(row => ({...row, attribution: "unknown", tenant_id: null, user_name: row.client_id}));
  const hasCharges = metric !== "charged" || rows.some(row => historyRankValue(row, metric, provider?.billingUnit) != null);
  let providers = [provider];
  if (!provider) {
    // Match stored provider keys just as dashboardHistoryProviders does for traffic totals.
    const labels = new Map(catalog.map(entry => [historyProviderID(entry.id), entry.name]));
    providers = [...new Set(rows.map(row => row.provider).filter(id => labels.has(id)))]
      .map(id => ({id, historyId: id, name: labels.get(id)}));
  }
  return create(y.Fragment, null,
    state.error && create(PanelNote, {error: true}, historyReadMessage("history.staleResults", state)),
    dashboard && (state.data.incomplete_since || (state.data.coverage_start && Date.parse(from) < Date.parse(state.data.coverage_start))) &&
      create(PanelNote, null, consoleText("history.partialCoverage")),
    !hasCharges && create(PanelNote, null, consoleText("history.noChargesInScope")),
    hasCharges && !providers.length && create("div", {className: "console-empty"}, consoleText("quota.no_usage_details_in_this_scope")),
    hasCharges && providers.map(entry => create(HistoryUserRanking, {key: entry.id, provider: entry, metric, unit: entry.billingUnit, rangeLabel, rangeKey, standalone: dashboard,
      // A scoped summary already filters by pool and may return rows labeled with its protocol.
      rows: provider ? rows : rows.filter(row => (row.provider || "") === entry.historyId), onSelect})));
}

function dashboardHistoryTraffic(summary) {
  const start = new Date(Date.now() - 24 * 60 * 60 * 1000);
  start.setUTCMinutes(0, 0, 0);
  const outcomes = (row = {}) => ({success: row.succeeded ?? 0,
    failed: (row.failed ?? 0) + (row.rejected ?? 0) + (row.canceled ?? 0)});
  const hours = new Map((summary.timeline ?? []).map(row => [Date.parse(row.at), row]));
  const formatHour = new Intl.DateTimeFormat("en-GB", {hour: "2-digit", minute: "2-digit", timeZone: "Asia/Shanghai"});
  const buckets = Array.from({length: 25}, (_, i) => {
    const at = start.getTime() + i * 3600000;
    return {time: formatHour.format(at) + " - " + formatHour.format(at + 3600000), ...outcomes(hours.get(at))};
  });
  const {success: totalSuccess, failed: totalFailure} = outcomes(summary.totals);
  const total = totalSuccess + totalFailure;
  const peaks = buckets.map(bucket => bucket.success + bucket.failed);
  const peakTotal = Math.max(...peaks);
  return {buckets, totalSuccess, totalFailure, total, successRate: total ? totalSuccess / total * 100 : null,
    peakTotal, peakIndex: peakTotal ? peaks.indexOf(peakTotal) : -1, windowMinutes: 24 * 60};
}

function dashboardHistoryProviders(summary, runtime, previous) {
  const rows = new Map();
  const previousByID = new Map(previous.map(row => [historyProviderID(row.id), row]));
  for (const provider of runtime ?? []) {
    const id = historyProviderID(provider.id);
    rows.set(id, {...previousByID.get(id), id, credentials: provider.credentials.length, buckets: [], success: 0, failure: 0});
  }
  for (const client of summary.clients ?? []) {
    const row = rows.get(client.provider || "");
    if (!row) continue;
    row.success += client.succeeded ?? 0;
    row.failure += (client.failed ?? 0) + (client.rejected ?? 0) + (client.canceled ?? 0);
  }
  return [...rows.values()].map(row => {
    const total = row.success + row.failure;
    return {...row, total, successRate: total ? row.success / total * 100 : null};
  }).sort((a, b) => b.total - a.total || a.id.localeCompare(b.id));
}

function ProviderUsageOverview({state, catalog}) {
  useConsoleLocale();
  const create = y.createElement;
  const range = historyRange({preset: "24h"});
  return create(PanelSection, {
    title: consoleText("history.dashboardTitle"),
    action: create("div", {className: "console-toolbar", style: {marginBlock: 0, alignItems: "center"}},
      create("span", {className: "console-help"}, consoleText("history.dashboardPeriod")),
      create(Yi, {to: "/usage-history", className: "ark-quota-link"}, consoleText("nav.usageHistory")))
  },
    create(HistoryProviderCharts, {state, catalog: catalog.providers, dashboard: true, from: range.from, rangeKey: range.from, rangeLabel: consoleText("history.dashboardRange")}));
}

function PanelHistoryPage() {
  const search = dr().search;
  return y.createElement(PanelHistory, {key: search, search});
}

function HistoryUsageBoardSettings({connected}) {
  const create = y.createElement;
  const path = "/usage-board/providers";
  const [open, setOpen] = y.useState(false);
  const settings = usePanelRead(path, connected && open);
  const [saving, setSaving] = y.useState(false);
  const [change, setChange] = y.useState(null);
  const revision = settings.data?.revision;
  const busy = saving || settings.pending || settings.error || !revision;

  async function toggle(provider, undo = false) {
    if (busy || change?.revision !== revision || change.id !== provider.id) return;
    setSaving(true);
    setChange(null);
    try {
      const saved = await op.patch(path, {
        expected_revision: revision,
        provider: provider.id,
        enabled: !provider.enabled
      });
      if (!undo) setChange({id: provider.id, revision: saved.revision, undo: true});
      await settings.refresh();
      consoleNotify("history.boardSaved", {}, "success");
    } catch {
      await settings.refresh();
      consoleNotify("history.boardSaveFailed", {}, "error");
    } finally {
      setSaving(false);
    }
  }

  if (!connected) return null;
  const providers = settings.data?.providers || [];
  return create("details", {className: "history-board-settings", onToggle: event => {
    setOpen(event.currentTarget.open);
    if (!event.currentTarget.open) setChange(null);
  }},
    create("summary", null, consoleText("history.boardTitle")),
    create("p", {className: "console-help"}, consoleText("history.boardHelp")),
    settings.error && create(PanelNote, {error: true}, consoleText("history.boardReadFailed")),
    settings.pending && !settings.data && create(PanelNote, null, consoleText("history.boardLoading")),
    settings.data && !providers.length && create(PanelNote, null, consoleText("quota.noConfiguredProviders")),
    providers.map(provider => {
      const name = provider.name || provider.id;
      const active = change?.id === provider.id && change.revision === revision;
      return create("div", {key: provider.id, className: "history-board-row"},
        create("strong", null, name),
        create("button", {type: "button", className: "console-button", role: "switch",
          "aria-checked": provider.enabled, "aria-label": consoleText("history.boardProvider", {provider: name}),
          disabled: busy, onClick: () => setChange({id: provider.id, revision})},
          consoleText(provider.enabled ? "history.boardOn" : "history.boardOff")),
        active && (change.undo ?
          create("button", {type: "button", className: "console-button", disabled: busy, onClick: () => toggle(provider, true)}, consoleText("history.undo")) :
          create("div", {className: "history-board-confirm", role: "group", "aria-label": name},
            create("span", {role: "status"}, consoleText(provider.enabled ? "history.hideFromBoard" : "history.showOnBoard", {provider: name})),
            create("button", {type: "button", className: "console-primary", disabled: busy, onClick: () => toggle(provider)},
              consoleText(provider.enabled ? "history.confirmOff" : "history.confirmOn")),
            create("button", {type: "button", className: "console-button", onClick: () => setChange(null)}, consoleText("users.cancel")))));
    }));
}

function PanelHistory({search}) {
  useConsoleLocale();
  const create = y.createElement, initial = new URLSearchParams(search);
  const connected = Om(state => state.connectionStatus) === "connected";
  const catalog = useProviderCatalog(connected);
  const overview = catalog.runtime;
  const [filter, setFilter] = y.useState(() => ({
    preset: historyPresets.some(([value]) => value === initial.get("preset")) ? initial.get("preset") : "7d",
    startDate: initial.get("startDate") || "", endDate: initial.get("endDate") || "",
    cutoff: initial.get("cutoff") || "",
    fixed: initial.get("range") !== "relative" && !initial.get("cutoff") && initial.get("from") && initial.get("to")
      ? {from: initial.get("from"), to: initial.get("to")} : null,
    provider: initial.get("provider")?.trim() || "", tenant: initial.get("tenant") || "", attribution: initial.get("attribution") || "",
    client: initial.get("client") || "", model: initial.get("model") || "", outcome: initial.get("outcome") || "",
    request_id: initial.get("request_id") || "", billing_status: initial.get("billing_status") || "", unit: initial.get("unit") || ""
  }));
  const [draft, setDraft] = y.useState({});
  const [timeDraft, setTimeDraft] = y.useState(null);
  const [query, setQuery] = y.useState(() => historyQuery(filter) || {params: ""});
  const relative = historyRelative(filter);
  const [page, setPage] = y.useState(0), [notice, setNotice] = y.useState("");
  const [detailsOpen, setDetailsOpen] = y.useState(() => Boolean(filter.request_id));
  const detailTarget = y.useRef(null), focusDetails = y.useRef(null);
  const [view, setView] = y.useState("clients");
  const [metric, setMetric] = y.useState(() => historyComparisonMetrics.find(([value]) => value === initial.get("metric"))?.[0] ?? "calls");
  const metricRef = y.useRef(metric); metricRef.current = metric;
  const version = y.useRef(0);
  const validating = y.useRef(null);
  const byProviderID = new Map();
  for (const entry of catalog.providers) {
    const historyId = entry.historyId ?? historyProviderID(entry.id);
    const {name, billingUnit} = entry;
    if (!historyId) continue;
    const existing = byProviderID.get(historyId);
    if (existing) {
      const label = name === existing.name ? name + " (" + entry.id + ")" : name;
      const sharedNames = [...new Set([...(existing.sharedNames ?? [existing.name]), label])];
      byProviderID.set(historyId, {...existing, sharedNames, billingUnit: existing.billingUnit === billingUnit ? billingUnit : null});
      continue;
    }
    // The API strips one compatibility prefix before looking up stored records.
    const id = historyId.startsWith("openai-compatible-") ? entry.id : historyId;
    byProviderID.set(historyId, {id, historyId, name, billingUnit});
  }
  const historyId = byProviderID.has(filter.provider) ? filter.provider : catalog.providers.find(entry => entry.id === filter.provider)?.historyId;
  const providers = [...byProviderID.values()];
  const provider = byProviderID.get(historyId);
  const soleProvider = !filter.provider && !catalog.pending && !catalog.error && providers.length === 1 ? providers[0].id : "";
  y.useEffect(() => {
    if (soleProvider) void apply({...filter, provider: soleProvider}, true);
  }, [soleProvider]);
  const historyEnabled = connected && Boolean(provider && query.params);
  const summary = usePanelRead("/usage-history/summary?" + query.params + "&bucket=" + query.bucket, historyEnabled);
  const detail = usePanelRead("/usage-history/requests?" + query.params + "&limit=" + historyLimit + "&offset=" + page * historyLimit,
    historyEnabled && detailsOpen);
  const directory = usePanelRead("/tenants", historyEnabled);
  const scopeParams = historyScopeParams(query, filter.client);
  const scope = usePanelRead("/usage-history/clients?" + scopeParams,
    historyEnabled && (Boolean(filter.client) || !summary.pending || Boolean(summary.data)));
  y.useLayoutEffect(() => {
    const target = detailTarget.current;
    if (!focusDetails.current || !target) return;
    if (focusDetails.current === "open") {
      target.focus({preventScroll: true});
      target.scrollIntoView({block: "start"});
      focusDetails.current = "loading";
    }
    // The ranking above the list changes height when the filtered summary arrives.
    if (document.activeElement !== target) focusDetails.current = null;
    else if (!summary.pending && !detail.pending && !scope.pending) {
      target.scrollIntoView({block: "start"});
      focusDetails.current = null;
    }
  });
  const refresh = y.useCallback(() => {void summary.refresh(); void detail.refresh(); void scope.refresh();}, [summary.refresh, detail.refresh, scope.refresh]);
  ng(relative ? () => apply(filter) : refresh, historyEnabled);
  useConsoleReadNotice(scope.error, "history.scopeError");
  useConsoleReadNotice(directory.error, "history.tenantsUnavailable");
  useConsoleReadNotice(summary.error, "history.usageUnavailable");
  useConsoleReadNotice(detail.error, "history.detailsError");
  const tenantMap = new Map((directory.data?.tenants || []).map(row => [row.id, row.name]));
  for (const row of scope.data?.tenant_options || []) if (row.id != null && !tenantMap.has(row.id)) tenantMap.set(row.id, row.name || row.id);
  const tenants = [{value: "", label: consoleText("users.allTenants")}, ...Array.from(tenantMap, ([value, label]) => ({value, label})),
    {value: "__unknown__", label: consoleText("history.unknownIdentity")}];
  const previousUser = y.useRef(null);
  const selectedUser = [scope.data?.selected, previousUser.current].find(user => user?.client_id === filter.client);
  y.useEffect(() => {previousUser.current = selectedUser;}, [selectedUser]);
  const userLabel = selectedUser?.user_name || filter.client;
  const noUserRecords = filter.client && !scope.pending && !scope.error && scope.data?.selected_in_scope === false;
  const scopeKey = historyScopeParams(query).toString();
  const loadUsers = async q => {
    if (!historyEnabled) return {rows: [], total: 0};
    const params = new URLSearchParams(scopeKey);
    params.set("q", q);
    return op.get("/usage-history/clients?" + params);
  };
  function showNotice(key) {
    setNotice(key);
    consoleNotify(key, {}, "error");
  }
  function saveURL(next, nextQuery, nextMetric = metricRef.current) {
    if (!nextQuery.params) return;
    const address = new URLSearchParams(nextQuery.params);
    for (const field of ["preset", "startDate", "endDate", "cutoff"]) if (next[field]) address.set(field, next[field]);
    if (historyRelative(next)) address.set("range", "relative");
    address.set("metric", nextMetric);
    window.history.replaceState(window.history.state, "", "#/usage-history?" + address);
  }
  async function apply(next, keepRange = false, openDetails = false) {
    const call = ++version.current;
    validating.current?.abort();
    validating.current = null;
    const nextQuery = historyQuery(next, keepRange && query.params ? query : undefined);
    if (!nextQuery) {showNotice(next.cutoff ? "history.invalidCutoff" : "history.invalidDates"); return false;}
    // Historical membership is a match check. An empty result must never widen the query.
    if (next.client && !openDetails && (next.tenant !== filter.tenant || next.attribution !== filter.attribution)) {
      const request = new AbortController();
      validating.current = request;
      try {
        await op.get("/usage-history/clients?" + historyScopeParams(nextQuery, next.client), {signal: request.signal});
      } catch {if (call === version.current) showNotice("history.scopeCheckFailed"); return;}
      finally {if (validating.current === request) validating.current = null;}
    }
    if (call !== version.current) return;
    if (nextQuery.params === query.params && page === 0) refresh();
    focusDetails.current = openDetails ? "open" : null;
    if (openDetails || next.request_id) setDetailsOpen(true);
    setNotice(""); setPage(0); setFilter(next); setQuery(nextQuery); saveURL(next, nextQuery);
    return true;
  }
  y.useEffect(() => () => {version.current++; validating.current?.abort();}, []);
  function quickFilter(patch) {
    if (!patch.preset) return apply({...filter, ...patch}, true);
    if (patch.preset === "custom") {
      setTimeDraft({startDate: filter.startDate, endDate: filter.endDate});
      return;
    }
    if (timeDraft && !Object.hasOwn(timeDraft, "cutoff")) setTimeDraft(null);
    return apply({...filter, ...patch, startDate: "", endDate: "", fixed: null});
  }
  async function submitTime(event) {
    event.preventDefault();
    if (Object.hasOwn(timeDraft, "cutoff")) {
      if (!historyCutoff(timeDraft.cutoff)) {showNotice("history.invalidCutoff"); return;}
      if (await apply({...filter, cutoff: timeDraft.cutoff.trim(), fixed: null})) setTimeDraft(null);
    } else {
      const same = filter.preset === "custom" && filter.startDate === timeDraft.startDate && filter.endDate === timeDraft.endDate;
      if (await apply({...filter, ...timeDraft, preset: "custom", fixed: same ? filter.fixed : null, cutoff: ""}, same)) setTimeDraft(null);
    }
  }
  const advancedFields = Object.keys(historyAdvancedFields);
  const pending = advancedFields.some(field => (draft[field] ?? filter[field]) !== filter[field]);
  const applied = advancedFields.filter(field => filter[field]).map(field => {
    const value = filter[field];
    const key = field === "outcome" ? historyOutcomes[value] : field === "billing_status" ? historyBillingStates[value] : null;
    return consoleText(historyAdvancedFields[field]) + " " + (key ? consoleText(key) : value);
  });
  async function applyAdvanced(clear) {
    const values = Object.fromEntries(advancedFields.map(field => [field, clear ? "" : (draft[field] ?? filter[field]).trim()]));
    if (await apply({...filter, ...values}, true)) setDraft({});
  }
  const bind = field => {
    const [values, update] = Object.hasOwn(historyAdvancedFields, field) ? [draft, setDraft] : [timeDraft, setTimeDraft];
    return {name: field, value: values[field] ?? filter[field], onChange: event => update({...values, [field]: event.target.value})};
  };
  const input = (field, label, props) => create("label", null, label,
    create("input", {className: "input", "aria-label": label, style: {display: "block"}, ...bind(field), ...props}));
  const select = (field, label, options) => create("label", null, label,
    create("select", {className: "input", "aria-label": label, ...bind(field)}, create("option", {value: ""}, consoleText("history.all")),
      options.map(([value, name]) => create("option", {key: value, value}, name))));
  const button = (label, props) => create("button", {type: "button", className: "console-button", ...props}, label);
  const totals = summary.data?.totals, coverage = summary.data?.coverage_start ?? detail.data?.coverage_start;
  const incomplete = summary.data?.incomplete_since ?? detail.data?.incomplete_since;
  const callsKnown = !(coverage && Date.parse(query.to) <= Date.parse(coverage)) && filter.outcome !== "imported";
  const maxPage = Math.max(0, Math.ceil((detail.data?.total ?? 0) / historyLimit) - 1);
  const billingUnit = provider?.billingUnit;
  const knownUnits = [...new Set([billingUnit, filter.unit, draft.unit, ...(summary.data?.billing || []).map(row => row.unit)].filter(Boolean))];
  const byTime = historyBars(summary.data?.timeline || [], row => historyStamp(row.at), row => row.at, metric, billingUnit);
  const timeChartLabel = consoleText(historyComparisonMetrics.find(([value]) => value === metric)[2]);
  const rangeStamp = value => historyStamp(value) + (relative ? "" : value?.match(/\.\d*[1-9]\d*/)?.[0] || "");
  const rangeLabel = consoleText("history.range", {from: rangeStamp(query.from), to: rangeStamp(query.to)});
  function exportPage() {
    if (!detail.data) return;
    const blob = new Blob([JSON.stringify({filter: {...filter, ...query, metric}, summary: summary.data, page: detail.data}, null, 2)], {type: "application/json;charset=utf-8"});
    const url = URL.createObjectURL(blob), link = document.createElement("a");
    link.href = url; link.download = "cliproxy-usage-page-" + (page + 1) + ".json"; link.click(); window.setTimeout(() => URL.revokeObjectURL(url), 0);
  }
  const providerChooser = create("section", {className: "history-provider-section", "aria-labelledby": "history-provider-label"},
    create("h2", {id: "history-provider-label"}, consoleText("history.chooseProvider")),
    create("div", {className: "history-segments history-provider-options", role: "group", "aria-labelledby": "history-provider-label"},
      providers.map(entry => button(entry.sharedNames ? consoleText("history.sharedProviderName", {name: entry.name}) : entry.name, {key: entry.id, "aria-pressed": entry === provider,
        onClick: () => {if (entry !== provider) return apply({...filter, provider: entry.id}, true);}}))),
    connected && !providers.length && catalog.pending && create(PanelNote, null, consoleText("providers.catalogLoading")),
    catalog.error && create(PanelNote, {error: true}, consoleText("providers.catalogFailed")),
    overview.error && create(PanelNote, {error: true}, consoleText("quota.could_not_refresh_the_provider_overview")),
    !providers.length && !catalog.pending && !overview.pending && create(PanelNote, null, consoleText("quota.noConfiguredProviders")));
  const results = provider && create("div", {className: "history-data"},
    provider.sharedNames && create(PanelNote, null, consoleText("history.sharedProvider", {names: provider.sharedNames.join(", ")})),
    create(PanelTenantFilters, {filters: filter, periods: historyPresets,
      tenants, selectedUser,
      scopeKey, loadUsers, contextNote: scope.pending ? consoleText("history.checkingUsers") : consoleText("history.searchScope"),
      onChange: quickFilter}),
    noUserRecords && create(PanelNote, null, consoleText("history.userOutOfScope", {user: userLabel}),
      button(consoleText("history.showAllUsers"), {onClick: () => apply({...filter, client: ""}, true)})),
    scope.error && create(PanelNote, {error: true}, historyReadMessage("history.scopeError", scope)),
    directory.error && create(PanelNote, {error: true}, consoleText("history.tenantsUnavailable")),
    create("div", {className: "history-window"},
      create("p", {className: "history-range"}, !relative && create("strong", null, consoleText("history.fixedRange") + " · "), rangeLabel),
      !timeDraft && (filter.preset === "custom" ?
        button(consoleText("history.editDates"), {onClick: () => quickFilter({preset: "custom"})}) :
        button(consoleText("history.boardCutoff"), {onClick: () => setTimeDraft({cutoff: filter.cutoff})})),
      !relative && filter.preset !== "custom" && button(consoleText("history.unpin"), {onClick: () => {
        setTimeDraft(null);
        return apply({...filter, fixed: null, cutoff: ""});
      }})),
    timeDraft && create("form", {className: "history-time-form", onSubmit: submitTime},
      Object.hasOwn(timeDraft, "cutoff") && create("p", {className: "console-help", id: "history-cutoff-help"}, consoleText("history.cutoffHelp")),
      create("div", {className: "console-toolbar"},
        Object.hasOwn(timeDraft, "cutoff") ?
          input("cutoff", consoleText("history.cutoff"), {placeholder: "YYYY-MM-DD HH:mm:ss", required: true, autoFocus: true, "aria-describedby": "history-cutoff-help"}) :
          create(y.Fragment, null,
            input("startDate", consoleText("history.startDate"), {type: "date", required: true, autoFocus: true}),
            input("endDate", consoleText("history.endDate"), {type: "date", required: true, min: timeDraft.startDate})),
        create("button", {type: "submit", className: "console-primary"}, consoleText("history.applyTime")),
        button(consoleText("users.cancel"), {onClick: () => {setTimeDraft(null); setNotice("");}}))),
    !query.params && !notice && create(PanelNote, {error: true}, consoleText(filter.cutoff ? "history.invalidCutoff" : "history.invalidDates")),
    create("form", {className: "history-more-filters", onSubmit: event => {event.preventDefault(); return applyAdvanced(false);}},
      create("details", null, create("summary", null, consoleText("history.moreFilters"),
        pending && create("strong", {className: "history-pending", role: "status"}, consoleText("history.pendingFilters"))),
        create("div", {className: "console-toolbar"},
          input("model", consoleText("history.model"), {placeholder: consoleText("history.allModels")}),
          select("outcome", consoleText("history.result"), Object.entries(historyOutcomes).map(([id, key]) => [id, consoleText(key)])),
          input("request_id", consoleText("history.requestNumber"), {placeholder: consoleText("history.fullID")}),
          select("billing_status", consoleText("history.billingState"), Object.entries(historyBillingStates).map(([id, key]) => [id, consoleText(key)])),
          select("unit", consoleText("history.unit"), knownUnits.map(unit => [unit, unit])),
          create("button", {type: "submit", className: "console-primary"}, consoleText("history.apply")),
          pending && button(consoleText("history.discardDraft"), {onClick: () => setDraft({})}))),
      applied.length > 0 && create("div", {className: "history-applied"},
        create("p", {className: "history-range", role: "status"}, consoleText("history.appliedFilters") + " · " + applied.join(" · ")),
        button(consoleText("history.clearFilters"), {onClick: () => applyAdvanced(true)}))),
    coverage && Date.parse(query.from) < Date.parse(coverage) && create(PanelNote, null, consoleText("history.completeFrom", {date: historyStamp(coverage)})),
    incomplete && Date.parse(incomplete) < Date.parse(query.to) && create(PanelNote, {error: true}, consoleText("history.interrupted")),
    summary.data?.identity_coverage?.incomplete_since && create(PanelNote, {error: true}, consoleText("history.identityInterrupted")),
    (summary.data?.identity_coverage?.unknown_calls > 0 || summary.data?.identity_coverage?.unknown_usage) &&
      create(PanelNote, null, consoleText("history.unknownAttribution", {count: consoleNumber(summary.data.identity_coverage.unknown_calls || 0)})),
    summary.data?.billing_projection?.incomplete_since && create(PanelNote, {error: true}, consoleText("history.billingInterrupted")),
    totals && create("ul", {className: "history-totals"}, historyMetrics(totals, callsKnown).map(label => create("li", {key: label}, label))),
    create(PanelSection, {title: consoleText("history.comparison"), action: create("div", {className: "history-chart-controls"},
      create("div", {className: "history-segments", role: "group", "aria-label": consoleText("history.comparison")},
        button(consoleText("history.byUser"), {"aria-pressed": view === "clients", onClick: () => setView("clients")}),
        button(consoleText("history.byTime"), {"aria-pressed": view === "time", onClick: () => setView("time")})),
      create("div", {className: "history-segments", role: "group", "aria-label": consoleText("history.metric")},
        ...historyComparisonMetrics.map(([value, label]) => button(consoleText(label), {"aria-pressed": metric === value,
          onClick: () => {setMetric(value); saveURL(filter, query, value);}}))))},
      metric === "charged" && !billingUnit ? create(PanelNote, null, consoleText("history.noBillingUnit")) :
      view === "time" && summary.data ? create("div", {className: "history-timeline"}, create(PanelUsageBars, {rows: byTime, metric, label: timeChartLabel, unit: billingUnit})) :
        create(HistoryProviderCharts, {state: summary, provider, metric, rangeLabel, rangeKey: query.params,
          onSelect: row => apply({...filter, client: row.client_id,
            tenant: row.attribution === "captured" ? row.tenant_id || "" : "", attribution: row.attribution === "captured" ? "" : "unknown"}, true, true)})),
    create("div", {className: "history-details", tabIndex: -1, ref: detailTarget, role: "region", "aria-label": consoleText("history.details")},
      create(PanelSection, {title: consoleText("history.details"), action: detailsOpen ?
        button(consoleText("history.export"), {onClick: exportPage, disabled: !detail.data || detail.pending}) :
        button(consoleText("history.loadDetails"), {onClick: () => setDetailsOpen(true)})},
        detailsOpen && create("p", {className: "history-range"}, [provider.name,
          filter.attribution === "unknown" ? consoleText("history.unknownIdentity") : tenantMap.get(filter.tenant) || filter.tenant,
          userLabel, rangeLabel].filter(Boolean).join(" · ")),
        detail.error && create(PanelNote, {error: true}, historyReadMessage("history.detailsError", detail)),
        detail.pending && !detail.data && create(PanelNote, null, consoleText("history.detailsLoading")),
        detail.data && !detail.data.rows?.length && create(PanelNote, null, consoleText("history.noRecords")),
        detail.data?.rows?.length > 0 && create(HistoryTable, {rows: detail.data.rows, providers}),
        detail.data?.total > 0 && create("div", {className: "history-pagination"},
          button(consoleText("history.prevPage"), {disabled: page === 0 || detail.pending, onClick: () => setPage(page - 1)}),
          create("span", {role: "status"}, consoleText("history.page", {page: consoleNumber(page + 1), pages: consoleNumber(maxPage + 1), total: quotaNumber.format(detail.data.total)})),
          button(consoleText("history.nextPage"), {disabled: page >= maxPage || detail.pending, onClick: () => setPage(page + 1)})))));
  return create("div", {className: E9.page + " console-page tenant-history-page"},
    create(ConsolePageHeader, {title: consoleText("nav.usageHistory") + (providers.length === 1 && provider ? " · " + provider.name : "")}),
    (!provider || providers.length > 1 || catalog.error) && providerChooser,
    notice && create(PanelNote, {error: true}, consoleText(notice)),
    results,
    create(HistoryUsageBoardSettings, {connected}));
}

function HistoryTable({rows, providers}) {
  useConsoleLocale();
  const create = y.createElement;
  const columns = [consoleText("history.beijingTimeLabel"), consoleText("history.userAndTenant"), consoleText("history.provider"), consoleText("history.model"), consoleText("history.result"), consoleText("history.input"), consoleText("history.output"), consoleText("history.cached"), consoleText("history.requestNumber"), "Trace ID", consoleText("history.billingDetails")];
  return create("div", {className: "console-table-wrap history-table-wrap"},
    create("table", {className: "console-table history-table", "aria-label": consoleText("history.details")},
      create("thead", null, create("tr", null, columns.map(name => create("th", {key: name, scope: "col"}, name)))),
      create("tbody", null, rows.map((row, index) => create("tr", {key: (row.request_id || row.at) + ":" + index}, [
        historyStamp(row.at), (row.user_name || row.client_id || "—") + " · " + (row.tenant_name || row.tenant_id || consoleText("history.unknownIdentity")), historyTitle(row.provider, providers), row.model || "—",
        (row.usage_only ? consoleText("history.usageOnly") + " · " : "") + (historyOutcomes[row.outcome] ? consoleText(historyOutcomes[row.outcome]) : row.outcome) + (row.status_code ? " · " + row.status_code : ""),
        historyValue(row.input_tokens), historyValue(row.output_tokens), historyValue(row.cached_tokens), row.request_id || "—", row.trace_id || consoleText("history.noTrace"),
        row.billing?.length ? create("div", null, row.billing.map(attempt => create("details", {key: attempt.attempt_id},
          create("summary", null, (attempt.state === "settled" || Number(attempt.charged) !== 0 ?
            quotaPretty(attempt.charged) + " " + (attempt.unit === "points" ? consoleText("history.points") : attempt.unit) : "—") +
            " · " + (historyBillingStates[attempt.state] ? consoleText(historyBillingStates[attempt.state]) : attempt.state)),
          create("p", null, consoleText("history.attempt", {id: attempt.attempt_id, reserved: quotaPretty(attempt.reserved)})),
          create("p", null, consoleText("history.billingPool", {account: attempt.account_id, pool: attempt.pool_id, cycle: attempt.cycle_id})),
          create("p", null, consoleText("history.dispatchedAt", {date: historyStamp(attempt.dispatch_at)})),
          attempt.reason && create("p", null, attempt.reason),
          create("pre", null, JSON.stringify({usage: attempt.usage, rate_snapshot: attempt.policy?.rates}, null, 2))))) : consoleText("history.unmetered")
      ].map((value, column) => create("td", {key: column, "data-label": columns[column]}, value)))))));
}
