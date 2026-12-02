import {spawn} from "node:child_process";
import {readFile} from "node:fs/promises";
import {join} from "node:path";
import {setTimeout as pause} from "node:timers/promises";

const [gateway, upstream, runtime] = process.argv.slice(2);
const provider = "openai-compatible-ark-fixture";
const chrome = spawn(process.env.CHROME_BIN || (process.platform === "win32" ? "chrome.exe" : "chromium"), [
  "--headless=new", "--disable-gpu", "--disable-background-networking", "--no-first-run",
  "--remote-debugging-port=0", "--remote-allow-origins=*",
  "--user-data-dir=" + join(runtime, "chrome"), "about:blank",
], {stdio: "ignore", windowsHide: true});
const startDashboard = `
import sys
sys.path.insert(0, 'usage-dashboard/app')
import server
with server.ThreadingHTTPServer(('127.0.0.1', 0), server.Handler) as httpd:
    httpd.snapshots = server.SnapshotPublisher(server._snapshot_path(), server._build_snapshot, server._now)
    httpd.snapshots.start()
    print(httpd.server_address[1], flush=True)
    httpd.serve_forever()
`;
const dashboard = spawn(process.env.PYTHON_BIN || "python", ["-c", startDashboard], {
  env: {...process.env, USAGE_UPSTREAM: gateway, USAGE_TENANTS: "studio", CLIPROXY_MANAGEMENT_KEY: "fixture-board",
    USAGE_SNAPSHOT_DIR: join(runtime, "snapshots"), PYTHONDONTWRITEBYTECODE: "1"},
  stdio: ["ignore", "pipe", "inherit"], windowsHide: true,
});
let dashboardPort;
let processError;
chrome.on("error", error => { processError = error; });
dashboard.on("error", error => { processError = error; });
dashboard.stdout.on("data", chunk => { dashboardPort = Number(String(chunk).trim()); });

async function until(label, read, timeout = 12000) {
  let latest;
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    if (processError) throw processError;
    try {
      latest = await read();
      if (latest) return latest;
    } catch (error) {
      latest = String(error);
    }
    await pause(100);
  }
  throw new Error(label + " timed out " + (latest || ""));
}

