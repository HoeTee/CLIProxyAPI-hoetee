import {spawn} from "node:child_process";
import {readFile, writeFile} from "node:fs/promises";
import {join, resolve} from "node:path";
import {setTimeout as pause} from "node:timers/promises";

const [gateway, runtime] = process.argv.slice(2);
const chrome = spawn(process.env.CHROME_BIN || (process.platform === "win32" ? "chrome.exe" : "chromium"), [
  "--headless=new", "--disable-gpu", "--disable-background-networking", "--no-first-run",
  "--disable-breakpad", "--disable-crash-reporter",
  "--remote-debugging-port=0", "--remote-allow-origins=*",
  "--user-data-dir=" + join(runtime, "chrome"), "about:blank",
], {stdio: "ignore", windowsHide: true});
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
    await value("input[type=password]", "audio-fixture-admin");
    await click("button", /login|sign in|登录|登入/i);
    await until("management authenticated", () => evaluate("!!document.querySelector('a[href*=ai-providers]')"));
  };
  const screenshot = async name => {
    if (!process.env.ARK_AUDIO_EVIDENCE_DIR) return;
    const result = await call("Page.captureScreenshot", {format: "png"});
    await writeFile(join(process.env.ARK_AUDIO_EVIDENCE_DIR, name + ".png"), Buffer.from(result.data, "base64"));
  };

  await call("Page.navigate", {url: gateway + "/management.html"});
  await login();
  await evaluate("location.hash = '/ai-providers'");
  await click("aside button", /Volcengine Ark|火山方舟 Ark/i);
  const connection = "[data-ark-resources] section[aria-label=ark-voice-fixture]";
  const dialog = "[role=dialog]";
  const add = async (operation, alias) => {
    await click(connection + " button", /^(添加模型|Add model)$/i);
    await until("model editor", () => evaluate("!!document.querySelector('[data-ark-model-editor]')"));
    await value("[data-ark-model-editor] select", operation);
    await value("[data-ark-model-editor] > label:nth-of-type(3) input", alias);
    await click(dialog + " button[type=submit]", /^(保存|Save)$/i);
    await until("saved model " + alias, () => evaluate(`!!document.querySelector('[data-ark-model=lab-${alias}]')`));
  };
  await add("speech", "tts");
  await add("transcription", "asr");
  await add("realtime-audio", "live");
  await value("[data-ark-resources] .console-toolbar select", "audio");
  await screenshot("audio-resources");
  const openProbe = async alias => {
    await click(`[data-ark-model=lab-${alias}] button`, /^(测试模型|Test model)$/i);
    await until("test panel " + alias, () => evaluate("!!document.querySelector('[data-ark-model-probe]')"));
  };
  const closeProbe = async alias => {
    await click(dialog + " button", /^(取消|关闭|Cancel|Close)$/i);
    await until("probe closed", () => evaluate("!document.querySelector('[data-ark-model-probe]')"));
    await until("restored focus", () => evaluate(`document.activeElement?.closest('[data-ark-model]')?.dataset.arkModel === 'lab-${alias}'`));
  };
  await openProbe("tts");
  const sampleText = (await readFile(resolve("test/fixtures/ark_audio/sample.txt"), "utf8")).trim();
  await value("[data-ark-model-probe] textarea", sampleText);
  await click(dialog + " button", /测试合成|Synthesize test audio/i);
  await until("browser decoded synthesized WAV", () => evaluate(`(() => {
    const audio = document.querySelector('[data-ark-model-probe] audio');
    return audio?.readyState >= 1 && audio.duration > 0 && /Billable characters|计费字符数/.test(document.querySelector('[data-ark-model-probe]').innerText);
  })()`));
  await screenshot("audio-speech-probe");
  await closeProbe("tts");
  for (const alias of ["asr", "live"]) {
    if (alias === "live") {
      await call("Emulation.setDeviceMetricsOverride", {width: 390, height: 844, deviceScaleFactor: 1, mobile: false});
    }
    await openProbe(alias);
    await until("WAV input", () => evaluate("!!document.querySelector('[data-ark-model-probe] input[type=file]')"));
    const {root} = await call("DOM.getDocument");
    const {nodeId} = await call("DOM.querySelector", {nodeId: root.nodeId, selector: "[data-ark-model-probe] input[type=file]"});
    await call("DOM.setFileInputFiles", {nodeId, files: [resolve("test/fixtures/ark_audio/sample.wav")]});
    await click(dialog + " button", /测试转写|Transcribe test audio/i);
    await until("terminal text and duration", () => evaluate(`(() => {
      const text = document.querySelector('[data-ark-model-probe]').innerText;
      return text.includes('语音验收通过') && text.includes('73 ms');
    })()`));
    await screenshot(alias === "live" ? "audio-realtime-narrow" : "audio-transcription-probe");
    await closeProbe(alias);
  }
  const response = await fetch(gateway + "/v0/management/ark-upstreams/openai-compatible-ark-voice-fixture/allocations/voice-user", {
    method: "PATCH",
    headers: {authorization: "Bearer audio-fixture-admin", "content-type": "application/json"},
    body: JSON.stringify({expected_allocation: "10", allocation: "10"}),
  });
  if (!response.ok) throw new Error("Browser-saved models did not reload");
  console.log("Saved three voice operations from the provider Sheet, decoded the WAV, and verified each transcript and focus restoration.");
} finally {
  if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({id: 99999, method: "Browser.close"}));
  socket?.close();
  await Promise.race([new Promise(resolve => chrome.once("exit", resolve)), pause(1500)]);
  if (chrome.exitCode === null) chrome.kill();
}
