const assert = require("node:assert/strict");
const {execFileSync} = require("node:child_process");
const {mkdirSync, readFileSync, writeFileSync} = require("node:fs");
const path = require("node:path");
const {chromium} = require("playwright");

const root = path.resolve(process.argv[2]);
const compose = path.join(__dirname, "compose.yaml");
const project = process.argv[3];
const {gateway, board} = JSON.parse(readFileSync(path.join(root, "ports.json")));
const keys = JSON.parse(readFileSync(path.join(root, "login.json")));
const evidence = path.join(root, "evidence");
const base = "http://127.0.0.1:" + gateway;
const boardBase = "http://127.0.0.1:" + board;
const mgmt = "/v0/management";
const wav = readFileSync(path.join(__dirname, "../ark_audio/sample.wav"));
const transcript = "语音验收通过";
mkdirSync(evidence, {recursive: true});

function composeRun(...args) {
  execFileSync("docker", ["compose", "--project-directory", root, "--env-file", path.join(root, "preview.env"),
    "-p", project, "-f", compose, ...args], {stdio: "pipe"});
}

async function request(route, {method = "GET", body, key = keys.client, status = 200, headers = {}} = {}) {
  if (key) headers = {...headers, Authorization: "Bearer " + key};
  if (body && !(body instanceof FormData)) {
    headers = {...headers, "Content-Type": "application/json"};
    body = JSON.stringify(body);
  }
  const url = route.startsWith("http") ? route : base + route;
  const response = await fetch(url, {method, body, headers, signal: AbortSignal.timeout(15000)});
  assert.equal(response.status, status, method + " " + new URL(url).pathname);
  return response;
}

async function ready() {
  for (let attempt = 0; attempt < 40; attempt++) {
    try {
      await request("/management/branding", {key: ""});
      await request(mgmt + "/build-info", {key: keys.admin});
      return;
    } catch (error) {
      if (attempt === 39) throw error;
      await new Promise(resolve => setTimeout(resolve, 500));
    }
  }
}

async function registrations() {
  const response = await request(mgmt + "/openai-compatibility", {key: keys.admin});
  return (await response.json())["openai-compatibility"];
}

function prepare(stage) {
  execFileSync("python", [path.join(__dirname, "fixture.py"), root, "prepare", stage], {stdio: "pipe"});
}

async function open(browser, width) {
  const page = await browser.newPage({viewport: {width, height: width < 500 ? 844 : 900},
    colorScheme: width < 500 ? "dark" : "light", reducedMotion: "reduce"});
  await page.addInitScript(() => localStorage.setItem("cli-proxy-language", JSON.stringify({state: {language: "en"}, version: 0})));
  await page.goto(base + "/management.html");
  const key = page.locator("[name=cpa-management-key]");
  await key.fill(keys.admin);
  await key.press("Enter");
  if (width < 500) await page.getByRole("button", {name: "Expand sidebar"}).click();
  await page.locator('.sidebar a[href="#/ai-providers"]').click();
  await page.getByRole("button", {name: /^Volcengine Ark/}).waitFor();
  return page;
}

async function shot(page, label) {
  await page.screenshot({path: path.join(evidence, label + ".png"), animations: "disabled"});
}

async function focusReturned(trigger) {
  await trigger.evaluate(node => {
    if (node === document.activeElement) return;
    return new Promise((resolve, reject) => {
      node.addEventListener("focus", resolve, {once: true});
      setTimeout(() => reject(Error("Focus did not return to the trigger")), 3000);
    });
  });
}

