import {spawn} from "node:child_process";
import {readFile, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {setTimeout as pause} from "node:timers/promises";

const [gateway, runtime] = process.argv.slice(2);
const provider = "openai-compatible-ark-fixture";
const chrome = spawn(process.env.CHROME_BIN || (process.platform === "win32" ? "chrome.exe" : "chromium"), [
  "--headless=new", "--disable-gpu", "--disable-background-networking", "--no-first-run",
  "--disable-breakpad", "--disable-crash-reporter",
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
let dashboard;
let dashboardPort;
let processError;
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
  const value = (selector, text) => evaluate(`
    (() => {
      const element = document.querySelector(${JSON.stringify(selector)});
      const descriptor = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value");
      descriptor.set.call(element, ${JSON.stringify(text)});
      element.dispatchEvent(new Event(element.tagName === "SELECT" ? "change" : "input", {bubbles: true}));
    })()`);

  const login = async () => {
    await until("management login", () => evaluate("!!document.querySelector('input[type=password]')"));
    await value("input[type=password]", "fixture-admin");
    await click("button", /login|sign in|登录|登入/i);
    await until("management authenticated", () => evaluate("!!document.querySelector('a[href*=ai-providers]')"));
  };
  const screenshot = async name => {
    if (!process.env.ARK_EVIDENCE_DIR) return;
    const result = await call("Page.captureScreenshot", {format: "png"});
    await writeFile(join(process.env.ARK_EVIDENCE_DIR, name + ".png"), Buffer.from(result.data, "base64"));
  };

  await call("Page.navigate", {url: gateway + "/management.html"});
  await login();
  await evaluate("location.hash = '/ai-providers'");
  const readCompatibility = async () => {
    const response = await fetch(gateway + "/v0/management/openai-compatibility", {headers: {authorization: "Bearer fixture-admin"}});
    return (await response.json())["openai-compatibility"];
  };
  const closeSheet = () => click("[role=dialog] button", /^(取消|Cancel)$/i);
  const selectArk = () => click("aside button", /Volcengine Ark|火山方舟 Ark/i);
  const model = '[data-ark-model="design-seedream"]';
  const fixture = "[data-ark-resources] section[aria-label='ark-fixture']";
  await click("aside button", /OpenAI 兼容|OpenAI Compatible|OpenAI Compatibility/i);
  await until("ordinary compatibility provider", () => evaluate(
    "document.body.innerText.includes('ordinary-fixture') && !document.body.innerText.includes('ark-fixture')"));
  await selectArk();
  await until("Ark selected and models displayed in resource panel", () => evaluate(
    '!!document.querySelector(' + JSON.stringify(model) + ') && /Volcengine Ark|火山方舟 Ark/.test(document.querySelector("aside button[aria-current=page]")?.textContent || "") && !document.body.innerText.includes("ordinary-fixture")'));
  const assertNoTopCard = async () => {
    if (!await evaluate(`!document.querySelector('section[aria-label="图片生成"],section[aria-label="Image generation"]') &&
      !/Add Ark Seedream|添加 Ark Seedream/.test(document.body.innerText)`)) {
      throw new Error("The retired image card is still present");
    }
  };
  await assertNoTopCard();
  await screenshot("ark-workbench-desktop");
  await click("button", /^(新建|New)$/i);
  await until("create picker includes Ark", () => evaluate(
    "/Volcengine Ark|火山方舟 Ark/.test(document.querySelector('option[value=ark-agent-plan]')?.textContent || '')"));
  await value(".console-provider-picker select", "ark-agent-plan");
  await until("Ark create form", () => evaluate("!!document.querySelector('form.console-provider-editor input[type=url]')"));
  await value("form.console-provider-editor > label:first-child input", "browser-empty-ark");
  await value("form.console-provider-editor input[type=password]", "fixture-unused");
  await value("form.console-provider-editor fieldset input", "browser-empty-plan");
  await click("[role=dialog] button[type=submit]", /^(创建|Create)$/i);
  await until("empty Ark connection saved", async () => (await readCompatibility()).some(entry =>
    entry.name === "browser-empty-ark" && entry.protocol === "ark-agent-plan" && !entry.models?.length));
  const newConnection = "[data-ark-resources] section[aria-label=browser-empty-ark]";
  await click(newConnection + " button", /^(添加模型|Add model)$/i);
  await until("Ark add-model editor", () => evaluate("!!document.querySelector('[data-ark-model-editor]')"));
  await value("[data-ark-model-editor] > label:nth-of-type(3) input", "browser-extra-seedream");
  await click("[role=dialog] button[type=submit]", /^(保存|Save)$/i);
  await until("added model visible", () => evaluate("!!document.querySelector('[data-ark-model=browser-extra-seedream]')"));

  await click(fixture + " button", /^(编辑连接|Edit connection)$/i);
  await until("connection editor has its saved URL", () => evaluate(
    "document.querySelector('form.console-provider-editor input[type=url]')?.value.includes('/api/plan/v3')"));
  await closeSheet();
  await until("connection sheet closes", () => evaluate("!document.querySelector('form.console-provider-editor')"));
  await click(fixture + " button", /^(编辑连接|Edit connection)$/i);
  await value("form.console-provider-editor input[type=number]", "300");
  await click("[role=dialog] button[type=submit]", /^(保存|Save)$/i);
  await until("connection save preserves model and allocation", async () => (await readCompatibility()).some(entry =>
    entry["provider-id"] === provider && entry.models[0].alias === "seedream" &&
    entry["ark-plan"]["snapshot-ttl-seconds"] === 300 && entry["ark-plan"]["monthly-allocations"].designer === "600"));

  await click(model + " button", /^(测试模型|Test model)$/i);
  await until("Ark test sheet", () => evaluate("!!document.querySelector('[role=dialog] [data-ark-model-probe]')"));
  await click("button", /Check catalog|查询目录/i);
  await until("catalog rejects", () => evaluate("document.body.innerText.includes('HTTP 401')"));
  await value("[data-ark-model-probe] input", "fixture browser probe");
  await click("button", /Generate test image|测试生图/i);
  await until("separate catalog and generation states", () => evaluate(
    "document.body.innerText.includes('HTTP 401') && document.body.innerText.includes('HTTP 200') && !!document.querySelector('[data-ark-model-probe] a[href=\"https://fixture.invalid/generated.png\"]')"));
  await closeSheet();
  await until("focus restored to model test", () => evaluate(
    "document.activeElement?.closest('[data-ark-model]')?.dataset.arkModel === 'design-seedream'"));
  await click(model + " button", /^(编辑模型|Edit model)$/i);
  await value("[data-ark-model-editor] > label:nth-of-type(3) input", "cancelled-seedream");
  await closeSheet();
  await click("button", /discard|放弃|丢弃/i);
  await until("model changes discarded", () => evaluate("!document.querySelector('[data-ark-model-editor]')"));
  if ((await readCompatibility()).find(entry => entry["provider-id"] === provider).models[0].alias !== "seedream") {
    throw new Error("Cancelled alias was saved");
  }
  await click(model + " button", /^(编辑模型|Edit model)$/i);
  await value("[data-ark-model-editor] > label:nth-of-type(3) input", "browser-seedream");
  await click("[role=dialog] button[type=submit]", /^(保存|Save)$/i);
  await until("model saved and read back", async () => (await readCompatibility()).some(entry =>
    entry["provider-id"] === provider && entry.prefix === "design" &&
    entry.models[0].alias === "browser-seedream" && entry.models[0].operations[0] === "image-generation" &&
    entry["api-key-entries"].length === 2 && entry["ark-plan"]["monthly-allocations"].designer === "600"));
  await until("saved public alias visible", () => evaluate("document.body.innerText.includes('design-browser-seedream')"));
  await call("Emulation.setDeviceMetricsOverride", {width: 390, height: 844, deviceScaleFactor: 1, mobile: false});
  await assertNoTopCard();
  await evaluate("document.querySelector('[data-ark-model=design-browser-seedream]').scrollIntoView({block:'center'})");
  await screenshot("ark-workbench-narrow");
  await click('[data-ark-model="design-browser-seedream"] button', /^(编辑模型|Edit model)$/i);
  await until("narrow Sheet and saved alias fit viewport", () => evaluate(`
    (() => {
      const dialog = document.querySelector('[role=dialog]');
      const bounds = dialog?.getBoundingClientRect();
      return bounds && bounds.left >= -1 && bounds.right <= innerWidth + 1 && bounds.width >= 380 &&
        [...dialog.querySelectorAll('input')].some(input => input.value === 'browser-seedream') &&
        [...dialog.querySelectorAll('button[type=submit]')].some(button => button.getBoundingClientRect().bottom <= innerHeight + 1);
    })()`));
  await screenshot("ark-model-sheet-narrow");
  await closeSheet();
  await call("Emulation.setDeviceMetricsOverride", {width: 1280, height: 960, deviceScaleFactor: 1, mobile: false});
  await click(fixture + " a", /Manage AFP allocations|管理 AFP 分配/i);
  await until("Ark quotas", () => evaluate("document.querySelector('[data-ark-snapshot]')?.dataset.arkSnapshot === 'fresh'"));
  await until("Ark quota and rate", () => evaluate(
    "document.body.innerText.includes('60 AFP') && /12,?000/.test(document.body.innerText)"));
  await click("button", /^(同步官方费率|Sync official rates)$/i);
  await until("official rate sync from quotas", () => evaluate(
    "/官方费率已同步|Official rates synchronized/.test(document.body.innerText)"));
  await click("button", /^(刷新额度|Refresh quota)$/i);
  await until("manual refresh succeeded", () => evaluate("/This refresh succeeded|本次刷新成功/.test(document.body.innerText)"));
  const snapshot = await evaluate("document.querySelector('[data-ark-snapshot]').textContent");
  await fetch(gateway + "/ark-fixture/management-failure?enabled=1", {method: "POST"});
  await click("button", /^(刷新额度|Refresh quota)$/i);
  await until("manual auth failure with fresh snapshot", () => evaluate(
    "/This refresh failed|本次刷新失败/.test(document.body.innerText) && document.body.innerText.includes('HTTP 401')"));
  if (snapshot !== await evaluate("document.querySelector('[data-ark-snapshot]').textContent")) {
    throw new Error("Failed refresh modified the previous successful snapshot");
  }
  await screenshot("ark-refresh-failed-fresh-snapshot");
  await fetch(gateway + "/ark-fixture/management-failure", {method: "POST"});
  await click("button", /^(刷新额度|Refresh quota)$/i);
  await until("manual refresh recovered", () => evaluate("/This refresh succeeded|本次刷新成功/.test(document.body.innerText)"));
  const q = "tr[data-client=designer]";
  await until("quota user rows", () => evaluate("!!document.querySelector('tr[data-client=designer]')"));
  await value("section[aria-label='月度 AFP 分配'] select,section[aria-label='Monthly AFP allocations'] select", "elsewhere");
  await until("tenant filter", () => evaluate("!document.querySelector('tr[data-client=designer]') && !!document.querySelector('tr[data-client=neighbor]')"));
  await value("section[aria-label='月度 AFP 分配'] select,section[aria-label='Monthly AFP allocations'] select", "studio");
  const allocation = async (amount, expected) => {
    await click(q + " button", /Edit allocation|编辑分配/i);
    await until("allocation editor", () => evaluate("!!document.querySelector('form[data-ark-allocation-editor] input')"));
    await value("form[data-ark-allocation-editor] input", amount);
    await click("form[data-ark-allocation-editor] button[type=submit]", /Save allocation|保存分配/i);
    await until("allocation saved and rendered", () => evaluate(
      `!document.querySelector('form[data-ark-allocation-editor]') && ${expected}.test(document.querySelector('${q}')?.children[2]?.textContent || '')`));
  };
  const generate = async () => fetch(gateway + "/v1/images/generations", {
    method: "POST", headers: {authorization: "Bearer fixture-designer", "content-type": "application/json"},
    body: JSON.stringify({model: "design-browser-seedream", prompt: "browser public alias", n: 1}),
  });
  await allocation("0", /^0 AFP$/);
  let image = await generate();
  if (image.status !== 429 || !(await image.text()).includes("ark_allocation_exhausted")) throw new Error("Zero allocation did not block the public alias");
  await allocation("", /Unallocated|未分配/);
  image = await generate();
  if (image.status !== 403 || !(await image.text()).includes("ark_allocation_missing")) throw new Error("Unset allocation did not block the public alias");
  await allocation("600.000000001", /600[.,]000000001 AFP/);
  await call("Page.reload");
  await login();
  await click("a", /^(额度与分配|Quotas and allocations)$/i);
  await click("button", /^ark-fixture$/i);
  await until("fractional amount survives reopening", () => evaluate(
    `/600[.,]000000001 AFP/.test(document.querySelector('${q}')?.textContent || '')`));
  await evaluate(`document.querySelector('${q}').scrollIntoView({block: 'center'})`);
  await screenshot("ark-allocation-readback");
  image = await generate();
  if (image.status !== 200 || !(await image.text()).includes("https://fixture.invalid/generated.png")) {
    throw new Error("The public alias did not generate an image after the allocation save");
  }
  console.log("Ark Workbench passed desktop and narrow checks, catalog rejection and independent inference, model cancel and save, retained quota after HTTP 401, and one public alias generation.");
  // The report queries send their cutoff to the gateway at whole-second precision.
  const requestSecond = Math.floor(Date.now() / 1000);
  await until("report cutoff includes the request", () => Math.floor(Date.now() / 1000) > requestSecond);
  const historyPath = "/usage-history?provider=" + encodeURIComponent(provider) + "&tenant=studio&metric=charged";
  await evaluate("location.hash = " + JSON.stringify(historyPath));
  await until("usage history displays the designer's AFP", () => evaluate(`
    [...document.querySelectorAll('.tenant-rank-row')].some(row =>
      row.textContent.includes('designer') && row.textContent.includes('60 AFP'))`));
  await evaluate("document.querySelector('.tenant-rank-row').scrollIntoView({block:'center'})");
  await screenshot("ark-usage-history");
  console.log("Usage History displays the designer's 60 AFP under the same provider and tenant.");
  await call("Page.navigate", {url: "about:blank"});

  dashboard = spawn(process.env.PYTHON_BIN || "python", ["-c", startDashboard], {
    env: {...process.env, USAGE_UPSTREAM: gateway, USAGE_TENANTS: "studio", CLIPROXY_MANAGEMENT_KEY: "fixture-board",
      USAGE_SNAPSHOT_DIR: join(runtime, "snapshots"), PYTHONDONTWRITEBYTECODE: "1"},
    stdio: ["ignore", "pipe", "inherit"], windowsHide: true,
  });
  dashboard.on("error", error => { processError = error; });
  dashboard.stdout.on("data", chunk => { dashboardPort = Number(String(chunk).trim()); });

  const portDashboard = await until("dashboard bind", () => dashboardPort);
  const home = "http://127.0.0.1:" + portDashboard;
  const query = "?provider=" + encodeURIComponent(provider) + "&tenant=studio";
  const data = await until("dashboard snapshot", async () => {
    const response = await fetch(home + "/api/usage" + query + "&period=today");
    return response.ok && response.json();
  }, 45000);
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
  await screenshot("dashboard-afp");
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
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({id: 99999, method: "Browser.close"}));
  socket?.close();
  await Promise.race([new Promise(resolve => chrome.once("exit", resolve)), pause(1500)]);
  if (chrome.exitCode === null) chrome.kill();
  dashboard?.kill();
}
