consoleRegisterRows({
  "oauth.advancedPlanSummary": [
    "Advanced: Protected Codex Plan session",
    "高级：Codex Plan（受保护官方会话）",
    "進階：Codex Plan（受保護官方工作階段）",
    "Дополнительно: защищённая сессия Codex Plan"
  ],
  "oauth.planDistinctionHelp": [
    "Only for protected official Codex Plan sessions (manual callback). For standard ChatGPT personal, Team, or Business accounts, use Codex OAuth above.",
    "仅用于受保护的官方 Codex Plan 会话（需手动粘贴回调地址）。常规个人、Team 或 Business ChatGPT 账号请直接使用上方的 Codex OAuth 登录。",
    "僅用於受保護的官方 Codex Plan 工作階段（需手動貼上回呼網址）。一般個人、Team 或 Business ChatGPT 帳號請直接使用上方的 Codex OAuth 登入。",
    "Только для защищённых официальных сессий Codex Plan (ручной callback). Для обычных аккаунтов ChatGPT (личных, Team или Business) используйте Codex OAuth выше."
  ]
});

function oauthProviderFiles(files, pools = []) {
  const seen = new Set();
  return (files || []).filter(file => file && !file.runtime_only &&
    (file.protected || file.provider_id || file.oauth_provider || file.provider_setup_pending || file.provider_setup_required ||
      file.account_type === "oauth" || pools.some(pool => pool.connection_id === (file.id || file.name)))).map(file => {
    const id = file.is_plugin_source && file.source_auth_id ? file.source_auth_id : file.id || file.name;
    const name = file.is_plugin_source && file.source_name ? file.source_name : file.name || id;
    const pool = pools.find(pool => pool.connection_id === id);
    return {...file, id, name, provider_id: file.provider_id || pool?.id || "",
      provider_name: file.provider_name || pool?.name || "", supports_provider_quota: file.supports_provider_quota ?? Boolean(pool),
      protocol: file.protocol || file.provider || file.type || ""};
  }).filter(file => {
    if (!file.id || seen.has(file.id)) return false;
    seen.add(file.id);
    return true;
  });
}

function oauthGearAttributes(file, fallback) {
  const [connection] = oauthProviderFiles([file]);
  const label = connection ? consoleText("oauth.credentialSettings") : fallback;
  return {"data-oauth-credential": connection?.id, "aria-label": label, title: label};
}

function OAuthConnectLink() {
  return y.createElement(Yi, {to: "/oauth", className: "btn btn-secondary console-connect-oauth"}, consoleText("oauth.connect"));
}

function useOAuthOnboardingDirectory() {
  const connected = Om(state => state.connectionStatus) === "connected";
  const auths = usePanelRead("/auth-files", connected, 10000);
  const pools = usePanelRead("/codex-oauth-providers", connected, 10000);
  const compatibility = usePanelRead("/openai-compatibility", connected, 10000);
  const files = oauthProviderFiles(auths.data?.files, pools.data?.providers);
  const refresh = y.useCallback(() => Promise.all([auths.refresh(), pools.refresh(), compatibility.refresh()]),
    [auths.refresh, pools.refresh, compatibility.refresh]);
  y.useEffect(() => {
    function receive() {void refresh();}
    window.addEventListener("console-auth-directory-changed", receive);
    return () => window.removeEventListener("console-auth-directory-changed", receive);
  }, [refresh]);
  return {connected, files, pending: auths.pending, error: auths.error, refresh,
    compatibility: compatibility.data?.["openai-compatibility"] || []};
}

function oauthProviderDraftIssue(draft, directory, authID = "") {
  const name = String(draft?.providerName || "").trim();
  const prefix = String(draft?.providerPrefix || "").trim();
  if (!name || Array.from(name).length > 80 || /[\u0000-\u001f\u007f]/.test(name)) return consoleText("oauth.providerNameRequired");
  if (/[\s/\\\u0000-\u001f\u007f]/.test(prefix)) return consoleText("oauth.invalidPrefix");
  const sameName = other => normalizedProviderID(other) === normalizedProviderID(name);
  const owner = directory.files.find(file => file.id !== authID && file.provider_name && sameName(file.provider_name)) ||
    directory.compatibility.find(entry => entry.name && sameName(entry.name));
  if (owner) return consoleText("oauth.providerNameConflict", {provider: owner.provider_name || owner.name});
  return "";
}

