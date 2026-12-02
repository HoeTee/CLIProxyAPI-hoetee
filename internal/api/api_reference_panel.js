function apiReferenceCurl(entry, origin, auth) {
  const path = entry.path.replace(/[:*]([a-z_]+)/gi, (_, name) => entry.params?.[name] || name.toUpperCase());
  const url = origin + path + (entry.query ? "?" + entry.query : "");
  const quote = value => "'" + value.replace(/'/g, "'\"'\"'") + "'";
  const lines = ["curl -sS -X " + entry.method + " " + quote(url)];
  if (auth !== "none") {
    const key = {management: "YOUR_MANAGEMENT_KEY", "usage-board": "YOUR_USAGE_BOARD_KEY", client: "YOUR_API_KEY"}[auth];
    lines.push("-H " + quote("Authorization: Bearer " + key));
  }
  if (entry.body !== undefined) {
    lines.push("-H 'Content-Type: application/json'");
    lines.push("--data-raw " + quote(JSON.stringify(entry.body).replaceAll("@ORIGIN@", origin)));
  } else if (entry.externalSchema && ["POST", "PUT", "PATCH"].includes(entry.method)) {
    lines.push("-H 'Content-Type: application/json'", "--data-binary @request.json");
  }
  return lines.join(" \\\n  ");
}

function APIReferenceFields({rows, label, ui}) {
  const h = y.createElement;
  if (!rows.length) return h("p", null, ui.noFields);
  return h("div", {className: "api-reference-table-wrap"},
    h("table", {"aria-label": label, className: "api-reference-table"},
      h("thead", null, h("tr", null,
        h("th", {scope: "col"}, ui.field), h("th", {scope: "col"}, ui.type), h("th", {scope: "col"}, ui.description))),
      h("tbody", null, rows.map(([name, type, description, location, required]) => h("tr", {key: name},
        h("th", {scope: "row"}, h("code", null, name),
          location && h("small", null, ui.locations[location] + " · " + (required ? ui.required : ui.optional))),
        h("td", null, h("code", null, type)),
        h("td", null, description))))));
}

function APIReferenceOperation({entry, origin, ui, defaultAuth}) {
  const h = y.createElement;
  const auth = entry.auth || defaultAuth;
  const curl = apiReferenceCurl(entry, origin, auth);
  const fields = (rows, label) => entry.externalSchema
    ? h("p", null, ui.missing)
    : h(APIReferenceFields, {rows, label, ui});
  return h("details", {className: "api-reference-operation"},
    h("summary", null,
      h("span", {className: "api-reference-method"}, entry.method),
      h("span", {className: "api-reference-route"},
        h("code", null, entry.path),
        entry.title && h("span", null, entry.title))),
    h("div", {className: "api-reference-details"},
      h("section", null, h("h3", null, ui.example), h("pre", null, h("code", null, curl))),
      h("section", null, h("h3", null, ui.input),
        h("p", null, ui.auth[auth]),
        fields(entry.input, ui.input)),
      h("section", null, h("h3", null, ui.output),
        entry.status && h("p", null, h("code", null, "HTTP " + entry.status)),
        fields(entry.output, ui.output),
        entry.response && h("pre", null, h("code", null, JSON.stringify(entry.response, null, 2))),
        entry.errors && h("p", null, entry.errors)),
      entry.source && h("a", {href: entry.source, target: "_blank", rel: "noreferrer"}, ui.source)));
}

