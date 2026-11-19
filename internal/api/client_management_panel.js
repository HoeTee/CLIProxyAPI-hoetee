function PanelClientsPage() {
  useConsoleLocale();
  const create = y.createElement;
  const connected = Om(state => state.connectionStatus) === "connected";
  const clients = usePanelRead("/clients", connected);
  const tenants = usePanelRead("/tenants", connected);
  const [tenant, setTenant] = y.useState("");
  const [search, setSearch] = y.useState("");
  const [page, setPage] = y.useState(0);
  const [view, setView] = y.useState("users");
  const [selected, setSelected] = y.useState(null);
  const [issued, setIssued] = y.useState(null);
  const [busy, setBusy] = y.useState(false);
  const refresh = y.useCallback(() => {void clients.refresh(); void tenants.refresh();}, [clients.refresh, tenants.refresh]);
  ng(refresh, connected);
  useConsoleReadNotice(tenants.error, "users.tenantReadFailed");
  useConsoleReadNotice(clients.error, "users.readFailed");
  async function mutate(run) {
    setBusy(true);
    try {
      const result = await run();
      if (result.api_key) setIssued({id: result.client.id, key: result.api_key});
      setSelected(null);
      await clients.refresh();
      await tenants.refresh();
      const applied = result.applied_revision && result.applied_revision === result.saved_revision;
      consoleNotify(applied ? "users.applied" : "users.saved", {}, applied ? "success" : "warning");
    } catch {
      await clients.refresh();
      await tenants.refresh();
      consoleNotify("users.saveFailed", {}, "error");
    } finally {
      setBusy(false);
    }
  }
  const controls = (label, onClick, disabled = false) => create("button", {
    type: "button", className: "console-button", disabled: busy || !connected || disabled, onClick
  }, label);
  const visibleClients = (clients.data?.clients || []).filter(client => (!tenant || (client.tenant_id || "default") === tenant) &&
    [client.id, client.display_name].join(" ").toLowerCase().includes(search.toLowerCase()));
  const currentPage = Math.min(page, Math.max(0, Math.ceil(visibleClients.length / 20) - 1));
  return create("div", {className: E9.page + " console-page"},
    create(ConsolePageHeader, {title: consoleText("nav.users"), description: consoleText("users.description")}),
    issued && create(PanelIssuedKey, {issued, close: () => setIssued(null)}),
    create("nav", {className: "console-tabs", "aria-label": consoleText("users.views")},
      create("button", {type: "button", className: "console-button", "aria-pressed": view === "users", onClick: () => setView("users")}, consoleText("users.list")),
      create("button", {type: "button", className: "console-button", "aria-pressed": view === "tenants", onClick: () => setView("tenants")}, consoleText("users.tenants"))),
    tenants.error && create(PanelNote, {error: true}, consoleText("users.tenantReadFailed")),
    tenants.pending && !tenants.data && create(PanelNote, null, consoleText("users.tenantLoading")),
    view === "tenants" && create(PanelTenantManager, {state: tenants.data, refresh, disabled: !connected || !tenants.data}),
    view === "users" && create(y.Fragment, null,
    create("div", {className: "console-toolbar"}, controls(consoleText("users.new"), () => {setSelected({});}, !tenants.data),
      controls(consoleText("users.refresh"), refresh, clients.pending || tenants.pending)),
    clients.error && create(PanelNote, {error: true}, consoleText("users.readFailed")),
    clients.pending && !clients.data && create(PanelNote, null, consoleText("users.loading")),
    selected && create(PanelClientEditor, {key: selected.id ?? "new", client: selected, tenants: tenants.data?.tenants || [], disabled: busy || !connected || !tenants.data,
      close: () => setSelected(null), save: body => mutate(() => selected.id
        ? op.patch("/clients/" + encodeURIComponent(selected.id), {...body, expected_revision: clients.data?.revision})
        : op.post("/clients", {...body, expected_revision: clients.data?.revision}))}),
    clients.data?.clients?.length === 0 && create(PanelNote, null, consoleText("users.empty")),
    create("div", {className: "console-toolbar"},
      create("label", null, consoleText("users.tenant") + " ", create("select", {className: "input", value: tenant, "aria-label": consoleText("users.currentTenant"), onChange: event => {setTenant(event.target.value); setPage(0);}},
        create("option", {value: ""}, consoleText("users.allTenants")), (tenants.data?.tenants || []).map(row => create("option", {key: row.id, value: row.id}, row.name)))),
      create("label", null, consoleText("users.search") + " ", create("input", {className: "input", value: search, placeholder: consoleText("users.searchPlaceholder"), onChange: event => {setSearch(event.target.value); setPage(0);}}))),
    clients.data && visibleClients.length === 0 && create(PanelNote, null, consoleText("users.noMatch")),

    create("div", {className: "console-table-wrap"}, create("table", {className: "console-table", "aria-label": consoleText("users.list")},
      create("thead", null, create("tr", null, [consoleText("users.user"), consoleText("users.tenant"), consoleText("users.providerAccess"), consoleText("users.status"), consoleText("users.quotaHistory"), consoleText("users.actions")].map(label => create("th", {key: label, scope: "col"}, label)))),
      create("tbody", null, visibleClients.slice(currentPage * 20, currentPage * 20 + 20).map(client => {
        const path = "/clients/" + encodeURIComponent(client.id);
        const allowed = client.allowed_providers?.length ? client.allowed_providers.map(id => quotaProviders.find(provider => provider.id === id)?.name ?? id).join("、") : consoleText("users.allProviders");
        return create("tr", {key: client.id},
          create("td", {"data-label": consoleText("users.user")}, create("strong", null, client.display_name || client.id), create("span", {className: "console-help"}, client.id), client.note && create("span", {className: "console-help"}, client.note)),
          create("td", {"data-label": consoleText("users.tenant")}, client.tenant_name || client.tenant_id || consoleText("users.defaultTenant")),
          create("td", {"data-label": consoleText("users.providerAccess")}, allowed),
          create("td", {"data-label": consoleText("users.status")}, create("span", {className: "console-chip"}, client.disabled ? consoleText("users.disabled") : consoleText("users.enabled"))),
          create("td", {"data-label": consoleText("users.quotaHistory")}, create("div", {className: "console-toolbar"}, quotaProviders.map(provider => create(Yi, {key: provider.id,
            to: "/quota?provider=" + provider.id + "&view=detail&client=" + encodeURIComponent(client.id)}, consoleText("users.providerQuota", {provider: provider.name})))), create(Yi, {to: "/usage-history?client=" + encodeURIComponent(client.id)}, consoleText("users.history"))),
          create("td", {"data-label": consoleText("users.actions")}, create("div", {className: "console-toolbar"},
            controls(consoleText("users.edit"), () => {setSelected(client);}),
            controls(client.disabled ? consoleText("users.enable") : consoleText("users.disable"), () => mutate(() => op.patch(path, {disabled: !client.disabled, expected_revision: clients.data?.revision}))),
            controls(consoleText("users.rotateKey"), () => {if (window.confirm(consoleText("users.rotateConfirm", {user: client.display_name || client.id}))) void mutate(() => op.post(path + "/rotate", {expected_revision: clients.data?.revision}));}))));
      })))),
    create(ConsolePagination, {page: currentPage, total: visibleClients.length, onChange: setPage})));

}

