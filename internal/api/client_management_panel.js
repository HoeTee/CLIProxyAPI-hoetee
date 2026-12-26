// Keep search text and selection in this tab only, scoped to the originating history entry.
let clientListReturn;

function clientListScroller(node) {
  for (let parent = node?.parentElement; parent; parent = parent.parentElement) {
    if (parent.scrollHeight > parent.clientHeight && /auto|scroll/.test(getComputedStyle(parent).overflowY)) return parent;
  }
  return document.scrollingElement;
}

function ClientRowActions({disabled, children}) {
  const create = y.createElement;
  const [open, setOpen] = y.useState(false);
  const root = y.useRef(null);
  const trigger = y.useRef(null);
  y.useEffect(() => {
    if (!open) return;
    const dismiss = event => {if (!root.current?.contains(event.target)) setOpen(false);};
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("focusin", dismiss);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("focusin", dismiss);
    };
  }, [open]);
  function close() {
    setOpen(false);
    trigger.current?.focus({preventScroll: true});
  }
  return create("div", {className: "console-user-more", ref: root, onKeyDown: event => {
    if (open && event.key === "Escape") {event.preventDefault(); close();}
  }},
    create("button", {type: "button", ref: trigger, className: "console-button", disabled,
      "aria-label": consoleText("users.moreActions"), "aria-expanded": open, onClick: () => setOpen(!open)}, "⋯"),
    open && create("div", {role: "group", "aria-label": consoleText("users.moreActions"), onClick: close}, children));
}

