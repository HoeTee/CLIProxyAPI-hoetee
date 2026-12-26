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

var KEYS = ["period", "dates", "cutoff", "kind", "updated"];
var HELP_KEYS = ["from", "to", "fetch", "cache", "consistency"];

function assertSameShape(a, b) {
  KEYS.forEach(function (k) {
    assert.ok(Object.prototype.hasOwnProperty.call(a, k), "missing " + k);
    assert.strictEqual(typeof a[k], "string");
    assert.strictEqual(typeof b[k], "string");
  });
}

var today = {
  period: "today",
  from: "2026-11-20T00:00:00+08:00",
  to: "2026-11-20T13:21:36+08:00",
  fetched_at: "2026-11-20T13:21:36+08:00",
  coverage_complete: true,
  recorded_from: "2026-11-20T00:00:00+08:00",
  upstream_ms: 51800,
  served_from_cache: true,
  cache_age_ms: 20900,
  consistency: { hours_sum_equals_calls: true }
};
var week = {
  period: "week",
  from: "2026-11-16T00:00:00+08:00",
  to: "2026-11-20T13:21:36+08:00",
  fetched_at: "2026-11-20T13:21:36+08:00",
  coverage_complete: true
};
var monthGap = {
  period: "month",
  from: "2026-11-01T00:00:00+08:00",
  to: "2026-11-20T13:21:36+08:00",
  fetched_at: "2026-11-20T13:21:36+08:00",
  coverage_complete: false,
  coverage_start: "2026-11-11T14:48:56+08:00",
  recorded_from: "2026-11-11T14:48:56+08:00",
  consistency: { days_sum_equals_calls: false }
};

check("every status kind and period keeps the same slot keys and row labels", function () {
  var kinds = ["snapshot", "live", "fail", "loading", "unconfigured"];
  var payloads = [today, week, monthGap];
  var sample = L.statusSlots("snapshot", today, null);
  payloads.forEach(function (payload) {
    kinds.forEach(function (kind) {
      var slots = L.statusSlots(kind, payload, today.fetched_at);
      assertSameShape(slots, sample);
      assert.ok(["今天", "本周", "本月"].indexOf(slots.period) !== -1);
      assert.strictEqual(slots.cutoff, "2026-11-20 13:21:36");
      assert.ok(slots.updated.length === 5);
      assert.match(slots.dates, /^\d{4}年\d{2}月\d{2}日(?:–\d{4}年\d{2}月\d{2}日)?$/);
      assert.ok(["离线快照", "实时", "连接失败", "加载中", "未配置"].indexOf(slots.kind) !== -1);
      assert.strictEqual(slots.coverage, undefined);
    });
  });
});

check("range displays the full Shanghai calendar date on both sides of a year boundary", function () {
  assert.strictEqual(L.statusSlots("live", today).dates, "2026年11月20日");
  var slots = L.statusSlots("live", {
    period: "week",
    from: "2026-12-28T00:00:00+08:00",
    to: "2026-12-31T18:25:00Z"
  });
  assert.strictEqual(slots.dates, "2026年12月28日–2027年01月01日");
  assert.strictEqual(slots.cutoff, "2027-01-01 02:25:00");
  var precise = {to: "2026-12-31T18:25:31.123456Z", snapshot_generated_at: "2026-12-31T18:26:15Z"};
  assert.strictEqual(L.statusSlots("snapshot-stale", precise).cutoff, "2027-01-01 02:25:31.123456");
  assert.strictEqual(L.helpSlots(precise).to, L.statusSlots("snapshot-stale", precise).cutoff);
  assert.strictEqual(L.statusSlots("loading", {}).cutoff, "—");
  assert.strictEqual(L.helpSlots(today).from, "2026-11-20 00:00:00");
  assert.strictEqual(L.helpSlots(today).to, L.statusSlots("snapshot", today).cutoff);
});

check("coverage_complete stays in payload metadata but is not labeled in status or help slots", function () {
  assert.strictEqual(monthGap.coverage_complete, false);
  ["snapshot", "live", "fail", "loading", "unconfigured"].forEach(function (kind) {
    var slots = L.statusSlots(kind, monthGap, monthGap.fetched_at);
    assert.strictEqual(slots.coverage, undefined);
    assert.ok(["离线快照", "实时", "连接失败", "加载中", "未配置"].indexOf(slots.kind) !== -1);
  });
  assert.strictEqual(L.helpSlots(monthGap).coverage, undefined);
  assert.strictEqual(L.helpSlots(monthGap).recorded, undefined);
  assert.strictEqual(L.coverageNote(monthGap), "");
  assert.strictEqual(L.shortCoverageLine(monthGap), "");
});

check("help slots stay a fixed key set for long and short timings", function () {
  var live = L.helpSlots(today, { live: true });
  var offline = L.helpSlots(today, { live: false });
  var empty = L.helpSlots({}, { live: false });
  var failed = L.helpSlots({
    period: "today",
    from: "2026-11-20T00:00:00+08:00",
    to: "2026-11-20T13:21:36+08:00",
    coverage_complete: true
  }, { live: false });
  [live, offline, empty, failed].forEach(function (row) {
    HELP_KEYS.forEach(function (k) {
      assert.strictEqual(typeof row[k], "string");
      assert.ok(row[k].length > 0);
    });
  });
  assert.strictEqual(live.fetch, "51.8 秒");
  assert.strictEqual(live.cache, "20.9 秒");
  assert.strictEqual(live.consistency, "一致");
  assert.strictEqual(failed.fetch, "—");
  assert.strictEqual(failed.cache, "—");
  assert.strictEqual(L.helpSlots(monthGap).consistency, "不一致");
});

