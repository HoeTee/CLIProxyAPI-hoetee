const assert = require("node:assert/strict");
const {execFileSync} = require("node:child_process");
const {mkdirSync, readFileSync} = require("node:fs");
const path = require("node:path");
const {chromium} = require("playwright");

const root = path.resolve(process.argv[2]);
const evidence = path.join(root, "evidence");
const base = "http://127.0.0.1:18321";
const admin = {Authorization: "Bearer console-fixture-admin"};
const html = base + "/management.html";
const loginTitle = "Fixture Login";
const sidebarTitle = "Fixture Sidebar";
const artwork = ["VIOLET", "MODEL", "GATEWAY"];
mkdirSync(evidence, {recursive: true});

function dataURL(name) {
  return "data:image/png;base64," + readFileSync(path.join(root, name)).toString("base64");
}

function luminance(hex) {
  const [r, g, b] = hex.match(/[a-f\d]{2}/gi).map(byte => {
    const channel = parseInt(byte, 16) / 255;
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(left, right) {
  const pair = [luminance(left), luminance(right)].sort((a, b) => b - a);
  return (pair[0] + 0.05) / (pair[1] + 0.05);
}

async function waitForServer() {
  for (let attempt = 0; attempt < 30; attempt++) {
    try {
      if ((await fetch(base + "/management/branding")).ok) return;
    } catch {}
    await new Promise(resolve => setTimeout(resolve, 500));
  }
  throw Error("Isolated console did not start");
}

async function openPage(browser, width, options = {}) {
  const page = await browser.newPage({viewport: {width, height: width < 500 ? 844 : 900}, ...options});
  await page.addInitScript(() => localStorage.setItem("cli-proxy-language", JSON.stringify({state: {language: "en"}, version: 0})));
  await page.goto(html);
  return page;
}

async function login(page) {
  const key = page.locator("[name=cpa-management-key]");
  await key.fill("console-fixture-admin");
  await key.press("Enter");
  await page.locator(".sidebar-brand").waitFor({state: "attached"});
}

async function reload(page) {
  await page.reload();
  const key = page.locator("[name=cpa-management-key]");
  const sidebar = page.locator(".sidebar-brand");
  await Promise.race([key.waitFor(), sidebar.waitFor({state: "attached"})]);
  if (await key.isVisible()) await login(page);
}

async function nav(page, route, ready) {
  const link = page.locator('.sidebar a[href="#' + route + '"]');
  const before = await link.boundingBox();
  if (!before || before.x + before.width <= 0) await page.getByRole("button", {name: "Expand sidebar"}).click();
  await link.click();
  await ready.waitFor();
}

async function screenshot(page, name) {
  await page.screenshot({path: path.join(evidence, name + ".png"), animations: "disabled"});
}

function readScroll(node) {
  const offsets = [window.scrollY];
  for (let parent = node.parentElement; parent; parent = parent.parentElement) {
    if (parent.scrollHeight > parent.clientHeight) offsets.push(parent.scrollTop);
  }
  return offsets;
}

async function waitForFocus(trigger) {
  await trigger.evaluate(node => {
    if (document.activeElement === node) return;
    return new Promise((resolve, reject) => {
      node.addEventListener("focus", resolve, {once: true});
      setTimeout(() => reject(Error("Focus did not return to the trigger")), 2500);
    });
  });
}

async function assertLoginBrand(browser, expectedLogo, name) {
  const page = await openPage(browser, 1440, {colorScheme: "dark"});
  await page.getByText(loginTitle, {exact: true}).waitFor();
  const logo = page.locator('img[class*="LoginPage-module__logo"]');
  assert.equal(await logo.getAttribute("src"), expectedLogo);
  assert.equal(await logo.evaluate(async img => {await img.decode(); return img.naturalWidth;}), 24);
  assert.deepEqual(await page.locator('[class*="LoginPage-module__brandWord"]').allTextContents(), artwork);
  assert.ok(await page.locator("[name=cpa-management-key]").isVisible());
  await screenshot(page, name);
  await page.close();
}

async function run(browser) {
  const desktop = await openPage(browser, 1440, {colorScheme: "light"});
  const phone = await openPage(browser, 390, {colorScheme: "dark"});
  const errors = [];
  for (const page of [desktop, phone]) page.on("pageerror", error => errors.push(error.message));
  await login(desktop);
  await login(phone);

  const search = phone.getByPlaceholder("Name or client ID", {exact: false});
  await nav(phone, "/clients", phone.getByRole("heading", {name: "Tenants and users"}));
  const tenant = phone.getByRole("combobox", {name: "Current tenant filter", exact: true});
  await tenant.selectOption("team");
  await search.fill("Fixture User 1");
  const usersTable = phone.getByRole("table", {name: "Users", exact: true});
  const user = id => usersTable.getByRole("row").filter({hasText: "fixture-" + id});
  assert.equal(await usersTable.locator("tbody tr").count(), 10);
  const selectAll = phone.getByRole("button", {name: "Select all", exact: true});
  const deselectAll = phone.getByRole("button", {name: "Deselect all", exact: true});
  const toggleWidth = (await selectAll.boundingBox()).width;
  await selectAll.click();
  assert.equal(await usersTable.getByRole("checkbox", {checked: true}).count(), 10);
  assert.equal((await deselectAll.boundingBox()).width, toggleWidth);
  await phone.getByRole("button", {name: "Remove 10 users"}).waitFor();
  await deselectAll.click();
  assert.equal(await phone.locator(".console-bulk-toolbar").count(), 0);
  const more = user("14").getByRole("button", {name: "More actions"});
  await more.click();
  await user("14").getByRole("button", {name: "Remove", exact: true}).waitFor();
  await more.press("Escape");
  assert.equal(await more.getAttribute("aria-expanded"), "false");
  await phone.getByRole("button", {name: "Add user", exact: true}).click();
  const addSheet = phone.getByRole("dialog");
  const draft = addSheet.locator('[name="id"]');
  await draft.fill("draft-user");
  const excelTab = addSheet.getByRole("button", {name: "Bulk import from Excel"});
  await excelTab.click();
  assert.ok(await draft.isHidden());
  await addSheet.getByRole("region", {name: "Manage existing users"}).waitFor();
  await addSheet.locator('input[type="file"]').setInputFiles({
    name: "users.csv", mimeType: "text/csv", buffer: Buffer.from("id,display_name\nnew-one,One\nnew-two,Two")
  });
  const createBatch = addSheet.getByRole("button", {name: "Create 2 users"});
  await createBatch.waitFor();
  await addSheet.getByRole("button", {name: "Add one user"}).click();
  assert.equal(await draft.inputValue(), "draft-user");
  await excelTab.click();
  await createBatch.waitFor();
  await addSheet.getByRole("button", {name: "Cancel", exact: true}).click();
  await addSheet.waitFor({state: "hidden"});
  for (const [id, save] of [["14", false], ["15", true]]) {
    const trigger = user(id).getByRole("button", {name: "Edit", exact: true});
    await trigger.evaluate(node => node.scrollIntoView({block: "center", behavior: "instant"}));
    await trigger.scrollIntoViewIfNeeded();
    const before = await trigger.evaluate(readScroll);
    assert.ok(before.some(offset => offset > 0), "fixture should exercise an already scrolled list");
    await trigger.click();
    const sheet = phone.getByRole("dialog");
    await sheet.waitFor();
    const footer = sheet.locator('[class*="Sheet-module__footer"]');
    const note = sheet.locator('[name="note"]');
    await note.fill("fixture edit " + id);
    const box = await sheet.boundingBox();
    assert.ok(box.x < 5 && box.width >= 385 && box.y > 0);
    assert.ok(await footer.getByRole("button", {name: "Save", exact: true}).isVisible());
    assert.ok(await footer.getByRole("button", {name: "Cancel", exact: true}).isVisible());
    if (save) {
      await screenshot(phone, "phone-user-sheet");
      const saved = phone.waitForResponse(response => response.request().method() === "PATCH" && response.url().endsWith("/clients/fixture-" + id));
      await footer.getByRole("button", {name: "Save", exact: true}).click();
      assert.equal((await saved).status(), 200);
    } else {
      await sheet.locator('[name="tenant_id"]').selectOption("other");
      await sheet.getByText(/existing API key works after a tenant change/i).waitFor();
      await footer.getByRole("button", {name: "Cancel", exact: true}).click();
    }
    await sheet.waitFor({state: "hidden"});
    await waitForFocus(trigger);
    assert.deepEqual(await trigger.evaluate(readScroll), before);
    assert.equal(await tenant.inputValue(), "team");
    assert.equal(await search.inputValue(), "Fixture User 1");
  }
  assert.equal(await user("14").getByText("fixture edit 14").count(), 0);
  await user("15").getByText("fixture edit 15").waitFor();
  await screenshot(phone, "phone-filtered-users-restored");
  console.log("Phone user edits preserved filters, focus, and scroll");

  const movedUser = user("14").getByRole("button", {name: "Edit", exact: true});
  await movedUser.evaluate(node => node.scrollIntoView({block: "center", behavior: "instant"}));
  const beforeMove = await usersTable.evaluate(readScroll);
  await movedUser.click();
  const moveSheet = phone.getByRole("dialog");
  await moveSheet.locator('[name="tenant_id"]').selectOption("other");
  const moveWrite = phone.waitForResponse(response => response.request().method() === "PATCH" && response.url().endsWith("/clients/fixture-14"));
  await moveSheet.getByRole("button", {name: "Save", exact: true}).click();
  assert.equal((await moveWrite).status(), 200);
  await moveSheet.waitFor({state: "hidden"});
  await user("14").waitFor({state: "detached"});
  await phone.waitForFunction(() => {
    const focus = document.activeElement;
    const {top, bottom} = focus.getBoundingClientRect();
    return focus.hasAttribute("data-console-user-edit") && top >= 0 && bottom <= innerHeight;
  });
  assert.deepEqual(await usersTable.evaluate(readScroll), beforeMove);
  assert.equal(await tenant.inputValue(), "team");
  assert.equal(await search.inputValue(), "Fixture User 1");
  await screenshot(phone, "phone-focus-after-tenant-move");
  console.log("Moving a user out of the filter restored focus to a visible row");

  await user("15").getByRole("button", {name: "Edit", exact: true}).click();
  const userEditor = phone.getByRole("dialog");
  await userEditor.locator(".console-quota-navigation select").selectOption("deepseek");
  await userEditor.locator('[name="note"]').fill("Unsaved quota navigation check");
  await userEditor.getByRole("link", {name: "Adjust quota"}).click();
  await userEditor.getByRole("button", {name: "Keep editing"}).click();
  assert.equal(await userEditor.locator('[name="note"]').inputValue(), "Unsaved quota navigation check");
  await userEditor.getByRole("link", {name: "Adjust quota"}).click();
  await userEditor.getByRole("button", {name: "Discard and continue"}).click();
  const quota = phone.getByRole("dialog").locator('input[name="limit-cny"]');
  await quota.waitFor();
  assert.equal(await phone.getByRole("dialog").count(), 1, "the user editor must release its modal before the quota editor opens");
  await quota.fill("17.25");
  const [quotaResponse] = await Promise.all([
    phone.waitForResponse(response => response.request().method() === "PATCH" && response.url().endsWith("/provider-quota-policies/deepseek")),
    phone.getByRole("button", {name: "Save user quota", exact: true}).click(),
  ]);
  assert.equal(quotaResponse.status(), 200, await quotaResponse.text());
  await quota.waitFor({state: "detached"});
  const original = user("15").getByRole("button", {name: "Edit", exact: true});
  await original.waitFor();
  await waitForFocus(original);
  assert.equal(await tenant.inputValue(), "team");
  assert.equal(await search.inputValue(), "Fixture User 1");
  await original.click();
  assert.equal(await userEditor.locator('[name="note"]').inputValue(), "fixture edit 15");
  async function openSavedQuota() {
    await userEditor.locator(".console-quota-navigation select").selectOption("deepseek");
    await userEditor.getByRole("link", {name: "Adjust quota"}).click();
    await quota.waitFor();
    assert.equal(await phone.getByRole("dialog").count(), 1);
    assert.equal(await quota.inputValue(), "17.25");
  }
  await openSavedQuota();
  await reload(phone);
  // Signing in again can return to the dashboard. Reopen the same user to check persistence.
  if (!(await quota.isVisible())) {
    await nav(phone, "/clients", phone.getByRole("heading", {name: "Tenants and users"}));
    await tenant.selectOption("team");
    await search.fill("Fixture User 1");
    await original.click();
    await openSavedQuota();
  } else {
    assert.equal(await quota.inputValue(), "17.25");
  }
  await screenshot(phone, "phone-quota-persisted");
  console.log("DeepSeek allocation persisted after refresh");

  const gear = desktop.locator('[data-oauth-credential="fixture-claude.json"]');
  await nav(desktop, "/auth-files", gear);
  assert.ok((await gear.boundingBox()).height >= 44);
  for (const save of [false, true]) {
    await gear.click();
    const sheet = desktop.getByRole("dialog", {name: "OAuth settings"});
    await sheet.locator('[name="provider-name"]').fill("Fixture OAuth");
    const prefix = sheet.locator('[name="prefix"]');
    await prefix.fill(save ? "fixtureupdated" : "discarded");
    if (!save) await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    else {
      const write = desktop.waitForResponse(response => response.request().method() === "PATCH" && response.url().endsWith("/auth-files/fields"));
      await sheet.getByRole("button", {name: "Save provider", exact: true}).click();
      const response = await write;
      assert.equal(response.status(), 200, await response.text());
    }
    await sheet.waitFor({state: "hidden"});
    await waitForFocus(gear);
  }
  await gear.click();
  const oauth = desktop.getByRole("dialog", {name: "OAuth settings"});
  assert.equal(await oauth.locator('[name="prefix"]').inputValue(), "fixtureupdated");
  const oauthBox = await oauth.boundingBox();
  assert.ok(oauthBox.width <= 650 && oauthBox.x > 700);
  await desktop.getByText("Provider settings saved.", {exact: true}).waitFor({state: "hidden"});
  await oauth.getByText(/Loading models/).first().waitFor({state: "hidden"});
  await screenshot(desktop, "desktop-oauth-sheet");
  await oauth.getByRole("button", {name: "Cancel", exact: true}).click();
  await oauth.waitFor({state: "hidden"});
  await desktop.getByText("Advanced options", {exact: true}).click();
  await desktop.getByText("Import Vertex service account", {exact: true}).waitFor();
  await desktop.getByText("OAuth shared model rules", {exact: true}).waitFor();
  console.log("OAuth gear cancel and save passed");

  const inventory = desktop.locator(".console-inventory");
  await nav(desktop, "/", inventory);
  for (const [provider, model] of [["Prefixed Fixture", "fixture-alpha"], ["Bare Fixture", "beta"]]) {
    const row = inventory.locator("details").filter({hasText: provider});
    await row.locator("summary").click();
    assert.deepEqual(await row.locator("thead th").allTextContents(), ["Model"]);
    assert.deepEqual(await row.locator("tbody td").allTextContents(), [model]);
  }
  await screenshot(desktop, "desktop-public-models");
  console.log("Inventory displayed one column with both public model ID forms");

  for (const [page, size] of [[desktop, "desktop"], [phone, "phone"]]) {
    const compatible = page.getByRole("button", {name: /^OpenAI Compatible/});
    await nav(page, "/ai-providers", compatible);
    await compatible.click();
    await page.getByRole("button", {name: "Edit", exact: true}).first().click();
    const providerSheet = page.getByRole("dialog", {name: "Edit · OpenAI Compatible"});
    await providerSheet.getByText("API key entries", {exact: true}).waitFor();
    await screenshot(page, size + "-api-upstream-editor");
    await providerSheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await providerSheet.waitFor({state: "hidden"});

    const quick = page.locator(".quick-start-steps");
    await nav(page, "/quick-start", quick);
    const connect = page.getByRole("link", {name: "Connect OAuth"});
    assert.equal(await quick.evaluate(node => getComputedStyle(node).fontSize), "16px");
    assert.equal(await connect.evaluate(node => getComputedStyle(node).fontSize), "16px");
    assert.ok((await connect.boundingBox()).height >= 44);
    const colors = await quick.evaluate(node => {
      const style = getComputedStyle(node);
      return ["surface", "subtle", "text", "muted", "accent", "action"].map(key => style.getPropertyValue("--console-" + key).trim());
    });
    const [surface, subtle, ink, muted, accent, action] = colors;
    for (const background of [surface, subtle]) {
      for (const foreground of [ink, muted, accent]) assert.ok(contrast(foreground, background) >= 4.5);
    }
    assert.ok(contrast("#ffffff", action) >= 4.5);
    await page.emulateMedia({reducedMotion: "reduce"});
    await page.addStyleTag({content: "html { font-size: 150% !important; }"});
    await page.getByRole("option", {name: "Prefixed Fixture"}).waitFor({state: "attached"});
    await page.evaluate(() => window.scrollTo({top: 0, behavior: "instant"}));
    await screenshot(page, size + "-quick-start-enlarged");
    assert.equal(await quick.evaluate(node => getComputedStyle(node).fontSize), "24px");
    await nav(page, "/clients", page.getByRole("heading", {name: "Tenants and users"}));
    await page.getByRole("button", {name: "Add user", exact: true}).click();
    const sheet = page.getByRole("dialog");
    assert.equal(await sheet.evaluate(node => getComputedStyle(node).animationName), "none");
    assert.ok(await sheet.getByRole("button", {name: "Create and issue key", exact: true}).isVisible());
    await screenshot(page, size + "-reduced-motion-enlarged");
    await sheet.getByRole("button", {name: "Cancel", exact: true}).click();
    await sheet.waitFor({state: "hidden"});
  }

  const branding = desktop.locator('.console-branding-form');
  await nav(desktop, "/system", branding);
  await branding.locator('[name="console-title"]').fill(sidebarTitle);
  await branding.locator('[name="login-title"]').fill(loginTitle);
  for (const [line, word] of artwork.entries()) await branding.locator('[name="login-artwork-' + line + '"]').fill(word);
  await branding.locator('[name="logo"]').setInputFiles(path.join(root, "sidebar.png"));
  const saveBranding = async () => {
    const write = desktop.waitForResponse(response => response.request().method() === "PUT" && response.url().endsWith("/v1/management/console-branding"));
    await branding.getByRole("button", {name: "Save", exact: true}).click();
    const response = await write;
    assert.equal(response.status(), 200, await response.text());
  };
  await saveBranding();
  await desktop.locator(".sidebar-brand").getByText(sidebarTitle, {exact: true}).waitFor();
  await assertLoginBrand(browser, dataURL("sidebar.png"), "private-login-inherited-logo");
  await branding.locator('[name="login_logo"]').setInputFiles(path.join(root, "login.png"));
  await saveBranding();
  const publicResponse = await fetch(base + "/management/branding");
  assert.deepEqual(await publicResponse.json(), {login_artwork: artwork, login_logo: dataURL("login.png"), login_title: loginTitle});
  assert.equal(publicResponse.headers.get("cache-control"), "no-store");
  const legacy = await fetch(base + "/v0/management/console-branding", {headers: admin});
  assert.deepEqual(await legacy.json(), {title: sidebarTitle, logo: dataURL("sidebar.png")});
  await reload(desktop);
  await desktop.locator(".sidebar-brand").getByText(sidebarTitle, {exact: true}).waitFor();
  await assertLoginBrand(browser, dataURL("login.png"), "private-login-separate-logo");
  execFileSync("docker", ["compose", "-p", "cliproxyapi-modify-management-console", "-f", path.join(root, "compose.yaml"), "restart"]);
  await waitForServer();
  await assertLoginBrand(browser, dataURL("login.png"), "private-login-after-restart");
  assert.deepEqual(errors, []);
  console.log("Passed management console acceptance at 390px and 1440px");
}

(async () => {
  await waitForServer();
  const browser = await chromium.launch({channel: "msedge"});
  try {
    await run(browser);
  } finally {
    await browser.close();
  }
})().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
