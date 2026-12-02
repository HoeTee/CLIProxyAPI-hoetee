function PanelClientsPage() {
  useConsoleLocale();
  const create = y.createElement;
  const connected = Om(state => state.connectionStatus) === "connected";
  const clients = usePanelRead("/clients", connected);
  const tenants = usePanelRead("/tenants", connected);
  const catalog = useProviderCatalog(connected);
  const [tenant, setTenant] = y.useState("");
  const [search, setSearch] = y.useState("");
  const [page, setPage] = y.useState(0);
  const [view, setView] = y.useState("users");
  const [selected, setSelected] = y.useState(null);
  const [importOpen, setImportOpen] = y.useState(false);
  const [importResult, setImportResult] = y.useState(null);
  const [quotaOpen, setQuotaOpen] = y.useState(false);
  const [issued, setIssued] = y.useState(null);
  const [busy, setBusy] = y.useState(false);
  const [saveError, setSaveError] = y.useState("");
  const [checked, setChecked] = y.useState(() => new Set());
  const [showBulk, setShowBulk] = y.useState(false);
  const [bulkBusy, setBulkBusy] = y.useState(false);
  const removalLock = y.useRef(false);
  const refresh = y.useCallback(() => {void clients.refresh(); void tenants.refresh(); void catalog.refresh();}, [clients.refresh, tenants.refresh, catalog.refresh]);
  ng(refresh, connected);
  useConsoleReadNotice(tenants.error, "users.tenantReadFailed");
  useConsoleReadNotice(clients.error, "users.readFailed");
  useConsoleReadNotice(catalog.error, "providers.catalogFailed");
  async function mutate(run) {
    setBusy(true);
    setSaveError("");
    try {
      const result = await run();
      if (result.api_key) setIssued({id: result.client.id, key: result.api_key});
      setSelected(null);
      await clients.refresh();
      await tenants.refresh();
      const applied = result.applied_revision && result.applied_revision === result.saved_revision;
      consoleNotify(result.removed && applied ? "users.removed" : applied ? "users.applied" : "users.saved", {}, applied ? "success" : "warning");
    } catch (error) {
      await clients.refresh();
      await tenants.refresh();
      const detail = error?.response?.data?.error ?? error?.data?.error;
      if (typeof detail === "string") setSaveError(detail);
      consoleNotify("users.saveFailed", {}, "error");
    } finally {
      setBusy(false);
    }
  }
  const controls = (label, onClick, disabled = false) => create("button", {
    type: "button", className: "console-button", disabled: busy || bulkBusy || !connected || disabled, onClick
  }, label);
  const visibleClients = (clients.data?.clients || []).filter(client => (!tenant || (client.tenant_id || "default") === tenant) &&
    [client.id, client.display_name].join(" ").toLowerCase().includes(search.toLowerCase()));
  const currentPage = Math.min(page, Math.max(0, Math.ceil(visibleClients.length / 20) - 1));
  const pageRows = visibleClients.slice(currentPage * 20, currentPage * 20 + 20);
  const selectedRows = visibleClients.filter(client => checked.has(client.id));
  const assignableProviders = catalog.providers.filter(provider => provider.canAssign !== false);
  const providerLabels = new Map(catalog.providers.map(provider => [provider.id, provider.name]));
  const managedProviders = catalog.providers.filter(provider => provider.fields?.length);
  function resetBulk() {setChecked(new Set()); setShowBulk(false); setQuotaOpen(false);}
  y.useEffect(() => {
    if (tenant && tenants.data && !tenants.data.tenants.some(row => row.id === tenant)) {
      setTenant(""); setPage(0); resetBulk();
    }
  }, [tenant, tenants.data]);
  async function removeUsers(rows) {
    const revision = clients.data?.revision;
    if (removalLock.current || busy || bulkBusy || !connected || !revision || !rows.length) return;
    const confirm = rows.length === 1
      ? consoleText("users.removeConfirm", {user: rows[0].display_name || rows[0].id})
      : consoleText("users.bulkRemoveConfirm", {count: rows.length});
    if (!window.confirm(confirm)) return;
    removalLock.current = true;
    setBulkBusy(true); setSelected(null); setShowBulk(false); setQuotaOpen(false); setSaveError("");
    try {
      const result = await patchIdentityBatch("/clients", rows, revision, {remove: true}, (path, body) => op.patch(path, body));
      const removed = new Set(rows.slice(0, result.saved).map(row => row.id));
      setChecked(previous => new Set([...previous].filter(id => !removed.has(id))));
      setIssued(previous => removed.has(previous?.id) ? null : previous);
      setImportResult(previous => previous && {...previous, issued: previous.issued.filter(item => !removed.has(item.id))});
      await Promise.all([clients.refresh(), tenants.refresh()]);
      if (result.stopped) setSaveError(removalBatchMessage(result));
      else consoleNotify(rows.length === 1 ? "users.removed" : "users.bulkRemoved", {count: result.saved}, "success");
    } finally {removalLock.current = false; setBulkBusy(false);}
  }
  function toggleRows(rows, select) {
    setChecked(current => {
      const next = new Set(current);
      for (const row of rows) if (select) next.add(row.id); else next.delete(row.id);
      return next;
    });
  }
  return create("div", {className: E9.page + " console-page"},
    create(ConsolePageHeader, {title: consoleText("nav.users"), description: consoleText("users.description")}),
    issued && create(PanelIssuedKey, {issued, providers: managedProviders, close: () => setIssued(null)}),
    create("nav", {className: "console-tabs", "aria-label": consoleText("users.views")},
      create("button", {type: "button", className: "console-button", "aria-pressed": view === "users", disabled: bulkBusy, onClick: () => setView("users")}, consoleText("users.list")),
      create("button", {type: "button", className: "console-button", "aria-pressed": view === "tenants", disabled: bulkBusy || importOpen, onClick: () => {setView("tenants"); resetBulk();}}, consoleText("users.tenants"))),
    tenants.error && create(PanelNote, {error: true}, consoleText("users.tenantReadFailed")),
    tenants.pending && !tenants.data && create(PanelNote, null, consoleText("users.tenantLoading")),
    view === "tenants" && create(PanelTenantManager, {state: tenants.data, refresh: tenants.refresh, onBusy: setBulkBusy,
      disabled: !connected || !tenants.data || tenants.error}),
    view === "users" && create(y.Fragment, null,
    create("div", {className: "console-toolbar"}, controls(consoleText("users.new"), () => {setSelected({});}, !tenants.data || importOpen),
      controls(consoleText("users.import"), () => {setSelected(null); setImportOpen(true);}, !tenants.data || !clients.data || importOpen),
      controls(consoleText("users.refresh"), refresh, clients.pending || tenants.pending)),
    clients.error && create(PanelNote, {error: true}, consoleText("users.readFailed")),
    saveError && create(PanelNote, {error: true}, saveError),
    clients.pending && !clients.data && create(PanelNote, null, consoleText("users.loading")),
    catalog.error && create(PanelNote, {error: true}, consoleText("users.providerReadFailed")),
    importOpen && create(PanelClientImport, {clients: clients.data?.clients ?? [], tenants: tenants.data?.tenants ?? [],
      defaultTenant: tenant, revision: clients.data?.revision, disabled: !connected || clients.error || tenants.error, busy: busy || bulkBusy,
      refresh: clients.refresh, onBusy: setBulkBusy, result: importResult, onResult: setImportResult,
      close: () => {setImportResult(null); setImportOpen(false);}}),
    selected && create(PanelClientEditor, {key: selected.id ?? "new", client: selected, tenants: tenants.data?.tenants || [], providers: assignableProviders, disabled: busy || bulkBusy || !connected || !tenants.data || catalog.pending || catalog.error,
      close: () => setSelected(null), save: body => mutate(() => selected.id
        ? op.patch("/clients/" + encodeURIComponent(selected.id), {...body, expected_revision: clients.data?.revision})
        : op.post("/clients", {...body, expected_revision: clients.data?.revision}))}),
    clients.data?.clients?.length === 0 && create(PanelNote, null, consoleText("users.empty")),
    create("div", {className: "console-toolbar"},
      create("label", null, consoleText("users.tenant") + " ", create("select", {className: "input", value: tenant, disabled: bulkBusy, "aria-label": consoleText("users.currentTenant"), onChange: event => {setTenant(event.target.value); setPage(0); resetBulk();}},
        create("option", {value: ""}, consoleText("users.allTenants")), (tenants.data?.tenants || []).map(row => create("option", {key: row.id, value: row.id}, row.name)))),
      create("label", null, consoleText("users.search") + " ", create("input", {className: "input", value: search, disabled: bulkBusy, placeholder: consoleText("users.searchPlaceholder"), onChange: event => {setSearch(event.target.value); setPage(0); resetBulk();}}))),
    clients.data && visibleClients.length === 0 && create(PanelNote, null, consoleText("users.noMatch")),
    visibleClients.length > 0 && create("div", {className: "console-toolbar console-bulk-toolbar"},
      controls(consoleText("users.bulkSelectFiltered"), () => toggleRows(visibleClients, true), selectedRows.length === visibleClients.length),
      selectedRows.length > 0 && controls(consoleText("users.bulkClear"), resetBulk),
      selectedRows.length > 0 && controls(consoleText("users.bulkRemove", {count: selectedRows.length}), () => removeUsers(selectedRows), !clients.data?.revision),
      controls(selectedRows.length ? consoleText("users.bulkProviders", {count: consoleNumber(selectedRows.length)}) : consoleText("users.bulkTitle"),
        () => {setSelected(null); setQuotaOpen(false); setShowBulk(true);}, !selectedRows.length || catalog.pending || catalog.error),
      selectedRows.length > 0 && managedProviders.length > 0 && controls(consoleText("quota.bulkTitle"), () => {setSelected(null); setShowBulk(false); setQuotaOpen(!quotaOpen);})),
    quotaOpen && selectedRows.length > 0 && create("div", {className: "console-toolbar"}, managedProviders.map(provider => create(Yi, {
      key: provider.id, to: "/quota?" + new URLSearchParams({provider: provider.id, view: "users", tenant}),
      state: {quotaClients: selectedRows.map(client => client.id)}
    }, consoleText("users.setQuota", {provider: provider.name})))),
    showBulk && selectedRows.length > 0 && create(PanelBulkProviderEditor, {rows: selectedRows, providers: catalog.providers,
      revision: clients.data?.revision, disabled: busy || !connected || catalog.pending || catalog.error,
      refresh: clients.refresh, onBusy: setBulkBusy, close: resetBulk}),
    create("div", {className: "console-table-wrap"}, create("table", {className: "console-table", "aria-label": consoleText("users.list")},
      create("thead", null, create("tr", null, create("th", {scope: "col"},
        create("input", {type: "checkbox", checked: !!pageRows.length && pageRows.every(row => checked.has(row.id)), disabled: busy || bulkBusy || !pageRows.length,
          "aria-label": consoleText("users.bulkSelectPage"), onChange: event => toggleRows(pageRows, event.target.checked)})),
        [consoleText("users.user"), consoleText("users.tenant"), consoleText("users.providerAccess"), consoleText("users.status"), consoleText("users.actions")].map(label => create("th", {key: label, scope: "col"}, label)))),
      create("tbody", null, pageRows.map(client => {
        const path = "/clients/" + encodeURIComponent(client.id);
        const allowed = client.allowed_providers?.length
          ? client.allowed_providers.map(id => providerLabels.get(id)).filter(Boolean).join("、") || consoleText("users.noRegisteredAllowedProviders")
          : consoleText("users.allProviders");
        return create("tr", {key: client.id},
          create("td", {"data-label": consoleText("users.bulkSelect")}, create("input", {type: "checkbox", checked: checked.has(client.id), disabled: busy || bulkBusy,
            "aria-label": consoleText("users.bulkSelectUser", {user: client.display_name || client.id}), onChange: event => toggleRows([client], event.target.checked)})),
          create("td", {"data-label": consoleText("users.user")}, create("strong", null, client.display_name || client.id), create("span", {className: "console-help"}, client.id), client.note && create("span", {className: "console-help"}, client.note)),
          create("td", {"data-label": consoleText("users.tenant")}, client.tenant_name || client.tenant_id || consoleText("users.defaultTenant")),
          create("td", {"data-label": consoleText("users.providerAccess")}, allowed),
          create("td", {"data-label": consoleText("users.status")}, create("span", {className: "console-chip"}, client.disabled ? consoleText("users.disabled") : consoleText("users.enabled"))),
          create("td", {"data-label": consoleText("users.actions")}, create("div", {className: "console-toolbar"},
            controls(consoleText("users.edit"), () => {setSelected(client);}, importOpen),
            controls(client.disabled ? consoleText("users.enable") : consoleText("users.disable"), () => mutate(() => op.patch(path, {disabled: !client.disabled, expected_revision: clients.data?.revision}))),
            controls(consoleText("users.rotateKey"), () => {if (window.confirm(consoleText("users.rotateConfirm", {user: client.display_name || client.id}))) void mutate(() => op.post(path + "/rotate", {expected_revision: clients.data?.revision}));}, importOpen),
            controls(consoleText("users.remove"), () => removeUsers([client]), !clients.data?.revision))));
      })))),
    create(ConsolePagination, {page: currentPage, total: visibleClients.length, onChange: setPage})));

}

