const quickStartStrings = [
  ["title", "Quick Start", "快速开始", "快速開始", "Быстрый старт"],
  ["description", "Choose a model and copy a runnable request for your client.", "选择模型并复制可运行的调用示例。", "選擇模型並複製可執行的呼叫範例。", "Выберите модель и скопируйте готовый запрос."],
  ["steps", "Setup steps", "接入步骤", "接入步驟", "Подключение"],
  ["keyStep", "Get a user API key", "获取用户 API Key", "取得使用者 API Key", "Получите ключ пользователя"],
  ["quotaStep", "Assign quota", "分配额度", "分配額度", "Назначьте квоту"],
  ["copyStep", "Set the endpoint and run the example", "配置地址并运行示例", "設定網址並執行範例", "Укажите адрес и запустите пример"],
  ["views", "Quick Start views", "快速开始视图", "快速開始檢視", "Разделы быстрого старта"],
  ["api", "API examples", "API 调用示例", "API 呼叫範例", "Примеры API"],
  ["client", "Client configuration", "客户端配置", "用戶端設定", "Настройка клиента"],
  ["settings", "Connection", "连接设置", "連線設定", "Подключение"],
  ["provider", "Provider", "供应商", "供應商", "Провайдер"],
  ["model", "Model ID", "模型 ID", "模型 ID", "ID модели"],
  ["modelPlaceholder", "Choose or enter a configured model", "选择或填写已配置的模型", "選擇或輸入已設定的模型", "Выберите или введите настроенную модель"],
  ["modelLoading", "Loading available models…", "正在读取可用模型…", "正在讀取可用模型…", "Загрузка доступных моделей…"],
  ["modelReadError", "Could not load model suggestions. You can enter a configured model ID.", "无法读取模型建议，可以手动填写已配置的模型 ID。", "無法讀取模型建議，可以手動輸入已設定的模型 ID。", "Не удалось загрузить список моделей. Введите ID настроенной модели."],
  ["requiredModel", "Choose or enter the model ID to generate an example.", "选择或填写模型 ID 后生成示例。", "選擇或輸入模型 ID 後產生範例。", "Укажите ID модели, чтобы получить пример."],
  ["invalidModel", "Use a model ID without control characters.", "模型 ID 不能包含控制字符。", "模型 ID 不可包含控制字元。", "ID модели не должен содержать управляющих символов."],
  ["baseHint", "Enter the API address reachable from your client. The management address is an unverified suggestion.", "填写客户端能访问的模型 API 地址。预填的管理页面地址未经验证。", "填寫用戶端可存取的模型 API 網址。預填的管理頁面網址未經驗證。", "Укажите доступный клиенту адрес API. Адрес панели подставлен без проверки."],
  ["invalidBase", "Enter an HTTP or HTTPS Base URL without credentials, a query, a fragment or a request endpoint.", "填写 HTTP 或 HTTPS Base URL，去掉凭据、查询参数、片段和具体接口路径。", "填寫 HTTP 或 HTTPS Base URL，移除憑證、查詢參數、片段及具體端點路徑。", "Введите Base URL HTTP или HTTPS без учётных данных, параметров, фрагмента или пути запроса."],
  ["endpoint", "Request endpoint", "请求端点", "請求端點", "Адрес запроса"],
  ["stream", "Stream responses", "流式返回", "串流回傳", "Потоковый ответ"],
  ["connectionHelp", "Find your API address", "如何填写 API 地址", "如何填寫 API 網址", "Как найти адрес API"],
  ["addressHelp", "On the server, use http://127.0.0.1:8317/v1. On your computer, use an exposed model API or the local port of an SSH tunnel. Your reverse proxy must route /v1.", "在服务器上可用 http://127.0.0.1:8317/v1。从自己电脑调用时，填写已配置的模型 API 公网地址或 SSH 隧道的本地端口。反向代理需转发 /v1。", "在伺服器上可用 http://127.0.0.1:8317/v1。從自己的電腦呼叫時，填寫已設定的模型 API 公開網址或 SSH 通道的本機連接埠。反向代理需轉送 /v1。", "На сервере используйте http://127.0.0.1:8317/v1. На своём компьютере укажите внешний адрес API или локальный порт SSH-туннеля. Прокси должен перенаправлять /v1."],
  ["languages", "Example language", "示例语言", "範例語言", "Язык примера"],
  ["keyHelp", "Set CLIPROXY_API_KEY to the user key in your terminal. The gateway identifies the tenant from this key.", "在终端将 CLIPROXY_API_KEY 设为用户 Key。网关会根据这个 Key 识别租户。", "在終端機將 CLIPROXY_API_KEY 設為使用者 Key。閘道會依此 Key 識別租戶。", "Установите CLIPROXY_API_KEY в терминале. Шлюз определяет арендатора по этому ключу."],
  ["streamHelp", "The example prints SSE events as they arrive.", "示例会实时输出收到的 SSE 事件。", "範例會即時輸出收到的 SSE 事件。", "Пример выводит события SSE по мере поступления."],
  ["copy", "Copy", "复制", "複製", "Копировать"],
  ["download", "Download", "下载", "下載", "Скачать"],
  ["copied", "Copied to clipboard.", "已复制到剪贴板。", "已複製到剪貼簿。", "Скопировано в буфер обмена."],
  ["copyFailed", "Clipboard unavailable. Select the code and copy it manually.", "无法访问剪贴板，请选中代码并手动复制。", "無法存取剪貼簿，請選取程式碼並手動複製。", "Буфер обмена недоступен. Выделите и скопируйте код вручную."],
  ["downloadReady", "Download prepared.", "已生成下载文件。", "已產生下載檔案。", "Файл подготовлен к скачиванию."],
  ["workbuddyHelp", "Save this file to .codebuddy/models.json, set CLIPROXY_API_KEY to your user key and restart WorkBuddy or CodeBuddy.", "保存到 .codebuddy/models.json，将 CLIPROXY_API_KEY 设为用户 Key，再重启 WorkBuddy 或 CodeBuddy。", "儲存至 .codebuddy/models.json，將 CLIPROXY_API_KEY 設為使用者 Key，再重新啟動 WorkBuddy 或 CodeBuddy。", "Сохраните файл в .codebuddy/models.json, задайте CLIPROXY_API_KEY и перезапустите WorkBuddy или CodeBuddy."],
  ["workbuddyCodex", "This client preset requires Chat Completions. Select GLM or DeepSeek, or open the Codex API examples for Responses.", "此客户端预设使用 Chat Completions。请选择 GLM 或 DeepSeek，或使用 Codex 的 Responses 调用示例。", "此用戶端預設使用 Chat Completions。請選擇 GLM 或 DeepSeek，或使用 Codex 的 Responses 呼叫範例。", "Для этой настройки нужен Chat Completions. Выберите GLM или DeepSeek либо откройте примеры Codex для Responses."],
  ["protocol", "Protocol details", "协议说明", "通訊協定說明", "Подробности протокола"],
  ["chatDetail", "GLM and DeepSeek use native Chat Completions. Use the canonical model ID from your configuration.", "GLM 和 DeepSeek 使用原生 Chat Completions，请填写配置中的实际模型 ID。", "GLM 與 DeepSeek 使用原生 Chat Completions，請填寫設定中的實際模型 ID。", "GLM и DeepSeek используют Chat Completions. Укажите исходный ID модели из конфигурации."],
  ["responsesDetail", "Codex uses Responses with store disabled and streaming required. Supported fields depend on the connection.", "Codex 使用 Responses，关闭存储并保持流式。支持的字段取决于连接。", "Codex 使用 Responses，停用儲存並維持串流。支援的欄位取決於連線。", "Codex использует Responses без сохранения и с обязательным потоком. Поддержка полей зависит от подключения."],
];