function PanelClientsPage() {
  useConsoleLocale();
  const create = y.createElement;
  const location = dr();
  const navigate = mr();
  const restore = y.useRef(clientListReturn?.key === location.key ? clientListReturn : null);
  const connected = Om(state => state.connectionStatus) === "connected";
  const clients = usePanelRead("/clients", connected);
  const tenants = usePanelRead("/tenants", connected);
  const catalog = useProviderCatalog(connected);
  const [tenant, setTenant] = y.useState(restore.current?.tenant ?? "");
  const [providerFilter, setProviderFilter] = y.useState(restore.current?.providerFilter ?? "");
  const [search, setSearch] = y.useState(restore.current?.search ?? "");
  const [page, setPage] = y.useState(restore.current?.page ?? 0);
  const [view, setView] = y.useState("users");
  const [editor, setEditor] = y.useState(null);
  const [tenantEditor, setTenantEditor] = y.useState(null);
  const [importResult, setImportResult] = y.useState(null);
  const quotaPicker = y.useRef(null);
  const [issued, setIssued] = y.useState(null);
  const [busy, setBusy] = y.useState(false);
  const [saveError, setSaveError] = y.useState("");
  const [checked, setChecked] = y.useState(() => new Set(restore.current?.checked));
  const [showBulk, setShowBulk] = y.useState(false);
  const [bulkBusy, setBulkBusy] = y.useState(false);
  const writeLockRef = y.useRef(false);
  const writing = busy || bulkBusy;
  const searchField = y.useRef(null);
  const usersList = y.useRef(null);
  const editorFallback = y.useCallback(() => {
    const visibleEdit = Array.from(usersList.current?.querySelectorAll("[data-console-user-edit]:enabled") || []).find(button => {
      const {top, bottom} = button.getBoundingClientRect();
      return top >= 0 && bottom <= window.innerHeight;
    });
    return visibleEdit || usersList.current || searchField.current;
  }, []);
  function openEditor(client, event) {
    event.currentTarget.focus({preventScroll: true});
    setSaveError("");
    setEditor({client, open: true, tenant: tenant || "all", revision: clients.data?.revision, scroll: clientListScroller(usersList.current).scrollTop});
  }
  function confirmDiscardImport() {
    return !importResult?.issued?.length || window.confirm(consoleText("users.discardImportKeys"));
  }
  const closeEditor = y.useCallback(() => {
    setSaveError("");
    setImportResult(null);
    setEditor(current => current && {...current, open: false});
  }, []);
  const refreshIdentities = y.useCallback(() => Promise.all([clients.refresh(), tenants.refresh()]), [clients.refresh, tenants.refresh]);
  const refresh = y.useCallback(() => {void refreshIdentities(); void catalog.refresh();}, [refreshIdentities, catalog.refresh]);
  ng(refresh, connected);
  useConsoleReadNotice(tenants.error, "users.tenantReadFailed");
  useConsoleReadNotice(clients.error, "users.readFailed");
  useConsoleReadNotice(catalog.error, "providers.catalogFailed");
  function rememberList(clientID, scroll = clientListScroller(usersList.current).scrollTop) {
    clientListReturn = {key: location.key, tenant, providerFilter, search, page, checked: selectedRows.map(row => row.id), clientID, scroll};
  }
  function leaveForQuota() {
    rememberList(editor.client.id, editor.scroll);
    // The router keeps the old page mounted during transitions. Release its modal first.
    setEditor(null);
  }
  y.useEffect(() => {
    const entry = restore.current;
    if (!entry || !clients.data || !tenants.data) return;
    const frame = requestAnimationFrame(() => {
      const trigger = (!entry.clientID && quotaPicker.current) || Array.from(usersList.current?.querySelectorAll("[data-console-user-edit]") || [])
        .find(node => node.dataset.consoleUserEdit === entry.clientID) || searchField.current;
      if (trigger) {
        clientListScroller(trigger).scrollTop = entry.scroll;
        trigger.focus({preventScroll: true});
        trigger.scrollIntoView({block: "nearest", inline: "nearest", behavior: "instant"});
      }
      restore.current = null;
      if (clientListReturn === entry) clientListReturn = null;
    });
    return () => cancelAnimationFrame(frame);
  }, [clients.data, tenants.data]);
  async function withWrite(run) {
    if (writeLockRef.current || !connected || bulkBusy) return false;
    writeLockRef.current = true;
    setBusy(true);
    try {return await run();}
    finally {writeLockRef.current = false; setBusy(false);}
  }
  function mutate(run, closeAfterSave = false) {
    return withWrite(() => saveIdentity(run, closeAfterSave));
  }
  async function saveIdentity(run, closeAfterSave) {
    if (closeAfterSave && !editor.client.id && !confirmDiscardImport()) return false;
    setSaveError("");
    try {
      const result = await run();
      if (result.api_key) setIssued({id: result.client.id, key: result.api_key, allowed: result.client.allowed_providers});
      await refreshIdentities();
      if (closeAfterSave) closeEditor();
      const applied = result.applied_revision && result.applied_revision === result.saved_revision;
      consoleNotify(result.removed && applied ? "users.removed" : applied ? "users.applied" : "users.saved", {}, applied ? "success" : "warning");
      return Boolean(applied);
    } catch (error) {
      await refreshIdentities();
      const detail = error?.response?.data?.error ?? error?.data?.error;
      const status = error?.status ?? error?.response?.status;
      const conflict = status === 409 ? detail !== "configuration is managed by Home"
        : /revision (changed|conflict|mismatch)|stale revision/i.test(detail ?? error?.message);
      if (closeAfterSave && editor.client.id && conflict) {
        setEditor(current => current && {...current, conflict: true});
        return false;
      }
      setSaveError(typeof detail === "string" ? detail : consoleText("users.saveFailed"));
      return false;
    }
  }
  const latest = editor?.conflict && !clients.error && !clients.pending && clients.data?.revision &&
    clients.data.revision !== editor.revision && clients.data.clients.find(row => row.id === editor.client.id);
  function resolveConflict(keepDraft) {
    if (!latest || writing) return;
    setEditor({...editor, conflict: false, revision: clients.data.revision, client: keepDraft ? editor.client : {...latest}});
  }
  const controls = (label, onClick, disabled = false, attributes) => create("button", {
    type: "button", className: "console-button", disabled: busy || bulkBusy || !connected || disabled, onClick, ...attributes
  }, label);
  const visibleClients = (clients.data?.clients || []).filter(client => {
    const permissions = client.allowed_providers || [];
    return (!tenant || (client.tenant_id || "default") === tenant) &&
      (!providerFilter || (providerFilter === "__unrestricted__" ? permissions.length === 0 : permissions.includes(providerFilter))) &&
      [client.id, client.display_name].join(" ").toLowerCase().includes(search.toLowerCase());
  });
  const currentPage = Math.min(page, Math.max(0, Math.ceil(visibleClients.length / 20) - 1));
  const pageRows = visibleClients.slice(currentPage * 20, currentPage * 20 + 20);
  const selectedRows = visibleClients.filter(client => checked.has(client.id));
  const assignableProviders = catalog.providers.filter(provider => provider.canAssign !== false);
  const providerLabels = new Map(catalog.providers.map(provider => [provider.id, provider.name]));
  const managedProviders = catalog.providers.filter(provider => provider.fields?.length || isArkProtocol(provider.kind));
  function resetBulk() {setChecked(new Set()); setShowBulk(false);}
  const overview = catalog.runtime;
  y.useEffect(() => {
    if (!clients.data || clients.error) return;
    if (checked.size !== selectedRows.length) setChecked(new Set(selectedRows.map(row => row.id)));
    if (!selectedRows.length) setShowBulk(false);
  }, [clients.data, clients.error, checked, tenant, providerFilter, search]);
  y.useEffect(() => {
    if (providerFilter && providerFilter !== "__unrestricted__" && !overview.error && !overview.pending &&
        Array.isArray(overview.data?.providers) && !overview.data.providers.some(provider => provider.id === providerFilter)) {
      setProviderFilter(""); setPage(0); resetBulk();
    }
  }, [providerFilter, overview.data, overview.pending, overview.error]);
  y.useEffect(() => {
    if (tenant && tenants.data && !tenants.data.tenants.some(row => row.id === tenant)) {
      setTenant(""); setPage(0); resetBulk();
    }
  }, [tenant, tenants.data]);
  function removeUsers(rows) {
    const revision = clients.data?.revision;
    if (writeLockRef.current || writing || !connected || !revision || !rows.length) return;
    const confirm = rows.length === 1
      ? consoleText("users.removeConfirm", {user: rows[0].display_name || rows[0].id})
      : consoleText("users.bulkRemoveConfirm", {count: rows.length});
    if (!window.confirm(confirm)) return;
    return withWrite(async () => {
      setShowBulk(false); setSaveError("");
      const result = await patchIdentityBatch("/clients", rows, revision, {remove: true}, (path, body) => op.patch(path, body), ({id}) => {
        setIssued(previous => previous?.id === id ? null : previous);
        setImportResult(previous => previous && {...previous, issued: previous.issued.filter(item => item.id !== id)});
        if (editor?.client.id === id) closeEditor();
      });
      const removed = new Set(rows.slice(0, result.saved).map(row => row.id));
      setChecked(previous => new Set([...previous].filter(id => !removed.has(id))));
      await refreshIdentities();
      if (result.stopped) setSaveError(removalBatchMessage(result));
      else consoleNotify(rows.length === 1 ? "users.removed" : "users.bulkRemoved", {count: result.saved}, "success");
    });
  }
  return create("div", {className: E9.page + " console-page"},
    create(ConsolePageHeader, {title: consoleText("nav.users"), action: create("div", {className: "console-header-actions"},
      controls(create("span", {"aria-hidden": true}, "↻"), refresh, clients.pending || tenants.pending || catalog.pending,
        {className: "console-button console-refresh", "aria-label": consoleText("users.refresh"), title: consoleText("users.refresh")}),
      view === "users"
        ? controls(consoleText("users.new"), event => openEditor({}, event), !tenants.data || !clients.data, {className: "console-primary"})
        : controls(consoleText("tenant.add"), () => setTenantEditor({}), !tenants.data || tenants.error, {className: "console-primary"}))}),
    issued && create(PanelIssuedKey, {issued, providers: managedProviders.filter(provider => !issued.allowed?.length || issued.allowed.includes(provider.id)),
      onQuota: () => rememberList(issued.id), close: () => setIssued(null)}),
    create("nav", {className: "console-tabs", "aria-label": consoleText("users.views")},
      create("button", {type: "button", className: "console-button", "aria-pressed": view === "users", disabled: writing, onClick: () => {setTenantEditor(null); setView("users");}}, consoleText("users.list")),
      create("button", {type: "button", className: "console-button", "aria-pressed": view === "tenants", disabled: writing, onClick: () => {setView("tenants"); resetBulk();}}, consoleText("users.tenants"))),
    tenants.error && create(PanelNote, {error: true}, consoleText("users.tenantReadFailed")),
    tenants.pending && !tenants.data && create(PanelNote, null, consoleText("users.tenantLoading")),
    view === "tenants" && create(PanelTenantManager, {state: tenants.data, refresh: refreshIdentities, onBusy: setBulkBusy, editing: tenantEditor, setEditing: setTenantEditor,
      onViewUsers: tenantID => {setTenantEditor(null); setTenant(tenantID); setPage(0); resetBulk(); setView("users");},
      disabled: !connected || !tenants.data || tenants.error}),
    view === "users" && create(y.Fragment, null,
    clients.error && create(PanelNote, {error: true}, consoleText("users.readFailed")),
    saveError && !editor?.open && create(PanelNote, {error: true}, saveError),
    clients.pending && !clients.data && create(PanelNote, null, consoleText("users.loading")),
    catalog.error && create(PanelNote, {error: true}, consoleText("users.providerReadFailed")),
    editor && create(PanelClientEditor, {key: editor.client.id ?? "new", client: editor.client, open: editor.open,
      tenants: tenants.data?.tenants || [], providers: assignableProviders, quotaProviders: managedProviders, busy,
      disabled: busy || bulkBusy || !connected || !tenants.data || !catalog.runtime.data || catalog.error, error: saveError,
      fallbackFocus: editorFallback, close: closeEditor,
      conflict: editor.conflict, resolveConflict: latest ? resolveConflict : null, refresh: refreshIdentities,
      importProps: {clients: clients.data?.clients ?? [], activeTenant: editor.tenant, defaultTenant: editor.tenant === "all" ? "default" : editor.tenant,
        tenantNames: new Map((tenants.data?.tenants || []).map(row => [row.id, row.name])), revision: clients.data?.revision,
        disabled: !connected || !clients.data || clients.error || tenants.error, withWrite, removeUsers,
        refresh: refreshIdentities, result: importResult, onResult: setImportResult, confirmDiscard: confirmDiscardImport},
      remember: leaveForQuota,
      openQuota: target => {
        leaveForQuota();
        navigate(target, {state: {quotaReturn: "clients"}});
      },
      save: body => mutate(() => editor.client.id
        ? op.patch("/clients/" + encodeURIComponent(editor.client.id), {...body, expected_revision: editor.revision})
        : op.post("/clients", {...body, expected_revision: clients.data?.revision}), true)}),
    clients.data?.clients?.length === 0 && create(PanelNote, null, consoleText("users.empty")),
    create("div", {className: "console-toolbar console-list-filters"},
      create("label", null, consoleText("users.tenant"), create("select", {className: "input", value: tenant, disabled: writing,
        "aria-label": consoleText("users.currentTenant"), onChange: event => {setTenant(event.target.value); setPage(0); resetBulk();}},
        create("option", {value: ""}, consoleText("users.allTenants")), (tenants.data?.tenants || []).map(row => create("option", {key: row.id, value: row.id}, row.name)))),
      create("label", null, consoleText("users.providerAccess"), create("select", {className: "input", value: providerFilter,
        disabled: writing, "aria-label": consoleText("users.providerAccess"), onChange: event => {setProviderFilter(event.target.value); setPage(0); resetBulk();}},
        create("option", {value: ""}, consoleText("users.allPermissions")),
        create("option", {value: "__unrestricted__"}, consoleText("users.unrestricted")),
        providerFilter && providerFilter !== "__unrestricted__" && !providerLabels.has(providerFilter) &&
          (overview.pending || overview.error || !Array.isArray(overview.data?.providers)) && create("option", {value: providerFilter}, providerFilter),
        catalog.providers.map(provider => create("option", {key: provider.id, value: provider.id},
          provider.status === "disabled" ? consoleText("users.disabledProvider", {provider: provider.name}) : provider.name)))),
      create("label", null, consoleText("users.search"), create("input", {ref: searchField, className: "input", value: search, disabled: writing,
        placeholder: consoleText("users.searchPlaceholder"), onChange: event => {setSearch(event.target.value); setPage(0); resetBulk();}})),
      create("span", {className: "console-help", role: "status"}, consoleText("quota.userCount", {count: consoleNumber(visibleClients.length)})),
      selectionToggle(visibleClients, checked, setChecked, resetBulk, writing)),
    clients.data && visibleClients.length === 0 && create(PanelNote, null, consoleText("users.noMatch")),
    selectedRows.length > 0 && create("div", {className: "console-toolbar console-bulk-toolbar"},
      selectionCount(selectedRows.length, visibleClients.length),
      controls(consoleText("users.bulkProviders"), () => setShowBulk(true), catalog.pending || catalog.error),
      managedProviders.length > 0 && create("select", {className: "input console-allocate", ref: quotaPicker, value: "", disabled: writing || !connected,
        "aria-label": consoleText("users.assignQuota"), onChange: event => {
          const id = event.target.value;
          if (!id) return;
          rememberList();
          navigate(quotaProviderURL(id, {view: "users", tenant}), {state: {quotaClients: selectedRows.map(client => client.id)}});
        }},
        create("option", {value: "", disabled: true}, consoleText("users.assignQuota")),
        managedProviders.map(provider => create("option", {key: provider.id, value: provider.id}, provider.name))),
      controls(consoleText("users.bulkRemove", {count: selectedRows.length}), () => removeUsers(selectedRows),
        !clients.data?.revision, {className: "console-button console-danger"})),
    showBulk && selectedRows.length > 0 && create(PanelBulkProviderEditor, {rows: selectedRows, providers: catalog.providers,
      revision: clients.data?.revision, disabled: busy || !connected || catalog.pending || catalog.error,
      refresh: refreshIdentities, withWrite, busy, close: resetBulk, cancel: () => setShowBulk(false)}),
    create("div", {className: "console-table-wrap"}, create("table", {ref: usersList, tabIndex: -1, className: "console-table console-user-table", "aria-label": consoleText("users.list")},
      create("thead", null, create("tr", null, create("th", {scope: "col"}, consoleText("users.bulkSelect")),
        [consoleText("users.user"), consoleText("users.tenant"), consoleText("users.providerAccess"), consoleText("users.status"), consoleText("users.actions")].map(label => create("th", {key: label, scope: "col"}, label)))),
      create("tbody", null, pageRows.map(client => {
        const path = "/clients/" + encodeURIComponent(client.id);
        const allowed = client.allowed_providers?.length
          ? client.allowed_providers.map(id => providerLabels.get(id)).filter(Boolean).join("、") || consoleText("users.noRegisteredAllowedProviders")
          : consoleText("users.allProviders");
        return create("tr", {key: client.id},
          create("td", {"data-label": consoleText("users.bulkSelect")}, create("label", {className: "console-user-check"},
            create("input", {type: "checkbox", checked: checked.has(client.id), disabled: busy || bulkBusy,
              "aria-label": consoleText("users.bulkSelectUser", {user: client.display_name || client.id}),
              onChange: event => toggleSelectedID(setChecked, client.id, event.target.checked)}))),
          create("td", {"data-label": consoleText("users.user")}, create("strong", null, client.display_name || client.id),
            client.display_name && client.display_name !== client.id && create("small", null, client.id),
            client.note && create("small", null, client.note)),
          create("td", {"data-label": consoleText("users.tenant")}, client.tenant_name || client.tenant_id || consoleText("users.defaultTenant")),
          create("td", {"data-label": consoleText("users.providerAccess")}, allowed),
          create("td", {"data-label": consoleText("users.status")}, create("span", {className: "console-chip"}, client.disabled ? consoleText("users.disabled") : consoleText("users.enabled"))),
          create("td", {"data-label": consoleText("users.actions")}, create("div", {className: "console-toolbar"},
            controls(consoleText("users.edit"), event => openEditor(client, event), false, {"data-console-user-edit": client.id}),
            create(ClientRowActions, {disabled: writing || !connected},
              controls(client.disabled ? consoleText("users.enable") : consoleText("users.disable"), () => mutate(() => op.patch(path, {disabled: !client.disabled, expected_revision: clients.data?.revision}))),
              controls(consoleText("users.rotateKey"), () => {if (window.confirm(consoleText("users.rotateConfirm", {user: client.display_name || client.id}))) void mutate(() => op.post(path + "/rotate", {expected_revision: clients.data?.revision}));}),
              controls(consoleText("users.remove"), () => removeUsers([client]), !clients.data?.revision, {className: "console-button console-danger"})))));
      })))),
    create(ConsolePagination, {page: currentPage, total: visibleClients.length, onChange: setPage})));

}

