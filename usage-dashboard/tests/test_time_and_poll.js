#!/usr/bin/env node
"use strict";

var assert = require("assert");
var { spawnSync } = require("child_process");
var path = require("path");
var logic = require("./client-logic.js");

var ISO = "2026-11-20T12:46:31+08:00";
var EXPECT_FULL = "2026-11-20 12:46:31";
var EXPECT_MIN = "2026-11-20 12:46";
var EXPECT_LABEL = "2026-11-20 12:46:31（Asia/Shanghai）";
var WRONG_PACIFIC = "2026-11-19 20:46:31";

var passed = 0;
function check(name, fn) {
  fn();
  passed += 1;
  console.log("ok  " + name);
}

check("explicit +08:00 formats as Shanghai wall time", function () {
  assert.strictEqual(logic.formatShanghai(ISO), EXPECT_FULL);
  assert.strictEqual(logic.formatShanghai(ISO, false), EXPECT_MIN);
  assert.strictEqual(logic.formatShanghaiLabel(ISO), EXPECT_LABEL);
  assert.notStrictEqual(logic.formatShanghai(ISO), WRONG_PACIFIC);
});

check("same instant in UTC and Pacific also shows 12:46 Shanghai", function () {
  assert.strictEqual(logic.formatShanghai("2026-11-20T04:46:31Z"), EXPECT_FULL);
  assert.strictEqual(logic.formatShanghai("2026-11-20T04:46:31.000Z"), EXPECT_FULL);
  assert.strictEqual(logic.formatShanghai("2026-11-19T20:46:31-08:00"), EXPECT_FULL);
  assert.strictEqual(logic.formatShanghai("2026-11-19T23:46:31-05:00"), EXPECT_FULL);
  assert.strictEqual(logic.formatShanghai("2026-11-20T13:46:31+09:00"), EXPECT_FULL);
});

check("naive timestamp is treated as already Shanghai, no second offset", function () {
  assert.strictEqual(logic.formatShanghai("2026-11-20T12:46:31"), EXPECT_FULL);
  assert.strictEqual(logic.formatShanghai("2026-11-20 12:46:31"), EXPECT_FULL);
});

check("range uses Shanghai and does not flip the day", function () {
  var text = logic.formatShanghaiRange({
    from: "2026-11-20T00:00:00+08:00",
    to: ISO
  });
  assert.strictEqual(text, "2026-11-20 00:00–12:46（Asia/Shanghai）");
  assert.ok(!text.includes("2026-11-19"));
});

check("next poll delay: slow request does not add another 10s", function () {
  assert.strictEqual(logic.nextPollDelayMs({
    startedAt: 0, endedAt: 11000, intervalMs: 10000, visible: true, failed: false
  }), 0);
  assert.strictEqual(logic.nextPollDelayMs({
    startedAt: 1000, endedAt: 11150, intervalMs: 10000, visible: true, failed: false
  }), 0);
  assert.strictEqual(logic.nextPollDelayMs({
    startedAt: 0, endedAt: 2000, intervalMs: 10000, visible: true, failed: false
  }), 8000);
  assert.strictEqual(logic.nextPollDelayMs({
    startedAt: 0, endedAt: 10000, intervalMs: 10000, visible: true, failed: false
  }), 0);
});

check("hidden pages do not schedule; failure uses backoff", function () {
  assert.strictEqual(logic.nextPollDelayMs({
    startedAt: 0, endedAt: 2000, visible: false, failed: false, intervalMs: 10000
  }), null);
  assert.strictEqual(logic.nextPollDelayMs({
    startedAt: 0, endedAt: 2000, visible: true, failed: true, backoffMs: 20000
  }), 20000);
});

check("cross-day payload clears the open user", function () {
  assert.strictEqual(
    logic.shouldClearOpenId("2026-11-20T00:00:00+08:00", "2026-11-21T00:00:00+08:00"),
    true
  );
  assert.strictEqual(
    logic.shouldClearOpenId("2026-11-20T23:50:00+08:00", "2026-11-20T23:59:59+08:00"),
    false
  );
  // Instant around UTC midnight must still follow Shanghai calendar
  assert.strictEqual(
    logic.shouldClearOpenId("2026-11-20T00:10:00+08:00", "2026-11-20T16:10:00Z"),
    true
  );
});