async function patchIdentityBatch(resource, rows, revision, fields, patch) {
  let saved = 0;
  for (const row of rows) {
    try {
      const changes = typeof fields === "function" ? fields(row) : fields;
      const result = await patch(resource + "/" + encodeURIComponent(row.id), {...changes, expected_revision: revision});
      if (!result?.saved_revision) return {saved, stopped: row.id};
      revision = result.saved_revision;
      saved++;
    } catch (failure) {
      const detail = failure?.response?.data?.error ?? failure?.data?.error;
      return {saved, stopped: row.id, detail};
    }
  }
  return {saved, stopped: null};
}

function planProviderAccess(rows, providers, mode, choices) {
  const chosen = new Set(choices);
  const assignable = providers.filter(provider => provider.canAssign !== false);
  const oauthProtocols = assignable.filter(provider => chosen.has(provider.id) && provider.id.startsWith("oauth-")).map(provider => provider.kind);
  const changes = [];
  const blocked = [];
  let restricted = 0;
  for (const row of rows) {
    const previous = row.allowed_providers || [];
    let allowed = choices;
    if (mode === "all") allowed = [];
    if (mode === "grant") allowed = previous.length ? [...previous, ...choices] : [];
    if (mode === "revoke") {
      allowed = (previous.length ? previous : assignable.map(provider => provider.id)).filter(id => !chosen.has(id));
      if (!allowed.length || (!previous.length && providers.length !== assignable.length) || oauthProtocols.some(protocol => allowed.includes(protocol))) {
        blocked.push(row);
        continue;
      }
      if (!previous.length) restricted++;
    }
    allowed = [...new Set(allowed)].sort();
    if (JSON.stringify(allowed) !== JSON.stringify([...previous].sort())) changes.push({id: row.id, allowed});
  }
  return {changes, blocked, restricted};
}