async function startOAuthProviderAuth(provider, signal, draft) {
  const id = Uy(provider), params = {provider_name: String(draft.providerName || "").trim(), prefix: String(draft.providerPrefix || "").trim()};
  if (draft.authID) params.auth_id = draft.authID;
  if (Hy.has(id)) params.is_webui = true;
  return op.get("/" + id + "-auth-url", {params, ...(signal ? {signal} : {})});
}

function OAuthNewProviderFields({provider, draft = {}, change, busy}) {
  if (!draft.providerConfigOpen) return null;
  const create = y.createElement;
  return create("div", {className: "console-oauth-onboarding-fields", "data-oauth-draft": provider.id},
    create("label", {className: "console-field"}, consoleText("oauth.codexProviderName"),
      create("input", {className: "input", name: "oauth-provider-name", value: draft.providerName || "", required: true,
        maxLength: 80, disabled: busy, autoComplete: "off", onChange: event => change(provider.id, {providerName: event.target.value, error: undefined})})),
    create("label", {className: "console-field"}, consoleText("providers.prefix"),
      create("input", {className: "input", name: "oauth-provider-prefix", value: draft.providerPrefix || "", disabled: busy,
        autoComplete: "off", placeholder: "rewardee", onChange: event => change(provider.id, {providerPrefix: event.target.value, error: undefined})})),
    create("small", {className: "console-help"}, consoleText("oauth.nameBeforeAuthorization")));
}

function oauthOnboardingSucceeded(protocol, result, update, finish, directory) {
  const authID = result.auth_id || result.auth_ids?.[0];
  if (!authID || !result.provider_id) {
    update(protocol, {status: "error", error: consoleText("oauth.providerIncomplete"), polling: false});
    void directory.refresh();
    return false;
  }
  finish(protocol);
  update(protocol, {providerName: "", providerPrefix: "", authID: "", providerConfigOpen: false, providerResult: {authID, providerID: result.provider_id, name: result.provider_name}});
  void directory.refresh();
  return true;
}

function oauthOnboardingFailed(protocol, result, update, directory, failureLabel) {
  const authID = result.auth_id || result.auth_ids?.[0];
  const setupRequired = Boolean(authID && result.provider_setup_required);
  const detail = codexOAuthSessionMessage(protocol, result.error) || "";
  const reason = detail.replace(/^(?:credentials saved; provider setup (?:requires attention|required):\s*)+/i, "");
  const message = setupRequired ? [consoleText("oauth.needsProviderSetup"), reason].filter(Boolean).join(" · ") : detail;
  update(protocol, {status: "error", error: message, polling: false, providerResult: setupRequired ? {authID} : undefined});
  if (authID) void directory.refresh();
  return setupRequired ? message : [failureLabel, detail].filter(Boolean).join(" ");
}

function useOAuthReauthorization(update, directory) {
  const target = new URLSearchParams(dr().search).get("reauthorize");
  const file = directory.files.find(file => file.id === target && !file.protected);
  const initialized = y.useRef("");
  y.useEffect(() => {
    if (!file) {initialized.current = ""; return;}
    const protocol = file.oauth_provider;
    if (!protocol || initialized.current === file.id) return;
    initialized.current = file.id;
    update(protocol, {providerName: file.provider_name || "", providerPrefix: file.prefix || "", authID: file.id,
      providerConfigOpen: true, status: "idle", error: undefined, url: undefined, state: undefined});
  }, [file, update]);
}

function oauthPlanPath(file) {
  return "/codex-plan/" + encodeURIComponent(file.registration_id);
}

function oauthError(failure, key = "quota.saveFailed") {
  return failure?.data?.error || failure?.response?.data?.error || failure?.message || consoleText(key);
}