function PanelIssuedKey({issued, close}) {
  useConsoleLocale();
  const create = y.createElement;
  async function copy() {
    try {
      await navigator.clipboard.writeText(issued.key);
      consoleNotify("users.copied", {}, "success");
    } catch {
      consoleNotify("users.copyFailed", {}, "error");
    }
  }
  return create(PanelCard, {title: consoleText("users.issuedKey", {user: issued.id}), icon: "K", actions: create(y.Fragment, null,
    create("button", {className: eN.actionPill, type: "button", onClick: copy}, consoleText("users.copyKey")),
    create("button", {className: eN.actionPill, type: "button", onClick: close}, consoleText("users.closeKey")))},
    create(PanelNote, null, consoleText("users.keyHelp")),
    create("div", {style: quotaControls}, quotaProviders.map(provider => create(Yi, {key: provider.id,
      to: "/quota?provider=" + provider.id + "&view=detail&client=" + encodeURIComponent(issued.id)}, consoleText("users.setQuota", {provider: provider.name})))),
    create("input", {className: "input", "aria-label": consoleText("users.apiKey"), readOnly: true, autoComplete: "off",
      spellCheck: false, value: issued.key, onFocus: event => event.target.select(), style: {width: "100%", fontFamily: "monospace"}}));
}

function PanelClientEditor({client, tenants = [], disabled, close, save}) {
  useConsoleLocale();
  const create = y.createElement;
  const [restricted, setRestricted] = y.useState(Boolean(client.allowed_providers?.length));
  const [notice, setNotice] = y.useState("");
  function submit(event) {
    event.preventDefault();
    if (disabled) return;
    const form = new FormData(event.currentTarget);
    const allowed = restricted ? form.getAll("provider") : [];
    if (restricted && !allowed.length) {
      setNotice("users.requiredProvider");
      consoleNotify("users.requiredProvider", {}, "error");
      return;
    }
    setNotice("");
    void save({...(!client.id && {id: form.get("id").trim()}), allowed_providers: allowed,
      display_name: String(form.get("display_name") || "").trim(), tenant_id: String(form.get("tenant_id") || "default"),
      note: String(form.get("note") || "").trim()});
  }
  return create(PanelSection, {title: client.id ? consoleText("users.editIdentity", {user: client.display_name || client.id}) : consoleText("users.new")},
    create("form", {onSubmit: submit},
      create("fieldset", {disabled, style: {border: 0, padding: 0, margin: 0}},
        !client.id && create("label", null, consoleText("users.clientID"), create("input", {
          name: "id", className: "input", required: true, maxLength: 64, pattern: "[A-Za-z0-9][A-Za-z0-9_.\\-]{0,63}",
          title: consoleText("users.clientIDHelp"), placeholder: consoleText("users.clientIDExample"), autoFocus: true
        })),
        create("div", {style: {...quotaControls, alignItems: "end", margin: "12px 0"}},
          create("label", null, consoleText("users.displayName"), create("input", {name: "display_name", className: "input", maxLength: 80, defaultValue: client.display_name || "", placeholder: consoleText("users.displayNameHelp")})),
          create("label", null, consoleText("users.tenant"), create("select", {name: "tenant_id", className: "input", defaultValue: client.tenant_id || "default"},
            tenants.map(row => create("option", {key: row.id, value: row.id}, row.name)))),
          create("label", null, consoleText("users.note"), create("input", {name: "note", className: "input", maxLength: 500, defaultValue: client.note || ""}))),
        create(PanelNote, null, consoleText("users.editHelp")),
        create("p", {className: tN.quotaAmount}, consoleText("users.providerAccess")),
        create("div", {style: quotaControls},
          create("label", null, create("input", {type: "radio", name: "restriction", checked: !restricted, onChange: () => setRestricted(false)}), consoleText("users.allProviders")),
          create("label", null, create("input", {type: "radio", name: "restriction", checked: restricted, onChange: () => setRestricted(true)}), consoleText("users.limitProviders"))),
        create("div", {style: {...quotaControls, margin: "8px 0", display: restricted ? "flex" : "none"}},
          quotaProviders.map(provider => create("label", {key: provider.id}, create("input", {type: "checkbox", name: "provider", value: provider.id,
            disabled: !restricted, defaultChecked: client.allowed_providers?.includes(provider.id) ?? false}), provider.name))),
        create(PanelNote, null, consoleText("users.newUserQuota")),
        create("div", {style: quotaControls}, quotaProviders.map(provider => create(Yi, {key: provider.id,
          to: "/quota?provider=" + provider.id + (client.id ? "&view=detail&client=" + encodeURIComponent(client.id) : "&view=users")}, consoleText("users.editQuota", {provider: provider.name})))),
        notice && create(PanelNote, {error: true}, consoleText(notice)),
        create("div", {style: {...quotaControls, marginTop: 12}},
          create("button", {className: eN.actionPill, type: "submit"}, client.id ? consoleText("users.save") : consoleText("users.createKey")),
          create("button", {className: eN.actionPill, type: "button", onClick: close}, consoleText("users.cancel"))))));
}