let socket;
let evaluate;
try {
  const port = await until("Chromium", async () => (await readFile(join(runtime, "chrome", "DevToolsActivePort"), "utf8")).split("\n")[0]);
  const tabs = await (await fetch("http://127.0.0.1:" + port + "/json/list")).json();
  socket = new WebSocket(tabs.find(tab => tab.type === "page").webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener("open", resolve, {once: true});
    socket.addEventListener("error", reject, {once: true});
  });
  let sequence = 0;
  const requests = new Map();
  socket.addEventListener("message", event => {
    const message = JSON.parse(event.data);
    const pending = requests.get(message.id);
    if (pending) {
      requests.delete(message.id);
      if (message.error) pending.reject(new Error(message.error.message));
      else pending.resolve(message.result);
    }
  });
  const call = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++sequence;
    requests.set(id, {resolve, reject});
    socket.send(JSON.stringify({id, method, params}));
  });
  evaluate = async expression => {
    const result = await call("Runtime.evaluate", {expression, returnByValue: true, awaitPromise: true});
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text);
    return result.result.value;
  };
  const click = (selector, pattern) => until(pattern, () => evaluate(`
    (() => {
      const element = Array.from(document.querySelectorAll(${JSON.stringify(selector)}))
        .find(el => el.getClientRects().length && !el.disabled &&
          [el.textContent.trim(), el.getAttribute("aria-label") || "", el.title || ""].some(text => ${pattern}.test(text)));
      if (!element) return false;
      element.click(); return true;
    })()`));
  const value = (selector, text) => evaluate(`
    (() => {
      const element = document.querySelector(${JSON.stringify(selector)});
      const descriptor = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value");
      descriptor.set.call(element, ${JSON.stringify(text)});
      element.dispatchEvent(new Event(element.tagName === "SELECT" ? "change" : "input", {bubbles: true}));
    })()`);

  await call("Page.navigate", {url: gateway + "/management.html"});
  await until("management login", () => evaluate("!!document.querySelector('input[type=password]')"));
  await value("input[type=password]", "fixture-admin");
  await click("button", /login|sign in|登录|登入/i);
  await until("management authenticated", () => evaluate("!!document.querySelector('a[href*=ai-providers]')"));
  await evaluate("location.hash = '/ai-providers'");
  await click("button", /OpenAI Compatible|OpenAI 兼容|OpenAI 相容/i);
  await click("button", /^(查看|View|Details)$/i);
  await click("button", /Check catalog|查询目录/i);
  await until("catalog rejects", () => evaluate("document.body.innerText.includes('HTTP 401')"));
  await value("section.console-form input", "fixture browser image");
  await click("button", /Generate test image|测试生图/i);
  await until("separate catalog and generation states", () => evaluate(
    "document.body.innerText.includes('HTTP 401') && document.body.innerText.includes('HTTP 200')"));
  await until("Ark quota details", () => evaluate("document.body.innerText.includes('60 AFP') && /12,?000/.test(document.body.innerText)"));
  console.log("Management shows catalog HTTP 401, generation HTTP 200 and AFP rate/quota together.");

  await click("button", /^(取消|Cancel)$/i);
  await click("button", /^(新建|New)$/i);
  await value(".console-provider-picker select", "ark-agent-plan");
  await until("Ark editor", () => evaluate("!!document.querySelector('form.console-provider-editor input[type=url]')"));
  const editField = (label, text) => evaluate(`
    (() => {
      const row = Array.from(document.querySelectorAll("form.console-provider-editor label"))
        .find(el => ${label}.test(el.textContent));
      const element = row.querySelector("input,textarea");
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value").set.call(element, ${JSON.stringify(text)});
      element.dispatchEvent(new Event("input", {bubbles: true}));
    })()`);
  await editField(/提供商名称|Provider name/i, "ark-browser-check");
  await editField(/^Base URL$/i, upstream + "/api/plan/v3");
  await editField(/模型前缀|Model prefix/i, "browser");
  await editField(/专属 API Key|Agent Plan API key/i, "fixture-key-2");
  await editField(/原始模型|Upstream model/i, "doubao-seedream-5.0-flash");
  await editField(/模型别名|Model alias/i, "manual");
  await editField(/账号绑定 ID|Account binding ID/i, "fixture-browser");
  await click("button[type=submit]", /^(创建|Create)$/i);
  await until("model saved and read back", async () => {
    const response = await fetch(gateway + "/v0/management/openai-compatibility", {headers: {authorization: "Bearer fixture-admin"}});
    const records = (await response.json())["openai-compatibility"];
    return records.some(entry => entry.name === "ark-browser-check" && entry.prefix === "browser" &&
      entry.models[0].alias === "manual" && entry.models[0].operations[0] === "image-generation");
  });
  console.log("Management saved and read back a manual image-generation model and alias.");

  const portDashboard = await until("dashboard bind", () => dashboardPort);
  const home = "http://127.0.0.1:" + portDashboard;
  const query = "?provider=" + encodeURIComponent(provider) + "&tenant=studio";
  const data = await until("dashboard snapshot", async () => {
    const response = await fetch(home + "/api/usage" + query + "&period=today");
    return response.ok && response.json();
  }, 25000);
  const text = JSON.stringify(data);
  if (data.billing_unit !== "AFP" || !text.includes("designer") || !text.includes("60")) {
    throw new Error("Expected the designer's AFP in the dashboard snapshot");
  }
  await call("Page.navigate", {url: home});
  await click("button", /^(已扣 AFP|Billed AFP)$/i);
  await until("dashboard rendered AFP", () => evaluate(
    "document.body.innerText.includes('已扣 AFP') && document.body.innerText.includes('60 AFP') && document.body.innerText.includes('designer')"));
  await click("button", /^designer\s*60$/i);
  await until("dashboard detail", () => evaluate("document.body.innerText.match(/60 AFP/g)?.length >= 2"));
  console.log("Dashboard displays 已扣 AFP and 60 AFP in the summary, ranking and designer detail.");
} catch (error) {
  if (evaluate) {
    try {
      console.error(await evaluate(`({
        url: location.href, buttons: Array.from(document.querySelectorAll("button")).filter(el => el.getClientRects().length)
          .slice(0,30).map(el => [el.textContent.trim(),el.title,el.getAttribute("aria-label")]),
        text: document.body.innerText.slice(0,1500)
      })`));
    } catch {
      // The page may have closed before diagnostics.
    }
  }
  throw error;
} finally {
  socket?.close();
  chrome.kill();
  dashboard.kill();
}
