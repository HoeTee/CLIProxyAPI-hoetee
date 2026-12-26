consoleRegisterRows({
  "users.import": ["Bulk import from Excel", "Excel 批量导入", "Excel 批次匯入", "Массовый импорт из Excel"],
  "users.importTemplate": ["Download template", "下载模板", "下載範本", "Скачать шаблон"],
  "users.importHelp": ["Upload .xlsx or UTF-8 .csv. Use the first sheet and include an id column. Optional columns are display_name, tenant_id, and note.", "上传 .xlsx 或 UTF-8 .csv。读取第一个工作表，必须有 id（用户 ID）列。可填写 display_name（用户名）、tenant_id（租户 ID）和 note（备注）。", "上傳 .xlsx 或 UTF-8 .csv。讀取第一個工作表，必須有 id 欄。可填寫 display_name、tenant_id 和 note。", "Загрузите .xlsx или UTF-8 .csv. Первый лист должен содержать id. Необязательные столбцы: display_name, tenant_id, note."],
  "users.importFile": ["User spreadsheet", "用户表格", "使用者試算表", "Таблица пользователей"],
  "users.importBadFile": ["Cannot read this workbook. Save it as .xlsx or UTF-8 .csv and check the first sheet against the template.", "无法读取表格。请保存为 .xlsx 或 UTF-8 .csv，并对照模板检查第一个工作表。", "無法讀取試算表。請儲存為 .xlsx 或 UTF-8 .csv，並依照範本檢查第一個工作表。", "Не удалось прочитать файл. Сохраните его в .xlsx или UTF-8 .csv и проверьте первый лист по шаблону."],
  "users.importRow": ["Row {{row}} · {{id}}", "第 {{row}} 行 · {{id}}", "第 {{row}} 行 · {{id}}", "Строка {{row}} · {{id}}"],
  "users.importRowInvalid": ["Check the ID, tenant ID, and field lengths.", "请检查用户 ID、租户 ID 和字段长度。", "請檢查使用者 ID、租戶 ID 和欄位長度。", "Проверьте ID пользователя, ID арендатора и длину полей."],
  "users.importDuplicate": ["This user ID already exists or appears twice in the file.", "用户 ID 已存在或在表格中重复。", "使用者 ID 已存在或在試算表中重複。", "Этот ID уже существует или повторяется в файле."],
  "users.importStart": ["Create {{count}} users", "创建 {{count}} 位用户", "建立 {{count}} 位使用者", "Создать пользователей: {{count}}"],
  "users.importComplete": ["Created {{count}} users.", "已创建 {{count}} 位用户。", "已建立 {{count}} 位使用者。", "Создано пользователей: {{count}}."],
  "users.importStopped": ["Created {{count}} users. Import stopped at row {{row}} ({{id}}). Check the user list before retrying.", "已创建 {{count}} 位用户，导入在第 {{row}} 行（{{id}}）停止。重试前请核对用户列表。", "已建立 {{count}} 位使用者，匯入在第 {{row}} 列（{{id}}）停止。重試前請核對使用者清單。", "Создано: {{count}}. Импорт остановился на строке {{row}} ({{id}}). Проверьте список перед повтором."],
  "users.importKeys": ["Generated API keys. Copy now, because they are only shown once.", "本次生成的 API Key 只显示一次，请先复制保存。", "本次產生的 API Key 只顯示一次，請先複製儲存。", "Скопируйте созданные API-ключи. Они показываются один раз."],
  "users.importDefaultTenant": ["Default tenant for blank cells", "租户列留空时使用", "租戶欄留空時使用", "Арендатор для пустых ячеек"]
});

function clientCSVRows(raw) {
  const rows = [];
  let row = [], field = "", quoted = false;
  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (ch === '"') {
      if (quoted && raw[i + 1] === '"') { field += ch; i++; }
      else {
        if (!quoted && field || quoted && i + 1 < raw.length && ![",", "\n", "\r"].includes(raw[i + 1])) {
          throw new Error("invalid CSV quoting");
        }
        quoted = !quoted;
      }
    } else if (!quoted && ch === ",") {
      row.push(field); field = "";
    } else if (!quoted && (ch === "\r" || ch === "\n")) {
      if (ch === "\r" && raw[i + 1] === "\n") i++;
      rows.push([...row, field]); row = []; field = "";
    } else field += ch;
  }
  if (quoted) throw new Error("unclosed CSV field");
  if (row.length || field) rows.push([...row, field]);
  return rows;
}