function saveProviderAccessBatch(rows, revision, patch) {
  return patchIdentityBatch("/clients", rows, revision, row => ({allowed_providers: row.allowed}), patch);
}

function removalBatchMessage(result) {
  const message = consoleText("users.bulkRemovalStopped", {count: result.saved, id: result.stopped});
  return typeof result.detail === "string" ? message + " " + result.detail : message;
}

function PanelBulkProviderEditor({rows, providers, revision, disabled, refresh, onBusy, close}) {
  const create = y.createElement;
  const t = consoleText;
  const [mode, setMode] = y.useState("grant");
  const [choices, setChoices] = y.useState([]);
  const [preview, setPreview] = y.useState(null);
  const [feedback, setFeedback] = y.useState(null);
  const [busy, setBusy] = y.useState(false);
  const locked = y.useRef(false);
  const ids = JSON.stringify(rows.map(row => row.id).sort());
  const assignable = providers.filter(provider => provider.canAssign !== false);
  const catalog = new Map(assignable.map(item => [item.id, item.name]));
  const providerRevision = JSON.stringify(providers.map(provider => [provider.id, provider.canAssign !== false]));
  function plan(event) {
    event.preventDefault();
    if (locked.current || disabled || !revision || (mode !== "all" && (!choices.length || choices.some(id => !catalog.has(id))))) return;
    const selected = mode === "all" ? [] : choices;
    setFeedback(null);
    setPreview({ids, revision, providerRevision, choices: selected, ...planProviderAccess(rows, providers, mode, selected)});
  }
  const current = preview && preview.ids === ids && preview.revision === revision && preview.providerRevision === providerRevision;
  async function save() {
    if (!current || disabled || locked.current || preview.blocked.length || !preview.changes.length) return;
    locked.current = true;
    setBusy(true);
    onBusy(true);
    try {
      const result = await saveProviderAccessBatch(preview.changes, preview.revision, (path, body) => op.patch(path, body));
      await refresh();
      const params = {count: consoleNumber(result.saved), user: result.stopped};
      if (result.stopped) {
        setPreview(null);
        setFeedback({...params, detail: result.detail});
        consoleNotify("users.bulkStopped", params, "warning");
      } else {
        consoleNotify("users.bulkSaved", params, "success");
        close();
      }
    } finally {
      locked.current = false;
      setBusy(false);
      onBusy(false);
    }
  }
  return create(PanelSection, {title: t("users.bulkTitle")},
    create("p", {className: "console-help"}, t("users.bulkHelp")),
    create("form", {onSubmit: plan},
      create("fieldset", {disabled: busy || disabled},
        create("div", {className: "console-toolbar"},
          [["grant", "users.bulkGrant"], ["revoke", "users.bulkRevoke"], ["selected", "users.bulkReplace"], ["all", "users.allProviders"]].map(([value, label]) => create("button", {key: value, type: "button", className: "console-button",
            "aria-pressed": mode === value, onClick: () => {setMode(value); setPreview(null);}},
          t(label)))),
        mode !== "all" && create("div", {className: "console-models"}, assignable.map(provider =>
          create("label", {key: provider.id},
            create("input", {type: "checkbox", checked: choices.includes(provider.id), onChange: event => {
              setChoices(event.target.checked ? [...choices, provider.id] : choices.filter(id => id !== provider.id));
              setPreview(null);
            }}), provider.name))),
        create("button", {type: "submit", className: "console-button", disabled: mode !== "all" && (!choices.length || choices.some(id => !catalog.has(id)))}, t("users.bulkPreviewAction")))),
    feedback && create(PanelNote, {error: true}, t("users.bulkStopped", feedback), typeof feedback.detail === "string" && " " + feedback.detail),
    preview && create("div", {className: "console-bulk-confirm"},
      create("p", {role: "status"}, t("users.bulkPreview", {selected: consoleNumber(rows.length), changed: consoleNumber(preview.changes.length)})),
      create("p", null, preview.choices.length ? preview.choices.map(id => catalog.get(id) ?? id).join(", ") : t("users.allProviders")),
      preview.restricted > 0 && create(PanelNote, null, t("users.bulkRestrictAll", {count: consoleNumber(preview.restricted)})),
      preview.blocked.length > 0 && create(PanelNote, {error: true}, t("users.bulkRevokeBlocked", {users: preview.blocked.map(row => row.display_name || row.id).join(", ")})),
      !current && create(PanelNote, {error: true}, t("quota.bulkStale")),
      create("button", {type: "button", className: "console-primary", onClick: save,
        disabled: !current || busy || disabled || preview.blocked.length > 0 || !preview.changes.length}, t(busy ? "quota.saving" : "users.bulkSaveAction"))));
}