check("fake-clock poller: 11s fetch then immediate retry, 2s fetch waits remainder", function () {
  function runSchedule(events) {
    var now = 0;
    var log = [];
    var inflight = false;
    var visible = true;
    var timer = null;
    function arm(delay) {
      timer = delay == null ? null : now + delay;
    }
    function startFetch() {
      if (!visible || inflight) return;
      inflight = true;
      log.push({ t: now, event: "start" });
    }
    function endFetch(duration, failed) {
      now += duration;
      inflight = false;
      log.push({ t: now, event: failed ? "fail" : "ok" });
      var delay = logic.nextPollDelayMs({
        startedAt: now - duration,
        endedAt: now,
        intervalMs: 10000,
        visible: visible,
        failed: failed,
        backoffMs: failed ? 20000 : 10000
      });
      arm(delay);
    }
    events.forEach(function (ev) {
      if (ev.wait != null) now += ev.wait;
      if (ev.visible === false) {
        visible = false;
        timer = null;
        log.push({ t: now, event: "hidden" });
      }
      if (ev.visible === true) {
        visible = true;
        log.push({ t: now, event: "visible" });
        arm(0);
      }
      if (timer != null && now >= timer && ev.fireTimer) {
        timer = null;
        startFetch();
      }
      if (ev.start) startFetch();
      if (ev.done != null) endFetch(ev.done, !!ev.failed);
    });
    return { now: now, log: log, timer: timer, inflight: inflight };
  }

  var slow = runSchedule([
    { start: true },
    { done: 11000 },
    { fireTimer: true, wait: 0 }
  ]);
  assert.strictEqual(slow.log[0].t, 0);
  assert.strictEqual(slow.log[1].t, 11000);
  assert.strictEqual(slow.log[2].event, "start");
  assert.strictEqual(slow.log[2].t, 11000);

  var fast = runSchedule([
    { start: true },
    { done: 2000 }
  ]);
  assert.strictEqual(fast.timer, 10000);
  assert.strictEqual(fast.log[1].t, 2000);

  var hidden = runSchedule([
    { start: true },
    { done: 2000 },
    { visible: false, wait: 0 },
    { fireTimer: true, wait: 30000 }
  ]);
  assert.ok(hidden.log.every(function (x) { return x.event !== "start" || x.t === 0; }));
  assert.strictEqual(hidden.timer, null);

  var resume = runSchedule([
    { start: true },
    { done: 2000 },
    { visible: false },
    { visible: true, wait: 5000 },
    { fireTimer: true }
  ]);
  var starts = resume.log.filter(function (x) { return x.event === "start"; });
  assert.strictEqual(starts.length, 2);
  assert.strictEqual(starts[1].t, 7000);
});

var zones = [
  "UTC",
  "Etc/UTC",
  "America/Los_Angeles",
  "America/New_York",
  "Pacific/Honolulu",
  "Europe/London",
  "Asia/Tokyo",
  "Asia/Shanghai"
];

zones.forEach(function (tz) {
  var script = [
    "const l=require(" + JSON.stringify(path.join(__dirname, "client-logic.js")) + ");",
    "const t=l.formatShanghai(" + JSON.stringify(ISO) + ");",
    "const m=l.formatShanghai(" + JSON.stringify(ISO) + ", false);",
    "const r=l.formatShanghaiRange({from:'2026-11-20T00:00:00+08:00',to:" + JSON.stringify(ISO) + "});",
    "if (t !== " + JSON.stringify(EXPECT_FULL) + ") { console.error(process.env.TZ, t); process.exit(2); }",
    "if (m !== " + JSON.stringify(EXPECT_MIN) + ") { console.error(process.env.TZ, m); process.exit(3); }",
    "if (r.indexOf('2026-11-19') !== -1) { console.error(process.env.TZ, r); process.exit(4); }",
    "const localWrong = new Date(" + JSON.stringify(ISO) + ");",
    "console.log(process.env.TZ, t, m, 'localWouldBe', localWrong.getFullYear()+'-'+String(localWrong.getMonth()+1).padStart(2,'0')+'-'+String(localWrong.getDate()).padStart(2,'0'), localWrong.getHours()+':'+localWrong.getMinutes());"
  ].join("");
  var result = spawnSync(process.execPath, ["-e", script], {
    env: Object.assign({}, process.env, { TZ: tz }),
    encoding: "utf8"
  });
  if (result.status !== 0) {
    console.error(result.stdout, result.stderr);
    throw new Error("timezone subprocess failed for " + tz);
  }
  check("TZ=" + tz + " still displays 12:46 Shanghai", function () {
    assert.ok(result.stdout.indexOf(EXPECT_FULL) !== -1);
    assert.ok(result.stdout.indexOf(EXPECT_MIN) !== -1);
  });
});

console.log("passed " + passed + " checks");
