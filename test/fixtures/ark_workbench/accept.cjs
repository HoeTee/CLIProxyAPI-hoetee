const assert = require("node:assert/strict");
const {execFileSync} = require("node:child_process");
const {mkdirSync, readFileSync, writeFileSync} = require("node:fs");
const path = require("node:path");
const {chromium} = require("playwright");

const root = path.resolve(process.argv[2]);
const compose = path.join(__dirname, "compose.yaml");
const project = process.argv[3];
const {gateway, board} = JSON.parse(readFileSync(path.join(root, "ports.json")));
const candidate = readFileSync(path.join(root, "preview.env"), "utf8").match(/^ARK_SHA=(\S+)$/m)[1];
const keys = JSON.parse(readFileSync(path.join(root, "login.json")));
const evidence = path.join(root, "evidence");
const base = "http://127.0.0.1:" + gateway;
const boardBase = "http://127.0.0.1:" + board;
const mgmt = "/v0/management";
const wav = readFileSync(path.join(__dirname, "../ark_audio/sample.wav"));
const transcript = "语音验收通过";
const models = {
  "design-seedream": {operation: "image-generation", upstream: "doubao-seedream-5.0-flash", charge: "60"},
  "vector-text": {operation: "embeddings", upstream: "doubao-embedding-vision-251215", charge: "0.0000126"},
  "vector-joint": {operation: "multimodal-embeddings", upstream: "doubao-embedding-vision-251215", charge: "0.0001828"},
  "studio-render": {operation: "video-generation", upstream: "doubao-seedance-2.0", charge: "4600"},
  "lab-tts": {operation: "speech", upstream: "doubao-seed-tts-2.0", charge: "0.945"},
  "lab-asr": {operation: "transcription", upstream: "doubao-seed-asr-2.0", charge: "0.009125"},
  "lab-live": {operation: "realtime-audio", upstream: "doubao-seed-asr-2.0", charge: "0.009125"},
};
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
      const build = await (await request(mgmt + "/build-info", {key: keys.admin})).json();
      assert.equal(build.commit, candidate, "the fixture is calling the candidate checkout");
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

async function setAvailability(provider, alias, disabled) {
  const entry = (await registrations()).find(entry => entry["provider-id"] === provider);
  const updated = entry.models.map(model => model.alias === alias ? {...model, disabled} : model);
  await request(mgmt + "/openai-compatibility", {method: "PATCH", key: keys.admin,
    body: {provider_id: provider, expected_models: entry.models, value: {models: updated}}});
  const catalog = await (await request("/v1/models")).json();
  assert.equal(catalog.data.some(model => model.id === alias), !disabled, alias + " public inventory");
}

function prepare(stage) {
  execFileSync("python", [path.join(__dirname, "fixture.py"), root, "prepare", stage], {stdio: "pipe"});
}