async function patchIdentityBatch(resource, rows, revision, fields, patch, onSaved) {
  let saved = 0;
  for (const row of rows) {
    try {
      const changes = typeof fields === "function" ? fields(row) : fields;
      const result = await patch(resource + "/" + encodeURIComponent(row.id), {...changes, expected_revision: revision});
      if (!result?.saved_revision) return {saved, stopped: row.id};
      revision = result.saved_revision;
      saved++;
      onSaved?.(row);
    } catch (failure) {
      const detail = failure?.response?.data?.error ?? failure?.data?.error;
      return {saved, stopped: row.id, detail};
    }
  }
  return {saved, stopped: null};
}

function bulkProviderAssignable(provider) {
  return provider.canAssign !== false && provider.status !== "disabled";
}

function planProviderAccess(rows, providers, mode, choices) {
  const chosen = new Set(choices);
  const assignable = providers.filter(bulkProviderAssignable);
  const allIDs = providers.map(provider => provider.id);
  const added = new Set(), revoked = new Set();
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
    if (JSON.stringify(allowed) === JSON.stringify([...previous].sort())) continue;
    changes.push({id: row.id, allowed});
    const before = new Set(previous.length ? previous : allIDs);
    const after = new Set(allowed.length ? allowed : allIDs);
    for (const id of after) if (!before.has(id)) added.add(id);
    if (allowed.length) for (const id of before) if (!after.has(id)) revoked.add(id);
  }
  return {changes, blocked, restricted, added: [...added], revoked: [...revoked]};
}