function PanelAdvancedSettings({field, children}) {
  useConsoleLocale();
  const create = y.createElement;
  const [open, setOpen] = y.useState(Boolean(field));
  y.useEffect(() => { if (field) setOpen(true); }, [field]);
  return create(y.Fragment, null,
    create(PanelSection, {title: consoleText("settings.routine"), action: create(Yi, {to: "/clients"}, consoleText("settings.keys"))},
      create(Yi, {to: "/quota"}, consoleText("settings.quotas")), " · ", create(Yi, {to: "/usage-history"}, consoleText("settings.history"))),
    create("details", {open, onToggle: event => setOpen(event.currentTarget.open)},
      create("summary", null, consoleText("settings.advanced")), open && children));
}

function PanelAuthPage() {
  return y.createElement(y.Fragment, null,
    y.createElement("div", {className: E9.page}, y.createElement(PlanConnectionsSection, {})),
    y.createElement(Bj, {}));
}

function PlanConnectionsSection() {
  useConsoleLocale();
  const create = y.createElement;
  const connected = Om(state => state.connectionStatus) === "connected";
  const status = usePanelRead("/codex-plan/status", connected);
  const [signIn, setSignIn] = y.useState(null);
  const [busy, setBusy] = y.useState(false);
  const flow = usePanelRead("/codex-plan/auth/flow/" + encodeURIComponent(signIn?.state ?? ""), Boolean(signIn), 3000);
  y.useEffect(() => { if (flow.data?.status === "complete") {void status.refresh(); setSignIn(null);} }, [flow.data?.status, status.refresh]);
  useConsoleReadNotice(status.error, "codex.unavailable");
  async function run(operation, notifySuccess = true) {
    if (busy) return;
    setBusy(true);
    try {
      await operation(); await status.refresh();
      if (notifySuccess) consoleNotify("codex.operationComplete", {}, "success");
    } catch {consoleNotify("codex.operationFailed", {}, "error");}
    finally {setBusy(false);}
  }
  return create(PanelSection, {title: consoleText("codex.connections"), action: create("button", {
    className: eN.actionPill, type: "button", disabled: busy || !connected,
    onClick: () => run(async () => setSignIn(await op.post("/codex-plan/auth/start", {})), false)
  }, consoleText("codex.signIn"))},
    create(PanelNote, null, consoleText("codex.authorizationHelp")),
    create(PanelNote, null, consoleText("codex.callbackHelp")),
    create("button", {className: eN.actionPill, type: "button", onClick: status.refresh, disabled: status.pending}, consoleText("codex.refreshStatus")),
    status.error && create(PanelNote, {error: true}, consoleText("codex.unavailable")),
    signIn && create(PanelCard, {title: consoleText("codex.awaiting"), icon: "C"},
      create("a", {href: signIn.authorization_url, target: "_blank", rel: "noopener noreferrer"}, consoleText("codex.openSignIn")),
      create(PanelNote, null, consoleText("codex.callback", {url: signIn.redirect_uri})),
      create(PanelNote, {error: ["failed", "expired"].includes(flow.data?.status)}, ({waiting: consoleText("codex.waiting"), failed: consoleText("codex.failed"), expired: consoleText("codex.expired")}[flow.data?.status] ?? consoleText("codex.verifying")))),
    create("div", {className: PN.grid}, status.data?.connections?.map(connection => create(PanelCard, {key: connection.registration_id,
      title: connection.email || connection.registration_id, icon: "C", actions: create("button", {
        className: eN.actionPill, type: "button", disabled: busy, onClick: () => run(() => op.post("/codex-plan/" + encodeURIComponent(connection.registration_id) + "/refresh", {}))
      }, consoleText("codex.verifyAgain"))},
      create("p", {className: tN.quotaAmount}, consoleText("codex.permissions", {identity: consoleText(connection.identity_verified ? "codex.signatureVerified" : "codex.unverified"),
        permission: consoleText(connection.plan_authorized ? "codex.authorized" : "codex.ungranted")})),
      create("p", {className: tN.quotaAmount}, consoleText("codex.connection", {state: consoleText("codex.state." + (["ready", "revoked", "permission_required", "deployment_pending", "expired", "registration_incomplete", "reauthorization_required"].includes(connection.state) ? connection.state : "unknown")), until: historyStamp(connection.expires_at)})),
      connection.reason && create("details", null, create("summary", null, consoleText("codex.diagnostics")), create("p", null, connection.reason)),
      create("details", null, create("summary", null, consoleText("codex.deployment")),
        create(PanelNote, null, consoleText("codex.eligibilityHelp")),
        create("form", {onSubmit: event => {
          event.preventDefault(); const form = new FormData(event.currentTarget);
          void run(() => op.post("/codex-plan/" + encodeURIComponent(connection.registration_id) + "/deployment-confirmation", {confirmed: true, evidence: String(form.get("evidence") ?? "").trim()}));
        }}, create("label", null, consoleText("codex.evidence"), create("input", {className: "input", name: "evidence", required: true, defaultValue: connection.deployment_evidence ?? "", style: {width: "100%"}})),
        create("button", {className: eN.actionPill, type: "submit", disabled: busy || !connection.identity_verified || !connection.plan_authorized}, consoleText("codex.confirmDeploy"))),
        connection.deployment_confirmed && create("button", {className: eN.actionPill, type: "button", disabled: busy,
          onClick: () => run(() => op.post("/codex-plan/" + encodeURIComponent(connection.registration_id) + "/deployment-confirmation", {confirmed: false, evidence: ""}))}, consoleText("codex.revokeDeploy")))))),
    status.data?.connections?.length === 0 && create(PanelNote, null, consoleText("codex.noConnection")));
}

