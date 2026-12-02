#!/usr/bin/env node
"use strict";
var assert = require("assert");
var fs = require("fs");
var path = require("path");
var L = require("./client-logic.js");

var passed = 0;
function check(name, fn) {
  fn();
  passed += 1;
  console.log("ok  " + name);
}

check("resolveStatusKind keeps last success live during poll, loading only on first fetch", function () {
  assert.strictEqual(L.resolveStatusKind({ servedHere: false }), "snapshot");
  assert.strictEqual(L.resolveStatusKind({
    servedHere: true, loading: true, hasLastSuccess: false, connected: false, requestFailed: false
  }), "loading");
  assert.strictEqual(L.resolveStatusKind({
    servedHere: true, loading: true, hasLastSuccess: true, connected: true, requestFailed: false
  }), "live");
  assert.strictEqual(L.resolveStatusKind({
    servedHere: true, loading: false, hasLastSuccess: true, connected: true, requestFailed: false
  }), "live");
  assert.strictEqual(L.resolveStatusKind({
    servedHere: true, loading: false, hasLastSuccess: true, connected: false, requestFailed: true
  }), "fail");
  assert.strictEqual(L.resolveStatusKind({
    servedHere: true, unconfigured: true, loading: false, requestFailed: true
  }), "unconfigured");
  assert.strictEqual(L.resolveStatusKind({
    servedHere: true, loading: true, hasLastSuccess: false, requestFailed: true, unconfigured: false
  }), "fail");
});

check("classifyUsageHttp distinguishes missing configuration and pending snapshots", function () {
  assert.strictEqual(L.classifyUsageHttp(200, { ok: true }), "ok");
  assert.strictEqual(L.classifyUsageHttp(503, { ok: false, error: "server_not_configured" }), "unconfigured");
  assert.strictEqual(L.classifyUsageHttp(503, { ok: false, error: "snapshot_pending" }), "snapshot-pending");
  assert.strictEqual(L.classifyUsageHttp(503, { ok: false, error: "upstream_blocked" }), "fail");
  assert.strictEqual(L.classifyUsageHttp(502, { ok: false, error: "upstream_failed" }), "fail");
  assert.strictEqual(L.classifyUsageHttp(403, {}), "fail");
  assert.strictEqual(L.statusKindLabel("unconfigured"), "未配置");
});

check("display and bucket formats share units; zero is not null; metrics are not mixed", function () {
  var user = { calls: 4, points: "12.5", tokens: 2000 };
  assert.strictEqual(L.displayValue(user, "calls"), "4 次");
  assert.strictEqual(L.displayValue(user, "points"), "12.50 积分");
  assert.strictEqual(L.displayValue(user, "tokens"), "2,000 Token");
  assert.strictEqual(L.formatMetricText("calls", 4), L.displayValue(user, "calls"));
  assert.ok(L.displayValue(user, "points").indexOf("Token") === -1);
  assert.ok(L.displayValue(user, "tokens").indexOf("积分") === -1);

  var zero = { calls: 0, points: null, tokens: null };
  assert.strictEqual(L.displayValue(zero, "calls"), "0 次");
  assert.strictEqual(L.displayValue(zero, "points"), "无调用");
  assert.strictEqual(L.displayValue(zero, "tokens"), "无调用");

  var missing = { calls: 3, points: null, tokens: null };
  assert.strictEqual(L.displayValue(missing, "points"), "—");
  assert.strictEqual(L.displayValue(missing, "tokens"), "—");

  var hour = { calls: 3, charged_points: "12.5", total_tokens: 2000, status: "complete" };
  assert.strictEqual(L.bucketDisplay(hour, "calls"), "3 次");
  assert.strictEqual(L.bucketDisplay(hour, "points"), "12.50 积分");
  assert.strictEqual(L.bucketDisplay(hour, "tokens"), "2,000 Token");

  var large = { calls: 654, points: "8667.11922", tokens: 88106474 };
  assert.strictEqual(L.displayValue(large, "tokens"), "8,810.6万 Token");
  assert.strictEqual(L.displayValue(large, "points"), "8,667.12 积分");
  var shown = [L.displayValue(large, "calls"), L.displayValue(large, "points"), L.displayValue(large, "tokens")];
  shown.forEach(function (s) {
    assert.ok(s.indexOf("…") === -1 && s.indexOf("...") === -1, s);
  });
});

