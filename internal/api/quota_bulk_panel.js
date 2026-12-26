function quotaSelectedRows(rows, selected, amounts, divide, fields) {
  const sorted = rows.filter(row => selected.has(row.id)).sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  if (!sorted.length) return [];
  const count = BigInt(sorted.length);
  return sorted.map((client, index) => {
    // PATCH replaces the provider policy. Keep all unedited values, including absent fields.
    const before = client.policy ?? {};
    const policy = {...before};
    for (const [key, amount] of Object.entries(amounts)) {
      policy[key] = quotaDecimal(divide ? amount / count + (BigInt(index) < amount % count ? 1n : 0n) : amount);
    }
    const changed = fields.some(([key]) => policy[key] !== before[key] && quotaNano(policy[key]) !== quotaNano(before[key])) ||
      Object.keys(amounts).some(key => before[key] == null);
    return {id: client.id, client, policy, changed};
  });
}

function quotaWarningText(warning, provider) {
  const field = provider.fields.find(([key]) => key === warning.dimension);
  return consoleText(warning.code, {
    dimension: field?.[2] ?? warning.dimension, allocated: quotaPretty(warning.allocated),
    configured: quotaPretty(warning.configured), limit: quotaPretty(warning.limit), excess: quotaPretty(warning.excess)
  });
}

function quotaSaveFeedback(result) {
  const warnings = result.assessment?.warnings ?? [];
  if (warnings.length) {
    consoleNotify("quota.savedWarnings", {count: warnings.length}, "warning");
  } else if (result.saved_revision && result.saved_revision === result.applied_revision) {
    consoleNotify("quota.saved", {}, "success");
  } else {
    consoleNotify("quota.savedPending", {}, "warning");
  }
}

function quotaSaveError(error) {
  const code = error?.data?.code ?? error?.apiCode ?? error?.response?.data?.code;
  const status = error?.status ?? error?.response?.status;
  if (code === "quota.revision_conflict") return ["quota.conflict", "warning"];
  if (code === "quota.upstream_unverified") return ["quota.upstream_status_is_unverified_refresh_the_status_or_check_the_connection", "warning"];
  if (code === "quota.binding_conflict") return ["quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests", "error"];
  if (code === "quota.invalid_models") return ["quota.the_selected_models_do_not_match_this_connection_reload_the_package_and_select_models_again", "error"];
  const detail = String(error?.data?.error || error?.response?.data?.error || error?.message || "").toLowerCase();
  if (status === 409 && /ledger|migration|binding/.test(detail)) return ["quota.review_the_previous_ledger_and_confirm_migration_to_resume_requests", "error"];
  if (status === 409 && /revision/.test(detail)) return ["quota.conflict", "warning"];
  if (!status || status >= 500) return ["quota.unknownSave", "warning"];
  return ["quota.saveFailed", "error"];
}

function ProviderQuotaWarnings({provider, warnings}) {
  if (!warnings?.length) return null;
  const create = y.createElement;
  return create("div", {className:"console-status console-quota-warnings", "data-tone":"warning"},
    create("div", null, create("strong", null, consoleText("quota.warningTitle")),
      create("ul", null, warnings.map(item => create("li", {key:item.code + ":" + item.dimension}, quotaWarningText(item, provider))))));
}

function QuotaSelectionNotice({selected, excluded}) {
  const create = y.createElement;
  const counts = new Map();
  for (const row of excluded) counts.set(row.reason, (counts.get(row.reason) || 0) + 1);
  const summary = consoleText("quota.bulkRecipients", {total: selected.size + excluded.length, count: selected.size, skipped: excluded.length});
  return create("div", {className: "console-bulk-recipients", "data-skipped": excluded.length > 0},
    create("strong", {role: "status"}, summary),
    excluded.length > 0 && create("details", null,
      create("summary", null, [...counts].map(([reason, count]) => consoleText(reason) + " " + count).join(" · ")),
      create("ul", null, excluded.map(({id, name, reason}) => create("li", {key: id},
        (name && name !== id ? name + " (" + id + ")" : id) + " · " + consoleText(reason))))),
    !selected.size && create("p", {className: "console-help"}, consoleText("quota.bulkNobody")));
}

function quotaDivisionText(amount, size) {
  const count = BigInt(size);
  const share = amount / count;
  const remainder = amount % count;
  const pretty = value => quotaPretty(quotaDecimal(value));
  if (!remainder) return pretty(amount) + " ÷ " + size + " = " + pretty(share);
  return pretty(amount) + " = " + remainder + " × " + pretty(share + 1n) + " + " + (count - remainder) + " × " + pretty(share);
}

