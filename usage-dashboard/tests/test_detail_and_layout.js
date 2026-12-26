#!/usr/bin/env node
"use strict";
var assert = require("assert");
var fs = require("fs");
var path = require("path");
var { spawnSync } = require("child_process");
var L = require("./client-logic.js");

var passed = 0;
function check(name, fn) {
  fn();
  passed += 1;
  console.log("ok  " + name);
}

var user = {
  id: "heyuling",
  name: "何雨玲",
  calls: 10,
  hours: [
    { hour: "10:00", calls: 4, charged_points: "12.5", total_tokens: 2000, tokens_recorded: true, points_recorded: true, status: "complete" },
    { hour: "11:00", calls: 6, charged_points: null, total_tokens: null, tokens_recorded: false, points_recorded: false, status: "in_progress", in_progress: true }
  ],
  days: [
    { date: "2026-11-01", label: "11/01 周日", status: "outside_coverage", calls: null, charged_points: null, total_tokens: null },
    { date: "2026-11-19", label: "11/19 周四", status: "complete", calls: 4, charged_points: "10.25", total_tokens: 800, tokens_recorded: true, points_recorded: true },
    { date: "2026-11-20", label: "11/20 周五", status: "in_progress", in_progress: true, calls: 6, charged_points: "3", total_tokens: 200, tokens_recorded: true, points_recorded: true }
  ]
};

check("detail title and bar values follow the selected metric", function () {
  var calls = L.detailBuckets(user, "today", "calls");
  assert.strictEqual(calls.title, "当日逐小时调用次数");
  assert.strictEqual(calls.rows[0].display, "4 次");
  assert.strictEqual(calls.rows[0].value, 4);
  assert.strictEqual(calls.rows[0].width, 66.7);
  assert.strictEqual(calls.rows[1].display, "6 次");
  assert.strictEqual(calls.rows[1].width, 100);
  assert.strictEqual(calls.rows[1].inProgress, true);

  var points = L.detailBuckets(user, "today", "points");
  assert.strictEqual(points.title, "当日逐小时已扣积分");
  assert.strictEqual(points.rows[0].display, "12.50 积分");
  assert.strictEqual(points.rows[0].value, 12.5);
  assert.strictEqual(points.rows[0].width, 100);
  assert.strictEqual(points.rows[1].display, "—");
  assert.strictEqual(points.rows[1].value, null);
  assert.strictEqual(points.rows[1].width, 0);
  assert.strictEqual(points.rows[1].missing, true);

  var tokens = L.detailBuckets(user, "today", "tokens");
  assert.strictEqual(tokens.title, "当日逐小时总 Token");
  assert.strictEqual(tokens.rows[0].display, "2,000 Token");
  assert.strictEqual(tokens.rows[0].value, 2000);
  assert.strictEqual(tokens.rows[1].display, "—");
});

check("switching metric on an already open user rebuilds the same buckets", function () {
  var first = L.detailBuckets(user, "week", "calls");
  var next = L.detailBuckets(user, "week", "tokens");
  assert.strictEqual(first.title, "本周按日调用次数");
  assert.strictEqual(next.title, "本周按日总 Token");
  assert.strictEqual(first.rows[0].display, "—");
  assert.strictEqual(next.rows[0].display, "—");
  assert.strictEqual(first.rows[1].display, "4 次");
  assert.strictEqual(next.rows[1].display, "800 Token");
  assert.strictEqual(next.rows[1].width, 100);
  assert.strictEqual(next.rows[2].display, "200 Token");
  assert.strictEqual(next.rows[2].width, 25);
});

check("zero-call buckets say 无调用, not 0 tokens or points", function () {
  var empty = {
    hours: [{ hour: "00:00", calls: 0, charged_points: null, total_tokens: null, status: "complete" }]
  };
  assert.strictEqual(L.bucketDisplay(empty.hours[0], "tokens"), "无调用");
  assert.strictEqual(L.bucketDisplay(empty.hours[0], "points"), "无调用");
  assert.strictEqual(L.bucketDisplay(empty.hours[0], "calls"), "0 次");
});