function PanelIssuedKey({issued, providers = quotaProviders, close}) {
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
    create("div", {style: quotaControls}, providers.map(provider => create(Yi, {key: provider.id,
      to: "/quota?provider=" + provider.id + "&view=detail&client=" + encodeURIComponent(issued.id)}, consoleText("users.setQuota", {provider: provider.name})))),
    create("input", {className: "input", "aria-label": consoleText("users.apiKey"), readOnly: true, autoComplete: "off",
      spellCheck: false, value: issued.key, onFocus: event => event.target.select(), style: {width: "100%", fontFamily: "monospace"}}));
}

function PanelClientEditor({client, tenants = [], providers = [], disabled, close, save}) {
  useConsoleLocale();
  const create = y.createElement;
  const [restricted, setRestricted] = y.useState(Boolean(client.allowed_providers?.length));
  const [notice, setNotice] = y.useState("");
  function submit(event) {
    event.preventDefault();
    if (disabled) return;
    const form = new FormData(event.currentTarget);
    const dormant = (client.allowed_providers ?? []).filter(id => !providers.some(provider => provider.id === id));
    const allowed = restricted ? [...new Set([...dormant, ...form.getAll("provider")])] : [];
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
          providers.map(provider => create("label", {key: provider.id}, create("input", {type: "checkbox", name: "provider", value: provider.id,
            disabled: !restricted, defaultChecked: client.allowed_providers?.includes(provider.id) ?? false}), provider.name))),
        create(PanelNote, null, consoleText("users.newUserQuota")),
        create("div", {style: quotaControls}, providers.filter(provider => provider.fields?.length).map(provider => create(Yi, {key: provider.id,
          to: "/quota?provider=" + provider.id + (client.id ? "&view=detail&client=" + encodeURIComponent(client.id) : "&view=users")}, consoleText("users.editQuota", {provider: provider.name})))),
        notice && create(PanelNote, {error: true}, consoleText(notice)),
        create("div", {style: {...quotaControls, marginTop: 12}},
          create("button", {className: eN.actionPill, type: "submit"}, client.id ? consoleText("users.save") : consoleText("users.createKey")),
          create("button", {className: eN.actionPill, type: "button", onClick: close}, consoleText("users.cancel"))))));
}

