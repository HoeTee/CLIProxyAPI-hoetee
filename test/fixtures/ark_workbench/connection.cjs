const assert = require("node:assert/strict");
const {execFileSync} = require("node:child_process");
const {mkdirSync, readFileSync} = require("node:fs");
const path = require("node:path");
const {chromium} = require("playwright");

const root = path.resolve(process.argv[2]);
const project = process.argv[3];
const keys = JSON.parse(readFileSync(path.join(root, "login.json")));
const {gateway} = JSON.parse(readFileSync(path.join(root, "ports.json")));
const expectedSHA = readFileSync(path.join(root, "preview.env"), "utf8").match(/^ARK_SHA=(\S+)$/m)[1];
const base = "http://127.0.0.1:" + gateway;
const management = base + "/v0/management";
const evidence = path.join(root, "evidence");
const providers = "/openai-compatibility";
const planURL = "http://127.0.0.1:19999/api/plan/v3";
const paygURL = "http://127.0.0.1:19999/api/v3";
mkdirSync(evidence, {recursive: true});

async function api(route, method = "GET", value, status = 200) {
  const response = await fetch(management + route, {
    method,
    headers: {Authorization: "Bearer " + keys.admin, "Content-Type": "application/json"},
    body: value === undefined ? undefined : JSON.stringify(value),
    signal: AbortSignal.timeout(15000),
  });
  assert.equal(response.status, status, method + " " + route);
  return response.json();
}

async function ready() {
  for (let attempt = 0; attempt < 40; attempt++) {
    try {
      return await api("/build-info");
    } catch (error) {
      if (attempt === 39) throw error;
      await new Promise(resolve => setTimeout(resolve, 500));
    }
  }
}

async function registration(name) {
  const entries = (await api(providers))["openai-compatibility"];
  const entry = entries.find(item => item.name === name || item["provider-id"] === name);
  assert.ok(entry, "registration exists");
  return entry;
}

async function open(browser, width) {
  const page = await browser.newPage({viewport: {width, height: width < 500 ? 844 : 900},
    colorScheme: width < 500 ? "dark" : "light", reducedMotion: "reduce"});
  await page.addInitScript(() => localStorage.setItem("cli-proxy-language", JSON.stringify({state: {language: "en"}, version: 0})));
  await page.goto(base + "/management.html");
  await openWorkbench(page);
  return page;
}

async function openWorkbench(page) {
  const key = page.locator("[name=cpa-management-key]");
  const nav = page.locator('.sidebar a[href="#/ai-providers"]');
  const menu = page.getByRole("button", {name: "Expand sidebar"});
  const mobile = page.viewportSize().width < 500;
  await key.or(mobile ? menu : nav).first().waitFor();
  if (await key.isVisible()) {
    await key.fill(keys.admin);
    await key.press("Enter");
  }
  if (mobile) await menu.click();
  await nav.click();
  await page.getByRole("button", {name: /^Volcengine Ark/}).click();
}

async function reopenArk(page) {
  await page.reload();
  await openWorkbench(page);
}

async function edit(page, name, savedKey = true) {
  await page.getByRole("region", {name, exact: true}).getByRole("button", {name: "Edit connection"}).click();
  const sheet = page.getByRole("dialog");
  const key = sheet.getByLabel("API Key", {exact: true});
  assert.equal(await sheet.locator("input[type=password]").count(), 1);
  assert.equal(await key.getAttribute("type"), "password");
  assert.equal(await key.getAttribute("readonly") !== null, savedKey);
  assert.ok(savedKey ? /^•+$/.test(await key.inputValue()) : (await key.inputValue()) === "",
    "the field reflects the first credential slot");
  assert.equal(await sheet.getByText(/Personal Large|Account binding ID|Read-only AK|Read-only SK|Quota snapshot TTL|Missing or stale quota/).count(), 0);
  return {sheet, key};
}

async function save(sheet) {
  await sheet.locator("button[type=submit]").click();
  await sheet.waitFor({state: "hidden"});
}

async function verifyPlan(before, name, primary) {
  const current = await registration(before["provider-id"]);
  assert.equal(current.name, name);
  assert.deepEqual(current["ark-plan"], before["ark-plan"]);
  assert.deepEqual(current.models, before.models);
  const credentials = current["api-key-entries"];
  assert.ok(credentials[0]["api-key"] === primary, "primary key saved");
  assert.equal(credentials.length, before["api-key-entries"].length);
  for (const [index, credential] of credentials.entries()) {
    const original = before["api-key-entries"][index];
    assert.equal(credential.weight, original.weight);
    assert.equal(credential["proxy-url"], original["proxy-url"]);
    if (index > 0) assert.ok(credential["api-key"] === original["api-key"], "additional key and order retained");
  }
}