function PanelAPIReference() {
  const h = y.createElement;
  useConsoleLocale();
  const zh = consoleLocale().startsWith("zh");
  const configuredBase = Om(state => state.apiBase);
  const origin = (configuredBase || window.location.origin).replace(/\/v0\/management\/?$/, "").replace(/\/$/, "");
  const [search, setSearch] = y.useState("");
  const ui = {
    title: zh ? "API 文档" : "API reference",
    search: zh ? "搜索路径、方法或接口名称" : "Search by path, method, or name",
    example: zh ? "调用示例" : "Request example",
    input: zh ? "入参" : "Request fields",
    output: zh ? "出参" : "Response fields",
    field: zh ? "字段" : "Field",
    type: zh ? "类型" : "Type",
    description: zh ? "说明" : "Description",
    required: zh ? "必填" : "Required",
    optional: zh ? "可选" : "Optional",
    locations: zh ? {query: "查询", path: "路径", body: "请求体", header: "请求头", either: "查询或请求体"}
      : {query: "Query", path: "Path", body: "Body", header: "Header", either: "Query or body"},
    noFields: zh ? "无业务参数。" : "No operation parameters.",
    source: zh ? "查看协议文档或插件源码" : "Protocol documentation or plugin source",
    auth: {
      none: zh ? "无需 API Key。" : "No API key required.",
      client: "Authorization: Bearer YOUR_API_KEY",
      management: zh ? "使用 Authorization: Bearer YOUR_MANAGEMENT_KEY 或 X-Management-Key。" : "Use Authorization: Bearer YOUR_MANAGEMENT_KEY or X-Management-Key.",
      "usage-board": zh ? "适用于已配置独立只读密钥的部署。使用 Authorization: Bearer YOUR_USAGE_BOARD_KEY。" : "For deployments with a dedicated read-only key. Use Authorization: Bearer YOUR_USAGE_BOARD_KEY."
    },
    extended: zh ? "更多已注册路由" : "More registered routes",
    missing: zh ? "完整字段与错误结构见下方协议文档。JSON 写操作先按该文档准备 request.json。" : "See the protocol reference below for fields and errors. Prepare request.json for JSON write operations.",
    empty: zh ? "没有匹配的接口。" : "No matching endpoints."
  };
  const groups = [
    [zh ? "模型与用户用量" : "Models and user usage", "client", apiReferenceGateway],
    [zh ? "管理 API" : "Management API", "management", apiReferenceManagement],
    [zh ? "usage_board 只读 API" : "Usage board read-only API", "usage-board", apiReferenceUsageBoard],
    [zh ? "插件 API" : "Plugin APIs", "management", apiReferencePlugins]
  ];
  const documented = new Set(groups.flatMap(([, , entries]) => entries.map(entry => entry.method + " " + entry.path)));
  const additional = apiReferenceRoutes.filter(([method, path]) =>
    !documented.has(method + " " + path) && /^\/(?:v0\/management|v1|v1beta|openai\/v1|backend-api\/codex)\//.test(path))
    .sort((a, b) => a[1].localeCompare(b[1]) || a[0].localeCompare(b[0]))
    .map(([method, path]) => {
      const management = path.startsWith(apiManagementPrefix + "/");
      const source = management ? apiReferenceOfficial : "https://help.router-for.me/introduction/what-is-cliproxyapi";
      const auth = path.endsWith("/oauth-callback") ? "none" : management ? "management" : "client";
      return {method, path, source, auth, externalSchema: true};
    });
  groups.push([ui.extended, "client", additional]);
  const term = search.trim().toLowerCase();
  const sections = groups.map(([title, auth, entries]) => {
    const matches = entries.filter(entry => [entry.method, entry.path, entry.title, title].join(" ").toLowerCase().includes(term));
    if (!matches.length) return null;
    return h("section", {key: title, className: "api-reference-section"},
      h("h2", null, title),
      matches.map(entry => h(APIReferenceOperation, {key: entry.method + " " + entry.path, entry, origin, ui, defaultAuth: auth})));
  });
  return h("div", {className: E9.page + " console-page api-reference"},
    h("header", {className: "console-page-header"},
      h("h1", null, ui.title)),
    h("input", {type: "search", value: search, placeholder: ui.search, "aria-label": ui.search,
      onChange: event => setSearch(event.target.value)}),
    sections.some(Boolean) ? sections : h("p", {role: "status"}, ui.empty));
}