function saveProviderAccessBatch(rows, revision, patch) {
  return patchIdentityBatch("/clients", rows, revision, row => ({allowed_providers: row.allowed}), patch);
}

function removalBatchMessage(result) {
  const message = consoleText("users.bulkRemovalStopped", {count: result.saved, id: result.stopped});
  return typeof result.detail === "string" ? message + " " + result.detail : message;
}

function PanelBulkProviderEditor({rows, providers, revision, disabled, refresh, withWrite, busy, close, cancel}) {
  const create = y.createElement;
  const t = consoleText;
  const [mode, setMode] = y.useState("grant");
  const [choices, setChoices] = y.useState([]);
  const [preview, setPreview] = y.useState(null);
  const [feedback, setFeedback] = y.useState(null);
  const modes = {grant: "users.bulkGrant", revoke: "users.bulkRevoke", selected: "users.bulkReplace", all: "users.allProviders"};
  const ids = JSON.stringify(rows.map(row => row.id).sort());
  const assignable = providers.filter(bulkProviderAssignable);
  const catalog = new Set(assignable.map(item => item.id));
  const names = new Map(providers.map(item => [item.id, item.name]));
  const labels = entries => entries.map(id => names.get(id) ?? id).join(", ");
  const providerRevision = JSON.stringify(providers.map(provider => [provider.id, bulkProviderAssignable(provider), provider.kind]));
  y.useEffect(() => {
    if (disabled) return;
    const valid = choices.filter(id => catalog.has(id));
    if (valid.length === choices.length) return;
    setChoices(valid);
    setPreview(null);
    consoleNotify("users.bulkChoicesRemoved");
  }, [providerRevision, choices, disabled]);
  const canPreview = !busy && !disabled && Boolean(revision) &&
    (mode === "all" || (choices.length > 0 && choices.every(id => catalog.has(id))));
  function plan(event) {
    event.preventDefault();
    if (!canPreview) return;
    const selected = mode === "all" ? [] : choices;
    setFeedback(null);
    setPreview({ids, revision, providerRevision, choices: selected, ...planProviderAccess(rows, providers, mode, selected)});
  }
  const current = preview && preview.ids === ids && preview.revision === revision && preview.providerRevision === providerRevision;
  function save() {
    if (!current || disabled || busy || preview.blocked.length || !preview.changes.length) return;
    return withWrite(async () => {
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
    });
  }
  const closeRef = y.useRef(cancel);
  closeRef.current = cancel;
  const closeSheet = y.useCallback(() => closeRef.current(), []);
  return create(yT, {
    open: true,
    onClose: closeSheet,
    closeDisabled: busy,
    className: "console-editor-sheet",
    title: t("users.bulkTitle"),
    description: t("users.bulkHelp"),
    footer: create("div", {className: "console-editor-actions"},
      create("button", {type: "button", className: "console-button", disabled: busy, onClick: closeSheet}, t("users.cancel")),
      preview && create("button", {type: "button", className: "console-primary", onClick: save,
        disabled: !current || busy || disabled || preview.blocked.length > 0 || !preview.changes.length}, t(busy ? "quota.saving" : "users.bulkSaveAction")))
  },
    create("form", {className: "console-editor-form", onSubmit: plan},
      create("div", {className: "console-editor-section"},
        create("fieldset", {disabled: busy || disabled},
          create("div", {className: "console-toolbar console-bulk-toolbar"},
            Object.entries(modes).map(([value, label]) => create("button", {key: value, type: "button", className: "console-button",
              "aria-pressed": mode === value, onClick: () => {setMode(value); setPreview(null);}},
            t(label)))),
          mode !== "all" && create("div", {className: "console-models"}, assignable.map(provider =>
            create("label", {key: provider.id},
              create("input", {type: "checkbox", checked: choices.includes(provider.id), onChange: event => {
                setChoices(event.target.checked ? [...choices, provider.id] : choices.filter(id => id !== provider.id));
                setPreview(null);
              }}), provider.name)))),
        create("div", {className: "console-toolbar"},
          create("button", {type: "submit", className: preview ? "console-button" : "console-primary", disabled: !canPreview}, t("users.bulkPreviewAction"))))),
    feedback && create(PanelNote, {error: true}, t("users.bulkStopped", feedback), typeof feedback.detail === "string" && " " + feedback.detail),
    preview && create("div", {className: "console-bulk-confirm"},
      create("p", {role: "status"}, t("users.bulkPreview", {selected: consoleNumber(rows.length), changed: consoleNumber(preview.changes.length)})),
      create("p", null, create("strong", null, t(modes[mode])), preview.choices.length > 0 && " · " + labels(preview.choices)),
      mode === "selected" && create(PanelNote, null, t("users.bulkReplaceWarning")),
      preview.added.length > 0 && create("p", null, t("users.bulkAdded", {providers: labels(preview.added)})),
      preview.revoked.length > 0 && create("p", null, t("users.bulkRevoked", {providers: labels(preview.revoked)})),
      preview.restricted > 0 && create(PanelNote, null, t("users.bulkRestrictAll", {count: consoleNumber(preview.restricted)})),
      preview.blocked.length > 0 && create(PanelNote, {error: true}, t("users.bulkRevokeBlocked", {users: preview.blocked.map(row => row.display_name || row.id).join(", ")})),
      !current && create(PanelNote, {error: true}, t("quota.bulkStale"))));
}

