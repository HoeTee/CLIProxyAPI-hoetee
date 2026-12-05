import {spawn} from "node:child_process";
import {readFile, writeFile} from "node:fs/promises";
import {join} from "node:path";
import {setTimeout as delay} from "node:timers/promises";

const [gateway, runtime] = process.argv.slice(2);
const profile = join(runtime, "video-browser");
const chrome = spawn(process.env.CHROME_BIN || "chromium", [
  "--headless=new", "--disable-gpu", "--disable-background-networking",
  "--no-first-run", "--disable-breakpad", "--disable-crash-reporter",
  "--remote-debugging-port=0", "--remote-allow-origins=*",
  "--user-data-dir=" + profile, "about:blank",
], {stdio: "ignore", windowsHide: true});
let launchError;
let socket;
chrome.on("error", error => { launchError = error; });

async function waitFor(label, check) {
  const deadline = Date.now() + 15000;
  while (Date.now() < deadline) {
    if (launchError) throw launchError;
    if (await check()) return;
    await delay(100);
  }
  throw new Error("Timed out waiting for " + label);
}

try {
  let port;
  await waitFor("browser", async () => {
    const active = await readFile(join(profile, "DevToolsActivePort"), "utf8").catch(() => "");
    port = active.split("\n")[0];
    return port;
  });
  const tabs = await (await fetch("http://127.0.0.1:" + port + "/json/list")).json();
  socket = new WebSocket(tabs.find(tab => tab.type === "page").webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener("open", resolve, {once: true});
    socket.addEventListener("error", reject, {once: true});
  });
  let sequence = 0;
  const calls = new Map();
  socket.addEventListener("message", ({data}) => {
    const response = JSON.parse(data);
    const pending = calls.get(response.id);
    if (!pending) return;
    calls.delete(response.id);
    if (response.error) pending.reject(new Error(response.error.message));
    else pending.resolve(response.result);
  });
  const call = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++sequence;
    calls.set(id, {resolve, reject});
    socket.send(JSON.stringify({id, method, params}));
  });
  const evaluate = async expression => {
    const res = await call("Runtime.evaluate", {expression, returnByValue: true});
    if (res.exceptionDetails) throw new Error(res.exceptionDetails.exception?.description || res.exceptionDetails.text);
    return res.result.value;
  };
  const set = (selector, text) => evaluate(`(() => {
    const element = document.querySelector(${JSON.stringify(selector)});
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), "value").set.call(element, ${JSON.stringify(text)});
    element.dispatchEvent(new Event(element.matches("select") ? "change" : "input", {bubbles: true}));
  })()`);
  const click = (selector, pattern) => waitFor(pattern, () => evaluate(`(() => {
    const button = [...document.querySelectorAll(${JSON.stringify(selector)})].find(element =>
      element.getClientRects().length && !element.disabled && ${pattern}.test((element.getAttribute('aria-label') || element.textContent).trim()));
    if (!button) return false;
    button.click();
    return true;
  })()`));
  await call("Page.navigate", {url: gateway + "/management.html"});
  await waitFor("login", () => evaluate("!!document.querySelector('input[type=password]')"));
  await set("input[type=password]", "fixture-admin");
  await click("button", /login|sign in|登录|登入/i);
  await waitFor("provider workbench", () => evaluate("!!document.querySelector('a[href*=ai-providers]')"));
  await evaluate("location.hash = '/ai-providers'");
  await click("aside button", /Volcengine Ark|火山方舟 Ark/i);
  const connection = '[data-ark-resources] section[aria-label="video-fixture"]';
  await click(connection + " button", /^(添加模型|Add model)$/i);
  await waitFor("model category", () => evaluate("!!document.querySelector('[data-ark-category=video]')"));
  await evaluate("document.querySelector('[data-ark-category=video]').click()");
  await waitFor("operation editor", () => evaluate("!!document.querySelector('option[value=video-generation]')"));
  await set("[data-ark-alias]", "browser-video");
  await click("[role=dialog] button[type=submit]", /^(创建|Create)$/i);
  const model = '[data-ark-model="studio-browser-video"]';
  await click(model + " button", /^(测试模型|Test model)$/i);
  await waitFor("video probe", () => evaluate("!!document.querySelector('[data-ark-model-probe] textarea')"));
  await set("[data-ark-model-probe] textarea", "browser fixture");
  await click("[data-ark-model-probe] button", /Create video task|创建视频任务/i);
  await waitFor("video receipt", () => evaluate("document.querySelector('[data-ark-model-probe] input')?.value.startsWith('cgt-')"));
  await click("[data-ark-model-probe] button", /Check task|查询任务/i);
  await waitFor("queued probe response", () => evaluate("document.querySelector('[data-ark-model-probe]').innerText.includes('queued')"));
  if (process.env.ARK_EVIDENCE_DIR) {
    const shot = await call("Page.captureScreenshot", {format: "png"});
    await writeFile(join(process.env.ARK_EVIDENCE_DIR, "video-probe.png"), Buffer.from(shot.data, "base64"));
  }
  console.log(await call("Browser.getVersion").then(value => value.product) + " saved studio-browser-video and displayed the queued Ark task.");
} finally {
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({id: 99999, method: "Browser.close"}));
  socket?.close();
  await Promise.race([new Promise(resolve => chrome.once("exit", resolve)), delay(1500)]);
  if (chrome.exitCode === null) chrome.kill();
}