check("partial token observations are labeled, not filled as a fake complete 0", function () {
  var b = { calls: 3, total_tokens: 40, tokens_recorded: true, tokens_partial: true, status: "complete" };
  assert.strictEqual(L.bucketDisplay(b, "tokens"), "40 Token");
});

check("short range + status + coverage stay compact and timezone-stable", function () {
  var today = { period: "today", from: "2026-11-20T00:00:00+08:00", to: "2026-11-20T13:21:36+08:00", coverage_complete: true };
  var week = { period: "week", from: "2026-11-16T00:00:00+08:00", to: "2026-11-20T13:21:36+08:00", coverage_complete: true };
  var month = { period: "month", from: "2026-11-01T00:00:00+08:00", to: "2026-11-20T13:21:36+08:00", coverage_complete: false };
  assert.strictEqual(L.shortPeriodRange(today), "今天 11/20 · 截止 13:21");
  assert.strictEqual(L.shortPeriodRange(week), "本周 11/16–11/20 · 截止 13:21");
  assert.strictEqual(L.shortPeriodRange(month), "本月 11/01–11/20 · 截止 13:21");
  assert.ok(L.shortPeriodRange(today).length <= 28);
  assert.ok(L.shortPeriodRange(week).length <= 28);
  assert.ok(L.shortPeriodRange(month).length <= 28);
  assert.strictEqual(L.shortStatusLine("snapshot", today.to), "离线快照 · 13:21");
  assert.strictEqual(L.shortStatusLine("live", today.to), "实时 · 13:21");
  assert.strictEqual(L.shortStatusLine("fail", today.to, today.to), "连接失败 · 上次 13:21");
  assert.strictEqual(L.shortCoverageLine(today), "");
  assert.strictEqual(L.shortCoverageLine(week), "");
  assert.strictEqual(L.shortCoverageLine(month), "");
  var todaySlots = L.statusSlots("snapshot", today, null);
  assert.strictEqual(todaySlots.period, "今天");
  assert.strictEqual(todaySlots.dates, "2026年11月20日");
  assert.strictEqual(todaySlots.cutoff, "2026-11-20 13:21:36");
  assert.strictEqual(todaySlots.kind, "离线快照");
  assert.strictEqual(todaySlots.updated, "13:21");
  assert.strictEqual(todaySlots.coverage, undefined);
  assert.strictEqual(today.coverage_complete, true);
  var weekSlots = L.statusSlots("live", week, null);
  assert.strictEqual(weekSlots.period, "本周");
  assert.strictEqual(weekSlots.dates, "2026年11月16日–2026年11月20日");
  assert.strictEqual(weekSlots.kind, "实时");
  var failSlots = L.statusSlots("fail", today, today.to);
  assert.strictEqual(failSlots.kind, "连接失败");
  assert.strictEqual(failSlots.updated, "13:21");
  var loadSlots = L.statusSlots("loading", today, null);
  assert.strictEqual(loadSlots.kind, "加载中");
  assert.strictEqual(loadSlots.dates, "2026年11月20日");
  assert.strictEqual(loadSlots.coverage, undefined);
  var longNote = L.coverageNote(month);
  assert.strictEqual(longNote, "");
  assert.strictEqual(month.coverage_complete, false);
});