function PanelIssuedKey({issued, providers = quotaProviders, close, onQuota}) {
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
    create("button", {className: "console-primary", type: "button", onClick: copy}, consoleText("users.copyKey")),
    create("button", {className: "console-button", type: "button", onClick: close}, consoleText("users.closeKey")))},
    create(PanelNote, null, consoleText("users.keyHelp")),
    create("div", {style: quotaControls}, providers.map(provider => create(Yi, {key: provider.id,
      to: quotaProviderURL(provider.id, {view: "detail", client: issued.id}), onClick: onQuota,
      state: {quotaReturn: "clients"}}, consoleText("users.setQuota", {provider: provider.name})))),
    create("input", {className: "input", "aria-label": consoleText("users.apiKey"), readOnly: true, autoComplete: "off",
      spellCheck: false, value: issued.key, onFocus: event => event.target.select(), style: {width: "100%", fontFamily: "monospace"}}));
}

function PanelClientEditor({client, open, tenants, providers, quotaProviders, disabled, busy, error, fallbackFocus, close, save,
  remember, openQuota, importProps, conflict, resolveConflict, refresh}) {
  useConsoleLocale();
  const create = y.createElement;
  const formID = y.useId();
  const [importTab, setImportTab] = y.useState(false);
  const [restricted, setRestricted] = y.useState(Boolean(client.allowed_providers?.length));
  const [notice, setNotice] = y.useState("");
  const initialTenant = (client.id ? client.tenant_id : importProps?.defaultTenant) || "default";
  const [tenant, setTenant] = y.useState(initialTenant);
  const [displayName, setDisplayName] = y.useState(client.display_name || "");
  const [note, setNote] = y.useState(client.note || "");
  const [grants, setGrants] = y.useState(client.allowed_providers || []);
  const [leaving, setLeaving] = y.useState(false);
  const adjustTrigger = y.useRef(null);
  const [quotaProvider, setQuotaProvider] = y.useState("");
  const provider = quotaProviders.find(option => option.id === quotaProvider) ??
    quotaProviders.find(option => !restricted || grants.includes(option.id)) ?? quotaProviders[0];
  const target = client.id && provider ? quotaProviderURL(provider.id, {view: "detail", client: client.id}) : "";
  const savedGrants = client.allowed_providers || [];
  const dirty = displayName.trim() !== (client.display_name || "") || note.trim() !== (client.note || "") || tenant !== initialTenant ||
    restricted !== Boolean(savedGrants.length) || (restricted && (grants.length !== savedGrants.length || grants.some(id => !savedGrants.includes(id))));
  y.useEffect(() => {
    if (!open) return;
    setRestricted(Boolean(client.allowed_providers?.length));
    setImportTab(false);
    setTenant(initialTenant);
    setDisplayName(client.display_name || "");
    setNote(client.note || "");
    setGrants(client.allowed_providers || []);
    setLeaving(false);
    setQuotaProvider("");
    setNotice("");
  }, [open, client, initialTenant]);
  function changeAccess(restrict, next = grants) {
    setRestricted(restrict);
    setGrants(next);
    setQuotaProvider("");
    setLeaving(false);
    setNotice("");
  }
  async function submit(event) {
    event.preventDefault();
    if (disabled || busy || importTab || conflict) return;
    const continueToQuota = event.nativeEvent?.submitter?.value === "quota";
    const submitted = event.currentTarget;
    const form = new FormData(submitted);
    const dormant = (client.allowed_providers ?? []).filter(id => !providers.some(provider => provider.id === id));
    const allowed = restricted ? [...new Set([...dormant, ...form.getAll("provider")])] : [];
    if (restricted && !allowed.length) {
      setNotice("users.requiredProvider");
      return;
    }
    setNotice("");
    const applied = await save({...(!client.id && {id: form.get("id").trim()}), allowed_providers: allowed,
      display_name: String(form.get("display_name") || "").trim(), tenant_id: String(form.get("tenant_id") || "default"),
      note: String(form.get("note") || "").trim()});
    if (continueToQuota && applied && target && submitted.isConnected !== false) openQuota(target);
  }
  const confirmQuota = !conflict && leaving && dirty && target;
  function stay() {
    setLeaving(false);
    adjustTrigger.current?.focus({preventScroll: true});
    return false;
  }
  const prompt = confirmQuota && consoleText("users.unsavedQuota", {provider: provider.name});
  const confirmClose = confirmQuota ? stay : importProps?.result?.issued?.length ? importProps.confirmDiscard : undefined;
  function cancel() {
    if (!confirmClose || confirmClose()) close();
  }
  return create(yT, {open, onClose: close, closeDisabled: busy, confirmClose, fallbackFocus, className: "console-editor-sheet",
    title: client.id ? consoleText("users.editIdentity", {user: client.display_name || client.id}) : consoleText("users.new"),
    footer: conflict ? create("div", {className: "console-quota-leave"},
      create("p", {role: "alert"}, consoleText(resolveConflict ? "users.editConflict" : "users.latestUnavailable")),
      create("div", {className: "console-editor-actions"},
        create("button", {type: "button", className: "console-button", disabled: busy, onClick: close}, consoleText("users.cancel")),
        resolveConflict ? create("button", {type: "button", className: "console-button", disabled: busy, onClick: () => resolveConflict(false)}, consoleText("users.reloadUser"))
          : create("button", {type: "button", className: "console-button", disabled: busy, onClick: refresh}, consoleText("users.refresh")),
        resolveConflict && create("button", {type: "button", className: "console-primary", disabled: busy, onClick: () => resolveConflict(true)}, consoleText("users.keepDraft"))))
      : importTab ? create("div", {className: "console-editor-actions"},
      create("button", {type: "button", className: "console-button", disabled: busy, onClick: close},
        consoleText(importProps?.result?.createdCount > 0 ? "users.closeKey" : "users.cancel"))) : confirmQuota ? create("div", {className: "console-quota-leave", role: "group", "aria-label": prompt},
      create("p", {role: "status"}, prompt),
      create("div", {className: "console-editor-actions"},
        create("button", {type: "button", className: "console-button", autoFocus: true, disabled: busy, onClick: stay}, consoleText("users.keepEditing")),
        create("button", {type: "button", className: "console-button", disabled: busy, onClick: () => openQuota(target)}, consoleText("users.discardAndQuota")),
        create("button", {type: "submit", form: formID, value: "quota", className: "console-primary", disabled}, consoleText(busy ? "quota.saving" : "users.saveAndQuota")))) :
      create("div", {className: "console-editor-actions"},
      create("button", {className: "console-button", type: "button", disabled: busy, onClick: cancel}, consoleText("users.cancel")),
      create("button", {className: "console-primary", type: "submit", form: formID, disabled},
        consoleText(busy ? "quota.saving" : client.id ? "users.save" : "users.createKey")))},
    !client.id && create("nav", {className: "console-tabs", "aria-label": consoleText("users.new")},
      create("button", {type: "button", className: "console-button", disabled: busy, "aria-pressed": !importTab, onClick: () => setImportTab(false)}, consoleText("users.singleCreate")),
      create("button", {type: "button", className: "console-button", disabled: busy, "aria-pressed": importTab, onClick: () => setImportTab(true)}, consoleText("users.import"))),
    !client.id && open && create("div", {hidden: !importTab},
      create(PanelClientImport, {...importProps, tenants, busy, error})),
    create("form", {id: formID, hidden: importTab, className: "console-editor-form", onSubmit: submit},
      create("fieldset", {disabled, style: {border: 0, padding: 0, margin: 0}},
        !client.id && create("label", null, consoleText("users.clientID"), create("input", {
          name: "id", className: "input", required: true, maxLength: 64, pattern: "[A-Za-z0-9][A-Za-z0-9_.\\-]{0,63}",
          title: consoleText("users.clientIDHelp"), placeholder: consoleText("users.clientIDExample"), autoFocus: true
        })),
        create("div", {style: {...quotaControls, alignItems: "end", margin: "12px 0"}},
          create("label", null, consoleText("users.displayName"), create("input", {name: "display_name", className: "input", maxLength: 80, value: displayName, onChange: event => setDisplayName(event.target.value), placeholder: consoleText("users.displayNameHelp")})),
          create("label", null, consoleText("users.tenant"), create("select", {name: "tenant_id", className: "input", value: tenant,
            onChange: event => setTenant(event.target.value)}, tenants.map(row => create("option", {key: row.id, value: row.id}, row.name)))),
          client.id && tenant !== initialTenant && create("p", {className: "console-help", role: "status"}, consoleText("users.editHelp")),
          create("label", null, consoleText("users.note"), create("input", {name: "note", className: "input", maxLength: 500, value: note, onChange: event => setNote(event.target.value)}))),
        create("p", {className: "console-field"}, consoleText("users.providerAccess")),
        create("div", {style: quotaControls},
          create("label", null, create("input", {type: "radio", name: "restriction", checked: !restricted, onChange: () => changeAccess(false)}), consoleText("users.allProviders")),
          create("label", null, create("input", {type: "radio", name: "restriction", checked: restricted, onChange: () => changeAccess(true)}), consoleText("users.limitProviders"))),
        create("div", {style: {...quotaControls, margin: "8px 0", display: restricted ? "flex" : "none"}},
          providers.map(provider => create("label", {key: provider.id}, create("input", {type: "checkbox", name: "provider", value: provider.id,
            disabled: !restricted, checked: grants.includes(provider.id),
            onChange: event => changeAccess(true, event.target.checked ? [...grants, provider.id] : grants.filter(id => id !== provider.id))}), provider.name))),
        notice && create(PanelNote, {error: true}, consoleText(notice)),
        error && create(PanelNote, {error: true}, error)),
      client.id && provider && create("div", {className: "console-quota-navigation"},
        create("label", {className: "console-field"}, consoleText("quota.model_services"),
          create("select", {value: provider.id, disabled: busy, onChange: event => {setQuotaProvider(event.target.value); setLeaving(false);}},
            quotaProviders.map(option => create("option", {key: option.id, value: option.id}, option.name)))),
        !busy && create(Yi, {to: target, state: {quotaReturn: "clients"}, onClick: event => {
          if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
          if (!dirty) {remember(); return;}
          event.preventDefault();
          adjustTrigger.current = event.currentTarget;
          setLeaving(true);
        }}, consoleText("users.adjustQuota")),
        create(QuotaAccessNotice, {client, provider, restricted: restricted && !grants.includes(provider.id)}))));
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
    y.createElement("details", {className: "console-page console-auth-advanced"},
      y.createElement("summary", null, consoleText("oauth.advanced")),
      y.createElement(PanelVertexServiceAccountImport, {directory}),
      y.createElement(OAuthGlobalRules, {directory})));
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
  return create("details", {className: "console-oauth-global-rules"},
    create("summary", null, consoleText("oauth.vertexImport")),
    create("form", {className: "console-branding-form", onSubmit: submit},
      create("p", {className: "console-help"}, consoleText("oauth.vertexScope")),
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
  return y.createElement("span", {className: "console-auth-file-provider"},
    connection.provider_name || consoleText("oauth.pendingName"),
    (connection.provider_setup_pending || connection.provider_setup_required) &&
      y.createElement("small", {className: "console-help"}, consoleText("oauth.needsProviderSetup")));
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
  const branding = useConsoleBranding();
  const label = branding.title || title;
  return create("div", {className: "sidebar-brand", title: label},
    create("img", {src: branding.logo || logo, alt: "", className: "sidebar-brand-logo"}),
    expanded && create("span", {className: "sidebar-brand-text"},
      create("span", {className: "sidebar-brand-title"}, label),
      !branding.title && create("span", {className: "sidebar-brand-subtitle"}, subtitle)));
}

let consoleBranding;

function readConsoleBranding() {
  return consoleBranding ??= JSON.parse(document.getElementById("console-branding").textContent);
}

function subscribeConsoleBranding(listener) {
  window.addEventListener("console-branding-saved", listener);
  return () => window.removeEventListener("console-branding-saved", listener);
}

function useConsoleBranding() {
  return y.useSyncExternalStore(subscribeConsoleBranding, readConsoleBranding);
}

function applySavedConsoleBranding(branding) {
  consoleBranding = branding;
  document.title = branding.title || branding.login_title || "CLI Proxy API Management Center";
  const icon = document.getElementById("console-favicon");
  const logo = branding.logo || branding.login_logo;
  const href = logo || icon.dataset.defaultHref;
  const type = logo ? logo.slice(5, logo.indexOf(";")) : "image/svg+xml";
  if (icon.getAttribute("href") !== href || icon.type !== type) {
    const replacement = icon.cloneNode();
    replacement.href = href;
    replacement.type = type;
    icon.replaceWith(replacement);
  }
  window.dispatchEvent(new Event("console-branding-saved"));
}

function consoleLoginArtwork(lines, title) {
  const custom = lines.filter(Boolean);
  if (!custom.length && title) custom.push(title);
  return (custom.length ? custom : ["CLI", "PROXY", "API"]).map((line, index) =>
    y.createElement("span", {key: index, className: km.brandWord + (custom.length ? " console-login-artwork-line" : ""),
      style: custom.length ? {"--console-artwork-length": Array.from(line).length} : undefined}, line));
}

function PanelVersionPage() {
  useConsoleLocale();
  const create = y.createElement;
  const connected = Om(state => state.connectionStatus) === "connected";
  const version = usePanelRead("/build-info", connected);
  const apiBase = Om(state => state.apiBase);
  const endpoint = Zf(apiBase) + "/v1/management/console-branding";
  const branding = usePanelRead(endpoint, connected);
  const [draft, setDraft] = y.useState(null);
  const [busy, setBusy] = y.useState(false), [readingLogo, setReadingLogo] = y.useState(false), [error, setError] = y.useState("");
  const upload = y.useRef(0), saving = y.useRef(false);
  const defaults = {title: "", logo: "", login_title: "", login_logo: "", login_artwork: ["", "", ""]};
  const values = draft || branding.data || defaults;
  const update = change => setDraft(previous => ({...(previous || branding.data || defaults), ...change}));
  const build = version.data || {};
  const fields = [["version.current", build.version], ["version.image", build.image],
    ["version.buildImage", build.build_image], ["version.commit", build.commit], ["version.buildDate", build.build_date]];
  async function chooseLogo(event, field) {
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
      if (request === upload.current) update({[field]: logo});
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
      const updated = await op.put(endpoint, draft);
      setDraft(updated);
      if (new URL(endpoint, window.location.href).origin === window.location.origin) applySavedConsoleBranding(updated);
      void branding.refresh();
      consoleNotify("version.saved", {}, "success");
    } catch (failure) {
      setError(oauthError(failure));
    } finally {saving.current = false; setBusy(false);}
  }
  const unavailable = busy || !connected || !branding.data;
  function logoField(field, label, hint, reset, inherited) {
    return create("div", {className: "console-branding-logo"},
      (values[field] || inherited) && create("img", {src: values[field] || inherited, alt: ""}),
      create("label", {className: "console-field"}, consoleText(label),
        create("input", {name: field, type: "file", accept: "image/png,image/jpeg", disabled: unavailable || readingLogo,
          onChange: event => chooseLogo(event, field)}),
        create("small", {className: "console-help"}, consoleText(hint))),
      values[field] && create("button", {className: "console-button", type: "button", disabled: unavailable || readingLogo,
        onClick: () => update({[field]: ""})}, consoleText(reset)));
  }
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
            onChange: event => update({title: event.target.value})}),
          create("small", {className: "console-help"}, consoleText("version.titleHint"))),
        logoField("logo", "version.logo", "version.logoHint", "version.resetLogo"),
        create("label", {className: "console-field"}, consoleText("version.loginTitle"),
          create("input", {className: "input", name: "login-title", maxLength: 60, value: values.login_title, disabled: unavailable,
            onChange: event => update({login_title: event.target.value})}),
          create("small", {className: "console-help"}, consoleText("version.loginTitleHint"))),
        logoField("login_logo", "version.loginLogo", "version.loginLogoHint", "version.inheritLogo", values.logo || x),
        create("fieldset", {disabled: unavailable, className: "console-artwork-fields"},
          create("legend", null, consoleText("version.loginArtwork")),
          create("p", {className: "console-help"}, consoleText("version.loginArtworkHint")),
          defaults.login_artwork.map((_, index) => create("label", {key: index, className: "console-field"},
            consoleText("version.artworkLine", {number: index + 1}), create("input", {className: "input", maxLength: 24,
              name: "login-artwork-" + index, value: values.login_artwork[index],
              onChange: event => update({login_artwork: values.login_artwork.map((line, i) => i === index ? event.target.value : line)})})))),
        error && create(PanelNote, {error: true}, error),
        create("button", {className: "console-primary", type: "submit",
          disabled: unavailable || readingLogo || !draft || Object.keys(defaults).every(key => JSON.stringify(draft[key]) === JSON.stringify(branding.data?.[key]))},
          consoleText(busy ? "quota.saving" : "users.save")))));
}

function CodexOAuthPlanDetails({file, compact = false}) {
  const plan = file?.id_token?.plan_type;
  return y.createElement(compact ? "span" : "p", {className: compact ? "console-provider-plan" : "console-help", "data-oauth-plan": plan || "unknown"},
    plan || consoleText("providers.planUnknown"), ["team", "business"].includes(plan?.toLowerCase()) ? " · " + consoleText("providers.seatUnknown") : "");
}
