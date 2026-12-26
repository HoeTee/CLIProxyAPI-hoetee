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

var FORBIDDEN = [
  "部分记录",
  "记录不完整",
  "记录完整",
  "完整覆盖",
  "不能视为完整",
  "无分时数据",
  "无留存",
  "无 Token 记录",
  "无已扣积分",
  "未记录",
  "（部分）",
  "不能当成零用量",
  "已记录范围",
  "记录从"
];

check("official page has no completeness notes, coverage rows, or leftover empty coverage slots", function () {
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  var visible = html
    .replace(/<script[\s\S]*?<\/script>/g, "")
    .replace(/<style[\s\S]*?<\/style>/g, "");
  FORBIDDEN.forEach(function (s) {
    assert.ok(visible.indexOf(s) === -1, "visible copy still has " + s);
  });
  assert.ok(visible.indexOf("不完整") === -1, "visible 不完整");
  assert.ok(visible.indexOf("完整") === -1, "visible 完整");
  assert.ok(html.indexOf('id="coverage"') === -1);
  assert.ok(html.indexOf("help-cover") === -1);
  assert.ok(html.indexOf("help-recorded") === -1);
  assert.ok(html.indexOf('status-lab">记录') === -1);
  assert.ok((html.match(/class="help-row"/g) || []).length === 5);
  assert.ok(html.indexOf("repeat(5, minmax(1.5em, auto))") !== -1);
  assert.ok(html.indexOf("repeat(7, 1.5em)") === -1);
  assert.ok(html.indexOf("calc(7 * 1.5em)") === -1);
  assert.ok(html.indexOf("fillSlot(\"coverage\"") === -1);
  assert.ok(html.indexOf("usage-dashboard-ui: v9-live-init-period-cache") !== -1);
  assert.ok(html.indexOf(">V9<") !== -1);
  // underlying coverage metadata in the embedded snapshot remains, not displayed
  assert.ok(html.indexOf("coverage_start") !== -1);
  assert.ok(html.indexOf("coverage_complete") !== -1);
  assert.ok(html.indexOf("token_coverage") !== -1);
});

check("runtime status labels for live, failure, and unconfigured remain visible", function () {
  assert.strictEqual(L.statusKindLabel("live"), "实时");
  assert.strictEqual(L.statusKindLabel("fail"), "连接失败");
  assert.strictEqual(L.statusKindLabel("unconfigured"), "未配置");
  assert.strictEqual(L.statusKindLabel("loading"), "加载中");
  assert.strictEqual(L.statusKindLabel("snapshot"), "离线快照");
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  assert.ok(html.indexOf("连接失败") !== -1);
  assert.ok(html.indexOf("未配置") !== -1);
  assert.ok(html.indexOf("banner.unconfigured") !== -1);
  assert.ok(html.indexOf("id=\"status-kind\"") !== -1);
  var fail = L.statusSlots("fail", {
    period: "today",
    from: "2026-11-21T00:00:00+08:00",
    to: "2026-11-21T18:00:00+08:00",
    fetched_at: "2026-11-21T18:00:00+08:00"
  }, "2026-11-21T17:50:00+08:00");
  assert.strictEqual(fail.kind, "连接失败");
  assert.ok(fail.updated);
  var unconf = L.resolveStatusKind({
    servedHere: true,
    unconfigured: true,
    loading: false,
    connected: false,
    hasLastSuccess: false,
    requestFailed: true
  });
  assert.strictEqual(unconf, "unconfigured");
});