async function browserFlow() {
  const browser = await chromium.launch({channel: "msedge"});
  try {
    const desktop = await open(browser, 1440);
    const phone = await open(browser, 390);
    for (const [page, label] of [[desktop, "desktop"], [phone, "phone"]]) {
      await page.getByRole("button", {name: /^OpenAI Compatible/}).click();
      await page.getByText("preview-chat", {exact: true}).first().waitFor();
      await shot(page, label + "-openai");
      const ark = page.getByRole("button", {name: /^Volcengine Ark/});
      await ark.click();
      await ark.locator('img[src^="data:image/svg+xml;base64,"]').waitFor({state: "attached"});
      assert.match(await ark.innerText(), /0\s*\/\s*0/);
      assert.equal(await page.getByRole("button", {name: "Add Ark connection"}).count(), 0);
      await shot(page, label + "-ark-empty");
      for (const family of ["Image", "Embeddings", "Video", "Audio"]) {
        await page.locator("[data-ark-toolbar]").getByRole("button", {name: "Model category"}).click();
        await page.getByText(family, {exact: true}).last().click();
        const trigger = page.locator("[data-ark-toolbar]").getByRole("button", {name: "Add model"});
        await trigger.focus();
        await trigger.press("Enter");
        const sheet = page.getByRole("dialog");
        assert.equal(await sheet.getByRole("button", {name: family, exact: true}).getAttribute("aria-pressed"), "true");
        await sheet.getByLabel("API Key", {exact: true}).waitFor();
        assert.equal(await sheet.locator("input[type=password]").count(), 1);
        assert.equal(await sheet.getByText(/Personal Large|Account binding ID|Read-only AK|Read-only SK|Quota snapshot TTL|Missing or stale quota/).count(), 0);
        await shot(page, label + "-ark-" + family.toLowerCase() + "-sheet");
        await page.keyboard.press("Escape");
        await sheet.waitFor({state: "hidden"});
        await focusReturned(trigger);
      }
      const create = page.getByRole("button", {name: "New", exact: true});
      await create.click();
      await page.locator(".console-provider-picker select").selectOption("ark-agent-plan");
      const sheet = page.getByRole("dialog");
      assert.equal(await sheet.locator("[data-ark-category]:not([data-ark-category=''])").count(), 4);
      await shot(page, label + "-ark-global-new");
      await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
      await sheet.waitFor({state: "hidden"});
      await focusReturned(create);
    }

    async function add(family, alias, options = {}) {
      await desktop.locator("[data-ark-toolbar]").getByRole("button", {name: "Add model"}).click();
      const sheet = desktop.getByRole("dialog");
      await sheet.locator('[data-ark-category="' + family + '"]').click();
      if (options.operation) await sheet.getByLabel("Operation", {exact: true}).selectOption(options.operation);
      if (options.name) {
        await sheet.getByLabel("Name", {exact: true}).fill(options.name);
        await sheet.getByLabel("Base URL", {exact: true}).fill(options.url);
        await sheet.getByLabel("API Key", {exact: true}).fill(keys[options.key]);
      }
      await sheet.locator("[data-ark-alias]").fill(alias);
      if (options.name && family === "image") {
        await sheet.locator('[data-ark-category="embedding"]').click();
        await sheet.locator("[data-ark-alias]").fill("draft-vector");
        await sheet.locator('[data-ark-category="image"]').click();
        assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), alias);
        assert.equal(await sheet.getByLabel("Base URL", {exact: true}).inputValue(), options.url);
        assert.ok(await sheet.getByLabel("API Key", {exact: true}).inputValue() === keys[options.key], "API key draft was retained");
        await shot(desktop, "desktop-ark-image-draft");
      }
      await sheet.locator("button[type=submit]").click();
      await sheet.waitFor({state: "hidden"});
      await desktop.locator('[data-ark-model="' + alias + '"]').waitFor();
    }

    await add("image", "design-seedream", {name: "preview-plan", url: "http://127.0.0.1:19999/api/plan/v3", key: "plan"});
    prepare("image");
    let prior;
    for (let attempt = 0; attempt < 20; attempt++) {
      prior = (await registrations()).find(entry => entry.name === "preview-plan");
      if (prior?.["api-key-entries"]?.length === 2 && prior["ark-plan"]["snapshot-ttl-seconds"] === 777) break;
      await new Promise(resolve => setTimeout(resolve, 100));
    }
    assert.equal(prior?.["api-key-entries"]?.length, 2, "fixture prepared both credentials");
    const connection = desktop.getByRole("region", {name: "preview-plan", exact: true});
    const edit = connection.getByRole("button", {name: "Edit connection"});
    await edit.click();
    const sheet = desktop.getByRole("dialog");
    const masked = sheet.getByLabel("API Key", {exact: true});
    assert.ok(await masked.getAttribute("readonly") !== null);
    assert.ok(await masked.inputValue() !== keys.plan, "saved API key is masked");
    await sheet.getByLabel("Name", {exact: true}).fill("preview-plan-edited");
    await sheet.locator("button[type=submit]").click();
    await sheet.waitFor({state: "hidden"});
    const edited = desktop.getByRole("region", {name: "preview-plan-edited", exact: true});
    await edited.getByRole("button", {name: "Edit connection"}).click();
    await sheet.getByRole("button", {name: "Replace API key"}).click();
    await sheet.getByLabel("API Key", {exact: true}).fill(keys["plan-replacement"]);
    await sheet.locator("button[type=submit]").click();
    await sheet.waitFor({state: "hidden"});
    const updated = (await registrations()).find(entry => entry["provider-id"] === prior["provider-id"]);
    assert.ok(updated["api-key-entries"][0]["api-key"] === keys["plan-replacement"], "primary credential changed");
    assert.ok(updated["api-key-entries"][0].weight === 3 &&
      ["api-key", "weight", "proxy-url"].every(field => updated["api-key-entries"][1][field] === prior["api-key-entries"][1][field]), "credential metadata survived");
    assert.deepEqual(updated["ark-plan"], prior["ark-plan"]);

    await add("embedding", "vector-text", {name: "preview-payg", url: "http://127.0.0.1:19999/api/v3", key: "payg"});
    await add("embedding", "vector-joint", {operation: "multimodal-embeddings"});
    await add("video", "studio-render");
    await add("audio", "lab-tts");
    await add("audio", "lab-asr", {operation: "transcription"});
    await add("audio", "lab-live", {operation: "realtime-audio"});
    prepare("all");

    const row = desktop.locator('[data-ark-model="lab-live"]');
    const modelEdit = row.getByRole("button", {name: "Edit model"});
    await modelEdit.click();
    await sheet.locator("[data-ark-alias]").fill("discarded");
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await desktop.getByRole("button", {name: /Discard/}).click();
    await sheet.waitFor({state: "hidden"});
    await focusReturned(modelEdit);
    await desktop.reload();
    await desktop.locator("[data-ark-toolbar]").waitFor();
    await modelEdit.click();
    assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), "lab-live");
    await shot(desktop, "desktop-ark-saved");
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await phone.reload();
    await phone.locator('[data-ark-model="lab-live"]').getByRole("button", {name: "Edit model"}).click();
    await shot(phone, "phone-ark-saved");
    console.log("Browser saved and read back all seven aliases, preserved settings and extra credentials, and restored focus.");
  } finally {
    await browser.close();
  }
}

