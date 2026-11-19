function panelQuotaPlugin(pluginID) {
  return {"glm-key-quota": "glm-coding-plan", "codex-key-quota": "codex", "deepseek-key-quota": "deepseek"}[pluginID];
}
function panelQuotaFieldReadOnly(plugin, field) {
  if (!panelQuotaPlugin(plugin.id)) return false;
  const common = ["account-id", "pool-id", "ledger-path", "reservation", "account-protection"];
  const fields = plugin.id === "glm-key-quota" ? ["five-hour-points", "weekly-points", "allowed-models", "weekly-anchor"] :
    plugin.id === "codex-key-quota" ? ["weekly-credits", "weekly-anchor"] :
      ["calendar-version", "calendar-source", "calendar-valid-from", "calendar-valid-until", "holidays"];
  return common.concat(fields).includes(field.name);
}
function panelPluginConfigPatch(pluginID, patch) {
  return Object.fromEntries(Object.entries(patch).filter(([name]) => !panelQuotaFieldReadOnly({id: pluginID}, {name})));
}
function PanelReadOnlyQuotaField({plugin, field, value}) {
  useConsoleLocale();
  const create = y.createElement;
  return create("div", {style: {padding: "10px 0"}}, create("strong", null, field.name),
    create("pre", {style: {whiteSpace: "pre-wrap", overflowWrap: "anywhere", fontSize: 12}}, value == null ? consoleText("extensions.unconfigured") : String(value)),
    create(Yi, {to: "/quota?provider=" + panelQuotaPlugin(plugin.id)}, consoleText("extensions.editQuota")));
}
function PanelExtensionsPage() {
  useConsoleLocale();
  const create = y.createElement;
  const directory = new URLSearchParams(dr().search).get("view") === "directory";
  return create("div", {"data-extension-management": true},
    create("h1", null, consoleText("nav.extensions")),
    create(PanelNote, null, consoleText("extensions.description")),
    create("nav", {style: {...quotaControls, marginBottom: 16}, "aria-label": consoleText("extensions.views")},
      create(Yi, {to: "/plugins"}, consoleText("extensions.installed")), create(Yi, {to: "/plugins?view=directory"}, consoleText("extensions.directory"))),
    create(directory ? AP : tP, {}));
}