async function main() {
  assert.equal((await ready()).commit, expectedSHA);
  await api(providers, "POST", {
    name: "legacy-plan", protocol: "ark-agent-plan", "base-url": planURL,
    "api-key-entries": [
      {"api-key": keys.plan, weight: 3, "proxy-url": "direct"},
      {"api-key": keys.extra, weight: 0, "proxy-url": "direct"},
      {"api-key": keys.chat, weight: 1},
    ],
    "ark-plan": {"account-id": "legacy-plan-binding", "access-key-env": "ARK_FIXTURE_ACCESS_KEY",
      "secret-key-env": "ARK_FIXTURE_SECRET_KEY", "unknown-quota": "allow", "snapshot-ttl-seconds": 777},
    models: [{name: "doubao-seedream-5.0-flash", alias: "legacy-image", operations: ["image-generation"]}],
  });
  const {["provider-id"]: id} = await registration("legacy-plan");
  await api("/ark-upstreams/" + id + "/allocations/ark-reviewer", "PATCH", {expected_allocation: null, allocation: "60"});
  const before = await registration(id);
  const browser = await chromium.launch({channel: "msedge"});
  try {
    const desktop = await open(browser, 1440);
    const phone = await open(browser, 390);
    const rename = await edit(desktop, "legacy-plan");
    const rotate = await edit(phone, "legacy-plan");
    await desktop.screenshot({path: path.join(evidence, "desktop-ark-connection.png")});
    await phone.screenshot({path: path.join(evidence, "phone-ark-connection.png")});
    await rename.sheet.getByLabel("Name", {exact: true}).fill("legacy-plan-renamed");
    await save(rename.sheet);
    await verifyPlan(before, "legacy-plan-renamed", keys.plan);
    await rotate.sheet.getByRole("button", {name: "Replace API key"}).click();
    await rotate.key.fill(keys["plan-replacement"]);
    await save(rotate.sheet);
    await verifyPlan(before, "legacy-plan-renamed", keys["plan-replacement"]);

    await reopenArk(desktop);
    const reopened = await edit(desktop, "legacy-plan-renamed");
    await reopened.sheet.getByRole("button", {name: "Replace API key"}).click();
    await reopened.key.fill(keys.extra);
    await reopened.sheet.getByRole("button", {name: "Keep saved API key"}).click();
    assert.ok(/^•+$/.test(await reopened.key.inputValue()), "canceling a replacement restores the mask");
    await reopened.sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await reopened.sheet.waitFor({state: "hidden"});
    await verifyPlan(before, "legacy-plan-renamed", keys["plan-replacement"]);

    await desktop.getByRole("button", {name: "New", exact: true}).click();
    await desktop.locator(".console-provider-picker select").selectOption("ark-agent-plan");
    const sheet = desktop.getByRole("dialog");
    await sheet.getByLabel("Billing mode").selectOption("ark-payg");
    await sheet.getByLabel("Name", {exact: true}).fill("connection-payg");
    await sheet.getByLabel("Base URL", {exact: true}).fill(paygURL);
    await sheet.getByLabel("API Key", {exact: true}).fill(keys.payg);
    await save(sheet);
    const payg = await registration("connection-payg");
    assert.ok(payg["ark-payg"]["account-id"], "new PAYG account binding");
    assert.ok(!payg["ark-plan"], "PAYG settings stay separate from AFP");
    await api(providers, "PATCH", {provider_id: payg["provider-id"], value: {"primary-api-key": keys["plan-replacement"]}}, 400);

    await api(providers, "POST", {
      name: "legacy-empty-primary", protocol: "ark-agent-plan", "base-url": planURL,
      "ark-plan": {"account-id": "legacy-empty-primary-binding"},
      "api-key-entries": [{"api-key": "", weight: 3}, {"api-key": keys.extra}],
      models: [{name: "doubao-seedream-5.0-flash", alias: "legacy-secondary-image", operations: ["image-generation"]}],
    });
    await reopenArk(desktop);
    const empty = await edit(desktop, "legacy-empty-primary", false);
    await empty.sheet.getByLabel("Name", {exact: true}).fill("legacy-empty-renamed");
    await save(empty.sheet);
    const legacy = await registration("legacy-empty-renamed");
    assert.ok(!legacy["api-key-entries"][0]["api-key"] && legacy["api-key-entries"][1]["api-key"] === keys.extra,
      "an empty first slot and a populated secondary slot survive a routine save");

    await desktop.locator('[data-ark-model="legacy-secondary-image"]').getByRole("button", {name: "Test model"}).click();
    assert.equal(await sheet.getByLabel("Test credential").inputValue(), "1");
    await sheet.getByLabel("Test prompt").fill("controlled secondary credential probe");
    const probe = desktop.waitForResponse(response => response.url().endsWith("/ark-upstreams/" + legacy["provider-id"] + "/image-generation"));
    await sheet.getByRole("button", {name: "Generate test image (uses AFP)"}).click();
    const result = await probe;
    assert.deepEqual(result.request().postDataJSON(), {
      key_index: 1, model: "doubao-seedream-5.0-flash", model_alias: "legacy-secondary-image", prompt: "controlled secondary credential probe",
    });
    assert.equal((await result.json()).state, "available");
    await sheet.getByRole("link", {name: "Open generated image"}).waitFor();
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await sheet.waitFor({state: "hidden"});

    execFileSync("docker", ["compose", "--project-directory", root, "--env-file", path.join(root, "preview.env"),
      "-p", project, "-f", path.join(__dirname, "compose.yaml"), "restart", "gateway"], {stdio: "pipe"});
    assert.equal((await ready()).commit, expectedSHA);
    await verifyPlan(before, "legacy-plan-renamed", keys["plan-replacement"]);
    const catalog = await api("/ark-upstreams/" + id + "/catalog", "POST", {key_index: 0});
    assert.equal(catalog.state, "available");
    assert.equal(catalog.status, 200);
    const restarted = await registration(payg["provider-id"]);
    assert.deepEqual(restarted["ark-payg"], payg["ark-payg"]);
    assert.ok(restarted["api-key-entries"][0]["api-key"] === keys.payg, "PAYG key survived restart");
    await reopenArk(phone);
    await edit(phone, "legacy-plan-renamed");
    console.log("Ark connection browser checks passed at 1440px and 390px. The rotated credential's catalog probe passed after restart.");
  } finally {
    await browser.close();
  }
}

main().catch(error => {
  let message = error.stack || String(error);
  for (const key of Object.values(keys)) message = message.replaceAll(key, "[redacted]");
  console.error(message);
  process.exitCode = 1;
});
