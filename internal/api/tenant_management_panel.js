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

function PanelTenantManager({state, refresh, disabled, onBusy, editing, setEditing, onViewUsers}) {
  useConsoleLocale();
  const create = y.createElement;
  const formID = y.useId();
  const [busy, setBusy] = y.useState(false);
  const [checked, setChecked] = y.useState(() => new Set());
  const [removeError, setRemoveError] = y.useState("");
  const [saveError, setSaveError] = y.useState("");
  const removing = y.useRef(false);
  const rows = state?.tenants || [];
  const canRemove = tenant => tenant.id !== "default" && !tenant.member_count;
  const removable = rows.filter(canRemove);
  const hasRemovable = removable.length > 0;
  const selected = removable.filter(tenant => checked.has(tenant.id));
  const closeRef = y.useRef(null);
  closeRef.current = () => {
    if (busy) return;
    setSaveError("");
    setEditing(null);
  };
  const closeSheet = y.useCallback(() => closeRef.current(), []);
  y.useEffect(() => {
    if (selected.length !== checked.size) setChecked(new Set(selected.map(tenant => tenant.id)));
  }, [state, checked]);
  y.useEffect(() => {
    setSaveError("");
  }, [editing?.id, Boolean(editing)]);
  async function save(event) {
    event.preventDefault();
    if (busy || disabled || !editing) return;
    const data = new FormData(event.currentTarget);
    const body = {name: String(data.get("name") || "").trim(), expected_revision: state?.revision};
    setBusy(true); onBusy(true); setSaveError("");
    try {
      const result = editing.id ? await op.patch("/tenants/" + encodeURIComponent(editing.id), body) :
        await op.post("/tenants", {...body, id: String(data.get("id") || "").trim()});
      setEditing(null); await refresh();
      const applied = result.saved_revision && result.applied_revision === result.saved_revision;
      consoleNotify(applied ? "tenant.applied" : "tenant.saved", {}, applied ? "success" : "warning");
    } catch (error) {
      const detail = error?.response?.data?.error ?? error?.data?.error;
      setSaveError(typeof detail === "string" && detail ? detail : consoleText("tenant.saveFailed"));
      consoleNotify("tenant.saveFailed", {}, "error");
    } finally {setBusy(false); onBusy(false);}
  }
  async function removeTenants() {
    if (busy || disabled || removing.current || !selected.length || !state.revision) return;
    if (!window.confirm(consoleText("tenant.bulkRemoveConfirm", {count: selected.length}))) return;
    removing.current = true;
    setBusy(true); onBusy(true); setEditing(null); setRemoveError("");
    try {
      const result = await patchIdentityBatch("/tenants", selected, state.revision, {remove: true}, (path, body) => op.patch(path, body));
      setChecked(new Set(selected.slice(result.saved).map(tenant => tenant.id)));
      await refresh();
      if (result.stopped) setRemoveError(removalBatchMessage(result));
      else consoleNotify("tenant.bulkRemoved", {count: result.saved}, "success");
    } finally {removing.current = false; setBusy(false); onBusy(false);}
  }
  const sheetTitle = editing?.id
    ? consoleText("tenant.editTitle", {name: editing.name || editing.id})
    : consoleText("tenant.add");
  const sheetDescription = editing?.id
    ? consoleText("tenant.id") + ": " + editing.id
    : consoleText("tenant.detail");
  return create(PanelSection, {title: consoleText("users.tenants")},
    create(PanelNote, null, consoleText("tenant.detail")),
    create("p", {className: "console-help"}, consoleText("tenant.removeHelp")),
    removeError && create(PanelNote, {error: true}, removeError),
    hasRemovable && create("div", {className: "console-toolbar console-list-filters"},
      selectionCount(selected.length, removable.length),
      selectionToggle(removable, checked, setChecked, () => setChecked(new Set()), disabled || busy)),
    selected.length > 0 && create("div", {className: "console-toolbar console-bulk-toolbar"},
      create("button", {type: "button", className: "console-button console-danger", disabled: disabled || busy || !state.revision, onClick: removeTenants},
        consoleText("tenant.bulkRemove", {count: selected.length}))),
    create(yT, {
      open: Boolean(editing),
      onClose: closeSheet,
      closeDisabled: busy,
      className: "console-editor-sheet",
      title: sheetTitle,
      description: sheetDescription,
      footer: editing && create("div", {className: "console-editor-actions"},
        create("button", {type: "button", className: "console-button", disabled: busy, onClick: closeSheet}, consoleText("users.cancel")),
        create("button", {type: "submit", form: formID, className: "console-primary", disabled: disabled || busy},
          consoleText(busy ? "quota.saving" : "tenant.save")))
    }, editing && create("form", {
      id: formID,
      key: editing.id ? "edit:" + editing.id : "create",
      className: "console-editor-form",
      onSubmit: save
    },
      create("fieldset", {disabled: disabled || busy},
        !editing.id && create("label", {className: "console-field"},
          consoleText("tenant.id"),
          create("input", {name: "id", className: "input", required: true, maxLength: 64,
            pattern: "[A-Za-z0-9][A-Za-z0-9_.-]{0,63}", autoFocus: true}),
          create("small", {className: "console-help"}, consoleText("tenant.idHelp"))),
        create("label", {className: "console-field"},
          consoleText("tenant.name"),
          create("input", {name: "name", className: "input", required: true, maxLength: 80,
            defaultValue: editing.name || "", autoFocus: Boolean(editing.id)})),
        saveError && create(PanelNote, {error: true}, saveError)))),
    create("div", {className: "console-table-wrap"}, create("table", {className: "console-table", "aria-label": consoleText("tenant.list")},
      create("thead", null, create("tr", null,
        hasRemovable && create("th", {scope: "col"}, consoleText("users.bulkSelect")),
        [consoleText("tenant.label"), consoleText("tenant.id"), consoleText("tenant.members"), consoleText("users.actions")].map(label => create("th", {key: label, scope: "col"}, label)))),
      create("tbody", null, rows.map(tenant => create("tr", {key: tenant.id},
        hasRemovable && create("td", {"data-label": consoleText("users.bulkSelect")},
          canRemove(tenant)
            ? create("label", {className: "console-user-check", title: consoleText("tenant.selectNamed", {name: tenant.name})},
                create("input", {type: "checkbox", disabled: disabled || busy,
                  checked: checked.has(tenant.id), "aria-label": consoleText("tenant.selectNamed", {name: tenant.name}),
                  onChange: event => toggleSelectedID(setChecked, tenant.id, event.target.checked)}))
            : create("span", {className: "console-tenant-locked", title: consoleText("tenant.removeHelp")},
                consoleText(tenant.id === "default" ? "tenant.reserved" : "tenant.hasMembers"))),
        create("td", {"data-label": consoleText("tenant.label")}, create("strong", null, tenant.name)),
        create("td", {"data-label": consoleText("tenant.id")}, tenant.id),
        create("td", {"data-label": consoleText("tenant.members")}, consoleNumber(tenant.member_count || 0)),
        create("td", {"data-label": consoleText("users.actions")}, create("div", {className: "console-toolbar"},
          onViewUsers && create("button", {type: "button", className: "console-button", disabled: busy, onClick: () => onViewUsers(tenant.id)}, consoleText("tenant.viewUsers")),
          create("button", {type: "button", className: "console-button", disabled: disabled || busy, onClick: () => setEditing(tenant)}, consoleText("tenant.rename"))))))))));
}