async function clientWorkbookRows(buffer) {
  const zip = new DataView(buffer);
  const decode = new TextDecoder("utf-8", {fatal: true});
  let end = zip.byteLength - 22;
  while (end >= Math.max(0, zip.byteLength - 65557) &&
    (zip.getUint32(end, true) !== 0x06054b50 || end + 22 + zip.getUint16(end + 20, true) !== zip.byteLength)) end--;
  if (end < Math.max(0, zip.byteLength - 65557)) throw new Error("workbook ZIP directory missing");
  const entries = new Map();
  let offset = zip.getUint32(end + 16, true);
  for (let i = 0; i < zip.getUint16(end + 10, true); i++) {
    if (offset + 46 > end || zip.getUint32(offset, true) !== 0x02014b50) throw new Error("invalid workbook directory");
    const length = zip.getUint16(offset + 28, true);
    const name = decode.decode(new Uint8Array(buffer, offset + 46, length));
    entries.set(name, {method: zip.getUint16(offset + 10, true), size: zip.getUint32(offset + 20, true),
      expanded: zip.getUint32(offset + 24, true), local: zip.getUint32(offset + 42, true)});
    offset += 46 + length + zip.getUint16(offset + 30, true) + zip.getUint16(offset + 32, true);
  }
  async function xml(path) {
    const part = entries.get(path);
    const limit = 16 * 1024 * 1024;
    if (!part || part.expanded > limit || zip.getUint32(part.local, true) !== 0x04034b50) throw new Error("invalid workbook part");
    const start = part.local + 30 + zip.getUint16(part.local + 26, true) + zip.getUint16(part.local + 28, true);
    if (start + part.size > end) throw new Error("invalid workbook part offset");
    const data = new Uint8Array(buffer, start, part.size);
    let raw;
    if (part.method === 0) raw = decode.decode(data);
    else if (part.method === 8) {
      const reader = new Blob([data]).stream().pipeThrough(new DecompressionStream("deflate-raw")).getReader();
      let total = 0;
      raw = "";
      for (;;) {
        const {done, value} = await reader.read();
        if (done) break;
        total += value.byteLength;
        if (total > limit) { await reader.cancel(); throw new Error("workbook part too large"); }
        raw += decode.decode(value, {stream: true});
      }
      raw += decode.decode();
    } else throw new Error("unsupported compression");
    if (/<!DOCTYPE/i.test(raw)) throw new Error("workbook XML cannot declare a document type");
    const parsed = new DOMParser().parseFromString(raw, "application/xml");
    if (parsed.querySelector("parsererror")) throw new Error("invalid workbook XML");
    return parsed;
  }
  const elements = (node, name) => Array.from(node.getElementsByTagNameNS("*", name));
  const strings = node => elements(node, "t").map(text => text.textContent).join("");
  const [workbook, rels] = await Promise.all([xml("xl/workbook.xml"), xml("xl/_rels/workbook.xml.rels")]);
  const first = elements(workbook, "sheet")[0];
  const relationship = Array.from(first?.attributes || []).find(attr => attr.localName === "id")?.value;
  const target = elements(rels, "Relationship").find(rel => rel.getAttribute("Id") === relationship)?.getAttribute("Target");
  if (!target || !/^\/?(?:xl\/)?worksheets\/[^/]+\.xml$/i.test(target)) throw new Error("worksheet relationship missing");
  const worksheet = await xml(target.replace(/^\//, "").replace(/^(?!xl\/)/, "xl/"));
  const shared = entries.has("xl/sharedStrings.xml") ? elements(await xml("xl/sharedStrings.xml"), "si").map(strings) : [];
  return elements(worksheet, "row").map(row => {
    const values = [];
    for (const cell of elements(row, "c")) {
      const address = /^([A-Z]{1,3})\d+$/.exec(cell.getAttribute("r"));
      if (!address) throw new Error("invalid cell address");
      const column = Array.from(address[1]).reduce((index, char) => index * 26 + char.charCodeAt(0) - 64, 0) - 1;
      const type = cell.getAttribute("t");
      const value = elements(cell, "v")[0]?.textContent ?? "";
      values[column] = type === "s" ? shared[Number(value)] ?? "" : type === "inlineStr" ? strings(cell) : value;
    }
    values.line = Number(row.getAttribute("r"));
    return values;
  });
}

function clientImportRows(rows, tenant, clients, tenants) {
  const fields = new Map([["id", "id"], ["用户 id", "id"], ["用户id", "id"], ["用户编号", "id"],
    ["display_name", "display_name"], ["用户名", "display_name"], ["姓名", "display_name"],
    ["tenant_id", "tenant_id"], ["租户 id", "tenant_id"], ["租户id", "tenant_id"], ["note", "note"], ["备注", "note"]]);
  const header = rows.shift() ?? [];
  const columns = header.map(cell => fields.get(cell.trim().toLowerCase()));
  if (!columns.includes("id") || new Set(columns.filter(Boolean)).size !== columns.filter(Boolean).length) throw new Error("invalid workbook headers");
  const existing = new Set(clients.map(client => client.id));
  const tenantIDs = new Set(["default", ...tenants.map(row => row.id)]);
  const result = [];
  for (const [index, values] of rows.entries()) {
    const controlField = columns.find((key, column) => key && /[\u0000-\u001f\u007f-\u009f]/.test(values[column] ?? ""));
    if (!controlField && !values.some(value => value?.trim())) continue;
    const payload = {id: "", display_name: "", tenant_id: tenant, note: ""};
    columns.forEach((key, column) => { if (key && values[column]?.trim()) payload[key] = values[column].trim(); });
    let error = "";
    if (controlField) error = "users.importControl";
    else if (!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/.test(payload.id) || !tenantIDs.has(payload.tenant_id) ||
      [...payload.display_name].length > 80 || [...payload.note].length > 500) error = "users.importRowInvalid";
    else if (existing.has(payload.id)) error = "users.importDuplicate";
    existing.add(payload.id);
    result.push({line: values.line || index + 2, payload, error, controlField});
  }
  if (!result.length) throw new Error("workbook has no users");
  return result;
}

async function createImportedClients(rows, revision, post) {
  const issued = [];
  for (const row of rows) {
    try {
      const result = await post("/clients", {...row.payload, expected_revision: revision});
      if (!result?.api_key || !result?.saved_revision) return {issued, stopped: row};
      issued.push({id: row.payload.id, displayName: result.client?.display_name || row.payload.display_name || row.payload.id, key: result.api_key});
      revision = result.saved_revision;
    } catch (error) {
      return {issued, stopped: row, detail: error?.response?.data?.error ?? error?.data?.error};
    }
  }
  return {issued};
}

function PanelClientImport({clients, tenants, defaultTenant, activeTenant, tenantNames, revision, disabled, refresh, busy, withWrite, removeUsers, result, onResult, error}) {
  const {createElement: create} = y;
  const [rows, setRows] = y.useState(null);
  const [tenant, setTenant] = y.useState(defaultTenant || "default");
  const [reading, setReading] = y.useState(false);
  const [badFile, setBadFile] = y.useState(false);
  const [search, setSearch] = y.useState("");
  const [page, setPage] = y.useState(0);
  const [checked, setChecked] = y.useState(() => new Set());
  const [scope, setScope] = y.useState(activeTenant || "all");
  const matches = clients.filter(row => (scope === "all" || (row.tenant_id || "default") === scope) &&
    [row.id, row.display_name].join(" ").toLowerCase().includes(search.toLowerCase()));
  const selected = matches.filter(row => checked.has(row.id));
  const currentPage = Math.min(page, Math.max(0, Math.ceil(matches.length / 20) - 1));
  const cannotRemove = busy || disabled || !revision;
  y.useEffect(() => {
    if (selected.length !== checked.size) setChecked(new Set(selected.map(row => row.id)));
  }, [clients, checked, search, scope]);
  const created = result?.createdCount > 0;
  let preview;
  if (rows) {
    try { preview = clientImportRows([...rows], tenant, clients, tenants); }
    catch { preview = null; }
  }
  const invalid = preview?.filter(row => row.error) ?? [];
  async function read(event) {
    const file = event.target.files?.[0];
    onResult(null);
    setRows(null); setBadFile(false);
    if (!file) return;
    setReading(true);
    try {
      if (file.size > 8 * 1024 * 1024) throw new Error("workbook too large");
      if (/\.xlsx$/i.test(file.name)) setRows(await clientWorkbookRows(await file.arrayBuffer()));
      else if (/\.csv$/i.test(file.name)) setRows(clientCSVRows(await file.text()));
      else throw new Error("unsupported spreadsheet format");
    } catch { setBadFile(true); }
    finally { setReading(false); }
  }
  async function save(event) {
    event.preventDefault();
    if (!preview?.length || invalid.length || reading || disabled || busy || !revision || created) return;
    return withWrite(async () => {
      onResult(null);
      const outcome = await createImportedClients(preview, revision, (path, body) => op.post(path, body));
      onResult({...outcome, createdCount: outcome.issued.length});
      await refresh();
    });
  }
  const keys = result?.issued.length ? [
    [consoleText("users.displayName"), consoleText("users.clientID"), "API Key"],
    ...result.issued.map(({displayName, id, key}) => [displayName, id, key])
  ].map(row => row.join("\t")).join("\n") : "";
  const template = "data:text/csv;charset=utf-8,%EF%BB%BF" + encodeURIComponent("id,display_name,tenant_id,note\r\n");
  return create("div", {className: "console-client-import"},
    !created && create("form", {onSubmit: save}, create("fieldset", {disabled: disabled || busy || reading},
      create("p", {className: "console-help"}, consoleText("users.importHelp")),
      create("a", {href: template, download: "users-template.csv"}, consoleText("users.importTemplate")),
      create("label", {className: "console-field"}, consoleText("users.importDefaultTenant"),
        create("select", {className: "input", value: tenant, onChange: event => setTenant(event.target.value)},
          tenants.map(row => create("option", {key: row.id, value: row.id}, row.name)))),
      create("label", {className: "console-field"}, consoleText("users.importFile"),
        create("input", {type: "file", accept: ".xlsx,.csv", onChange: read})),
      (badFile || rows && !preview) && create(PanelNote, {error: true}, consoleText("users.importBadFile")),
      invalid.length > 0 && create("ul", {role: "alert"}, invalid.slice(0, 20).map(row => create("li", {key: row.line},
        consoleText("users.importRow", {row: row.line, id: row.payload.id}), " · ", consoleText(row.error, {field: row.controlField})))),
      preview && create("button", {className: "console-primary", type: "submit", disabled: invalid.length > 0 || !revision},
        consoleText("users.importStart", {count: preview.length})))),
    result && create(PanelNote, {error: Boolean(result.stopped)}, result.stopped ? consoleText("users.importStopped", {
      count: result.createdCount, row: result.stopped.line, id: result.stopped.payload.id
    }) : consoleText("users.importComplete", {count: result.createdCount}),
    typeof result.detail === "string" && " " + result.detail),
    keys && create("label", {className: "console-field"}, consoleText("users.importKeys"),
      create("textarea", {className: "input", readOnly: true, rows: Math.min(result.issued.length + 1, 12), value: keys,
        spellCheck: false, onFocus: event => event.target.select()})),
    error && create(PanelNote, {error: true}, error),
    create("section", {className: "console-editor-section console-import-users", "aria-label": consoleText("users.manageExisting")},
      create("h3", null, consoleText("users.manageExisting")),
      create("label", {className: "console-field"}, consoleText("users.tenant"),
        create("select", {className: "input", value: scope, disabled: busy, "aria-label": consoleText("users.currentTenant"),
          onChange: event => {setScope(event.target.value); setPage(0); setChecked(new Set());}},
          create("option", {value: "all"}, consoleText("users.allTenants")),
          tenants.map(row => create("option", {key: row.id, value: row.id}, row.name)))),
      create("label", {className: "console-field"}, consoleText("users.search"),
        create("input", {type: "search", className: "input", value: search, disabled: busy,
          onChange: event => {setSearch(event.target.value); setPage(0); setChecked(new Set());}})),
      create("div", {className: "console-toolbar"},
        selectionCount(selected.length, matches.length),
        selectionToggle(matches, checked, setChecked, () => setChecked(new Set()), cannotRemove),
        selected.length > 0 && create("button", {type: "button", className: "console-button console-danger",
          disabled: cannotRemove, onClick: () => removeUsers(selected)}, consoleText("users.bulkRemove", {count: selected.length}))),
      !matches.length && create(PanelNote, null, consoleText("users.noMatch")),
      create("ul", null, matches.slice(currentPage * 20, currentPage * 20 + 20).map(row =>
        create("li", {key: row.id},
          create("label", null, create("input", {type: "checkbox", disabled: cannotRemove, checked: checked.has(row.id),
            onChange: event => toggleSelectedID(setChecked, row.id, event.target.checked)}),
          row.display_name ? row.display_name + " (" + row.id + ")" : row.id,
          " · ", tenantNames.get(row.tenant_id || "default") || row.tenant_name || row.tenant_id || consoleText("users.defaultTenant")),
          create("button", {type: "button", className: "console-button console-danger", disabled: cannotRemove,
            "aria-label": consoleText("users.removeNamed", {user: row.id}), onClick: () => removeUsers([row])}, consoleText("users.remove"))))),
      create(ConsolePagination, {page: currentPage, total: matches.length, onChange: setPage})));
}