function PanelAdvancedSettings({children}) {
  useConsoleLocale();
  const create = y.createElement;
  return create(y.Fragment, null,
    create(PanelSection, {title: consoleText("settings.routine"), action: create(Yi, {to: "/clients"}, consoleText("settings.keys"))},
      create(Yi, {to: "/quota"}, consoleText("settings.quotas")), " · ", create(Yi, {to: "/usage-history"}, consoleText("settings.history"))),
    create("section", {className: "console-config-source"},
      create("h2", null, consoleText("settings.source")), children));
}

function PanelAuthPage() {
  useConsoleLocale();
  const directory = useOAuthOnboardingDirectory();
  return y.createElement(y.Fragment, null,
    y.createElement(Bj, {oauthDirectory: directory}),
    y.createElement(PanelVertexServiceAccountImport, {directory}),
    y.createElement(OAuthGlobalRules, {directory}));
}

function PanelVertexServiceAccountImport({directory}) {
  const create = y.createElement;
  const {t} = V();
  const [credential, setCredential] = y.useState(null), [location, setLocation] = y.useState("");
  const [busy, setBusy] = y.useState(false), [error, setError] = y.useState(""), [result, setResult] = y.useState(null);
  const locked = y.useRef(false), file = y.useRef(null);
  async function submit(event) {
    event.preventDefault();
    if (locked.current || !directory.connected || !credential) return;
    locked.current = true;
    setBusy(true); setError(""); setResult(null);
    try {
      const saved = await yb.importCredential(credential, location.trim() || undefined);
      setResult(saved);
      setCredential(null);
      if (file.current) file.current.value = "";
      aj();
      window.dispatchEvent(new Event("console-auth-files-reload"));
      void directory.refresh();
    } catch (failure) {
      setError(Ec(failure) || t("notification.upload_failed"));
    } finally {locked.current = false; setBusy(false);}
  }
  return create("details", {className: "console-page console-oauth-global-rules"},
    create("summary", null, t("vertex_import.title")),
    create("form", {className: "console-branding-form", onSubmit: submit},
      create("p", {className: "console-help"}, t("vertex_import.description")),
      create("label", {className: "console-field"}, t("vertex_import.file_label"),
        create("input", {ref: file, type: "file", accept: ".json,application/json", required: true, disabled: busy,
          onChange: event => {
            const selected = event.target.files?.[0];
            setError(""); setResult(null);
            if (selected && !selected.name.toLowerCase().endsWith(".json")) {
              event.target.value = "";
              setCredential(null);
              setError(t("vertex_import.file_required"));
            } else setCredential(selected || null);
          }})),
      create("label", {className: "console-field"}, t("vertex_import.location_label"),
        create("input", {className: "input", placeholder: t("vertex_import.location_placeholder"), value: location,
          disabled: busy, onChange: event => setLocation(event.target.value)})),
      error && create(PanelNote, {error: true}, error),
      result && create(PanelNote, null, t("vertex_import.success"), " ", result.project_id, " · ", result.email),
      create("button", {type: "submit", className: "console-primary", disabled: busy || !directory.connected || !credential}, t("vertex_import.import_button"))));
}

