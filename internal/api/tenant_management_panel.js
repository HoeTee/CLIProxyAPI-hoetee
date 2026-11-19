function PanelTenantFilters(props) {
  const locale = useConsoleLocale();
  const host = y.useRef(null);
  y.useEffect(() => {
    const element = host.current;
    return () => window.CPAMCAstryx?.unmount(element);
  }, []);
  y.useEffect(() => {
    if (host.current) window.CPAMCAstryx?.mountFilters(host.current, {
      ...props, locale, text: consoleText, reportSearchError: reportTenantUserSearchError
    });
  });
  return y.createElement("div", {ref: host, "data-tenant-filters": true},
    !window.CPAMCAstryx && y.createElement(PanelNote, {error: true}, consoleText("tenant.filtersFailed")));
}

function reportTenantUserSearchError() {
  consoleNotify("history.userSearchFailed", {}, "error");
}

function PanelTenantManager({state, refresh, disabled}) {
  useConsoleLocale();
  const create = y.createElement;
  const [editing, setEditing] = y.useState(null);
  const [busy, setBusy] = y.useState(false);
  async function save(event) {
    event.preventDefault();
    if (busy || disabled) return;
    const data = new FormData(event.currentTarget);
    const body = {name: String(data.get("name") || "").trim(), expected_revision: state?.revision};
    setBusy(true);
    try {
      const result = editing.id ? await op.patch("/tenants/" + encodeURIComponent(editing.id), body) :
        await op.post("/tenants", {...body, id: String(data.get("id") || "").trim()});
      setEditing(null); await refresh();
      const applied = result.saved_revision && result.applied_revision === result.saved_revision;
      consoleNotify(applied ? "tenant.applied" : "tenant.saved", {}, applied ? "success" : "warning");
    } catch {consoleNotify("tenant.saveFailed", {}, "error");}
    finally {setBusy(false);}
  }
  return create(PanelSection, {title: consoleText("users.tenants"), action: create("button", {type: "button", className: eN.actionPill,
    disabled: disabled || busy, onClick: () => setEditing({})}, consoleText("tenant.add"))},
    create(PanelNote, null, consoleText("tenant.detail")),
    editing && create("form", {key: editing.id ? "edit:" + editing.id : "create", onSubmit: save, style: {...quotaControls, alignItems: "end"}},
      !editing.id && create("label", null, consoleText("tenant.id"), create("input", {name: "id", className: "input", required: true,
        maxLength: 64, pattern: "[A-Za-z0-9][A-Za-z0-9_.-]{0,63}"})),
      create("label", null, consoleText("tenant.name"), create("input", {name: "name", className: "input", required: true, maxLength: 80, defaultValue: editing.name || ""})),
      create("button", {type: "submit", className: eN.actionPill, disabled: disabled || busy}, consoleText("tenant.save")),
      create("button", {type: "button", className: eN.actionPill, onClick: () => setEditing(null)}, consoleText("users.cancel"))),

    create("div", {className: "console-table-wrap"}, create("table", {className: "console-table", "aria-label": consoleText("tenant.list")},
      create("thead", null, create("tr", null, [consoleText("tenant.label"), consoleText("tenant.id"), consoleText("tenant.members"), consoleText("users.actions")].map(label => create("th", {key: label, scope: "col"}, label)))),
      create("tbody", null, (state?.tenants || []).map(tenant => create("tr", {key: tenant.id},
        create("td", {"data-label": consoleText("tenant.label")}, create("strong", null, tenant.name)), create("td", {"data-label": consoleText("tenant.id")}, tenant.id),
        create("td", {"data-label": consoleText("tenant.members")}, consoleNumber(tenant.member_count || 0)),
        create("td", {"data-label": consoleText("users.actions")}, create("button", {type: "button", className: "console-button", disabled: disabled || busy, onClick: () => setEditing(tenant)}, consoleText("tenant.rename")))))))));
}
