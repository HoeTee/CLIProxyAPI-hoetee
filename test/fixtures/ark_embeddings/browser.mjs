import {spawn} from "node:child_process";
import {readFile, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {setTimeout as pause} from "node:timers/promises";

const [gateway, runtime, upstream] = process.argv.slice(2);
const provider = "openai-compatible-vector-payg";
const chrome = spawn(process.env.CHROME_BIN || (process.platform === "win32" ? "chrome.exe" : "chromium"), [
  "--headless=new", "--disable-gpu", "--disable-background-networking", "--no-first-run",
  "--disable-breakpad", "--disable-crash-reporter",
  "--remote-debugging-port=0", "--remote-allow-origins=*",
  "--user-data-dir=" + join(runtime, "chrome"), "about:blank",
], {stdio: "ignore", windowsHide: true});
let processError;
let dashboard;
chrome.on("error", error => { processError = error; });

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
  await call("Emulation.setDeviceMetricsOverride", {width: 1280, height: 960, deviceScaleFactor: 1, mobile: false});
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
      element.focus({preventScroll: true});
      element.click(); return true;
    })()`));
  const value = (selector, text) => until(selector, () => evaluate(`
    (() => {
      const element = document.querySelector(${JSON.stringify(selector)});
      if (!element || element.disabled) return false;
      const descriptor = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value");
      descriptor.set.call(element, ${JSON.stringify(text)});
      element.dispatchEvent(new Event(element.tagName === "SELECT" ? "change" : "input", {bubbles: true}));
      return true;
    })()`));

  const login = async () => {
    await until("management login", () => evaluate("!!document.querySelector('input[type=password]')"));
    await value("input[type=password]", "test-embedding-admin");
    await click("button", /login|sign in|登录|登入/i);
    await until("management authenticated", () => evaluate("!!document.querySelector('a[href*=ai-providers]')"));
  };
  const screenshot = async name => {
    if (!process.env.ARK_EMBEDDINGS_EVIDENCE_DIR) return;
    const result = await call("Page.captureScreenshot", {format: "png"});
    await writeFile(join(process.env.ARK_EMBEDDINGS_EVIDENCE_DIR, name + ".png"), Buffer.from(result.data, "base64"));
  };

  await call("Page.navigate", {url: gateway + "/management.html"});
  await login();
  await evaluate("location.hash = '/ai-providers'");
  await click("aside button", /Volcengine Ark|火山方舟 Ark/i);
  const payg = "[data-ark-resources] section[aria-label='vector-payg']";
  const text = "[data-ark-model='vector-text']";
  const joint = "[data-ark-model='vector-joint']";
  await until("PAYG and Plan share the Ark provider group", () => evaluate(`
    document.querySelector(${JSON.stringify(payg)}) &&
    !!document.querySelector('[data-ark-model="plan-image"]')`));
  await click("[data-ark-toolbar] button", /All models|全部模型/i);
  await click("[role=option]", /Embeddings|向量/i);
  await until("embedding capability filter", () => evaluate(`
    !!document.querySelector(${JSON.stringify(text)}) &&
    !!document.querySelector(${JSON.stringify(joint)}) &&
    !document.querySelector('[data-ark-model="plan-image"]')`));
  await screenshot("payg-workbench");

  const close = () => click("[role=dialog] button", /^(取消|Cancel)$/i);
  await click(joint + " button", /^(测试模型|Test model)$/i);
  await until("multimodal probe opened", () => evaluate("!!document.querySelector('[data-ark-model-probe] textarea')"));
  await value("[data-ark-model-probe] textarea", "alpha");
  await value("[data-ark-model-probe] input", "https://fixture.invalid/image.png");
  await click("[data-ark-model-probe] button", /Test embedding|测试向量/i);
  await until("successful probe shows dimensions and tokens", () => evaluate(`
    document.querySelector('[data-ark-model-probe]')?.textContent.includes('HTTP 200') &&
    [...document.querySelectorAll('[data-ark-model-probe] [role=status]')].some(x => x.textContent.includes('1024') && x.textContent.includes('90'))`));
  await screenshot("payg-multimodal-probe");
  await close();

  await until("model test sheet closed", () => evaluate("!document.querySelector('[role=dialog]')"));
  await click("button", /^(New|新建)$/i);
  await until("provider picker", () => evaluate("!!document.querySelector('.console-provider-picker select')"));
  await value(".console-provider-picker select", "ark-agent-plan");
  const form = "form.console-provider-editor";
  await until("connection sheet", () => evaluate(`!!document.querySelector('${form} select option[value=ark-payg]')`));
  await value("[data-ark-connection-fields] > label:first-child input", "browser-vector-payg");
  await value(form + " select", "ark-payg");
  await value(form + " input[type=url]", upstream);
  await value(form + " input[type=password]", "fixture-payg-browser");
  await click("[role=dialog] button[type=submit]", /^(创建|Create)$/i);
  const read = async () => (await (await fetch(gateway + "/v0/management/openai-compatibility", {
    headers: {authorization: "Bearer test-embedding-admin"},
  })).json())["openai-compatibility"];
  await until("PAYG connection saves its billing scope", async () => (await read()).some(entry =>
    entry.name === "browser-vector-payg" && entry.protocol === "ark-payg" &&
    entry["ark-payg"]["account-id"] && !entry["ark-plan"]));

  const newConnection = "[data-ark-resources] section[aria-label='browser-vector-payg']";
  await click(newConnection + " button", /^(添加模型|Add model)$/i);
  await until("PAYG model editor", () => evaluate(
    "document.querySelector('[data-ark-operation]')?.options.length === 2"));
  await value("[data-ark-operation]", "multimodal-embeddings");
  await value("[data-ark-alias]", "browser-vector-joint");
  await click("[role=dialog] button[type=submit]", /^(创建|Create)$/i);
  await until("PAYG model saves with operation and alias", async () => (await read()).some(entry =>
    entry.name === "browser-vector-payg" &&
    entry.models?.some(model => model.alias === "browser-vector-joint" && model.operations[0] === "multimodal-embeddings")));

  await call("Emulation.setDeviceMetricsOverride", {width: 390, height: 844, deviceScaleFactor: 1, mobile: false});
  await click(newConnection + " [data-ark-model='browser-vector-joint'] button", /^(编辑模型|Edit model)$/i);
  await until("narrow model sheet", () => evaluate(`
    (() => {
      const dialog = document.querySelector('[role=dialog]');
      const bounds = dialog?.getBoundingClientRect();
      const save = dialog?.querySelector('button[type=submit]')?.getBoundingClientRect();
      return bounds && bounds.left >= -1 && bounds.right <= innerWidth + 1 &&
        bounds.bottom <= innerHeight + 1 && Number(getComputedStyle(dialog).opacity) >= 0.99 &&
        save && save.top >= 0 && save.bottom <= innerHeight + 1 &&
        [...dialog.querySelectorAll('input')].some(input => input.value === 'browser-vector-joint');
    })()`));
  await screenshot("payg-model-narrow");
  await close();
  await until("model edit sheet closed", () => evaluate("!document.querySelector('[role=dialog]')"));
  await call("Emulation.setDeviceMetricsOverride", {width: 1280, height: 960, deviceScaleFactor: 1, mobile: false});
  await click(payg + " a", /Manage allocations|管理额度分配/i);
  await until("CNY quota readback", () => evaluate(`
    document.querySelector('tr[data-client=vector-user]')?.textContent.includes('2 CNY') &&
    document.body.innerText.includes('0.7') && document.body.innerText.includes('1.8') &&
    ![...document.querySelectorAll('button')].some(x => /Refresh quota|刷新额度/i.test(x.textContent))`));
  await click("tr[data-client=vector-user] button", /Edit allocation|编辑分配/i);
  await value("form[data-ark-allocation-editor] input", "2.000000001");
  await click("form[data-ark-allocation-editor] button[type=submit]", /Save allocation|保存分配/i);
  await until("nine-digit CNY allocation readback", () => evaluate(
    "document.querySelector('tr[data-client=vector-user]')?.textContent.includes('2.000000001 CNY')"));
  await screenshot("payg-cny-allocation");

  if (!(await read()).some(entry => entry["provider-id"] === provider && entry["ark-payg"]["monthly-allocations"]["vector-user"] === "2.000000001")) {
    throw new Error("PAYG budget did not survive another connection and model save");
  }
  const query = "?provider=" + encodeURIComponent(provider) + "&tenant=embedding";
  await evaluate("location.hash = " + JSON.stringify("/usage-history" + query + "&metric=charged"));
  await until("usage history CNY amount", () => evaluate(`
    [...document.querySelectorAll('.tenant-rank-row')].some(row =>
      row.textContent.includes('vector-user') && row.textContent.includes('0.0005439 CNY'))`));
  await screenshot("payg-usage-history");
  console.log("Ark PAYG group, filter, joint probe, CNY allocation, separate connection, saved operation, narrow editor, and usage history passed");

  const serveDashboard = `
