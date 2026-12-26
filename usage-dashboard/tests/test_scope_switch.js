"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const html = fs.readFileSync(path.join(__dirname, "../app/static/index.html"), "utf8");
const script = html.match(/(\(function \(root, factory\)[\s\S]*?)<\/script>/);
const context = vm.createContext({AbortController});
vm.runInContext(script[1], context);

async function testSwitch() {
  const requests = [];
  const board = context.UsageLiveLogic.createLiveBoard({
    canFetch: scope => Boolean(scope),
    fetch: (period, signal, scope) => new Promise(resolve => requests.push({period, signal, scope, resolve})),
  });
  const oldScope = {provider: "codex", tenant: "union_staff"};
  const newScope = {provider: "glm-coding-plan", tenant: "ops"};
  const old = board.setScope(oldScope);
  const fresh = board.setScope(newScope);
  assert.ok(requests[0].signal.aborted);
  assert.equal(board.view().data.users.length, 0);
  requests[1].resolve({period: "today", ...newScope, users: [{id: "bob"}]});
  await fresh.promise;
  requests[0].resolve({period: "today", ...oldScope, users: [{id: "alice"}]});
  await old.promise;
  assert.equal(board.view().data.tenant, "ops");
  assert.equal(board.view().data.users[0].id, "bob");

  const switched = board.setScope(oldScope);
  requests[2].resolve({period: "today", ...newScope, users: [{id: "bob"}]});
  await switched.promise;
  assert.equal(board.view().requestFailed, true);
  assert.equal(board.view().data.users.length, 0);
  console.log("Scope switch aborts stale requests and rejects mismatched responses");
}

async function testTenantOptionsFollowProvider() {
  const makeSelect = () => ({
    value: "", dataset: {}, options: [],
    add(option) {
      option.remove = () => { this.options = this.options.filter(entry => entry !== option); };
      this.options.push(option);
    },
    addEventListener(name, listener) { this[name] = listener; },
  });
  const providerSelect = makeSelect();
  const tenantSelect = makeSelect();
  const requests = [];
  const scopes = [];
  const retries = new Map();
  const providers = ["codex", "glm", "deepseek"].map((id, i) => ({id, name: id, unit: ["credits", "points", "CNY"][i]}));
  const ui = vm.createContext({
    providerSelect, tenantSelect, AbortController, URLSearchParams,
    L: context.UsageLiveLogic, updateStatus: () => {},
    Option: function (label, value) { Object.assign(this, {label, value}); },
    location: {origin: "http://localhost"}, visible: true, language: "zh",
    scopeOptions: null, selectedScope: null, optionsPending: null, optionsRetry: null, pendingScope: null, scopeNotice: "",
    scopeStatus: {}, openId: null, detailUserId: null, metric: "calls", tr: zh => zh,
    motion: {snapAll() {}, reset() {}}, board: {setScope: scope => scopes.push(scope)},
    setTimeout: (run, delay) => {
      const id = Symbol();
      retries.set(id, {run, delay});
      return id;
    },
    clearTimeout: id => retries.delete(id),
    fetch: (url, {signal}) => new Promise(resolve => requests.push({url: new URL(url), signal, resolve})),
  });
  const start = html.indexOf("  function selectScope() {");
  vm.runInContext(html.slice(start, html.indexOf("  languageToggle.addEventListener", start)), ui);
  const respond = async (request, provider, ids) => {
    const tenants = ids.map(id => ({id, name: id}));
    request.resolve({ok: true, json: async () => ({providers, tenants, defaults: {provider, tenant: ids[0]}})});
    await new Promise(resolve => setImmediate(resolve));
  };
  const tenantIDs = () => tenantSelect.options.map(option => option.value).filter(Boolean);

  vm.runInContext("refreshOptions()", ui);
  assert.equal(requests[0].url.searchParams.get("provider"), "");
  await respond(requests[0], "codex", ["union_staff", "awardees"]);
  assert.deepEqual(tenantIDs(), ["union_staff", "awardees"]);
  assert.equal(scopes.at(-1).tenant, "union_staff");

  ui.metric = "tokens";
  ui.openId = "member";
  tenantSelect.value = "awardees";
  tenantSelect.change();
  assert.equal(ui.metric, "tokens");
  assert.equal(ui.openId, null);
  assert.equal(scopes.at(-1).tenant, "awardees");
  providerSelect.value = "glm";
  providerSelect.change();
  assert.deepEqual(tenantIDs(), []);
  assert.equal(ui.metric, "tokens");
  assert.equal(scopes.at(-1), null);
  assert.equal(requests[1].url.searchParams.get("provider"), "glm");

  providerSelect.value = "deepseek";
  providerSelect.change();
  assert.ok(requests[1].signal.aborted);
  await respond(requests[2], "deepseek", ["ops"]);
  await respond(requests[1], "glm", ["awardees"]);
  assert.deepEqual(tenantIDs(), ["ops"]);
  assert.equal(ui.metric, "tokens");
  assert.equal(scopes.at(-1).provider, "deepseek");
  assert.equal(scopes.at(-1).tenant, "ops");
  vm.runInContext("refreshOptions()", ui);
  requests[3].resolve({ok: false, status: 503, json: async () => ({error: "snapshot_pending"})});
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(ui.scopeNotice, "snapshot-pending");
  assert.match(ui.scopeStatus.textContent, /正在生成用量快照/);
  assert.equal(scopes.at(-1), null);
  assert.equal(retries.size, 1);
  const [retryID, retry] = retries.entries().next().value;
  assert.equal(retry.delay, 5000);
  retries.delete(retryID);
  retry.run();
  assert.equal(requests.length, 5);
  assert.equal(ui.scopeNotice, "snapshot-pending");
  assert.equal(requests[4].url.searchParams.get("provider"), "deepseek");
  await respond(requests[4], "deepseek", ["awardees", "ops"]);
  assert.equal(retries.size, 0);
  assert.equal(ui.metric, "tokens");
  assert.equal(ui.scopeNotice, "");
  assert.equal(scopes.at(-1).provider, "deepseek");
  assert.equal(scopes.at(-1).tenant, "ops");
  vm.runInContext("refreshOptions()", ui);
  requests[5].resolve({ok: false, status: 503, json: async () => ({error: "server_not_configured"})});
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(ui.scopeNotice, "unconfigured");
  assert.match(ui.scopeStatus.textContent, /未配置读取密钥/);
  assert.equal(scopes.at(-1), null);
  assert.deepEqual(tenantIDs(), []);
  assert.equal(retries.size, 0);
  vm.runInContext("refreshOptions()", ui);
  assert.equal(requests[6].url.searchParams.get("provider"), "deepseek");
  await respond(requests[6], "deepseek", ["awardees", "ops"]);
  assert.equal(scopes.at(-1).tenant, "ops");
  assert.equal(ui.scopeStatus.textContent, "");
  console.log("Provider selector loads matching tenants and ignores stale options");
}

function testDisplayStatus() {
  const ui = vm.createContext({isServedHere: () => true, scopeNotice: "", boardStatus: "snapshot"});
  const start = html.indexOf("  function displayStatusKind() {");
  vm.runInContext(html.slice(start, html.indexOf("  function updateStatus()", start)), ui);
  assert.equal(ui.displayStatusKind(), "loading");
  for (const [notice, kind] of [["unconfigured", "unconfigured"], ["error", "fail"], ["providers", "empty"],
    ["tenants", "empty"], ["snapshot-pending", "snapshot-pending"]]) {
    ui.scopeNotice = notice;
    assert.equal(ui.displayStatusKind(), kind);
    assert.notEqual(context.UsageLiveLogic.statusKindLabel(kind), "离线快照");
  }
  ui.scopeNotice = "";
  ui.boardStatus = "snapshot-ready";
  assert.equal(ui.displayStatusKind(), "snapshot-ready");
  ui.isServedHere = () => false;
  assert.equal(ui.displayStatusKind(), "snapshot");
}

async function testOlderPeriodCache() {
  const scope = {provider: "glm-coding-plan", tenant: "ops"};
  const requests = [];
  const board = context.UsageLiveLogic.createLiveBoard({
    period: "week",
    canFetch: active => Boolean(active),
    fetch: period => new Promise(resolve => requests.push({period, resolve})),
  });
  const respond = (period, to, calls) => {
    const request = requests.at(-1);
    assert.equal(request.period, period);
    request.resolve({...scope, period, to, users: [{id: "bob", calls}]});
    return board.store[period].inflight.promise;
  };
  board.setScope(scope);
  await respond("week", "2026-12-01T10:00:00+08:00", 0);
  board.setPeriod("today");
  await respond("today", "2026-12-01T10:00:10+08:00", 1);
  board.setPeriod("week");
  assert.equal(requests.length, 3);
  assert.equal(board.view().loading, true);
  assert.equal(board.view().data.users.length, 0);
  await respond("week", "2026-12-01T10:00:10+08:00", 1);
  assert.equal(board.view().data.users[0].calls, 1);
  board.setPeriod("today");
  assert.equal(requests.length, 3);
  assert.equal(board.view().data.users[0].calls, 1);
  console.log("Period switch refreshes an older cutoff and reuses a matching cutoff");
}

function testChargeSelection() {
  const ui = vm.createContext({
    metric: "points", chargeUnit: "credits", chargeChanged: false,
    isServedHere: () => true, tr: zh => zh,
    fillSlot: (_, value) => { ui.notice = value; },
  });
  const start = html.indexOf("  function updateMetricUnit() {");
  vm.runInContext(html.slice(start, html.indexOf("  function apply()", start)), ui);
  const transition = (scope, data = {}) => {
    ui.selectedScope = scope;
    ui.data = data;
    ui.updateMetricUnit();
  };
  transition(null);
  assert.equal(ui.metric, "points");
  assert.equal(ui.data.billing_unit, null);
  transition({unit: "credits"});
  assert.equal(ui.metric, "points");
  assert.equal(ui.notice, "");
  for (const unit of ["CNY", "AFP", "points", null]) {
    ui.metric = "points";
    ui.chargeChanged = false;
    transition({unit: "credits"}, {billing_unit: unit});
    assert.equal(ui.metric, "calls");
    assert.match(ui.notice, /计费单位.*调用次数/);
  }
  ui.isServedHere = () => false;
  ui.metric = "points";
  ui.chargeUnit = "points";
  ui.chargeChanged = false;
  transition(null);
  assert.equal(ui.metric, "points");
  assert.equal(ui.data.billing_unit, "points");
  console.log("Charges survive compatible scopes and explain a fallback for changed or missing units");
}

async function testSnapshotStatus() {
  const L = context.UsageLiveLogic;
  const scope = {provider: "glm-coding-plan", tenant: "ops"};
  const report = {
    ...scope,
    period: "today",
    from: "2026-12-01T00:00:00+08:00",
    to: "2026-12-01T10:00:00+08:00",
    fetched_at: "2026-12-01T10:00:00+08:00",
    snapshot_generated_at: "2026-12-01T10:01:00+08:00",
    users: [{id: "operator", calls: 4}],
  };
  let reply;
  const board = L.createLiveBoard({
    canFetch: active => Boolean(active),
    fetch: async () => reply(),
  });
  reply = () => { throw Object.assign(new Error("pending"), {usageKind: "snapshot-pending"}); };
  await board.setScope(scope).promise;
  assert.equal(board.view().kind, "snapshot-pending");
  assert.equal(board.view().data.users.length, 0);

  for (const stale of [false, true]) {
    reply = () => ({...report, snapshot_stale: stale});
    await board.requestPeriod("today", {force: true}).promise;
    const view = board.view();
    const slots = L.statusSlots(view.kind, view.data, view.lastLiveOkAt);
    assert.equal(view.kind, stale ? "snapshot-stale" : "snapshot-ready");
    assert.equal(slots.kind, stale ? "快照待更新" : "用量快照");
    assert.equal(slots.cutoff, "2026-12-01 10:00:00");
    assert.equal(slots.updated, "10:01");
    assert.equal(view.data.users[0].calls, 4);
  }
  reply = () => { throw Object.assign(new Error("configuration removed"), {usageKind: "unconfigured"}); };
  await board.requestPeriod("today", {force: true}).promise;
  assert.equal(board.view().kind, "unconfigured");
  assert.equal(board.view().live, false);
  assert.equal(board.view().data.users.length, 0);
  reply = () => ({...report, totals: {calls: 0}, users: []});
  await board.requestPeriod("today", {force: true}).promise;
  assert.equal(board.view().live, true);
  assert.equal(board.view().data.totals.calls, 0);
  console.log("Snapshot status preserves the last report's cutoff and generation time");
}

testChargeSelection();
testDisplayStatus();
Promise.all([testSwitch(), testTenantOptionsFollowProvider(), testOlderPeriodCache(), testSnapshotStatus()]).catch(error => {
  console.error(error);
  process.exitCode = 1;
});
