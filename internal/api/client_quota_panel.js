const quotaProviders = [
  {id: "codex", tab: "codex", name: "Codex", icon: "C", unit: "Credits", fields: [["weekly-credits", "weekly-credits", "quota.weekly_limit_credits"]]},
  {id: "deepseek", tab: "DeepSeek", name: "DeepSeek", icon: "D", unit: "CNY", fields: [["limit-cny", "limit-cny", "quota.lifetime_limit_cny"]]},
  {id: "glm-coding-plan", tab: "GLM", name: "GLM", icon: "G", unit: "quota.points", fields: [["five-hour-points", "five-hour-points", "quota.5_hour_limit_points"], ["weekly-points", "weekly-points", "quota.weekly_limit_points"]]}
];
function localizedQuotaProvider(provider) {
  return {...provider, unit: provider.id === "glm-coding-plan" ? consoleText(provider.unit) : provider.unit,
    fields:provider.fields.map(([field, policy, label]) => [field, policy, consoleText(label)])};
}
const quotaNumber = {format: value => consoleNumber(value, {maximumFractionDigits: 2})};
const quotaAmount = {format: value => consoleNumber(value, {maximumFractionDigits: 8})};
const quotaTime = {format: value => consoleDate(value, {month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", timeZone: "Asia/Shanghai"})};
const quotaControls = {display: "flex", alignItems: "center", flexWrap: "wrap", gap: 8};
const quotaPolicyKey = provider => provider.tab.toLowerCase();
const panelOverviewPath = "/provider-overview";

function usePanelRead(path, enabled, interval) {
  const scope = Om(state => state.managementKey);
  const base = Om(state => state.apiBase);
  const [result, setResult] = y.useState({path: null, data: null, error: false, pending: true});
  const sequence = y.useRef(0);
  const refresh = y.useCallback(async () => {
    if (!enabled) return;
    const request = ++sequence.current;
    setResult(old => ({...old, pending: true}));
    try {
      const data = await op.get(path);
      if (request === sequence.current) {setResult({path, data, error: false, pending: false}); return data;}
    } catch {
      if (request === sequence.current) setResult(old => ({...old, error: true, pending: false}));
    }
  }, [path, enabled, scope, base]);
  y.useEffect(() => {
    setResult({path, data: null, error: false, pending: true});
    void refresh();
    const timer = enabled && interval ? window.setInterval(refresh, interval) : null;
    return () => { ++sequence.current; if (timer !== null) window.clearInterval(timer); };
  }, [refresh, enabled, interval]);
  const current = result.path === path;
  return {...result, data: current ? result.data : null, error: current && result.error,
    pending: current ? result.pending : Boolean(enabled), refresh};
}

function PanelNote({children, error}) {
  return y.createElement("p", {className: "console-status", "data-tone": error ? "error" : "neutral", role: "status"}, children);
}

function PanelCard({title, icon, children, actions}) {
  const create = y.createElement;
  return create("article", {className: eN.card},
    create("header", {className: eN.head},
      create("span", {className: eN.iconWrap, "aria-hidden": true}, create("span", {className: eN.iconFallback}, icon)),
      create("span", {className: eN.fileName, title}, title)),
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

function codexOAuthCredentials(overview) {
  return overview.data?.providers.find(provider => provider.id === "codex")?.credentials.filter(item => item.kind === "oauth") ?? [];
}

function CodexOAuthList({credentials}) {
  useConsoleLocale();
  const create = y.createElement;
  if (!credentials.length) return null;
  return create("div", {style: {padding: "12px 16px"}},
    create(PanelSection, {title: consoleText("quota.codex_oauth_credentials"), action: create(Yi, {to: "/auth-files"}, consoleText("quota.manage_oauth_credentials"))},
      create("div", {className: PN.grid}, credentials.map((item, index) =>
        create(PanelCard, {key: item.name || index, icon: "C", title: item.name || "Codex OAuth"},
          create("p", {className: tN.quotaAmount}, (item.disabled ? consoleText("quota.disabled") : consoleText("quota.enabled")) + " · " + item.models.length + consoleText("quota.registered_models")))))));
}

function ProviderInventory({overview}) {
  useConsoleLocale();
  const create = y.createElement;
  return create(PanelSection, {title: consoleText("quota.running_providers_and_models")},
    overview.error && create(PanelNote, {error: true}, consoleText("quota.could_not_refresh_the_provider_overview")),
    create("div", {className: PN.grid}, quotaProviders.map(provider => {
      const credentials = overview.data?.providers.find(item => item.id === provider.id)?.credentials ?? [];
      const live = credentials.filter(item => !item.disabled);
      const models = [...new Set(live.flatMap(item => item.models))].sort();
      return create(PanelCard, {key: provider.id, icon: provider.icon, title: provider.name},
        create("p", {className: tN.quotaAmount}, overview.data ? live.length + " / " + credentials.length + consoleText("quota.active_credentials") + models.length + consoleText("quota.registered_models") : consoleText("quota.loading_runtime_status")),
        credentials.map((item, index) => create("p", {key: index, className: tN.quotaAmount},
          (item.kind === "oauth" ? "OAuth" : item.kind === "api_key" ? "API Key" : consoleText("quota.credential")) + (item.disabled ? consoleText("quota.copy_16") : "") + (item.name ? " · " + item.name : ""))),
        models.length > 0 && create("details", null, create("summary", null, consoleText("quota.view_models")),
          create("ul", null, models.map(model => create("li", {key: model}, model)))),
        credentials.some(item => item.kind === "oauth") && create(Yi, {to: "/auth-files"}, consoleText("quota.manage_oauth_credentials")));
    })));
}

function PanelUsageBars({rows, label, onSelect, metric = "tokens"}) {
  const create = y.createElement;
  const [hovered, setHovered] = y.useState(null);
  const [focused, setFocused] = y.useState(null);
  const id = y.useId();
  const active = rows.find(row => row.id === (hovered ?? focused));
  const availableSeries = metric === "calls" ? [["calls", consoleText("quota.requests"), "var(--primary-color, #4f77e8)"]] :
    historySeries.map(([field,key,color]) => [field, consoleText(key), color]);
  const series = availableSeries.filter(([field]) => rows.some(row => row.values[field] != null));
  const peak = rows.reduce((max, row) => Math.max(max, row.total), 1);
  const step = 10 ** Math.floor(Math.log10(peak / 4));
  const top = Math.max(4, Math.ceil(peak / (4 * step)) * 4 * step);
  const ticks = [top, top * .75, top * .5, top * .25, 0];
  const compact = new Intl.NumberFormat("zh-CN", {notation: "compact", maximumFractionDigits: 1});
  const plotHeight = 138;
  const tooltip = active && historyMetrics(active.metrics).join(" · ");
  if (!rows.length) return create(PanelNote, null, consoleText("quota.no_usage_details_in_this_scope"));
  return create("figure", {style: {margin: 0}, "aria-label": label},
      create("div", {id, role: active ? "tooltip" : undefined,
        style: {minHeight: "5em", marginBottom: 8, fontSize: "0.8rem", overflowWrap: "anywhere"}},
        active ? create(y.Fragment, null, create("strong", null, active.label), create("div", null, tooltip))
          : create("span", {className: tN.quotaAmount}, consoleText("quota.hover_or_focus_a_bar_to_see_usage"))),
      create("div", {style: {display: "flex", gap: 8}},
        create("div", {"aria-hidden": true, style: {height: plotHeight, display: "flex", flexDirection: "column", justifyContent: "space-between", textAlign: "right", fontSize: "0.72rem", color: "var(--text-secondary)"}},
          ticks.map(tick => create("span", {key: tick}, compact.format(tick)))),
        create("div", {style: {overflowX: "auto", flex: 1}},
          create("div", {style: {display: "grid", gridTemplateColumns: "repeat(" + rows.length + ", minmax(60px, 1fr))"}},
            rows.map(row => create("button", {type: "button", key: row.id, "aria-label": row.label + "：" + historyMetrics(row.metrics).join("，"),
              "aria-describedby": active?.id === row.id ? id : undefined,
              onPointerEnter: () => setHovered(row.id), onPointerLeave: () => setHovered(null),
              onFocus: () => setFocused(row.id), onBlur: () => setFocused(null),
              onKeyDown: event => { if (event.key === "Escape") { setHovered(null); setFocused(null); } },
              onClick: () => { setFocused(row.id); onSelect?.(row.id); },
              style: {background: "transparent", color: "inherit", border: 0, padding: "0 0 4px", minWidth: 0, cursor: "pointer", font: "inherit"}},
              create("span", {style: {display: "flex", height: plotHeight, alignItems: "flex-end", justifyContent: "center",
                borderBottom: "1px solid var(--border-hover)", background: "repeating-linear-gradient(to top, transparent 0 calc(25% - 1px), var(--border-color) calc(25% - 1px) 25%)"}},
                create("span", {"aria-hidden": true, style: {display: "flex", flexDirection: "column-reverse", width: "min(52%, 44px)", height: (row.total / top * 100) + "%",
                  minHeight: row.total === 0 ? 2 : 0, background: row.total === 0 ? "var(--border-hover)" : undefined, borderRadius: "4px 4px 0 0",
                  overflow: "hidden", opacity: active && active.id !== row.id ? .55 : 1}},
                  series.map(([field, , color]) => create("span", {key: field,
                    style: {background: color, flexGrow: row.values[field] ?? 0, flexBasis: 0}})))),
              create("span", {style: {display: "block", marginTop: 6, paddingInline: 4, fontSize: "0.75rem", overflowWrap: "anywhere"}}, row.label)))))),
      create("figcaption", {className: tN.quotaAmount, style: {...quotaControls, marginTop: 10}},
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

function quotaSelection() {
  const query = window.location.hash.split("?")[1] ?? window.location.search.slice(1);
  const params = new URLSearchParams(query);
  return {provider: params.get("provider") ?? "glm-coding-plan", view: params.get("view") ?? "overall", client: params.get("client") ?? "", tenant: params.get("tenant") ?? ""};
}

function quotaMessage(reason, code) {
  const known = {
    "quota.runtime_unavailable": "quota.could_not_verify_service_status_see_diagnostics_for_details",
    "quota.upstream_unverified": "quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection",
    "quota.binding_conflict": "quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests",
    "quota.not_ready": "quota.finish_package_setup_to_enable_quota_enforcement",
    "quota.revision_conflict": "quota.conflict"
  }[code];
  if (known) return consoleText(known);
  const text = String(reason || "").toLowerCase();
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

function ManagedClientTable({provider, clients, onEdit, checked, toggle}) {
  const create = y.createElement;
  const cell = (label, value, key) => create("td", {key: key ?? label, "data-label": label}, value);
  return create("div", {className: "console-table-wrap"}, create("table", {className: "console-table", "aria-label": consoleText("quota.providerLabel",{provider:provider.name})},
    create("thead", null, create("tr", null, [consoleText("quota.selectUser"), consoleText("quota.user"), consoleText("quota.tenant"), ...provider.fields.map(row => row[2]), consoleText("quota.current_usage"), consoleText("quota.actions")].map(label => create("th", {key: label, scope: "col"}, label)))),
    create("tbody", null, clients.map(client => create("tr", {key: client.id},
      cell(consoleText("quota.selectUser"), create("input", {type:"checkbox", checked:checked.has(client.id),
        "aria-label":consoleText("quota.selectNamed", {name:client.display_name || client.id}), onChange:event => toggle(client.id,event.target.checked)})),
      cell(consoleText("quota.user"), create(y.Fragment, null, create("strong", null, client.display_name || client.id),
        create("span", {className: "console-help"}, client.id), client.disabled && create("span", {className: "console-chip"}, consoleText("quota.disabled")))),
      cell(consoleText("quota.tenant"), client.tenant_name || client.tenant_id || consoleText("quota.default_tenant")),
      provider.fields.map(([field, , label]) => cell(label, quotaPretty(client.policy?.[field] ?? "0") + " " + provider.unit, field)),
      cell(consoleText("quota.current_usage"), provider.fields.map(([field, , label]) => create("div", {key: field}, label + ": " + (client.usage?.[field]?.used ?? consoleText("quota.pending_confirmation"))))),
      cell(consoleText("quota.actions"), create("button", {className: "console-button", type: "button", "aria-label": consoleText("quota.allocate_quota_to") + (client.display_name || client.id), onClick: () => onEdit(client)}, consoleText("quota.edit_quota"))))))));
}

function PanelManagedQuotaPage() {
  const create = y.createElement;
  useConsoleLocale();
  const connected = Om(state => state.connectionStatus) === "connected";
  const [selection, setSelection] = y.useState(quotaSelection);
  const [search, setSearch] = y.useState("");
  const [page, setPage] = y.useState(0);
  const [checked, setChecked] = y.useState(() => new Set());
  const [includeDisabled, setIncludeDisabled] = y.useState(false);
  const [showBulk, setShowBulk] = y.useState(false);
  function clearSelection() {setChecked(new Set()); setShowBulk(false);}
  y.useEffect(() => {
    const read = () => {setSelection(quotaSelection()); setPage(0); clearSelection(); setIncludeDisabled(false);};
    window.addEventListener("hashchange", read); window.addEventListener("popstate", read);
    return () => {window.removeEventListener("hashchange", read); window.removeEventListener("popstate", read);};
  }, []);
  function select(next) {
    const value = {...selection, ...next};
    if (value.provider !== selection.provider || value.tenant !== selection.tenant || value.view === "overall") {
      clearSelection(); setIncludeDisabled(false);
    }
    setSelection(value); setPage(0);
    window.history.pushState(null, "", "#/quota?" + new URLSearchParams(value));
  }
  const provider = localizedQuotaProvider(quotaProviders.find(item => item.id === selection.provider) ?? quotaProviders[2]);
  const result = usePanelRead("/provider-quota-policies/" + provider.id, connected && selection.provider !== "other", 15000);
  const state = {...result, data: result.data?.provider === provider.id ? result.data : null};
  useConsoleReadNotice(state.error, "quota.readFailed");
  ng(state.refresh, connected && selection.provider !== "other");
  const clients = state.data?.clients ?? [];
  const tenantOptions = [...new Map(clients.map(client => [client.tenant_id || "default", client.tenant_name || client.tenant_id || consoleText("quota.default_tenant")])).entries()];
  const filtered = clients.filter(client => (!selection.tenant || (client.tenant_id || "default") === selection.tenant) && [client.id, client.display_name].join(" ").toLowerCase().includes(search.toLowerCase()));
  const selectedClient = filtered.find(client => client.id === selection.client);
  const currentPage = Math.min(page, Math.max(0, Math.ceil(filtered.length / 20) - 1));
  const pageRows = filtered.slice(currentPage * 20, currentPage * 20 + 20);
  const eligible = rows => rows.filter(client => (includeDisabled || !client.disabled) &&
    (!client.allowed_providers?.length || client.allowed_providers.includes(provider.id)));
  const selected = new Set(filtered.filter(client => checked.has(client.id)).map(client => client.id));
  const chooseRows = rows => setChecked(previous => new Set([...previous,...eligible(rows).map(client => client.id)]));
  function toggleUser(id, on) {
    const next = new Set(selected);
    if (on) next.add(id); else next.delete(id);
    setChecked(next);
  }
  const button = (label, active, onClick) => create("button", {type: "button", className: "console-button", onClick, "aria-pressed": active}, label);
  const memberFilters = create("div", {className: "console-toolbar"},
    create("label", {className: "console-field"}, consoleText("quota.tenant"), create("select", {className: "input", value: selection.tenant, "aria-label": consoleText("quota.tenant_for_quota_users"), onChange: event => select({tenant: event.target.value, client: ""})},
      create("option", {value: ""}, consoleText("quota.all_tenants")), tenantOptions.map(([id,name]) => create("option", {key:id,value:id}, name)))),
    create("label", {className: "console-field"}, consoleText("quota.search_users"), create("input", {className: "input", value: search, onChange: event => {setSearch(event.target.value); setPage(0); clearSelection();}, placeholder: consoleText("quota.name_or_client_id")})),
    create("span", {className: "console-help"}, consoleText("quota.userCount",{count:consoleNumber(filtered.length)})));
  return create("div", {className: E9.page + " console-page", "data-managed-quota": provider.id},
    create(ConsolePageHeader, {title: consoleText("quota.quota_allocation"), description: consoleText("quota.connect_an_upstream_plan_set_shared_ceilings_and_allocate_user_quotas"),
      action: create(PanelRefresh, {onClick: state.refresh, disabled: state.pending || !connected})}),
    create("nav", {className: "console-tabs", "aria-label": consoleText("quota.model_services")}, quotaProviders.map(item => create(y.Fragment, {key: item.id}, button(item.name, selection.provider === item.id, () => select({provider: item.id, view: "overall", client: ""})))),
      button(consoleText("quota.other_providers"), selection.provider === "other", () => select({provider: "other", view: "overall", client: ""}))),
    selection.provider === "other" ? create(Dee, {}) : create(y.Fragment, null,
      create("nav", {className: "console-tabs", "aria-label": consoleText("quota.viewLabel",{provider:provider.name})},
        button(consoleText("quota.plan_limits"), selection.view === "overall", () => select({view: "overall", client: ""})),
        button(consoleText("quota.user_allocation"), selection.view !== "overall", () => select({view: "users", client: ""}))),
      state.pending && !state.data && create(PanelNote, null, consoleText("quota.loading_quota_status")),
      state.error && create(PanelNote, {error: true}, consoleText("quota.could_not_read_quota_status_refresh_and_retry")),
      state.data && create(y.Fragment, null,
        create("div", {className: "console-status", "data-tone": state.data.active ? "success" : "warning", role: "status"},
          state.data.active ? consoleText("quota.quota_enforcement_is_active") : quotaMessage(Object.keys(state.data.policy || {}).length ? state.data.reason : "quota policy is not configured", state.data.reason_code)),
        create(ProviderQuotaWarnings, {provider,warnings:state.data.assessment?.warnings}),
        selection.view === "overall" && create(y.Fragment, null,
          create(ManagedPolicyEditor, {key: provider.id, provider, state: state.data, refresh: state.refresh, disabled: !connected}),
          create(ManagedQuotaSummary, {provider, state: state.data})),
        selection.view !== "overall" && create(PanelSection, {title: consoleText("quota.user_allocation"), action: create(Yi, {to: "/clients"}, consoleText("quota.manage_tenants_and_users"))},
          memberFilters,
          filtered.length > 0 && create("div", {className:"console-toolbar console-bulk-toolbar"},
            button(consoleText("quota.selectPage"), false, () => chooseRows(pageRows)),
            button(consoleText("quota.selectMatching", {count:eligible(filtered).length}), false, () => chooseRows(filtered)),
            selected.size > 0 && button(consoleText("quota.clearSelection"), false, clearSelection),
            selected.size > 0 && button(consoleText(showBulk ? "quota.bulkClose" : "quota.bulkTitle"), showBulk, () => setShowBulk(!showBulk)),
            create("label", null, create("input", {type:"checkbox", checked:includeDisabled, onChange:event => {
              setIncludeDisabled(event.target.checked);
              if (!event.target.checked) setChecked(new Set(clients.filter(client => !client.disabled && selected.has(client.id)).map(client => client.id)));
            }}), consoleText("quota.includeDisabled")),
            create("span", {className:"console-help", role:"status"}, consoleText("quota.selectionCount",{count:selected.size}))),
          create("p", {className: "console-help"}, consoleText("quota.zero_or_missing_quota_prevents_requests_disabled_users_retain_their_allocation_until_it_is_lowered")),
          showBulk && selected.size > 0 && create(BulkQuotaEditor, {key:provider.id+":"+selection.tenant+":"+search, provider, clients,
            selected, state:state.data, refresh:state.refresh, clearSelection, disabled:!connected || state.error}),
          selection.view === "detail" && selectedClient && create(PanelSection, {title: consoleText("quota.edit") + (selectedClient.display_name || selectedClient.id),
            action: button(consoleText("quota.back_to_list"), false, () => select({view: "users", client: ""}))},
            create(ManagedClientPolicyEditor, {key: provider.id + selectedClient.id + state.data.revision, provider, client: selectedClient, revision: state.data.revision, refresh: state.refresh, disabled: !connected}),
            create(Yi, {to: "/usage-history?provider=" + quotaPolicyKey(provider) + "&client=" + encodeURIComponent(selectedClient.id)}, consoleText("quota.view_this_user_s_request_history"))),
          !filtered.length ? create("div", {className: "console-empty"}, consoleText("quota.no_users_match_change_the_tenant_or_search_criteria")) :
            create(ManagedClientTable, {provider, clients: pageRows, checked:selected, toggle:toggleUser, onEdit: client => select({view: "detail", client: client.id})}),
          create(ConsolePagination, {page: currentPage, total: filtered.length, onChange: setPage})),
        create("details", {className: "console-diagnostics"}, create("summary", null, consoleText("quota.diagnostics")),
          create("p", null, consoleText("quota.saved_revision") + (state.data.saved_revision || state.data.revision || consoleText("quota.not_saved"))),
          create("p", null, consoleText("quota.applied_revision") + (state.data.applied_revision || consoleText("quota.unconfirmed"))), state.data.reason && create("p", null, state.data.reason)))));
}

function ManagedQuotaSummary({provider, state}) {
  const create = y.createElement;
  return create(PanelSection, {title: consoleText("quota.current_local_quotas"), action: create(Yi, {to: "/quota?provider=" + provider.id + "&view=users"}, consoleText("quota.allocate_to_users"))},
    create("div", {className: "console-metrics"}, provider.fields.map(([field, , label]) => {
      const allocated = (state.clients || []).reduce((sum, client) => sum + (quotaNano(client.policy?.[field]) ?? 0n), 0n);
      const configured = provider.id === "deepseek" ? null : state.policy?.[field];
      const limit = provider.id === "deepseek" ? allocated : configured == null ? null : quotaNano(configured);
      const usage = state.summary?.[field] ?? state.summary ?? {};
      const assessed = state.assessment?.dimensions?.find(row => row.dimension === field);
      return create("article", {key: field, className: "console-metric"}, create("span", {className: "console-help"}, label),
        create("strong", null, limit == null ? consoleText("quota.not_set") : quotaPretty(quotaDecimal(limit)), create("small", null, " " + provider.unit)),
        create("p", null, consoleText("quota.allocated") + quotaPretty(quotaDecimal(allocated)) + (limit == null ? "" : consoleText("quota.unallocated") + quotaPretty(quotaDecimal(limit > allocated ? limit - allocated : 0n)))),
        provider.id !== "deepseek" && create("p", {className:"console-help"}, consoleText("quota.capacitySummary", {
          upstream:quotaPretty(assessed?.upstream_capacity), effective:quotaPretty(assessed?.effective_limit)})),
        usage.used != null && create("p", {className: "console-help"}, consoleText("quota.used_this_period") + usage.used),
        usage.reset_at && create("p", {className: "console-help"}, consoleText("quota.next_reset") + historyStamp(usage.reset_at) + consoleText("quota.beijing_time")));
    })));
}

function ManagedPolicyEditor({provider, state, refresh, disabled}) {
  const create = y.createElement;
  const manualBudget = provider.id === "codex";
  const sources = usePanelRead("/provider-quota-policies/" + provider.id + "/connections", !disabled);
  const [connectionID, setConnectionID] = y.useState("");
  const [preview, setPreview] = y.useState({status: "idle", data: null});
  const [limits, setLimits] = y.useState(() => Object.fromEntries(provider.fields.map(([field]) => [field, state.policy?.[field] ?? ""])));
  const [customLimit, setCustomLimit] = y.useState(false);
  const [models, setModels] = y.useState([]);
  const [errors, setErrors] = y.useState({});
  const [notice, setNotice] = y.useState(null);
  const [saving, setSaving] = y.useState(false);
  const sequence = y.useRef(0), selected = y.useRef(""), revision = y.useRef(state.revision), initialized = y.useRef("");
  useConsoleReadNotice(sources.error, "quota.readFailed");
  const connections = sources.data?.connections || [];
  const connection = connections.find(item => item.id === connectionID);
  const selectable = connections.filter(item => !item.disabled);
  function choose(id) {
    sequence.current++; selected.current = id; initialized.current = "";
    setConnectionID(id); setPreview({status: "idle", data: null}); setNotice(null); setErrors({}); setCustomLimit(false);
    const entry = connections.find(item => item.id === id);
    const allowed = sources.data?.selected_connection_id === id ? state.policy?.["allowed-models"] : null;
    setModels(entry?.models.filter(model => !allowed?.length || allowed.includes(model)) || []);
    if (manualBudget) setLimits({"weekly-credits": sources.data?.selected_connection_id === id ? state.policy?.["weekly-credits"] ?? "" : ""});
  }
  y.useEffect(() => {
    if (!sources.data) return;
    if (connections.some(item => item.id === selected.current && !item.disabled)) return;
    choose(sources.data.selected_connection_id || selectable[0]?.id || "");
  }, [sources.data]);
  y.useEffect(() => () => {sequence.current++;}, []);
  async function readPackage() {
    if (!connection || connection.disabled || disabled || saving) return;
    const request = ++sequence.current, id = connection.id;
    setPreview({status: "loading", data: null}); setNotice(null); setErrors({});
    try {
      const data = await op.post("/provider-quota-policies/" + provider.id + "/preview", {connection_id: id});
      if (request !== sequence.current || selected.current !== id) return;
      if (data.connection_id !== id) throw new Error("connection mismatch");
      setPreview({status: data.verified ? "ready" : "unavailable", data});
      if (!data.verified) consoleNotify("quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection", {}, "warning");
      revision.current = state.revision;
      if (!manualBudget && data.verified && initialized.current !== id) {
        const existing = sources.data.selected_connection_id === id;
        const values = Object.fromEntries(provider.fields.map(([field]) => [field, existing && state.policy?.[field] != null ? state.policy[field] : data.capacity?.[field] ?? ""]));
        setLimits(values);
        setCustomLimit(existing && provider.id !== "deepseek" && provider.fields.some(([field]) => {
          const value = quotaNano(values[field]), cap = quotaNano(data.capacity?.[field]);
          return value != null && cap != null && value !== cap;
        }));
        initialized.current = id;
      }
    } catch (error) {
      if (request !== sequence.current || selected.current !== id) return;
      consoleNotify("quota.readFailed", {}, "error");
      setPreview({status: "error", data: null}); setNotice({error: true, key: manualBudget ? "quota.could_not_refresh_upstream_status_you_can_still_save_the_weekly_budget" : "quota.could_not_read_the_package_check_the_upstream_connection_and_retry", detail: error?.data?.error || error?.response?.data?.error || error?.message});
    }
  }
  const matches = preview.status === "ready" && preview.data?.connection_id === connectionID;
  const observed = Date.parse(preview.data?.observed_at || "");
  const fresh = Number.isFinite(observed) && Date.now() - observed <= 60000;
  const changed = revision.current !== state.revision;
  const ready = Boolean(connection) && !connection.disabled && !changed && (manualBudget || matches && fresh);
  async function submit(event) {
    event.preventDefault();
    if (!ready || disabled || saving) return;
    const nextErrors = {};
    if (provider.id === "glm-coding-plan" && !models.length) nextErrors.models = "quota.select_at_least_one_allowed_model";
    if (manualBudget || customLimit) for (const [field] of provider.fields) {
      const amount = limits[field] === "" ? null : quotaNano(limits[field]);
      if (amount == null || amount <= 0n) nextErrors[field] = "quota.enter_a_positive_amount_with_up_to_9_decimal_places";
    }
    setErrors(nextErrors);
    if (Object.keys(nextErrors).length) {consoleNotify("quota.invalidSetup", {}, "error"); return;}
    const request = ++sequence.current, id = connectionID;
    const current = () => request === sequence.current && selected.current === id;
    setSaving(true); setNotice(null);
    try {
      const body = {expected_revision: revision.current, connection_id: connectionID,
        ...((manualBudget || customLimit) && {limits}), ...(provider.id === "glm-coding-plan" && {allowed_models: models})};
      const result = await op.post("/provider-quota-policies/" + provider.id + "/setup", body);
      if (!current()) return;
      revision.current = result.revision;
      quotaSaveFeedback(result);
      setNotice({key: manualBudget ? result.active ? "quota.weekly_budget_saved_and_quota_enforcement_is_active" : "quota.weekly_budget_saved_requests_remain_paused_while_upstream_status_is_unavailable" : result.active ? "quota.package_settings_saved_and_quota_enforcement_is_active" : "quota.package_settings_saved_requests_still_depend_on_upstream_status_and_user_allocation"});
      await refresh();
    } catch (error) {
      if (!current()) return;
      const detail = error?.data?.error || error?.response?.data?.error || error?.message;
      const [key,tone] = quotaSaveError(error);
      consoleNotify(key, {}, tone);
      setNotice({error: true, key, detail});
      await refresh();
    } finally {if (current()) setSaving(false);}
  }
  return create(PanelSection, {title: manualBudget ? consoleText("quota.codex_local_weekly_budget") : consoleText("quota.connect_package"), action: create("span", {className: "console-chip"}, manualBudget ? consoleText("quota.local_allocation") : provider.id === "deepseek" ? consoleText("quota.account_balance") : consoleText("quota.shared_plan"))},
    create("form", {onSubmit: submit},
      create("div", {className: "console-toolbar"},
        create("label", {className: "console-field"}, consoleText("quota.upstream_connection"), create("select", {className: "input", value: connectionID, disabled: disabled || saving || sources.pending && !sources.data,
          onChange: event => choose(event.target.value)}, create("option", {value: ""}, selectable.length ? consoleText("quota.select_a_configured_connection") : consoleText("quota.no_connections_available")),
          connections.map(item => create("option", {key: item.id, value: item.id, disabled: item.disabled}, item.label + (item.disabled ? consoleText("quota.copy_16") : ""))))),
        create("button", {type: "button", className: "console-button", disabled: !connection || connection.disabled || disabled || saving || preview.status === "loading", onClick: readPackage}, preview.status === "loading" ? consoleText("quota.reading") : manualBudget ? consoleText("quota.refresh_upstream_status") : consoleText("quota.read_package"))),
      sources.pending && !sources.data && create(PanelNote, null, consoleText("quota.loading_configured_upstream_connections")),
      sources.error && create(PanelNote, {error: true}, consoleText("quota.could_not_load_connections_refresh_and_retry")),
      sources.data && !selectable.length && create("div", {className: "console-empty"}, consoleText("quota.no_enabled_upstream_connections"), create(Yi, {to: "/ai-providers"}, consoleText("quota.configure_a_provider"))),
      manualBudget && create(y.Fragment, null,
        create("div", {className: "console-form-grid"}, create("label", {className: "console-field"}, consoleText("quota.local_weekly_budget_credits"),
          create("input", {className: "input", name: "weekly-credits", required: true, value: limits["weekly-credits"] || "", inputMode: "decimal", disabled: saving || disabled, "aria-invalid": Boolean(errors["weekly-credits"]),
            "aria-describedby": errors["weekly-credits"] ? "quota-error-weekly-credits" : "codex-weekly-budget-help", onChange: event => setLimits({"weekly-credits": event.target.value})}),
          errors["weekly-credits"] && create("span", {id: "quota-error-weekly-credits", className: "console-inline-error"}, consoleText(errors["weekly-credits"])))),
        create("p", {id: "codex-weekly-budget-help", className: "console-help"}, consoleText("quota.set_your_own_weekly_budget_in_credits_the_subscription_price_and_usage_percentage_do_not_determine_this_amount"))),
      preview.status === "idle" && connection && create("p", {className: "console-help"}, manualBudget ? consoleText("quota.you_can_save_the_budget_before_refreshing_account_status_and_weekly_reset_time") : consoleText("quota.read_the_package_to_see_its_actual_capacity_and_reset_time")),
      preview.status === "unavailable" && create("div", {className: "console-status", "data-tone": "warning", role: "status"},
        manualBudget ? consoleText("quota.weekly_budget_can_be_saved_requests_remain_paused_until_upstream_status_is_verified") : consoleText("quota.quota_enforcement_requires_a_verified_package_for_this_connection"), !manualBudget && create("p", null, quotaMessage(preview.data?.reason))),
      preview.data?.verified && create(y.Fragment, null,
        create("div", {className: "console-metrics", "aria-label": consoleText("quota.upstream_package_details")},
          (manualBudget ? [] : provider.id === "deepseek" ? [["balance-cny", consoleText("quota.account_balance")]] : provider.fields.map(([field, , label]) => [field, label])).map(([field, label]) =>
            create("article", {className: "console-metric", key: field}, create("span", {className: "console-help"}, label),
              create("strong", null, preview.data.capacity?.[field] == null ? consoleText("quota.not_provided") : quotaPretty(preview.data.capacity[field]), create("small", null, " " + provider.unit)))),
          create("article", {className: "console-metric"}, create("span", {className: "console-help"}, provider.id === "deepseek" ? consoleText("quota.quota_period") : consoleText("quota.next_weekly_reset_beijing_time")),
            provider.id === "deepseek" ? create("strong", null, consoleText("quota.lifetime_usage")) : create("time", {dateTime: preview.data.weekly_reset || undefined}, historyStamp(preview.data.weekly_reset)))),
        create("p", {className: "console-help"}, consoleText("quota.observed_at") + historyStamp(preview.data.observed_at) + consoleText("quota.beijing_time")),
        preview.data.allowed === false && create(PanelNote, {error: true}, consoleText("quota.upstream_is_unavailable_or_exhausted_local_changes_cannot_restore_upstream_capacity")),
        provider.id === "glm-coding-plan" && create("label", {className: "console-toolbar"}, create("input", {type: "checkbox", checked: customLimit, disabled: saving,
          onChange: event => {setCustomLimit(event.target.checked); setErrors({});}}), consoleText("quota.set_a_custom_local_ceiling")),
        customLimit && create("div", {className: "console-form-grid"}, provider.fields.map(([field, , label]) => create("label", {key: field, className: "console-field"}, consoleText("quota.local") + label,
          create("input", {className: "input", value: limits[field] || "", inputMode: "decimal", disabled: saving, "aria-invalid": Boolean(errors[field]), "aria-describedby": errors[field] ? "quota-error-" + field : undefined,
            onChange: event => setLimits({...limits, [field]: event.target.value})}), errors[field] && create("span", {id: "quota-error-" + field, className: "console-inline-error"}, consoleText(errors[field]))))),
        provider.id === "glm-coding-plan" && create("fieldset", {className: "console-models", disabled: saving}, create("legend", null, consoleText("quota.allowed_models")),
          connection?.models.map(model => create("label", {key: model}, create("input", {type: "checkbox", checked: models.includes(model), onChange: event => setModels(old => event.target.checked ? old.includes(model) ? old : [...old, model] : old.filter(item => item !== model))}), model)),
          errors.models && create("p", {className: "console-inline-error", role: "alert"}, consoleText(errors.models))),
        !manualBudget && matches && (!fresh || changed) && create(PanelNote, {error: true}, changed ? consoleText("quota.configuration_changed_read_the_package_again_before_confirming") : consoleText("quota.package_information_expired_read_it_again_before_saving"))),
      manualBudget && changed && create(PanelNote, {error: true}, consoleText("quota.configuration_changed_refresh_upstream_status_before_confirming_the_budget")),
      create("div", {className: "console-toolbar"}, create("button", {type: "submit", className: "console-primary", disabled: !ready || disabled || saving}, saving ? consoleText("quota.saving") : manualBudget ? consoleText("quota.save_weekly_budget") : consoleText("quota.save_package_settings")),
        create("span", {className: "console-help"}, consoleText("quota.after_saving_set_individual_limits_in_user_allocation"))),
      notice && create(PanelNote, {error: notice.error}, notice.key ? consoleText(notice.key) : notice.text),
      (notice?.detail || preview.data?.reason) && create("details", {className: "console-diagnostics"}, create("summary", null, consoleText("quota.view_read_details")), create("p", null, notice?.detail || preview.data.reason))));
}

function ManagedClientPolicyEditor({provider, client, revision, refresh, disabled}) {
  const create = y.createElement;
  const [notice, setNotice] = y.useState("");
  const [busy, setBusy] = y.useState(false);
  async function submit(event) {
    event.preventDefault();
    if (disabled || busy) return;
    const form = new FormData(event.currentTarget);
    const policy = {};
    for (const [field] of provider.fields) {
      const value = String(form.get(field) || "0");
      if (quotaNano(value) == null) {setNotice("quota.enter_a_nonnegative_amount_with_up_to_9_decimal_places"); consoleNotify("quota.bulkInvalid", {}, "error"); return;}
      policy[field] = value;
    }
    setBusy(true);
    try {
      const result = await op.patch("/provider-quota-policies/" + provider.id, {expected_revision: revision, clients: [{id: client.id, policy}]});
      quotaSaveFeedback(result);
      setNotice("");
      await refresh();
    } catch (error) {
      const [key,tone] = quotaSaveError(error);
      setNotice(key);
      consoleNotify(key, {}, tone);
      await refresh();
    }
    finally {setBusy(false);}
  }
  return create(PanelSection, {title: consoleText("quota.edit_user_allocation")}, create("form", {onSubmit: submit, style: {...quotaControls, alignItems: "end"}},
    provider.fields.map(([field, , label]) => create("label", {key: field}, label,
      create("input", {className: "input", name: field, defaultValue: client.policy?.[field] ?? "0", inputMode: "decimal", disabled: disabled || busy, style: {display: "block", width: "11em"}}))),
    create("button", {className: eN.actionPill, type: "submit", disabled: disabled || busy}, busy ? consoleText("quota.copy_137") : consoleText("quota.save_user_quota")),
    notice && create(PanelNote, {error:true}, consoleText(notice))));
}