function useOAuthCredentialEditor(directory) {
  const credential = new URLSearchParams(dr().search).get("credential");
  const requested = directory.files.find(file => file.id === credential);
  const [editor, setEditor] = y.useState(null);
  y.useEffect(() => {
    if (!requested) return;
    const trigger = Array.from(document.querySelectorAll("[data-oauth-credential]")).find(node => node.dataset.oauthCredential === requested.id);
    trigger?.scrollIntoView({block: "nearest"});
    trigger?.focus({preventScroll: true});
    setEditor({file: requested, open: true});
  }, [credential, requested?.id]);
  function show(raw, event) {
    const [connection] = oauthProviderFiles([raw]);
    if (!connection) return false;
    event.currentTarget.focus({preventScroll: true});
    setEditor({file: directory.files.find(file => file.id === connection.id) || connection, open: true});
    return true;
  }
  const close = y.useCallback(() => setEditor(current => current && {...current, open: false}), []);
  return {editor, show, close};
}

function OAuthProviderProfileForm({file, open, directory, close}) {
  const create = y.createElement;
  const formID = y.useId();
  const safeProfile = file.protected || Array.isArray(file.excluded_models);
  const initialDraft = () => ({providerName: file.provider_name || "", providerPrefix: file.prefix || "",
    excludedModels: file.excluded_models?.join("\n") || "", prefixChanged: false, exclusionsChanged: false});
  const [draft, setDraft] = y.useState(initialDraft);
  const [phase, setPhase] = y.useState(safeProfile ? "ready" : "loading"), [error, setError] = y.useState("");
  const active = y.useRef(true), locked = y.useRef(false), readSequence = y.useRef(0);
  async function load() {
    const request = ++readSequence.current;
    setPhase("loading"); setError("");
    try {
      const response = await op.get("/auth-files/download?name=" + encodeURIComponent(file.name || file.id));
      const raw = typeof response === "string" ? JSON.parse(response) : response;
      if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw Error(consoleText("providers.connectionFieldsFailed"));
      const fields = {prefix: typeof raw.prefix === "string" ? raw.prefix : "",
        excluded: Array.isArray(raw.excluded_models) ? raw.excluded_models.filter(value => typeof value === "string").join("\n") : ""};
      if (active.current && request === readSequence.current) {
        setDraft(old => ({...old, providerPrefix: old.prefixChanged ? old.providerPrefix : fields.prefix,
          excludedModels: old.exclusionsChanged ? old.excludedModels : fields.excluded}));
        setPhase("ready");
      }
    } catch {
      if (active.current && request === readSequence.current) {setPhase("read-error"); setError(consoleText("providers.connectionFieldsFailed"));}
    }
  }
  y.useEffect(() => {
    if (!open) return;
    active.current = true;
    setDraft(initialDraft());
    setError("");
    setPhase(safeProfile ? "ready" : "loading");
    if (!safeProfile) void load();
    return () => {active.current = false; readSequence.current++;};
  }, [open, file]);
  function change(key, value) {setDraft(old => ({...old, [key]: value})); setError("");}
  async function submit(event) {
    event.preventDefault();
    if (locked.current || phase !== "ready") return;
    const issue = oauthProviderDraftIssue(draft, directory, file.id);
    if (issue) {setError(issue); return;}
    locked.current = true; setPhase("saving"); setError("");
    try {
      if (file.protected) {
        await op.patch(oauthPlanPath(file), {provider_name: draft.providerName.trim(), ...(draft.prefixChanged && {model_prefix: draft.providerPrefix.trim()})});
      } else {
        await op.patch("/auth-files/fields", {name: file.id, provider_name: draft.providerName.trim(),
          ...(draft.prefixChanged && {prefix: draft.providerPrefix.trim()}),
          ...(draft.exclusionsChanged && {excluded_models: draft.excludedModels.split(/\r?\n/).map(value => value.trim()).filter(Boolean)})});
        window.dispatchEvent(new Event("console-auth-files-reload"));
      }
      await directory.refresh();
      if (active.current) {
        setPhase("ready");
        consoleNotify("oauth.providerSaved", {}, "success");
        close();
      }
    } catch (failure) {
      if (active.current) {setError(oauthError(failure)); setPhase("ready");}
    } finally {locked.current = false;}
  }
  const busy = phase === "saving";
  const status = file.disabled ? "users.disabled" : file.unavailable || ["error", "unavailable", "pending"].includes(file.status) ? "oauth.connectionUnavailable" : "users.enabled";
  return create(yT, {open, onClose: close, closeDisabled: busy, className: "console-editor-sheet",
    title: consoleText("oauth.credentialSettings"), description: oauthConnectionType(file),
    footer: create("div", {className: "console-editor-actions"},
      create("button", {className: "console-button", type: "button", disabled: busy, onClick: close}, consoleText("providers.cancel")),
      create("button", {className: "console-primary", type: "submit", form: formID,
        disabled: phase !== "ready" || !directory.connected || !draft.providerName.trim()}, consoleText(busy ? "quota.saving" : "providers.save")))},
    create("form", {id: formID, className: "console-provider-editor console-editor-form", onSubmit: submit, "data-oauth-profile-editor": file.id},
    create("div", {className: "console-oauth-fields"},
      create("label", {className: "console-field"}, consoleText("oauth.codexProviderName"), create("input", {className: "input", name: "provider-name", required: true,
        maxLength: 80, value: draft.providerName, disabled: busy, onChange: event => change("providerName", event.target.value)})),
      create("label", {className: "console-field"}, consoleText("providers.prefix"), create("input", {className: "input", name: "prefix", value: draft.providerPrefix,
        disabled: busy, onChange: event => {change("providerPrefix", event.target.value); change("prefixChanged", true);}}))),
    create("p", {className: "console-help"}, consoleText("providers.prefixHelp")),
    !file.protected && create(hA, {fileName: file.id, value: draft.excludedModels, disabled: phase !== "ready",
      onChange: value => {change("excludedModels", value); change("exclusionsChanged", true);}}),
    !file.protected && create("p", {className: "console-help"}, consoleText("oauth.credentialScope")),
    phase === "loading" && create(PanelNote, null, consoleText("providers.connectionFieldsLoading")),
    error && create(PanelNote, {error: true}, error),
    phase === "read-error" && create("button", {className: "console-button", type: "button", onClick: load}, consoleText("users.refresh")),
    !file.protected && !busy && create("div", {className: "console-quota-navigation"},
      create("span", {className: "console-chip"}, consoleText(status)),
      file.provider_id && file.supports_provider_quota && create(Yi, {to: "/quota?provider=" + encodeURIComponent(file.provider_id)}, consoleText("oauth.codexConfigureQuota")),
      file.oauth_provider && create(Yi, {to: "/oauth?reauthorize=" + encodeURIComponent(file.id)}, consoleText("oauth.reauthorize")))));
}