async function open(browser, width) {
  const page = await browser.newPage({viewport: {width, height: width < 500 ? 844 : 900},
    colorScheme: width < 500 ? "dark" : "light", hasTouch: width < 500, reducedMotion: "reduce"});
  await page.addInitScript(() => localStorage.setItem("cli-proxy-language", JSON.stringify({state: {language: "en"}, version: 0})));
  await page.goto(base + "/management.html");
  const key = page.locator("[name=cpa-management-key]");
  const remember = page.getByRole("checkbox", {name: "Remember password", exact: true});
  await remember.press("Space");
  assert.ok(await remember.isChecked());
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

function modelRow(page, alias) {
  return page.locator('[data-ark-model="' + alias + '"]');
}

async function assertModelLayout(page, alias, upstream, label) {
  const row = modelRow(page, alias);
  await row.scrollIntoViewIfNeeded();
  assert.equal(await row.locator(".ark-model-identity strong").innerText(), alias);
  assert.equal(await row.locator(".ark-model-identity code").innerText(), upstream);
  const layout = await row.evaluate(el => {
    const rect = ({left, right, top, bottom}) => ({left, right, top, bottom});
    const textRects = node => {
      const range = document.createRange();
      range.selectNodeContents(node);
      return Array.from(range.getClientRects(), rect);
    };
    const actions = [...el.querySelectorAll(".ark-model-actions button")];
    return {
      viewport: innerWidth, documentWidth: document.documentElement.scrollWidth, row: rect(el.getBoundingClientRect()),
      alias: textRects(el.querySelector(".ark-model-identity strong")),
      upstream: textRects(el.querySelector(".ark-model-identity code")),
      status: textRects(el.querySelector("[data-ark-model-status]")),
      actions: actions.map(button => ({...rect(button.getBoundingClientRect()), label: button.getAttribute("aria-label")})),
    };
  });
  assert.equal(layout.documentWidth, layout.viewport);
  assert.deepEqual(layout.actions.map(action => action.label), ["Test model", "Edit model", "Disable model"]);
  for (const cell of [layout.alias, layout.upstream, layout.status, layout.actions]) {
    assert.ok(cell.length > 0);
    for (const box of cell) {
      assert.ok(box.left >= Math.max(0, layout.row.left) && box.right <= Math.min(layout.viewport, layout.row.right), label);
      assert.ok(box.top >= layout.row.top && box.bottom <= layout.row.bottom, label);
    }
  }
  for (const action of layout.actions) {
    if (layout.viewport === 390) assert.ok(action.bottom - action.top >= 44);
    for (const content of [...layout.alias, ...layout.upstream, ...layout.status]) {
      assert.ok(action.left >= content.right || action.right <= content.left ||
        action.top >= content.bottom || action.bottom <= content.top, "action overlaps row text");
    }
  }
  writeFileSync(path.join(evidence, label + ".json"), JSON.stringify(layout, null, 2) + "\n");
  await shot(page, label);
}

async function checkModelToggle(page, alias, label) {
  const row = modelRow(page, alias);
  const change = async (action, next) => {
    const button = row.getByRole("button", {name: action + " model"});
    await button.scrollIntoViewIfNeeded();
    const saved = page.waitForResponse(response =>
      response.request().method() === "PATCH" && response.url().endsWith("/openai-compatibility"));
    if (label === "phone") {
      await button.tap();
    } else {
      await button.focus();
      await button.press("Enter");
    }
    assert.equal((await saved).status(), 200);
    const updated = row.getByRole("button", {name: next + " model"});
    await updated.waitFor();
    if (label === "desktop") await focusReturned(updated);
  };
  await change("Disable", "Enable");
  assert.equal(await row.getByRole("status").innerText(), "Disabled");
  assert.ok(await row.getByRole("button", {name: "Test model"}).isDisabled());
  const saved = (await registrations()).find(entry => entry.models.some(model => model.alias === alias));
  assert.ok(!saved.disabled);
  assert.deepEqual(saved.models.find(model => model.alias === alias), {
    name: models[alias].upstream, alias, operations: [models[alias].operation], disabled: true,
  });
  if (alias === "design-seedream") {
    await request("/v1/images/generations", {method: "POST", status: 400,
      body: {model: alias, prompt: "disabled model must not generate", n: 1, response_format: "url"}});
    await request(mgmt + "/ark-upstreams/" + saved["provider-id"] + "/image-generation", {method: "POST", status: 409,
      key: keys.admin, body: {key_index: 0, model: models[alias].upstream, model_alias: alias, prompt: "disabled probe"}});
  }
  await row.scrollIntoViewIfNeeded();
  await shot(page, label + "-ark-model-disabled");
  await change("Enable", "Disable");
  assert.ok(await row.getByRole("button", {name: "Test model"}).isEnabled());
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
      const toolbar = page.locator("[data-ark-toolbar]");
      await toolbar.getByRole("button", {name: "All models", exact: true}).waitFor();
      await toolbar.scrollIntoViewIfNeeded();
      await shot(page, label + "-ark-empty");
      for (const [family, operations] of Object.entries({
        Image: ["Image generation"], Embeddings: ["Text embeddings", "Multimodal embeddings"],
        Video: ["Video generation"], Audio: ["Speech synthesis", "File transcription", "Realtime transcription"],
      })) {
        await toolbar.getByRole("button", {name: family, exact: true}).click();
        const trigger = toolbar.getByRole("button", {name: "Add model"});
        await trigger.focus();
        await trigger.press("Enter");
        const sheet = page.getByRole("dialog");
        assert.equal(await sheet.getByRole("button", {name: family, exact: true}).getAttribute("aria-pressed"), "true");
        assert.deepEqual(await sheet.getByRole("combobox", {name: "Operation", exact: true}).locator("option").allTextContents(), operations);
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
      const toolbar = desktop.locator("[data-ark-toolbar]");
      if (options.row) await toolbar.getByRole("button", {name: "All models", exact: true}).click();
      const trigger = options.global ? desktop.getByRole("button", {name: "New", exact: true}) :
        (options.row ? desktop.getByRole("region", {name: options.row, exact: true}) : toolbar)
          .getByRole("button", {name: "Add model"});
      await trigger.click();
      if (options.global) await desktop.locator(".console-provider-picker select").selectOption("ark-agent-plan");
      const sheet = desktop.getByRole("dialog");
      await sheet.locator('[data-ark-category="' + family + '"]').click();
      const operation = sheet.getByRole("combobox", {name: "Operation", exact: true});
      const {operation: operationID, upstream} = models[alias];
      await operation.selectOption(operationID);
      const upstreamField = sheet.locator("[data-ark-upstream-id]");
      if (options.name) {
        await sheet.getByLabel("Name", {exact: true}).fill(options.name);
        await sheet.getByLabel("Base URL", {exact: true}).fill(options.url);
        if (family === "image") {
          await upstreamField.fill(upstream);
          await sheet.locator("button[type=submit]").click();
          assert.ok(await sheet.getByLabel("API Key", {exact: true}).evaluate(input => input === document.activeElement &&
            input.validity.valueMissing), "new connection requires an API key");
        }
        await sheet.getByLabel("API Key", {exact: true}).fill(keys[options.key]);
      } else {
        const connection = sheet.getByRole("combobox", {name: /^Connection · /});
        assert.equal(await connection.locator("option:checked").textContent(), options.row ||
          (family === "embedding" ? "preview-payg" : "preview-plan-edited"));
        assert.equal(await sheet.getByLabel("API Key", {exact: true}).count(), 0);
        if (options.global) {
          const provider = await connection.inputValue();
          await connection.selectOption("");
          await sheet.getByLabel("API Key", {exact: true}).waitFor();
          await connection.selectOption(provider);
          assert.equal(await sheet.getByLabel("API Key", {exact: true}).count(), 0);
        }
      }
      await sheet.locator("[data-ark-alias]").fill(alias);
      await upstreamField.fill(upstream);
      if (options.name && family === "image") {
        await upstreamField.fill("   ");
        await sheet.locator("button[type=submit]").click();
        assert.ok(await upstreamField.evaluate(input => input === document.activeElement && input.validity.patternMismatch),
          "whitespace is rejected at the model field");
        await upstreamField.fill("unsupported-fixture-image");
        await sheet.locator("button[type=submit]").click();
        await sheet.getByRole("alert").filter({hasText: /supported upstream model/i}).waitFor();
        assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), alias);
        await upstreamField.fill(upstream);
        await sheet.locator('[data-ark-category="embedding"]').click();
        await operation.selectOption("multimodal-embeddings");
        await sheet.locator("[data-ark-alias]").fill("draft-vector");
        await sheet.locator('[data-ark-category="image"]').click();
        assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), alias);
        assert.equal(await upstreamField.inputValue(), upstream);
        assert.equal(await sheet.getByLabel("Base URL", {exact: true}).inputValue(), options.url);
        assert.ok(await sheet.getByLabel("API Key", {exact: true}).inputValue() === keys[options.key], "API key draft was retained");
        await sheet.locator('[data-ark-category="embedding"]').click();
        assert.equal(await operation.inputValue(), "multimodal-embeddings");
        assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), "draft-vector");
        await sheet.locator('[data-ark-category="image"]').click();
        await shot(desktop, "desktop-ark-image-draft");
      } else if (alias === "lab-live") {
        await operation.selectOption("speech");
        assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), "");
        await sheet.locator("[data-ark-alias]").fill("unsaved-speech-draft");
        await operation.selectOption(operationID);
        assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), alias);
      }
      await sheet.locator("button[type=submit]").click();
      await sheet.waitFor({state: "hidden"});
      await focusReturned(trigger);
      const row = desktop.locator('[data-ark-model="' + alias + '"]');
      await row.getByText(upstream, {exact: true}).waitFor();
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

    await add("embedding", "vector-text", {global: true, name: "preview-payg", url: "http://127.0.0.1:19999/api/v3", key: "payg"});
    await add("embedding", "vector-joint");
    await add("video", "studio-render", {row: "preview-plan-edited"});
    await desktop.getByPlaceholder("Search keys, URLs, prefixes…").fill("no matching model");
    await add("audio", "lab-tts", {global: true});
    await add("audio", "lab-asr");
    await add("audio", "lab-live");
    prepare("all");

    await desktop.locator("[data-ark-toolbar]").getByRole("button", {name: "All models", exact: true}).click();
    const imageRow = desktop.locator('[data-ark-model="design-seedream"]');
    await imageRow.getByRole("button", {name: "Edit model"}).click();
    await sheet.getByRole("button", {name: "Check catalog"}).click();
    await sheet.getByText(/^Catalog · Available/).waitFor();
    assert.equal(await sheet.getByRole("button", {name: /Generate test image/}).count(), 0);
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await sheet.waitFor({state: "hidden"});
    const testImage = imageRow.getByRole("button", {name: "Test model"});
    await testImage.click();
    await sheet.getByLabel("Test credential").selectOption("0");
    await sheet.getByLabel("Test prompt", {exact: true}).fill("controlled console probe");
    const probeRequest = desktop.waitForRequest(request =>
      request.method() === "POST" && new URL(request.url()).pathname.endsWith("/image-generation"));
    await sheet.getByRole("button", {name: "Generate test image (uses AFP)"}).click();
    assert.deepEqual((await probeRequest).postDataJSON(), {
      key_index: 0, model: models["design-seedream"].upstream, model_alias: "design-seedream", prompt: "controlled console probe",
    });
    await sheet.getByText("Inference · Image generation · Available · HTTP 200", {exact: true}).waitFor();
    assert.equal(await sheet.getByRole("link", {name: "Open generated image"}).getAttribute("href"),
      "https://fixture.invalid/generated.png");
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await sheet.waitFor({state: "hidden"});
    await focusReturned(testImage);

    const row = desktop.locator('[data-ark-model="lab-live"]');
    const modelEdit = row.getByRole("button", {name: "Edit model"});
    await modelEdit.click();
    await sheet.locator("[data-ark-alias]").fill("discarded");
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await desktop.getByRole("button", {name: /Keep editing/}).click();
    assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), "discarded");
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await desktop.getByRole("button", {name: /Discard/}).click();
    await sheet.waitFor({state: "hidden"});
    await focusReturned(modelEdit);
    await modelEdit.click();
    const longAlias = "studio-" + "realtimetranscription".repeat(4) + "-renamed";
    await sheet.locator("[data-ark-alias]").fill(longAlias);
    await sheet.locator("button[type=submit]").click();
    await sheet.waitFor({state: "hidden"});
    await phone.reload();
    for (const [page, label] of [[desktop, "desktop"], [phone, "phone"]]) {
      await assertModelLayout(page, longAlias, models["lab-live"].upstream, label + "-ark-long-model-row");
      await assertModelLayout(page, "vector-joint", models["vector-joint"].upstream, label + "-ark-payg-model-row");
      await assertModelLayout(page, "design-seedream", models["design-seedream"].upstream, label + "-ark-plan-model-row");
    }
    await modelRow(desktop, longAlias).getByRole("button", {name: "Edit model"}).click();
    assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), longAlias);
    await sheet.locator("[data-ark-alias]").fill("lab-live");
    await sheet.locator("button[type=submit]").click();
    await sheet.waitFor({state: "hidden"});
    await desktop.reload();
    await desktop.locator("[data-ark-toolbar]").waitFor();
    for (const [alias, {operation, upstream}] of Object.entries(models)) {
      await desktop.locator('[data-ark-model="' + alias + '"]').getByRole("button", {name: "Edit model"}).click();
      assert.equal(await sheet.locator("[data-ark-alias]").inputValue(), alias);
      assert.equal(await sheet.locator("[data-ark-upstream-id]").inputValue(), upstream);
      assert.equal(await sheet.getByRole("combobox", {name: "Operation", exact: true}).inputValue(), operation);
      assert.match(await sheet.getByText(/^Connection · /).textContent(), alias.startsWith("vector-") ? /preview-payg/ : /preview-plan-edited/);
      if (alias === "lab-live") await shot(desktop, "desktop-ark-saved");
      await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
      await sheet.waitFor({state: "hidden"});
    }
    await phone.reload();
    await checkModelToggle(phone, "design-seedream", "phone");
    await checkModelToggle(desktop, "vector-text", "desktop");
    await phone.locator('[data-ark-model="lab-live"]').getByRole("button", {name: "Edit model"}).click();
    await shot(phone, "phone-ark-saved");
    console.log("Browser saved all aliases, kept model text and actions visible, and toggled AFP and CNY rows by touch and keyboard.");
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
    let finishSent = false;
    socket.addEventListener("message", ({data}) => {
      const event = JSON.parse(data);
      events.push(event);
      if (event.type === "session.ready") {
        const pcm = wav.subarray(44);
        const midpoint = Math.floor(pcm.length / 4) * 2;
        socket.send(pcm.subarray(0, midpoint));
        socket.send(pcm.subarray(midpoint));
      } else if (event.type === "transcript.partial" && !finishSent) {
        finishSent = true;
        socket.send(JSON.stringify({type: "finish"}));
      }
    });
    socket.addEventListener("error", () => { clearTimeout(timer); reject(Error("Realtime handshake failed")); });
    socket.addEventListener("close", ({code}) => {
      clearTimeout(timer);
      try {
        assert.equal(code, 1000);
        assert.equal(events[0]?.type, "session.ready");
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
  const plan = prior.find(entry => entry.protocol === "ark-agent-plan");
  const payg = prior.find(entry => entry.protocol === "ark-payg");
  const planID = plan["provider-id"];
  const paygID = payg["provider-id"];
  const rejectProbe = (id, alias, body) => request(mgmt + "/ark-upstreams/" + id + "/" + models[alias].operation,
    {method: "POST", status: 409, key: keys.admin, body: {...body, key_index: 0, model: models[alias].upstream, model_alias: alias}});
  const refreshPlan = async () => {
    const path = mgmt + "/ark-upstreams/" + encodeURIComponent(plan["provider-id"]) + "/refresh-quota";
    const status = await (await request(path, {method: "POST", key: keys.admin})).json();
    assert.equal(status.refresh.state, "succeeded", status.refresh.error);
    assert.equal(status.state, "fresh");
  };
  await refreshPlan();
  const post = (route, body, extra = {}) => request("/v1" + route, {method: "POST", body, ...extra});
  const image = await (await post("/images/generations", {model: "design-seedream", prompt: "白色陶瓷杯", n: 1, response_format: "url"})).json();
  assert.deepEqual(image.data.map(item => item.url), ["https://fixture.invalid/generated.png"]);
  console.log("Image returned exactly one URL.");
  const vectorBody = {model: "vector-text", input: ["beta", "alpha"], dimensions: 1024};
  const batch = await (await post("/embeddings", vectorBody)).json();
  assert.deepEqual(batch.data.map(row => [row.index, row.embedding.length, row.embedding[0]]), [[0, 1024, -0.5], [1, 1024, 0.25]]);
  assert.equal(batch.usage.total_tokens, 18);
  await setAvailability(paygID, "vector-text", true);
  await post("/embeddings", vectorBody, {status: 400});
  await rejectProbe(paygID, "vector-text", {input: "disabled probe", dimensions: 1024});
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
  await setAvailability(planID, "studio-render", true);
  const newVideo = status => post("/video/tasks", videoBody, {status, headers: {"Idempotency-Key": "ark-preview-video-after-toggle"}});
  const rejectedVideo = await (await newVideo(400)).json();
  assert.equal(rejectedVideo.error.code, "model_operation_not_supported");
  await rejectProbe(planID, "studio-render", {prompt: "disabled probe"});
  composeRun("restart", "gateway");
  await ready();
  await refreshPlan();
  const disabledModels = (await registrations()).flatMap(entry => entry.models.filter(model => model.disabled).map(model => model.alias));
  assert.deepEqual(disabledModels.sort(), ["studio-render", "vector-text"]);
  await newVideo(400);
  await post("/embeddings", vectorBody, {status: 400});
  assert.equal((await (await videoPost()).json()).id, id);
  for (const result of await Promise.all(Array.from({length: 5}, () => request(location).then(response => response.json())))) {
    assert.equal(result.status, "succeeded");
    assert.equal(result.content.video_url, "https://fixture.invalid/video.mp4");
    assert.equal(result.usage.completion_tokens, 200000);
  }
  assert.equal((await (await request(location)).json()).settlement_status, "settled");
  console.log("Disabled aliases stayed unavailable after restart. The submitted video still replayed, completed, and settled.");

  const speech = await post("/audio/speech", {model: "lab-tts", input: "你好，语音验收。", voice: "zh_female_vv_uranus_bigtts", response_format: "wav"});
  assert.match(speech.headers.get("content-type"), /^audio\/wav/);
  const audio = Buffer.from(await speech.arrayBuffer());
  assert.equal(audio.toString("ascii", 0, 4), "RIFF");
  assert.equal(audio.toString("ascii", 8, 12), "WAVE");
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
    const historyProvider = plan ? "preview-plan" : "preview-payg";
    const unit = plan ? "AFP" : "CNY";
    const current = after.find(entry => entry["provider-id"] === provider);
    assert.ok(JSON.stringify(before["api-key-entries"]) === JSON.stringify(current["api-key-entries"]), "credentials persisted through restart");
    assert.deepEqual(before["ark-plan"] || before["ark-payg"], current["ark-plan"] || current["ark-payg"]);
    assert.deepEqual(current.models.map(({disabled, ...model}) => model), before.models);
    const params = new URLSearchParams({provider, tenant: "ark-preview", unit, billing_status: "settled"});
    const history = await (await request(mgmt + "/usage-history/requests?" + params, {key: keys.admin})).json();
    const aliases = Object.keys(models).filter(alias => plan ? !alias.startsWith("vector-") : alias.startsWith("vector-"));
    for (const alias of aliases) {
      const rows = history.rows.filter(row => row.model === alias);
      assert.equal(rows.length, 1, alias + " settled once");
      const [row] = rows;
      assert.equal(row.client_id, "ark-reviewer");
      assert.equal(row.tenant_id, "ark-preview");
      assert.equal(row.provider, historyProvider);
      const charges = row.billing.filter(item => item.state === "settled");
      assert.deepEqual(charges.map(item => [item.provider, item.unit, item.charged]),
        [[provider, unit, models[alias].charge]], alias);
      const usage = charges[0].usage.tools;
      if (alias === "vector-joint") assert.deepEqual(usage, {image_input_tokens: 100, text_input_tokens: 4});
      if (alias === "lab-tts") assert.equal(usage.text_words, 7);
      if (alias === "lab-asr" || alias === "lab-live") assert.equal(usage.audio_duration_ms, 73);
    }
    const summary = await (await request("/v0/usage-board/usage-history/summary?" + params, {key: keys.board})).json();
    const report = summary.tenant_clients.find(row => row.client_id === "ark-reviewer" && row.tenant_id === "ark-preview" &&
      row.provider === historyProvider);
    const charged = plan ? "4660.96325" : "0.0001954";
    assert.equal(report?.charged_by_unit[unit], charged);
    providers.push({provider, unit, charged});
  }
  composeRun("restart", "board");
  for (const {provider, unit, charged} of providers) {
    const params = new URLSearchParams({period: "today", tenant: "ark-preview", provider});
    let user;
    for (let attempt = 0; attempt < 45; attempt++) {
      try {
        const report = await (await request(boardBase + "/api/usage?" + params, {key: ""})).json();
        if (report.tenant !== "ark-preview" || report.provider !== provider || report.billing_unit !== unit) continue;
        user = report.users.find(row => row.id === "ark-reviewer");
        if (user?.billed_amount != null) break;
      } catch {}
      await new Promise(resolve => setTimeout(resolve, 500));
    }
    assert.equal(user?.billed_amount, charged, "independent board attributed the expected charge to the fixture user");
  }
  console.log("Both billing units, one image and one video settlement, history, independent board, and ordinary chat passed.");
  await setAvailability(planID, "studio-render", false);
  const restoredVideo = await newVideo(202);
  assert.notEqual((await restoredVideo.json()).id, id);
  await request(restoredVideo.headers.get("location"));
  await setAvailability(paygID, "vector-text", false);
  await post("/embeddings", vectorBody);
  console.log("Re-enabled AFP and CNY models accepted new calls.");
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
