#!/usr/bin/env node
"use strict";
var assert = require("assert");
var { spawnSync } = require("child_process");
var path = require("path");
var L = require("./client-logic.js");

var passed = 0;
function check(name, fn) {
  fn();
  passed += 1;
  console.log("ok  " + name);
}

check("Friday 2026-11-20 windows are calendar today/week/month, not rolling", function () {
  var now = "2026-11-20T13:13:24+08:00";
  assert.deepStrictEqual(L.periodWindow("today", now), {
    from: "2026-11-20T00:00:00+08:00",
    to: now
  });
  assert.deepStrictEqual(L.periodWindow("week", now).from, "2026-11-16T00:00:00+08:00");
  assert.deepStrictEqual(L.periodWindow("month", now).from, "2026-11-01T00:00:00+08:00");
  assert.strictEqual(L.parsePeriodParam("WEEK"), "week");
  assert.strictEqual(L.parsePeriodParam("http://evil"), null);
});

check("Monday start and month start stay on the boundary", function () {
  assert.strictEqual(L.periodWindow("week", "2026-11-16T00:00:00+08:00").from, "2026-11-16T00:00:00+08:00");
  assert.strictEqual(L.periodWindow("month", "2026-11-01T00:30:00+08:00").from, "2026-11-01T00:00:00+08:00");
});

check("New Year week crosses into previous year", function () {
  var w = L.periodWindow("week", "2026-01-01T12:00:00+08:00");
  assert.strictEqual(w.from, "2025-12-29T00:00:00+08:00");
  assert.strictEqual(w.to, "2026-01-01T12:00:00+08:00");
  assert.strictEqual(L.periodWindow("month", "2026-01-01T12:00:00+08:00").from, "2026-01-01T00:00:00+08:00");
});

check("coverage: month incomplete, week/today complete for 2026-11-11 start", function () {
  var cov = "2026-11-11T06:48:56.289Z";
  var month = L.coverageInfo("2026-11-01T00:00:00+08:00", cov);
  var week = L.coverageInfo("2026-11-16T00:00:00+08:00", cov);
  var today = L.coverageInfo("2026-11-20T00:00:00+08:00", cov);
  assert.strictEqual(month.coverageComplete, false);
  assert.strictEqual(week.coverageComplete, true);
  assert.strictEqual(today.coverageComplete, true);
  var note = L.coverageNote({
    period: "month",
    from: "2026-11-01T00:00:00+08:00",
    coverage_complete: false,
    coverage_start: cov,
    recorded_from: cov
  });
  assert.strictEqual(note, "");
  assert.strictEqual(month.unknownBeforeCoverage, true);
});

check("period switch race: stale request cannot overwrite the new period", function () {
  var state = { period: "week", seq: 2 };
  assert.strictEqual(L.shouldApplyPayload(state, { period: "today", users: [] }, 1), false);
  assert.strictEqual(L.shouldApplyPayload(state, { period: "week", users: [] }, 1), false);
  assert.strictEqual(L.shouldApplyPayload(state, { period: "week", users: [] }, 2), true);
  assert.strictEqual(L.shouldApplyPayload({ period: "month", seq: 3 }, { period: "week", users: [] }, 3), false);
});

check("day/hour sums skip outside_coverage and match totals", function () {
  var user = {
    calls: 1640,
    days: [
      { date: "2026-11-01", status: "outside_coverage", calls: null },
      { date: "2026-11-11", status: "partial", calls: 0 },
      { date: "2026-11-18", status: "complete", calls: 7 },
      { date: "2026-11-19", status: "complete", calls: 981 },
      { date: "2026-11-20", status: "in_progress", calls: 652 }
    ]
  };
  assert.strictEqual(L.bucketSumCalls(user, "days"), 1640);
  assert.strictEqual(L.bucketSumCalls({ hours: [{ calls: 10 }, { calls: 5, status: "in_progress" }] }, "hours"), 15);
});

["UTC", "America/Los_Angeles", "Asia/Tokyo"].forEach(function (tz) {
  var script = [
    "const L=require(" + JSON.stringify(path.join(__dirname, "client-logic.js")) + ");",
    "const w=L.periodWindow('week','2026-11-20T13:13:24+08:00');",
    "if (w.from!=='2026-11-16T00:00:00+08:00') process.exit(2);",
    "const m=L.periodWindow('month','2026-01-01T12:00:00+08:00');",
    "if (m.from!=='2026-01-01T00:00:00+08:00') process.exit(3);",
    "const y=L.periodWindow('week','2026-01-01T12:00:00+08:00');",
    "if (y.from!=='2025-12-29T00:00:00+08:00') process.exit(4);",
    "console.log(process.env.TZ, w.from, y.from);"
  ].join("");
  var r = spawnSync(process.execPath, ["-e", script], {
    env: Object.assign({}, process.env, { TZ: tz }),
    encoding: "utf8"
  });
  check("TZ=" + tz + " period windows stay on Shanghai calendar", function () {
    assert.strictEqual(r.status, 0, r.stderr + r.stdout);
  });
});

console.log("passed " + passed + " checks");