function OAuthSavedProviderCard({file, directory, onSettings}) {
  const create = y.createElement;
  const configured = Boolean(file.provider_id && file.provider_name && !file.provider_setup_pending && !file.provider_setup_required);
  const [details, setDetails] = y.useState(false);
  const [busy, setBusy] = y.useState(false), [error, setError] = y.useState("");
  const locked = y.useRef(false);
  const planState = ["ready", "revoked", "permission_required", "deployment_pending", "expired",
    "registration_incomplete", "reauthorization_required"].includes(file.status) ? file.status : "unknown";
  const status = file.disabled ? "users.disabled" : file.protected ? "codex.state." + planState
    : file.unavailable || ["error", "unavailable", "pending"].includes(file.status) ? "oauth.connectionUnavailable" : "users.enabled";
  const title = file.provider_name || consoleText("oauth.pendingName");
  const link = "/oauth?reauthorize=" + encodeURIComponent(file.id);
  async function changeStatus(remove) {
    if (locked.current || !directory.connected) return;
    if (remove && !window.confirm(consoleText("oauth.removeConfirm", {provider: title}))) return;
    locked.current = true;
    setBusy(true); setError("");
    try {
      if (file.protected) {
        if (remove) await op.delete(oauthPlanPath(file));
        else await op.patch(oauthPlanPath(file), {disabled: !file.disabled});
      } else {
        if (remove) {
          const result = await Vy.deleteFile(file.name);
          if (!result.deleted) throw Error(result.failed?.[0]?.error || consoleText("oauth.removeFailed"));
        } else await Vy.setStatus(file.name, !file.disabled);
        window.dispatchEvent(new Event("console-auth-files-reload"));
        aj();
      }
      await directory.refresh();
      consoleNotify(remove ? "oauth.removed" : "oauth.providerSaved", {}, "success");
    } catch (failure) {
      setError(oauthError(failure, remove ? "oauth.removeFailed" : "quota.saveFailed"));
    } finally {locked.current = false; setBusy(false);}
  }
  return create("article", {className: "console-oauth-provider", "data-oauth-saved-provider": file.id, "aria-busy": busy},
    create("div", {className: "console-provider-summary"},
      create("div", {className: "console-provider-identity"}, create("strong", null, title),
        create("span", {className: "console-provider-account"}, oauthConnectionType(file),
          file.email || file.label ? " · " + (file.email || file.label) : "")),
      create("div", {className: "console-oauth-row-status"},
        create("span", {className: "console-chip", "data-oauth-state": file.disabled ? "disabled" : file.status || "enabled"}, consoleText(status)),
        !configured && create("span", {className: "console-help"}, consoleText("oauth.needsProviderSetup"))),
      create("div", {className: "console-provider-actions"},
        create("button", {className: "console-button console-auth-gear", type: "button", disabled: busy || !directory.connected,
          "aria-label": consoleText("oauth.credentialSettings"), title: consoleText("oauth.credentialSettings"),
          "data-oauth-credential": file.id, onClick: event => onSettings(file, event)}, create(ys, {size: 17})),
        create("button", {className: "console-button", type: "button", disabled: busy || !directory.connected, onClick: () => changeStatus(false)}, consoleText(file.disabled ? "users.enable" : "users.disable")),
        create("button", {className: "console-button console-oauth-remove", type: "button", disabled: busy || !directory.connected, onClick: () => changeStatus(true)}, consoleText("oauth.remove")))),
    error && create(PanelNote, {error: true}, error),
    create("details", {className: "console-provider-models", onToggle: event => setDetails(event.currentTarget.open)},
      create("summary", null, consoleText("oauth.details")),
      create("div", {className: "console-oauth-detail"},
        !file.protected && create("code", {className: "console-provider-credential"}, file.name),
        (file.plan_type || file.id_token?.plan_type) && create("span", null, file.plan_type || file.id_token.plan_type),
        file.prefix && create("code", {className: "console-provider-prefix"}, consoleText("providers.prefixLabel") + " · " + file.prefix),
        create("div", {className: "console-provider-actions"},
          file.provider_id && file.supports_provider_quota && create(Yi, {to: "/quota?provider=" + encodeURIComponent(file.provider_id)}, consoleText("oauth.codexConfigureQuota")),
          (file.protected || file.oauth_provider) && create(Yi, {to: link}, consoleText("oauth.reauthorize")))),
      details && create(OAuthConnectionModels, {key: JSON.stringify([file.id, file.prefix, file.disabled, file.status]),
        file, enabled: directory.connected}),
      details && file.protected && planState === "deployment_pending" && create(PlanDeploymentConfirmation, {file, refresh: directory.refresh})));
}