check("unknown values stay unknown as —, never 0, and partial flags do not add notes", function () {
  var gap = { status: "outside_coverage", calls: null, charged_points: null, total_tokens: null };
  assert.strictEqual(L.bucketDisplay(gap, "calls"), "—");
  assert.strictEqual(L.bucketDisplay(gap, "tokens"), "—");
  assert.strictEqual(L.bucketDisplay(gap, "points"), "—");
  assert.strictEqual(L.bucketNumeric(gap, "tokens"), null);

  var missing = { status: "complete", calls: 4, charged_points: null, total_tokens: null };
  assert.strictEqual(L.bucketDisplay(missing, "calls"), "4 次");
  assert.strictEqual(L.bucketDisplay(missing, "tokens"), "—");
  assert.strictEqual(L.bucketDisplay(missing, "points"), "—");
  assert.notStrictEqual(L.bucketDisplay(missing, "tokens"), "0");
  assert.notStrictEqual(L.bucketDisplay(missing, "tokens"), "0 Token");
  assert.notStrictEqual(L.bucketDisplay(missing, "points"), "0.00 积分");

  var zero = { status: "complete", calls: 0, charged_points: null, total_tokens: null };
  assert.strictEqual(L.bucketDisplay(zero, "calls"), "0 次");
  assert.strictEqual(L.bucketDisplay(zero, "tokens"), "无调用");
  assert.strictEqual(L.bucketDisplay(zero, "points"), "无调用");

  var partialTok = { status: "complete", calls: 8, total_tokens: 40, tokens_partial: true };
  assert.strictEqual(L.bucketDisplay(partialTok, "tokens"), "40 Token");
  assert.ok(L.bucketDisplay(partialTok, "tokens").indexOf("部分") === -1);

  var partialPts = { status: "complete", calls: 8, charged_points: 12.5, points_partial: true };
  assert.strictEqual(L.bucketDisplay(partialPts, "points"), "12.50 积分");
  assert.ok(L.bucketDisplay(partialPts, "points").indexOf("部分") === -1);

  var userPartial = { calls: 8, tokens: 20000, tokens_partial: true, points: null };
  assert.strictEqual(L.displayValue(userPartial, "tokens"), "2万 Token");
  assert.ok(L.displayValue(userPartial, "tokens").indexOf("部分记录") === -1);
  assert.strictEqual(L.displayValue(userPartial, "points"), "—");
  var userZero = { calls: 0, tokens: null, points: null };
  assert.strictEqual(L.displayValue(userZero, "calls"), "0 次");
  assert.strictEqual(L.displayValue(userZero, "tokens"), "无调用");
});

check("partial history days keep unknown width 0, in-progress mark only, metadata flags untouched", function () {
  var user = {
    calls: 10,
    tokens: 800,
    points: "10.25",
    days: [
      { date: "2026-11-01", label: "11/01 周日", status: "outside_coverage", calls: null, total_tokens: null, charged_points: null },
      { date: "2026-11-11", label: "11/11 周三", status: "partial", calls: 0, total_tokens: null, charged_points: null },
      { date: "2026-11-21", label: "11/21 周六", status: "in_progress", in_progress: true, calls: 10, total_tokens: 800, charged_points: "10.25", tokens_partial: true }
    ]
  };
  var model = L.detailBuckets(user, "month", "tokens");
  assert.strictEqual(model.rows[0].display, "—");
  assert.strictEqual(model.rows[0].value, null);
  assert.strictEqual(model.rows[0].width, 0);
  assert.strictEqual(model.rows[0].mark, "");
  assert.strictEqual(model.rows[1].display, "无调用");
  assert.strictEqual(model.rows[1].mark, "");
  assert.ok(model.rows[1].mark.indexOf("部分") === -1);
  assert.strictEqual(model.rows[2].display, "800 Token");
  assert.ok(model.rows[2].display.indexOf("部分") === -1);
  assert.strictEqual(model.rows[2].mark, "（进行中）");
  assert.strictEqual(user.days[2].tokens_partial, true);
  var payload = { period: "month", coverage_complete: false, coverage_start: "2026-11-11T14:48:56.289000+08:00" };
  assert.strictEqual(payload.coverage_complete, false);
  assert.strictEqual(L.coverageNote(payload), "");
  assert.strictEqual(L.statusSlots("live", payload, null).coverage, undefined);
});

check("metric units and zero calls stay after completeness-copy removal", function () {
  var user = { calls: 295, points: "4813.03398", tokens: 50041093 };
  assert.strictEqual(L.displayValue(user, "calls"), "295 次");
  assert.ok(L.displayValue(user, "points").indexOf("积分") !== -1);
  assert.ok(L.displayValue(user, "tokens").indexOf("Token") !== -1);
  assert.strictEqual(L.formatMetricText("calls", 0), "0 次");
});

console.log("passed " + passed + " no-coverage-notes tests");