function AuthFileProviderLabel({file}) {
  const [connection] = oauthProviderFiles([file]);
  if (!connection) return null;
  return y.createElement(Yi, {className: "console-auth-file-provider", to: "/auth-files?credential=" + encodeURIComponent(connection.id)},
    connection.provider_name || consoleText("oauth.pendingName"));
}

function useConsoleAuthFilesReload(refresh) {
  y.useEffect(() => {
    function receive() {void refresh({background: true});}
    window.addEventListener("console-auth-files-reload", receive);
    return () => window.removeEventListener("console-auth-files-reload", receive);
  }, [refresh]);
}

function ConsoleSidebarBrand({logo, title, subtitle, expanded}) {
  const create = y.createElement;
  const connected = Om(state => state.connectionStatus) === "connected";
  const branding = usePanelRead("/console-branding", connected);
  const selectedTitle = branding.data?.title;
  const selectedLogo = branding.data?.logo;
  const favicon = y.useRef(null);
  y.useEffect(() => {
    function receive() {void branding.refresh();}
    window.addEventListener("console-branding-saved", receive);
    return () => window.removeEventListener("console-branding-saved", receive);
  }, [branding.refresh]);
  y.useEffect(() => {
    const icon = document.querySelector('link[rel="icon"]');
    if (!favicon.current) favicon.current = {title: document.title, href: icon?.getAttribute("href"), type: icon?.getAttribute("type")};
    const original = favicon.current;
    document.title = selectedTitle || original.title;
    if (icon) {
      const href = selectedLogo || original.href, type = selectedLogo?.split(/[;:]/)[1] || original.type;
      if (href) icon.setAttribute("href", href);
      if (type) icon.setAttribute("type", type);
    }
    return () => {
      document.title = original.title;
      if (icon && original.href) icon.setAttribute("href", original.href);
      if (icon && original.type) icon.setAttribute("type", original.type);
    };
  }, [selectedTitle, selectedLogo]);
  const label = selectedTitle || title;
  return create("div", {className: "sidebar-brand", title: label},
    create("img", {src: selectedLogo || logo, alt: "", className: "sidebar-brand-logo"}),
    expanded && create("span", {className: "sidebar-brand-text"},
      create("span", {className: "sidebar-brand-title"}, label),
      !selectedTitle && create("span", {className: "sidebar-brand-subtitle"}, subtitle)));
}