check("axis ticks share one domain with bars and adapt to metric, period max, and all-zero", function () {
  var calls = L.axisTicks("calls", 654);
  assert.ok(calls.top >= 654);
  assert.strictEqual(calls.ticks[0].pos, 0);
  assert.strictEqual(calls.ticks[0].label, "0");
  assert.strictEqual(calls.ticks[calls.ticks.length - 1].pos, 100);
  assert.strictEqual(calls.ticks[1].pos, 50);
  var longest = L.barPct(654, calls.top);
  assert.ok(longest <= 100);
  assert.ok(longest > 0);
  // two users share the same top
  assert.strictEqual(L.barPct(100, calls.top) * 654 / 100, L.barPct(654, calls.top) * 100 / 100);
  assert.strictEqual(L.axisTicks("calls", 100).top, L.axisTicks("calls", 100).top);

  var tokens = L.axisTicks("tokens", 88106474);
  assert.ok(tokens.top >= 88106474);
  assert.ok(tokens.ticks[tokens.ticks.length - 1].label.indexOf("万") !== -1);
  assert.notStrictEqual(tokens.ticks[tokens.ticks.length - 1].label, calls.ticks[calls.ticks.length - 1].label);

  var points = L.axisTicks("points", 8667.11922);
  assert.notStrictEqual(points.ticks[points.ticks.length - 1].label, tokens.ticks[tokens.ticks.length - 1].label);

  var zero = L.axisTicks("calls", 0);
  assert.strictEqual(zero.top, 0);
  assert.strictEqual(zero.ticks[0].label, "0");
  assert.strictEqual(zero.ticks[zero.ticks.length - 1].label, "0");
  assert.strictEqual(L.barPct(0, zero.top), 0);
  assert.strictEqual(L.barPct(10, 0), 0);
});

check("status labels only include real kinds, coverage is not a status field", function () {
  var labels = ["snapshot", "live", "fail", "loading", "unconfigured"].map(L.statusKindLabel);
  assert.deepStrictEqual(labels, ["离线快照", "实时", "连接失败", "加载中", "未配置"]);
  var slots = L.statusSlots("live", {
    period: "today",
    from: "2026-11-21T00:00:00+08:00",
    to: "2026-11-21T14:17:39+08:00",
    fetched_at: "2026-11-21T14:17:39+08:00",
    coverage_complete: false
  }, null);
  assert.strictEqual(slots.kind, "实时");
  assert.strictEqual(slots.coverage, undefined);
  assert.strictEqual(slots.updated.length, 5);
});

check("official page drops hour-value ellipsis and packed status rows; keeps poll interval", function () {
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  assert.ok(html.indexOf("text-overflow: ellipsis") !== -1); // labels may still clip
  assert.ok(html.indexOf(".hour > span, .hour b") === -1);
  assert.ok(/\.hour b \{[^}]*overflow:\s*visible/.test(html));
  assert.ok(html.indexOf("7.75em") === -1);
  assert.ok(html.indexOf("grid-template-columns: 4em minmax(0, 1fr)") !== -1);
  assert.ok(html.indexOf("L.createLiveBoard") !== -1);
  assert.ok(html.indexOf("pollIntervalMs: 10000") !== -1);
  assert.ok(html.indexOf("board.start()") !== -1);
  assert.ok(html.indexOf("board.setVisible(visible)") !== -1);
  assert.ok(html.indexOf("L.statusSlots") !== -1);
  assert.ok(html.indexOf("L.axisTicks") !== -1);
  assert.ok(html.indexOf("L.classifyUsageHttp") !== -1);
  // number texts at 320/390 should not need ellipsis if compact units stay short
  var sample = L.displayValue({ calls: 981, points: "16848.695818", tokens: 121909438 }, "tokens");
  assert.ok(sample.length <= 18, sample);
  assert.ok(sample.indexOf("...") === -1);
});

console.log("passed " + passed + " checks");