function BulkQuotaEditor({provider, clients, selected, excluded = [], state, refresh, clearSelection, disabled, onClose, inSheet = false}) {
  const create = y.createElement;
  const t = consoleText;
  const isArk = isArkProtocol(provider?.kind);
  const [mode, setMode] = y.useState("same");
  const [draft, setDraft] = y.useState(() => isArk && provider?.fields?.length === 1 ? {[provider.fields[0][0]]: ""} : {});
  const [preview, setPreview] = y.useState(null);
  const [invalid, setInvalid] = y.useState([]);
  const [page, setPage] = y.useState(0);
  const [busy, setBusy] = y.useState(false);
  const locked = y.useRef(false);
  const alive = y.useRef(true);
  y.useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const recipients = JSON.stringify([[...selected].sort(), excluded.map(row => [row.id, row.reason])]);
  const stateToken = isArk ? JSON.stringify(state?.allocations || {}) : state?.revision;
  const current = preview?.revision === stateToken && preview?.recipients === recipients;
  function update(next) {
    setDraft(next); setPreview(null); setInvalid([]);
  }
  function inspect(event) {
    event.preventDefault();
    if (busy || disabled || !selected.size) return;
    const amounts = Object.fromEntries(Object.entries(draft).map(([key,value]) => [key, value === "" ? null : quotaNano(value)]));
    const errors = Object.keys(amounts).filter(key => amounts[key] == null);
    setInvalid(errors);
    if (errors.length || !Object.keys(amounts).length) {
      consoleNotify("quota.bulkInvalid", {}, "error");
      return;
    }
    const rows = quotaSelectedRows(clients, selected, amounts, mode === "divide", provider.fields);
    const policies = new Map(rows.map(row => [row.id,row.policy]));
    const totals = provider.fields.map(([dimension]) => {
      const sum = read => clients.reduce((total, client) => total + (quotaNano(read(client)?.[dimension]) ?? 0n), 0n);
      const before = sum(client => client.policy);
      const after = sum(client => policies.get(client.id) ?? client.policy);
      const assessed = state.assessment?.dimensions?.find(item => item.dimension === dimension);
      const local = assessed?.local_limit ?? state.policy?.[dimension];
      const upstream = assessed?.upstream_capacity;
      const excess = limit => {
        const parsed = limit == null ? null : quotaNano(limit);
        return parsed == null || after <= parsed ? null : quotaDecimal(after - parsed);
      };
      return {dimension,before:quotaDecimal(before),after:quotaDecimal(after),local,upstream,
        localExcess:excess(local),upstreamExcess:excess(upstream)};
    });
    if (totals.some(total => quotaNano(total.after) == null)) {
      consoleNotify("quota.bulkOverflow", {}, "error");
      return;
    }
    setPage(0);
    if (quotaHasGLMWindows(provider)) {
      for (const row of rows) row.allocation = quotaAllocationStatus(provider, row.policy);
    }
    setPreview({revision:stateToken,recipients,rows,totals,amounts});
  }
  async function save() {
    if (locked.current || !current || disabled || !preview.rows.some(row => row.changed)) return;
    locked.current = true;
    setBusy(true);
    const changes = preview.rows.filter(row => row.changed).map(({id,policy}) => ({id,policy}));
    try {
      if (isArk) {
        const field = provider.fields[0][0];
        const arkChanges = changes.map(({id, policy}) => {
          const hasExisting = Object.hasOwn(state?.allocations || {}, id);
          return {
            client: id,
            expected_allocation: hasExisting ? state.allocations[id] : null,
            allocation: policy[field] ?? null
          };
        });
        await op.patch("/ark-upstreams/" + encodeURIComponent(provider.id) + "/allocations", {changes: arkChanges});
        if (typeof notifyQuotaChanged === "function") notifyQuotaChanged();
        if (alive.current) {
          consoleNotify("quota.saved", {}, "success");
          clearSelection();
          onClose?.();
        }
        await refresh();
      } else {
        const result = await op.patch("/provider-quota-policies/" + encodeURIComponent(provider.id), {
          expected_revision:preview.revision,
          clients:changes
        });
        if (typeof notifyQuotaChanged === "function") notifyQuotaChanged();
        if (alive.current) {
          quotaSaveFeedback(result);
          clearSelection();
          onClose?.();
        }
        await refresh();
      }
    } catch (error) {
      const observed = await refresh();
      if (alive.current) {
        const [key,tone] = quotaSaveError(error);
        const persisted = !isArk && key === "quota.unknownSave" && observed?.revision !== preview.revision && changes.every(change => {
          const actual = observed?.clients?.find(client => client.id === change.id)?.policy;
          return actual && Object.keys(change.policy).every(field => String(change.policy[field]) === String(actual[field]));
        });
        if (persisted) {
          quotaSaveFeedback(observed);
          clearSelection();
          onClose?.();
        } else {
          consoleNotify(key,{},tone);
        }
        setPreview(null);
      }
    } finally {
      locked.current = false;
      if (alive.current) setBusy(false);
    }
  }
  const table = (label, headings, rows) => create("div", {className:"console-table-wrap"},
    create("table", {className:"console-table console-bulk-preview", "aria-label":label},
      create("thead", null, create("tr", null, headings.map((text,index) => create("th", {key:index, scope:"col"}, text)))),
      create("tbody", null, rows.map(row => create("tr", {key:row.id}, row.cells.map((value,index) =>
        create("td", {key:index, "data-label":headings[index]}, value)))))));
  if (!selected.size) return create(y.Fragment, null,
    create(QuotaSelectionNotice, {selected, excluded}),
    onClose && create("div", {className: "console-editor-actions"},
      create("button", {type: "button", className: "console-button", onClick: onClose}, t("providers.cancel"))));
  const content = create(y.Fragment, null,
    create(QuotaSelectionNotice, {selected, excluded}),
    create("p", {className:"console-help"}, t("quota.bulkHelp")),
    create("form", {onSubmit:inspect, className:"console-editor-form"},
      create("fieldset", {disabled:busy || disabled},
        create("section", {className:"console-editor-section"},
          create("label", {className:"console-field"}, t("quota.bulkMode"),
            create("select", {className:"input", value:mode, onChange:event => {setMode(event.target.value); setPreview(null);}},
              create("option", {value:"same"}, t("quota.bulkSame")),
              create("option", {value:"divide"}, t("quota.bulkDivide")))),
          create("div", {className:"console-form-grid console-bulk-dimensions"}, provider.fields.map(([key,,label]) =>
            create("div", {key},
              create("label", {className:"console-editor-toggle"}, create("input", {type:"checkbox", checked:Object.hasOwn(draft,key), onChange:event => {
                const next = {...draft};
                if (event.target.checked) next[key] = ""; else delete next[key];
                update(next);
              }}), label),
              Object.hasOwn(draft,key) && create("input", {className:"input", inputMode:"decimal", placeholder:"0", value:draft[key],
                "aria-label":label, "aria-invalid":invalid.includes(key), onChange:event => update({...draft,[key]:event.target.value})}),
              invalid.includes(key) && create("span", {className:"console-inline-error"}, t("quota.bulkInvalid")))))),
        create("div", {className:"console-editor-actions"},
          !preview && onClose && create("button", {type:"button", className:"console-button", onClick:onClose, disabled:busy}, t("providers.cancel")),
          create("button", {className:preview ? "console-button" : "console-primary", type:"submit", disabled:!Object.keys(draft).length}, t("quota.bulkPreview"))))),
    preview && create(y.Fragment, null,
      create("p", {role:"status"}, t("quota.bulkPreviewCount", {selected:preview.rows.length, changed:preview.rows.filter(row => row.changed).length})),
      preview.rows.some(row => row.allocation === "incomplete") && quotaGLMWarning(),
      !current && create(PanelNote, {error:true}, t("quota.bulkStale")),
      current && mode === "divide" && provider.fields.filter(([key]) => Object.hasOwn(preview.amounts, key)).map(([key,,label]) =>
        create("p", {key, className:"console-bulk-equation"}, label + " · " + quotaDivisionText(preview.amounts[key], preview.rows.length) + " " + (provider.unit || ""))),
      table(t("quota.bulkTotals"), [t("quota.bulkDimension"),t("quota.before"),t("quota.after"),t("quota.localCeiling"),
        t("quota.upstreamCapacity"),t("quota.localExcess"),t("quota.upstreamExcess")],
        preview.totals.map(row => ({id:row.dimension,cells:[provider.fields.find(([field]) => field === row.dimension)?.[2],
          quotaPretty(row.before),quotaPretty(row.after),quotaPretty(row.local),quotaPretty(row.upstream),
          row.localExcess == null ? "—" : quotaPretty(row.localExcess),
          row.upstreamExcess == null ? "—" : quotaPretty(row.upstreamExcess)]}))),
      table(t("quota.bulkDetails"), [t("quota.bulkUser"),...provider.fields.map(row => row[2])],
        preview.rows.slice(page*20,page*20+20).map(({id,client,policy,allocation}) => ({
          id,cells:[create(y.Fragment,null,client.display_name || id,
            client.display_name && client.display_name !== id && create("small", null, id),
            allocation && quotaAllocationBadge(allocation),
            client.disabled && create("small",null,t("quota.bulkDisabled")),
            client.allowed_providers?.length > 0 && !client.allowed_providers.includes(provider.id) && create("small",null,t("quota.bulkNoPermission"))),
          ...provider.fields.map(([key]) => (client.policy?.[key] == null ? t("quota.unallocated") : quotaPretty(client.policy[key])) + " → " + quotaPretty(policy[key] ?? "0"))]
        }))),
      create(ConsolePagination, {page,total:preview.rows.length,onChange:setPage}),
      create("div", {className: "console-editor-actions console-bulk-actions"},
        onClose && create("button", {type:"button", className:"console-button", onClick:onClose, disabled:busy}, t("providers.cancel")),
        create("button", {type:"button",className:"console-primary",onClick:save,
          disabled:!current || busy || disabled || !preview.rows.some(row => row.changed)}, busy ? t("quota.saving") : t("quota.bulkSave")))));
  return inSheet ? content : create(PanelSection, {title:t("quota.bulkTitle")}, content);
}