import sys
sys.path.insert(0, 'usage-dashboard/app')
import server
with server.ThreadingHTTPServer(('127.0.0.1', 0), server.Handler) as httpd:
    httpd.snapshots = server.SnapshotPublisher(server._snapshot_path(), server._build_snapshot, server._now)
    httpd.snapshots.start()
    print(httpd.server_address[1], flush=True)
    httpd.serve_forever()
`;
  let dashboardPort;
  dashboard = spawn(process.env.PYTHON_BIN || "python", ["-c", serveDashboard], {
    env: {...process.env, USAGE_UPSTREAM: gateway, USAGE_TENANTS: "embedding",
      CLIPROXY_MANAGEMENT_KEY: "test-embedding-board", USAGE_SNAPSHOT_DIR: join(runtime, "board"),
      PYTHONDONTWRITEBYTECODE: "1"},
    stdio: ["ignore", "pipe", "inherit"], windowsHide: true,
  });
  dashboard.on("error", error => { processError = error; });
  dashboard.stdout.on("data", chunk => { dashboardPort = Number(String(chunk).trim()); });
  const home = "http://127.0.0.1:" + await until("dashboard bind", () => dashboardPort);
  const data = await until("dashboard snapshot", async () => {
    const response = await fetch(home + "/api/usage" + query + "&period=today");
    return response.ok && response.json();
  }, 45000);
  if (data.billing_unit !== "CNY" || !JSON.stringify(data).includes("0.0005439")) {
    throw new Error("Dashboard snapshot is missing the exact CNY charge");
  }
  await call("Page.navigate", {url: home});
  await click("button", /已扣金额.*CNY|Billed amount.*CNY/i);
  await until("dashboard displays sub-cent CNY", () => evaluate(
    "document.body.innerText.includes('0.0005439 CNY')"));
  await screenshot("payg-dashboard");
  console.log("Dashboard displays 0.0005439 CNY");
} finally {
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({id: 99999, method: "Browser.close"}));
  socket?.close();
  await Promise.race([new Promise(resolve => chrome.once("exit", resolve)), pause(1500)]);
  if (chrome.exitCode === null) chrome.kill();
  dashboard?.kill();
}