consoleRegister(Object.fromEntries(["en", "zh-CN", "zh-TW", "ru"].map((locale, index) => [locale,
  Object.fromEntries(quickStartStrings.map(row => ["quick." + row[0], row[index + 1]]))])));

const quickStartProviders = {
  "glm-coding-plan": "GLM",
  deepseek: "DeepSeek",
  codex: "Codex",
};
const quickStartLanguages = [
  {id: "curl", label: "curl", filename: "request.sh", run: "bash request.sh"},
  {id: "python", label: "Python", filename: "request.py", run: "python request.py"},
  {id: "typescript", label: "TypeScript", filename: "request.ts", run: "node request.ts"},
  {id: "go", label: "Go", filename: "request.go", run: "go run request.go"},
];

function quickStartBase(rawBase) {
  const input = rawBase.trim();
  const absolute = /^https?:\/\/([^/]+)/i.exec(input);
  if (!absolute || absolute[1].includes("@") || /[?#\\\p{Cc}]/u.test(input)) return null;
  let url;
  try { url = new URL(input); } catch { return null; }
  if (!url.hostname || url.username || url.password) return null;
  const path = url.pathname.replace(/\/+$/, "");
  if (/\/(?:chat\/completions|responses|models|management\.html|v0\/management)$/.test(path)) return null;
  return url.origin + (path.endsWith("/v1") ? path : path + "/v1");
}

function quickStartRequest(providerID, rawBase, model, useStream) {
  if (!Object.hasOwn(quickStartProviders, providerID)) return {error: "requiredModel"};
  const baseURL = quickStartBase(rawBase);
  if (!baseURL) return {error: "invalidBase"};
  const responses = providerID === "codex";
  const stream = responses || Boolean(useStream);
  const protocol = responses ? "Responses" : "Chat Completions";
  const endpoint = baseURL + (responses ? "/responses" : "/chat/completions");
  model = model.trim();
  if (!model) return {baseURL, endpoint, error: "requiredModel"};
  if (/[\p{Cc}\p{Cs}]/u.test(model)) return {baseURL, endpoint, error: "invalidModel"};
  const body = responses ? {
    model, input: [{type: "message", role: "user", content: [{type: "input_text", text: "Hello"}]}],
    store: false, stream,
  } : {
    model, messages: [{role: "user", content: "Hello"}], stream,
    ...(stream ? {stream_options: {include_usage: true}} : {}),
  };
  const headers = {"Content-Type": "application/json", Accept: stream ? "text/event-stream" : "application/json"};
  return {baseURL, endpoint, model, protocol, stream, body, headers};
}

function quickStartShellQuote(value) {
  return "'" + value.replace(/'/g, "'\"'\"'") + "'";
}

function quickStartExample(language, spec) {
  if (spec.error || !spec.endpoint) return "";
  const endpoint = JSON.stringify(spec.endpoint);
  const body = JSON.stringify(spec.body);
  const bodyLiteral = JSON.stringify(body);
  // ASCII JSON survives command-line code pages when Bash invokes Windows curl.
  const shellBody = body.replace(/[\u007f-\uffff]/g, char => "\\u" + char.charCodeAt(0).toString(16).padStart(4, "0"));
  const headers = Object.entries(spec.headers);
  const quote = quickStartShellQuote;
  const programs = {
    curl: () => [
      '#!/usr/bin/env bash',
      'set -eu',
      ': "${CLIPROXY_API_KEY:?Set CLIPROXY_API_KEY to your user API key}"',
      '',
      'curl --disable --globoff --fail-with-body --silent --show-error' + (spec.stream ? ' --no-buffer' : '') + ' \\',
      '  --request POST --url ' + quote(spec.endpoint) + ' \\',
      '  --header "Authorization: Bearer $CLIPROXY_API_KEY" \\',
      ...headers.map(([name, value]) => '  --header ' + quote(name + ': ' + value) + ' \\'),
      '  --data-binary ' + quote(shellBody),
    ],
    python: () => [
      'import os',
      'import sys',
      'from urllib.error import HTTPError, URLError',
      'from urllib.request import HTTPRedirectHandler, Request, build_opener',
      '',
      'class NoRedirect(HTTPRedirectHandler):',
      '    def redirect_request(self, *args, **kwargs):',
      '        return None',
      '',
      'key = os.environ.get("CLIPROXY_API_KEY")',
      'if not key:',
      '    sys.exit("Set CLIPROXY_API_KEY to your user API key")',
      '',
      'request = Request(',
      '    ' + endpoint + ',',
      '    data=' + bodyLiteral + '.encode("utf-8"),',
      '    headers={',
      '        "Authorization": "Bearer " + key,',
      ...headers.map(([name, value]) => '        ' + JSON.stringify(name) + ': ' + JSON.stringify(value) + ','),
      '    },',
      '    method="POST",',
      ')',
      'try:',
      '    with build_opener(NoRedirect).open(request) as response:',
      ...(spec.stream ? ['        for line in response:', '            sys.stdout.buffer.write(line)', '            sys.stdout.buffer.flush()'] : ['        sys.stdout.buffer.write(response.read())']),
      'except HTTPError as error:',
      '    print(f"HTTP {error.code}", file=sys.stderr, flush=True)',
      '    sys.stderr.buffer.write(error.read())',
      '    sys.exit(1)',
      'except URLError as error:',
      '    sys.exit(str(error))',
    ],
    typescript: () => [
      'import { env, stdout } from "node:process";',
      '',
      'const key = env.CLIPROXY_API_KEY;',
      'if (!key) throw new Error("Set CLIPROXY_API_KEY to your user API key");',
      '',
      'const response: Response = await fetch(' + endpoint + ', {',
      '  method: "POST",',
      '  redirect: "manual",',
      '  headers: {',
      '    Authorization: "Bearer " + key,',
      ...headers.map(([name, value]) => '    ' + JSON.stringify(name) + ': ' + JSON.stringify(value) + ','),
      '  },',
      '  body: ' + bodyLiteral + ',',
      '});',
      'if (!response.ok) {',
      '  throw new Error("HTTP " + response.status + ": " + await response.text());',
      '}',
      ...(spec.stream ? [
        'if (!response.body) throw new Error("Missing response stream");',
        'const reader = response.body.getReader();',
        'while (true) {',
        '  const { done, value } = await reader.read();',
        '  if (done) break;',
        '  stdout.write(value);',
        '}',
      ] : ['stdout.write(await response.text());']),
    ],
    go: () => [
      'package main',
      '',
      'import (',
      '\t"fmt"',
      '\t"io"',
      '\t"net/http"',
      '\t"os"',
      '\t"strings"',
      ')',
      '',
      'func main() {',
      '\tif err := run(); err != nil {',
      '\t\tfmt.Fprintln(os.Stderr, err)',
      '\t\tos.Exit(1)',
      '\t}',
      '}',
      '',
      'func run() error {',
      '\tkey := os.Getenv("CLIPROXY_API_KEY")',
      '\tif key == "" {',
      '\t\treturn fmt.Errorf("set CLIPROXY_API_KEY to your user API key")',
      '\t}',
      '\tbody := strings.NewReader(' + bodyLiteral + ')',
      '\trequest, err := http.NewRequest(http.MethodPost, ' + endpoint + ', body)',
      '\tif err != nil {',
      '\t\treturn err',
      '\t}',
      '\trequest.Header.Set("Authorization", "Bearer "+key)',
      ...headers.map(([name, value]) => '\trequest.Header.Set(' + JSON.stringify(name) + ', ' + JSON.stringify(value) + ')'),
      '\tclient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {',
      '\t\treturn http.ErrUseLastResponse',
      '\t}}',
      '\tresponse, err := client.Do(request)',
      '\tif err != nil {',
      '\t\treturn err',
      '\t}',
      '\tdefer func() { _ = response.Body.Close() }()',
      '\tif response.StatusCode < 200 || response.StatusCode >= 300 {',
      '\t\tdetail, errRead := io.ReadAll(io.LimitReader(response.Body, 64*1024))',
      '\t\tif errRead != nil {',
      '\t\t\treturn fmt.Errorf("HTTP %d: %w", response.StatusCode, errRead)',
      '\t\t}',
      '\t\treturn fmt.Errorf("HTTP %d: %s", response.StatusCode, detail)',
      '\t}',
      '\t_, err = io.Copy(os.Stdout, response.Body)',
      '\treturn err',
      '}',
    ],
  };
  return programs[language]().join("\n") + "\n";
}

function quickStartClientConfig(spec, providerID) {
  if (spec.error || !spec.endpoint || providerID === "codex") return "";
  const provider = quickStartProviders[providerID];
  return JSON.stringify({models: [{id: spec.model, name: provider + " · " + spec.model, vendor: provider,
    url: spec.endpoint, apiKey: "${CLIPROXY_API_KEY}", supportsToolCall: true}], availableModels: [spec.model]}, null, 2) + "\n";
}

function PanelQuickStart() {
  const h = y.createElement;
  useConsoleLocale();
  const t = key => consoleText("quick." + key);
  const connected = Om(state => state.connectionStatus) === "connected";
  const configuredBase = Om(state => state.apiBase);
  const inventory = usePanelRead(panelOverviewPath, connected);
  const [providerID, setProviderID] = y.useState("glm-coding-plan");
  const [view, setView] = y.useState("api");
  const [languageID, setLanguageID] = y.useState("curl");
  const [model, setModel] = y.useState("");
  const [stream, setStream] = y.useState(false);
  const [baseInput, setBaseInput] = y.useState(() => {
    const origin = (configuredBase || window.location.origin).replace(/\/v0\/management\/?$/, "");
    return quickStartBase(origin) || origin;
  });

  const models = [...new Set((inventory.data?.providers?.find(row => row.id === providerID)?.credentials ?? [])
    .filter(row => !row.disabled).flatMap(row => row.models ?? []))].sort();
  const isClient = view === "client";
  const isCodex = providerID === "codex";
  const spec = quickStartRequest(providerID, baseInput, model, !isClient && stream);
  const language = quickStartLanguages.find(row => row.id === languageID);
  const filename = isClient ? "models.json" : language.filename;
  const content = isClient ? quickStartClientConfig(spec, providerID) : quickStartExample(languageID, spec);
  const invalidBase = spec.error === "invalidBase";
  const empty = isClient && isCodex ? "workbuddyCodex" : spec.error;

  y.useEffect(() => {
    if (inventory.error) consoleNotify("quick.modelReadError", {}, "error");
  }, [inventory.error]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(content);
      consoleNotify("quick.copied", {}, "success");
    } catch {
      consoleNotify("quick.copyFailed", {}, "error");
    }
  }

  function download() {
    const url = URL.createObjectURL(new Blob([content], {type: "text/plain;charset=utf-8"}));
    const link = document.createElement("a");
    link.href = url;
    link.download = filename;
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    consoleNotify("quick.downloadReady", {}, "success");
  }

  return h("div", {className: E9.page + " console-page quick-start"},
    h("header", {className: "console-page-header quick-start-header"}, h("div", null,
      h("h1", null, t("title")), h("p", {className: "console-subtitle"}, t("description")))),
    h("ol", {className: "quick-start-steps", "aria-label": t("steps")},
      h("li", null, h(Yi, {to: "/clients"}, t("keyStep"))),
      h("li", null, h(Yi, {to: "/quota"}, t("quotaStep"))),
      h("li", null, t("copyStep"))),
    h("nav", {className: "console-tabs quick-start-tabs", "aria-label": t("views")},
      ["api", "client"].map(id => h("button", {key: id, type: "button", "aria-pressed": view === id, onClick: () => setView(id)}, t(id)))),
    h("div", {className: "quick-start-grid"},
      h("section", {className: "console-section quick-start-settings", "aria-label": t("settings")},
        h("h2", null, t("settings")),
        h("label", {className: "console-field"}, t("provider"),
          h("select", {value: providerID, onChange: event => { setProviderID(event.target.value); setModel(""); }},
            Object.entries(quickStartProviders).map(([id, label]) => h("option", {key: id, value: id}, label)))),
        h("label", {className: "console-field"}, t("model"),
          h("input", {value: model, list: "quick-start-models", placeholder: t("modelPlaceholder"), spellCheck: false,
            "aria-invalid": spec.error === "invalidModel" || undefined, onChange: event => setModel(event.target.value)}),
          h("datalist", {id: "quick-start-models"}, models.map(id => h("option", {key: id, value: id})))),
        inventory.pending && !inventory.data && h("p", {className: "console-help"}, t("modelLoading")),
        inventory.error && h("p", {className: "console-help"}, t("modelReadError")),
        h("label", {className: "console-field"}, "API Base URL",
          h("input", {type: "url", value: baseInput, spellCheck: false, "aria-invalid": invalidBase || undefined,
            "aria-describedby": invalidBase ? "quick-base-hint quick-base-error" : "quick-base-hint",
            onChange: event => setBaseInput(event.target.value)})),
        h("p", {id: "quick-base-hint", className: "console-help"}, t("baseHint")),
        invalidBase && h("p", {className: "console-inline-error", id: "quick-base-error"}, t("invalidBase")),
        spec.endpoint && (!isClient || !isCodex) && h("div", {className: "quick-start-endpoint"},
          h("span", {className: "console-help"}, t("endpoint")), h("code", null, "POST " + spec.endpoint)),
        !isClient && !isCodex && h("label", {className: "quick-start-stream"},
          h("input", {type: "checkbox", checked: stream, onChange: event => setStream(event.target.checked)}), t("stream")),
        h("details", {className: "console-diagnostics quick-start-details"},
          h("summary", null, t("connectionHelp")), h("p", {className: "console-help"}, t("addressHelp")),
          h("code", null, "ssh -N -L 18317:127.0.0.1:8317 user@server"), " → ", h("code", null, "http://127.0.0.1:18317/v1"))),
      h("section", {className: "console-section quick-start-example", "aria-label": t(view)},
        h("div", {className: "quick-start-example-header"},
          isClient ? h("h2", null, "WorkBuddy / CodeBuddy") : h("div", {className: "quick-start-languages", role: "group", "aria-label": t("languages")},
            quickStartLanguages.map(row => h("button", {key: row.id, type: "button", className: "console-button",
              "aria-pressed": row.id === languageID, onClick: () => setLanguageID(row.id)}, row.label))),
          h("div", {className: "quick-start-actions"},
            h("button", {type: "button", className: "console-primary", disabled: !content, onClick: copy}, t("copy")),
            h("button", {type: "button", className: "console-button", disabled: !content, onClick: download}, t("download")))),
        h("p", {className: "console-help"}, isClient ? t("workbuddyHelp") : t("keyHelp")),
        content ? h("div", {className: "quick-start-code"},
          h("div", {className: "quick-start-code-header"},
            h("code", null, isClient ? ".codebuddy/" + filename : filename),
            !isClient && h("span", {className: "console-help"}, spec.protocol + (spec.stream ? " · SSE" : " · JSON"))),
          h("pre", {tabIndex: 0, "aria-label": filename}, h("code", null, content)),
          !isClient && h("footer", {className: "quick-start-code-footer"},
            h("code", null, language.run),
            languageID === "typescript" && h("span", {className: "console-help"}, "Node.js 22.18+"),
            spec.stream && h("span", {className: "console-help"}, t("streamHelp")))) :
          h("div", {className: "console-empty quick-start-empty", role: "status"}, t(empty)),
        h("details", {className: "console-diagnostics quick-start-details"},
          h("summary", null, t("protocol")), h("p", {className: "console-help"}, t(isCodex ? "responsesDetail" : "chatDetail"))))));
}