function oauthConnectionType(file) {
  if (file.protected) return "Codex Plan";
  const names = {"codex": "Codex", "claude": "Claude", "anthropic": "Claude",
    "gemini-cli": "Gemini CLI", "gemini": "Gemini", "meta": "Muse (Meta)", "antigravity": "Antigravity",
    "xai": "xAI", "devin": "Devin", "kimi": "Kimi", "kimi-ai": "Kimi AI"};
  return (names[file.protocol] || file.protocol) + " OAuth";
}

function OAuthConnectionModels({file, enabled}) {
  const create = y.createElement;
  const models = usePanelRead("/auth-files/models?name=" + encodeURIComponent(file.id), enabled);
  const list = models.data?.models || [];
  return create("div", {className: "console-oauth-model-list"},
    create("h3", null, consoleText("providers.modelDetails")),
    models.error ? create(PanelNote, {error: true}, oauthError(null, "quota.readFailed")) :
      models.pending && !models.data ? create("span", {className: "console-help"}, consoleText("providers.loadingShort")) :
      list.length ? create("ul", null, list.map(model => create("li", {key: model.id}, create("code", null, model.id)))) :
        create("span", {className: "console-help"}, consoleText("providers.noRegisteredModels")));
}

function OAuthProtectedConnections({directory, onSettings}) {
  const create = y.createElement;
  const files = directory.files.filter(file => file.protected);
  if (!files.length) return null;
  return create("div", {className: "console-page console-oauth-providers"}, create(PanelSection, {title: consoleText("oauth.protectedConnections")},
    create("div", {className: "console-oauth-provider-list"}, files.map(file => create(OAuthSavedProviderCard, {key: file.id, file, directory, onSettings})))));
}