async function realtime() {
  return new Promise((resolve, reject) => {
    const socket = new WebSocket(base.replace(/^http/, "ws") + "/v1/audio/realtime?model=lab-live&max_duration_ms=6000",
      {headers: {Authorization: "Bearer " + keys.client}});
    const timer = setTimeout(() => { socket.close(); reject(Error("Realtime fixture timed out")); }, 10000);
    const events = [];
    socket.addEventListener("message", ({data}) => {
      const event = JSON.parse(data);
      events.push(event);
      if (event.type === "session.ready") {
        socket.send(wav.subarray(44));
        socket.send(JSON.stringify({type: "finish"}));
      }
    });
    socket.addEventListener("error", () => { clearTimeout(timer); reject(Error("Realtime handshake failed")); });
    socket.addEventListener("close", ({code}) => {
      clearTimeout(timer);
      try {
        assert.equal(code, 1000);
        assert.ok(events.some(event => event.type === "transcript.partial"));
        const done = events.find(event => event.type === "transcript.done");
        assert.equal(done?.text, transcript);
        assert.equal(done?.duration_ms, 73);
        resolve();
      } catch (error) { reject(error); }
    });
  });
}

async function ioFlow() {
  const prior = (await registrations()).filter(entry => entry.protocol?.startsWith("ark-"));
  const post = (route, body, extra = {}) => request("/v1" + route, {method: "POST", body, ...extra});
  const image = await (await post("/images/generations", {model: "design-seedream", prompt: "白色陶瓷杯", n: 1, response_format: "url"})).json();
  assert.deepEqual(image.data.map(item => item.url), ["https://fixture.invalid/generated.png"]);
  console.log("Image returned exactly one URL.");
  const batch = await (await post("/embeddings", {model: "vector-text", input: ["beta", "alpha"], dimensions: 1024})).json();
  assert.deepEqual(batch.data.map(row => [row.index, row.embedding.length, row.embedding[0]]), [[0, 1024, -0.5], [1, 1024, 0.25]]);
  assert.equal(batch.usage.total_tokens, 18);
  const joint = await (await post("/embeddings/multimodal", {model: "vector-joint", instructions: "joint fixture",
    input: [{type: "text", text: "joint"}, {type: "image_url", image_url: {url: "https://fixture.invalid/image.png"}}]})).json();
  assert.equal(joint.data.embedding.length, 2048);
  assert.equal(joint.usage.prompt_tokens_details.image_tokens, 100);
  console.log("Text and multimodal vectors matched dimensions, order, and token data.");

  const videoBody = {model: "studio-render", resolution: "480p", duration: 4, content: [{type: "text", text: "树影在墙面上移动"}]};
  const videoPost = () => post("/video/tasks", videoBody, {status: 202, headers: {"Idempotency-Key": "ark-preview-video-01"}});
  const response = await videoPost();
  const {id} = await response.json();
  const location = response.headers.get("location");
  assert.equal(location, "/v1/video/tasks/" + id);
  assert.equal((await (await videoPost()).json()).id, id);
  composeRun("restart", "gateway");
  await ready();
  assert.equal((await (await videoPost()).json()).id, id);
  for (const result of await Promise.all(Array.from({length: 5}, () => request(location).then(response => response.json())))) {
    assert.equal(result.status, "succeeded");
    assert.equal(result.content.video_url, "https://fixture.invalid/video.mp4");
    assert.equal(result.usage.completion_tokens, 200000);
  }
  assert.equal((await (await request(location)).json()).settlement_status, "settled");
  console.log("Video retry survived gateway restart and concurrent terminal queries.");

  const speech = await post("/audio/speech", {model: "lab-tts", input: "你好，语音验收。", voice: "zh_female_vv_uranus_bigtts", response_format: "wav"});
  assert.match(speech.headers.get("content-type"), /^audio\/wav/);
  const audio = Buffer.from(await speech.arrayBuffer());
  assert.equal(audio.toString("ascii", 0, 4), "RIFF");
  assert.ok(audio.length > 44);
  writeFileSync(path.join(evidence, "synthesis.wav"), audio);
  const upload = new FormData();
  upload.append("model", "lab-asr");
  upload.append("response_format", "json");
  upload.append("file", new Blob([wav], {type: "audio/wav"}), "sample.wav");
  assert.equal((await (await post("/audio/transcriptions", upload)).json()).text, transcript);
  await realtime();
  console.log("Speech WAV, file transcription, and realtime partial and terminal events passed.");

  const chat = await (await post("/chat/completions", {model: "preview-chat", messages: [{role: "user", content: "ping"}]})).json();
  assert.equal(chat.choices[0].message.content, "fixture chat ok");
  const after = await registrations();
  const providers = [];
  for (const before of prior) {
    const provider = before["provider-id"];
    const plan = before.protocol === "ark-agent-plan";
    const unit = plan ? "AFP" : "CNY";
    const current = after.find(entry => entry["provider-id"] === provider);
    assert.ok(JSON.stringify(before["api-key-entries"]) === JSON.stringify(current["api-key-entries"]), "credentials persisted through restart");
    assert.deepEqual(before["ark-plan"] || before["ark-payg"], current["ark-plan"] || current["ark-payg"]);
    const params = new URLSearchParams({provider, tenant: "ark-preview", unit, billing_status: "settled"});
    const history = await (await request(mgmt + "/usage-history/requests?" + params, {key: keys.admin})).text();
    assert.match(history, /"client_id":"ark-reviewer"/);
    assert.match(history, /"tenant_id":"ark-preview"/);
    if (plan) {
      assert.equal((history.match(/"charged":"60"/g) || []).length, 1, "one Seedream charge");
      assert.equal((history.match(/"charged":"4600"/g) || []).length, 1, "one video charge");
      assert.match(history, /"charged":"0.945"/);
      assert.equal((history.match(/"charged":"0.009125"/g) || []).length, 2, "file and realtime charges");
    } else {
      assert.match(history, /"charged":"0.0000126"/);
      assert.match(history, /"image_tokens":100/);
    }
    const summary = await (await request("/v0/usage-board/usage-history/summary?" + params, {key: keys.board})).text();
    assert.match(summary, /"client_id":"ark-reviewer"/);
    assert.ok(summary.includes('"charged_by_unit":{"' + unit + '"'));
    providers.push(provider);
  }
  composeRun("restart", "board");
  for (const provider of providers) {
    const params = new URLSearchParams({period: "today", tenant: "ark-preview", provider});
    let report;
    for (let attempt = 0; attempt < 45; attempt++) {
      try {
        report = await (await request(boardBase + "/api/usage?" + params, {key: ""})).text();
        if (report.includes("ark-reviewer")) break;
      } catch {}
      await new Promise(resolve => setTimeout(resolve, 500));
    }
    assert.ok(report?.includes("ark-reviewer"), "independent board attributed usage to the fixture user");
  }
  console.log("Both billing units, one image and one video settlement, history, independent board, and ordinary chat passed.");
}

(async () => {
  await ready();
  if (process.argv[4] !== "io") await browserFlow();
  if (process.argv[4] !== "browser") await ioFlow();
})().catch(error => {
  let message = error.stack || String(error);
  for (const key of Object.values(keys)) message = message.replaceAll(key, "[redacted]");
  console.error(message);
  process.exitCode = 1;
});