function PanelVersionPage() {
  useConsoleLocale();
  const create = y.createElement;
  const connected = Om(state => state.connectionStatus) === "connected";
  const version = usePanelRead("/build-info", connected);
  const branding = usePanelRead("/console-branding", connected);
  const [draft, setDraft] = y.useState(null);
  const [busy, setBusy] = y.useState(false), [readingLogo, setReadingLogo] = y.useState(false), [error, setError] = y.useState("");
  const upload = y.useRef(0), saving = y.useRef(false);
  const values = draft || branding.data || {title: "", logo: ""};
  const update = change => setDraft(previous => ({...(previous || branding.data || {title: "", logo: ""}), ...change}));
  const build = version.data || {};
  const fields = [["version.current", build.version], ["version.image", build.image],
    ["version.buildImage", build.build_image], ["version.commit", build.commit], ["version.buildDate", build.build_date]];
  async function chooseLogo(event) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    const request = ++upload.current;
    setError("");
    if (!["image/png", "image/jpeg"].includes(file.type) || file.size > 256 * 1024) {
      setReadingLogo(false);
      setError(consoleText("version.logoInvalid"));
      return;
    }
    setReadingLogo(true);
    try {
      const logo = await new Promise((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(reader.result);
        reader.onerror = () => reject(reader.error);
        reader.readAsDataURL(file);
      });
      if (request === upload.current) update({logo});
    } catch {
      if (request === upload.current) setError(consoleText("version.logoInvalid"));
    } finally {
      if (request === upload.current) setReadingLogo(false);
    }
  }
  async function submit(event) {
    event.preventDefault();
    if (!draft || saving.current || readingLogo || !connected) return;
    saving.current = true;
    setBusy(true); setError("");
    try {
      const updated = await op.put("/console-branding", {title: draft.title.trim(), logo: draft.logo});
      setDraft(updated);
      window.dispatchEvent(new Event("console-branding-saved"));
      void branding.refresh();
      consoleNotify("version.saved", {}, "success");
    } catch (failure) {
      setError(oauthError(failure));
    } finally {saving.current = false; setBusy(false);}
  }
  const unavailable = busy || !connected || !branding.data;
  return create("div", {className: "console-page console-version-page"},
    create("h1", null, consoleText("nav.version")),
    create(PanelSection, {title: consoleText("version.build")},
      version.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
      create("dl", {className: "console-version-fields"}, fields.map(([key, value]) =>
        create("div", {key}, create("dt", null, consoleText(key)), create("dd", null, create("code", null, value || "—")))))),
    create(PanelSection, {title: consoleText("version.branding")},
      branding.error && create(PanelNote, {error: true}, consoleText("quota.readFailed")),
      create("form", {className: "console-form console-branding-form", onSubmit: submit},
        create("label", {className: "console-field"}, consoleText("version.title"),
          create("input", {className: "input", name: "console-title", maxLength: 60, value: values.title, disabled: unavailable,
            onChange: event => update({title: event.target.value})})),
        create("div", {className: "console-branding-logo"},
          values.logo && create("img", {src: values.logo, alt: ""}),
          create("label", {className: "console-field"}, consoleText("version.logo"),
            create("input", {type: "file", accept: "image/png,image/jpeg", disabled: unavailable, onChange: chooseLogo}),
            create("small", {className: "console-help"}, consoleText("version.logoHint"))),
          values.logo && create("button", {className: "console-button", type: "button", disabled: unavailable || readingLogo,
            onClick: () => update({logo: ""})}, consoleText("version.resetLogo"))),
        error && create(PanelNote, {error: true}, error),
        create("button", {className: "console-primary", type: "submit",
          disabled: unavailable || readingLogo || !draft || (draft.title.trim() === branding.data?.title && draft.logo === branding.data?.logo)},
          consoleText(busy ? "quota.saving" : "users.save")))));
}

function CodexOAuthPlanDetails({file, compact = false}) {
  const plan = file?.id_token?.plan_type;
  return y.createElement(compact ? "span" : "p", {className: compact ? "console-provider-plan" : "console-help", "data-oauth-plan": plan || "unknown"},
    plan || consoleText("providers.planUnknown"), ["team", "business"].includes(plan?.toLowerCase()) ? " · " + consoleText("providers.seatUnknown") : "");
}