["UTC", "America/Los_Angeles", "Asia/Tokyo"].forEach(function (tz) {
  var script = [
    "const L=require(" + JSON.stringify(path.join(__dirname, "client-logic.js")) + ");",
    "const t={period:'today',from:'2026-11-20T00:00:00+08:00',to:'2026-11-20T13:21:36+08:00'};",
    "if (L.shortPeriodRange(t)!=='今天 11/20 · 截止 13:21') process.exit(2);",
    "if (L.shortStatusLine('snapshot', t.to)!=='离线快照 · 13:21') process.exit(3);",
    "console.log(process.env.TZ, L.shortPeriodRange(t));"
  ].join("");
  var r = spawnSync(process.execPath, ["-e", script], {
    env: Object.assign({}, process.env, { TZ: tz }),
    encoding: "utf8"
  });
  check("TZ=" + tz + " short range stays on Shanghai wall time", function () {
    assert.strictEqual(r.status, 0, r.stderr + r.stdout);
  });
});

check("period switch race guard is unchanged", function () {
  var state = { period: "week", seq: 2 };
  assert.strictEqual(L.shouldApplyPayload(state, { period: "today" }, 1), false);
  assert.strictEqual(L.shouldApplyPayload(state, { period: "week" }, 2), true);
});

check("index.html keeps stable status layout and required safety copy", function () {
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  assert.ok(html.indexOf("scrollbar-gutter: stable") !== -1);
  assert.ok(html.indexOf("grid-template-columns: 4em minmax(0, 1fr)") !== -1);
  assert.ok(html.indexOf("grid-template-rows: 1.45em 2.4em 1.45em") === -1);
  assert.ok(html.indexOf("max-height: calc(1.45em + 2.4em + 1.45em + 12px)") === -1);
  assert.ok(html.indexOf('.status-slot.time') !== -1 && html.indexOf("overflow: visible") !== -1);
  assert.ok(html.indexOf('id="range-period"') !== -1);
  assert.ok(html.indexOf('id="status-kind"') !== -1);
  assert.ok(html.indexOf("help-slots") !== -1);
  assert.ok(html.indexOf("usage-dashboard-ui: v9-live-init-period-cache") !== -1);
  assert.ok(html.indexOf("build-mark") !== -1 && html.indexOf(">V9<") !== -1);
  assert.ok(html.indexOf('p === "/" || p === "/index.html"') !== -1);
  assert.ok((html.match(/class="help-row"/g) || []).length === 5);
  assert.ok(html.indexOf("grid-template-columns: 6.5em minmax(0, 1fr) minmax(6.75em, 8.5em)") !== -1);
  assert.match(html, /\.hour > span\s*\{[^}]*white-space:\s*pre-line/);
  assert.ok(html.indexOf("<details class=\"help\"") !== -1);
  assert.ok(html.indexOf("min-height: 44px") !== -1);
  assert.ok(html.indexOf("min-height: 46px") !== -1);
  assert.match(html, /h2\.sect-label\s*\{[^}]*font-size:\s*1rem/);
  assert.ok(html.indexOf("科技创新实验室 · api 中转站") !== -1);
  assert.ok(html.indexOf("这是离线快照，不是实时数据") !== -1);
  assert.ok(html.indexOf("无分时数据") === -1);
  assert.ok(html.indexOf("部分记录") === -1);
  assert.ok(html.indexOf("L.detailBuckets") !== -1);
  assert.ok(html.indexOf("L.statusSlots") !== -1);
  assert.ok(html.indexOf("L.helpSlots") !== -1);
  assert.ok(html.indexOf("function shortPeriodRange") !== -1);
  assert.ok(html.indexOf("demo_a") === -1);
  assert.ok(html.indexOf("CLIPROXY") === -1);
  assert.ok(html.indexOf("X-Management-Key") === -1);
  assert.ok(/white-space:\s*nowrap/.test(html));
  assert.ok(html.indexOf("createMotionRuntime") !== -1);
  assert.ok(html.indexOf("rowsEl.innerHTML") === -1);
  assert.ok(html.indexOf("transition: width 320ms") === -1);
  assert.ok(html.indexOf("location.reload") === -1);
  assert.ok(html.indexOf("id=\"coverage\"") === -1);
  assert.ok(html.indexOf("help-cover") === -1);
  assert.ok(html.indexOf("help-recorded") === -1);
});

console.log("passed " + passed + " checks");
