const assert = require("node:assert/strict");
const {chromium} = require("playwright");

// Run only against TestTenantBrowserAcceptanceServer and its local board.
const gateway = "http://127.0.0.1:" + (process.env.TENANT_BROWSER_PORT || "8937");
const board = "http://127.0.0.1:" + (process.env.USAGE_PORT || "18765");

async function check(browser) {
  const context = await browser.newContext({locale: "zh-CN", timezoneId: "Asia/Shanghai"});
  await context.grantPermissions(["clipboard-read", "clipboard-write"], {origin: board});
  const report = await context.newPage();
  const errors = [];
  report.on("pageerror", error => errors.push(error.message));
  await report.goto(board);
  await report.locator("#usage-tenant option").first().waitFor({state: "attached"});
  await report.locator('[data-metric="tokens"]').click();
  const choice = report.locator("#usage-tenant");
  const tenant = await choice.evaluate(el => [...el.options].find(option => option.value && !option.selected)?.value);
  assert.ok(tenant, "the fixture needs two active tenants");
  const loaded = report.waitForResponse(response => {
    const {pathname, searchParams} = new URL(response.url());
    return pathname === "/api/usage" && searchParams.get("tenant") === tenant && searchParams.get("period") === "week" && response.ok();
  });
  await choice.selectOption(tenant);
  await report.locator('[data-period="week"]').click();
  const snapshot = await (await loaded).json();
  assert.equal(await report.locator('[data-metric="tokens"]').getAttribute("aria-pressed"), "true");
  await report.waitForFunction(total => {
    const el = document.querySelector("#total-value");
    return el && el.textContent.replace(/\D/g, "") === String(total);
  }, snapshot.totals.tokens);
  await report.locator("#copy-cutoff").click();
  await report.locator("#copy-status").filter({hasText: /./}).waitFor();
  const cutoff = await report.evaluate(() => navigator.clipboard.readText());
  assert.equal(Date.parse(cutoff.replace(" ", "T") + "+08:00"), Date.parse(snapshot.to));
  const row = report.locator("#rows button.row").first();
  await row.press("Enter");
  await report.locator("#rows button.row:first-child + #person").waitFor();
  await report.keyboard.press("Escape");
  await report.locator("#person").waitFor({state: "hidden"});
  assert.ok(await row.evaluate(element => document.activeElement === element));

  const page = await context.newPage();
  page.on("pageerror", error => errors.push(error.message));
  const writes = [];
  page.on("request", request => {
    if (request.url().includes("/usage-board/") && request.method() !== "GET") writes.push(request.method());
  });
  await page.goto(gateway + "/management.html");
  const key = page.locator('[name="cpa-management-key"]');
  await key.fill("tenant-browser-fixture");
  await key.press("Enter");
  await page.locator(".sidebar-brand").waitFor({state: "attached"});
  await page.goto(gateway + "/management.html#/usage-history?" + new URLSearchParams({provider: snapshot.provider, tenant}));
  await page.locator(".ax-management-range-row").getByText("本周", {exact: true}).click();
  await page.getByRole("button", {name: "按看板截止时间查询"}).click();
  await page.locator('input[name="cutoff"]').fill(cutoff);
  const atCutoff = page.waitForResponse(response => {
    const {pathname, searchParams} = new URL(response.url());
    return pathname.endsWith("/usage-history/summary") && Date.parse(searchParams.get("to")) === Date.parse(snapshot.to);
  });
  await page.locator(".history-time-form [type=submit]").click();
  const response = await atCutoff;
  assert.equal(response.status(), 200);
  const params = new URL(response.url()).searchParams;
  for (const field of ["tenant", "provider"]) assert.equal(params.get(field), snapshot[field], field);
  assert.equal(Date.parse(params.get("from")), Date.parse(snapshot.from));
  const {totals} = await response.json();
  for (const field of ["calls", "input_tokens", "output_tokens"]) assert.equal(totals[field], snapshot.totals[field], field);
  assert.equal(totals.input_tokens + totals.output_tokens, snapshot.totals.tokens);
  await page.getByRole("button", {name: "总 Token", exact: true}).click();
  await page.locator(".history-rank-details").first().click();
  await page.locator(".history-details tbody tr").first().waitFor();
  assert.deepEqual(writes, []);
  assert.deepEqual(errors, []);
  console.log("Matched", snapshot.provider, tenant, cutoff, totals.calls, "requests and", snapshot.totals.tokens, "tokens");
}

async function main() {
  const browser = await chromium.launch({executablePath: process.env.CHROMIUM_PATH || undefined});
  try {
    await check(browser);
  } finally {
    await browser.close();
  }
}

main().catch(error => {console.error(error); process.exitCode = 1;});