function PanelOAuthPage() {
  useConsoleLocale();
  const directory = useOAuthOnboardingDirectory();
  const query = new URLSearchParams(dr().search);
  const credential = query.get("credential");
  const planID = query.get("reauthorize");
  if (credential) return y.createElement(ti, {to: "/auth-files?credential=" + encodeURIComponent(credential), replace: true});
  const plan = planID && directory.files.find(file => file.protected && file.id === planID);
  return y.createElement("div", {className: "console-oauth-onboarding"},
    y.createElement(RM, {directory, plan}));
}

function PlanOAuthLogin({directory, file}) {
  const create = y.createElement;
  const [expanded, setExpanded] = y.useState(Boolean(file));
  const [open, setOpen] = y.useState(Boolean(file));
  const [name, setName] = y.useState(file?.provider_name || "");
  const [prefix, setPrefix] = y.useState(file?.prefix || "");
  const [flow, setFlow] = y.useState(null), [connection, setConnection] = y.useState(null);
  const [callback, setCallback] = y.useState(""), [busy, setBusy] = y.useState(false), [error, setError] = y.useState("");
  const locked = y.useRef(false), section = y.useRef(null);
  y.useEffect(() => {
    if (file) {
      setExpanded(true);
      setOpen(true);
      section.current?.scrollIntoView({block: "nearest"});
    }
  }, [file?.id]);
  async function submit(event) {
    event.preventDefault();
    if (locked.current || !directory.connected || (flow && !callback.trim())) return;
    if (!flow) {
      const issue = oauthProviderDraftIssue({providerName: name, providerPrefix: prefix}, directory, file?.id);
      if (issue) {setError(issue); return;}
    }
    locked.current = true;
    setBusy(true); setError("");
    try {
      if (flow) {
        const response = await op.post("/codex-plan/auth/callback", {state: flow.state, redirect_url: callback.trim()});
        setConnection(response.connection); setFlow(null); setCallback("");
        await directory.refresh();
      } else {
        const response = await op.post("/codex-plan/auth/start", {manual_callback: true, provider_name: name.trim(), model_prefix: prefix.trim(),
          ...(file && {registration_id: file.registration_id})});
        setFlow(response);
      }
    } catch (failure) {
      setError(oauthError(failure));
    } finally {locked.current = false; setBusy(false);}
  }
  return create("details", {ref: section, className: "console-oauth-advanced-plan", "data-oauth-plan-login": true,
    open: expanded, onToggle: event => setExpanded(event.currentTarget.open)},
    create("summary", null, consoleText("oauth.advancedPlanSummary")),
    create("div", {className: "console-oauth-advanced-plan-body"},
      create(Vj, {title: "Codex Plan",
        extra: !open && create(U, {variant: "secondary", onClick: () => setOpen(true), disabled: !directory.connected}, consoleText("oauth.connectPlan"))},
        create("p", {className: "console-help console-oauth-plan-note"}, consoleText("oauth.planDistinctionHelp")),
        connection ? create(Yi, {to: "/auth-files?credential=" + encodeURIComponent("plan:" + connection.registration_id)}, consoleText("oauth.savedProviders")) :
          open && create("form", {className: "console-form", onSubmit: submit},
            flow ? [
              create("a", {key: "link", href: flow.authorization_url, target: "_blank", rel: "noreferrer"}, consoleText("oauth.openAuthorization")),
              create("label", {key: "redirect", className: "console-field"}, consoleText("oauth.planRedirect"),
                create("input", {className: "input", type: "url", required: true, autoComplete: "off", value: callback, disabled: busy, onChange: event => setCallback(event.target.value)}))
            ] : create("div", {className: "console-oauth-fields"},
              create("label", {className: "console-field"}, consoleText("oauth.codexProviderName"),
                create("input", {className: "input", required: true, maxLength: 80, value: name, disabled: busy, onChange: event => setName(event.target.value)})),
              create("label", {className: "console-field"}, consoleText("providers.prefix"),
                create("input", {className: "input", value: prefix, disabled: busy, onChange: event => setPrefix(event.target.value)}))),
            error && create(PanelNote, {error: true}, error),
            create("div", {className: "console-provider-actions"},
              create("button", {className: "console-primary", type: "submit", disabled: busy || !directory.connected}, consoleText(flow ? "oauth.verifyPlan" : "oauth.connectPlan")),
              flow && create("button", {className: "console-button", type: "button", disabled: busy, onClick: () => {setFlow(null); setCallback(""); setError("");}}, consoleText("providers.cancel")))))));
}