var user = {
  id: "heyuling",
  name: "何雨玲",
  calls: 10,
  tokens: 2200,
  points: "15.5",
  hours: [
    { hour: "10:00", calls: 4, charged_points: "12.5", total_tokens: 2000, status: "complete" },
    { hour: "11:00", calls: 6, charged_points: null, total_tokens: null, status: "in_progress", in_progress: true }
  ],
  days: [
    { date: "2026-11-01", label: "11/01 周日", status: "outside_coverage", calls: null, charged_points: null, total_tokens: null },
    { date: "2026-11-19", label: "11/19 周四", status: "complete", calls: 4, charged_points: "10.25", total_tokens: 800 },
    { date: "2026-11-20", label: "11/20 周五", status: "in_progress", in_progress: true, calls: 6, charged_points: "3", total_tokens: 200 }
  ]
};

var TITLE = {
  today: { calls: "当日逐小时调用次数", points: "当日逐小时已扣积分", tokens: "当日逐小时总 Token" },
  week: { calls: "本周按日调用次数", points: "本周按日已扣积分", tokens: "本周按日总 Token" },
  month: { calls: "本月按日调用次数", points: "本月按日已扣积分", tokens: "本月按日总 Token" }
};

check("all 3 periods x 3 metrics keep title and bucket values on the selected metric", function () {
  ["today", "week", "month"].forEach(function (period) {
    ["calls", "points", "tokens"].forEach(function (metric) {
      var model = L.detailBuckets(user, period, metric);
      assert.strictEqual(model.title, TITLE[period][metric]);
      assert.ok(model.title.indexOf("调用") === -1 || metric === "calls");
      if (metric === "tokens") {
        assert.ok(model.title.indexOf("总 Token") !== -1);
        assert.ok(model.title.indexOf("调用次数") === -1);
      }
      model.rows.forEach(function (row, i) {
        if (row.gap) {
          assert.strictEqual(row.display, "—");
          assert.strictEqual(row.value, null);
        } else if (row.missing) {
          assert.strictEqual(row.display, "—");
          assert.strictEqual(row.value, null);
          assert.strictEqual(row.width, 0);
        } else if (metric !== "calls") {
          assert.notStrictEqual(row.display, String(user.hours[0].calls));
        }
      });
    });
  });
  var afterSwitch = L.detailBuckets(user, "month", "tokens");
  assert.strictEqual(afterSwitch.title, "本月按日总 Token");
  assert.strictEqual(afterSwitch.rows[1].display, "800 Token");
  assert.notStrictEqual(afterSwitch.rows[1].display, "4");
});

check("embedded logic and tests/client-logic.js share statusSlots and helpSlots", function () {
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  function extract(src, name) {
    var start = src.indexOf("function " + name + "(");
    assert.ok(start !== -1, name + " missing");
    var brace = src.indexOf("{", start);
    var depth = 0;
    for (var i = brace; i < src.length; i++) {
      if (src[i] === "{") depth++;
      else if (src[i] === "}") {
        depth--;
        if (depth === 0) return src.slice(start, i + 1).replace(/\s+/g, " ");
      }
    }
    throw new Error("unclosed " + name);
  }
  var logic = fs.readFileSync(path.join(__dirname, "client-logic.js"), "utf8");
  ["statusSlots", "helpSlots", "statusKindLabel", "detailTitle", "bucketDisplay", "resolveStatusKind", "axisTicks"].forEach(function (name) {
    assert.strictEqual(extract(html, name), extract(logic, name), name + " drifted");
  });
});

check("Dockerfile allowlist still copies the official HTML and server, not a nested deploy copy", function () {
  var docker = fs.readFileSync(path.join(__dirname, "..", "Dockerfile"), "utf8");
  assert.ok(docker.indexOf("COPY app/server.py app/periods.py app/snapshots.py /app/") !== -1);
  assert.ok(docker.indexOf("COPY app/static/index.html /app/static/index.html") !== -1);
  assert.ok(!/^COPY\s+\.\s*$/m.test(docker));
  assert.ok(docker.indexOf("never COPY .") !== -1);
  var compose = fs.readFileSync(path.join(__dirname, "..", "docker-compose.yaml"), "utf8");
  assert.ok(/context:\s*\./.test(compose));
  assert.ok(/dockerfile:\s*Dockerfile/.test(compose));
  var ignore = fs.readFileSync(path.join(__dirname, "..", ".dockerignore"), "utf8");
  assert.ok(/^deploy\/$/m.test(ignore));
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  assert.ok(html.indexOf("usage-dashboard-ui: v9-live-init-period-cache") !== -1);
  assert.ok(html.indexOf("这是离线快照，不是实时数据") !== -1);
  assert.ok(html.indexOf("L.statusSlots") !== -1);
  assert.ok(html.indexOf("L.detailBuckets") !== -1);
});

console.log("passed " + passed + " checks");