function PlanDeploymentConfirmation({file, refresh}) {
  const create = y.createElement;
  const [evidence, setEvidence] = y.useState(""), [busy, setBusy] = y.useState(false), [error, setError] = y.useState("");
  async function submit(event) {
    event.preventDefault();
    if (busy || !evidence.trim()) return;
    setBusy(true); setError("");
    try {
      await op.post(oauthPlanPath(file) + "/deployment-confirmation", {confirmed: true, evidence: evidence.trim()});
      await refresh();
    } catch (failure) {
      setError(oauthError(failure));
    } finally {setBusy(false);}
  }
  return create("form", {className: "console-oauth-detail console-form", onSubmit: submit},
    create("label", {className: "console-field"}, consoleText("oauth.deploymentEvidence"),
      create("input", {className: "input", required: true, value: evidence, disabled: busy, onChange: event => setEvidence(event.target.value)})),
    create("button", {className: "console-button", type: "submit", disabled: busy || !evidence.trim()}, consoleText("oauth.confirmDeployment")),
    error && create(PanelNote, {error: true}, error));
}

function OAuthGlobalRules({directory}) {
  const [open, setOpen] = y.useState(false);
  return y.createElement("details", {className: "console-oauth-global-rules", open,
    onToggle: event => setOpen(event.currentTarget.open)},
    y.createElement("summary", null, consoleText("oauth.globalRules")),
    open && y.createElement(OAuthGlobalRuleEditors, {directory}));
}

function OAuthGlobalRuleEditors({directory}) {
  const [viewMode, setViewMode] = y.useState("list");
  const navigate = mr();
  const rules = lj({viewMode, files: directory.files});
  y.useEffect(() => {if (directory.connected) {void rules.loadExcluded(); void rules.loadModelAlias();}},
    [directory.connected, rules.loadExcluded, rules.loadModelAlias]);
  function edit(path, provider) {
    const query = new URLSearchParams();
    if (provider) query.set("provider", provider);
    navigate(path + (query.size ? "?" + query.toString() : ""), {state: {fromAuthFiles: true}});
  }
  return y.createElement("div", {className: "console-oauth-global-editors"},
    y.createElement(PanelNote, null, consoleText("oauth.globalRulesHelp")),
    y.createElement(jA, {disableControls: !directory.connected, excludedError: rules.excludedError, excluded: rules.excluded,
      onRetry: rules.loadExcluded, onAdd: () => edit("/auth-files/oauth-excluded"),
      onEdit: provider => edit("/auth-files/oauth-excluded", provider), onDelete: rules.deleteExcluded}),
    y.createElement(KA, {disableControls: !directory.connected, viewMode, onViewModeChange: setViewMode,
      onRetry: rules.loadModelAlias, onAdd: () => edit("/auth-files/oauth-model-alias"),
      onEditProvider: provider => edit("/auth-files/oauth-model-alias", provider), onDeleteProvider: rules.deleteModelAlias,
      modelAliasError: rules.modelAliasError, modelAlias: rules.modelAlias, allProviderModels: rules.allProviderModels,
      onUpdate: rules.handleMappingUpdate, onDeleteLink: rules.handleDeleteLink, onToggleFork: rules.handleToggleFork,
      onRenameAlias: rules.handleRenameAlias, onDeleteAlias: rules.handleDeleteAlias}));
}
