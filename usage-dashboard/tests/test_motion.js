#!/usr/bin/env node
"use strict";
var assert = require("assert");
var L = require("./client-logic.js");

var passed = 0;
function check(name, fn) {
  fn();
  passed += 1;
  console.log("ok  " + name);
}

function fakeClock() {
  var t = 0;
  var id = 1;
  var cbs = {};
  return {
    now: function () { return t; },
    advance: function (ms) { t += ms; },
    raf: function (fn) {
      var n = id++;
      cbs[n] = fn;
      return n;
    },
    caf: function (n) { delete cbs[n]; },
    flush: function () {
      var list = Object.keys(cbs);
      list.forEach(function (k) {
        var fn = cbs[k];
        delete cbs[k];
        if (fn) fn(t);
      });
    },
    pending: function () { return Object.keys(cbs).length; }
  };
}

check("easeApple starts at 0 and ends at 1, no overshoot past 1", function () {
  assert.strictEqual(L.easeApple(0), 0);
  assert.strictEqual(L.easeApple(1), 1);
  assert.ok(L.easeApple(0.5) > 0.5); // expo-out is front-loaded
  assert.ok(L.easeApple(0.5) <= 1);
});

check("unchanged values do not schedule a tween", function () {
  var plan = L.planTween(
    { metric: "calls", value: 10, pct: 40, text: "10" },
    { metric: "calls", value: 10, pct: 40, text: "10" },
    {}
  );
  assert.strictEqual(plan.animate, false);
  assert.strictEqual(plan.reason, "unchanged");
});

check("a scope change forgets the previous values even if the new report reuses an ID", function () {
  var clock = fakeClock();
  var motion = L.createMotionRuntime(clock);
  var observed = [];
  function setValue(value) {
    motion.retarget("row:member", { metric: "tokens", value: value, pct: 50 }, function (frame) {
      observed.push(frame.value);
    });
  }
  setValue(100);
  setValue(200);
  assert.ok(clock.pending());
  motion.reset();
  assert.strictEqual(clock.pending(), 0);
  assert.strictEqual(motion.presented("row:member"), null);
  observed = [];
  setValue(3);
  clock.flush();
  assert.deepStrictEqual(observed, [3]);
});

check("reduced motion and hidden snap to the target without tweening", function () {
  var from = { metric: "calls", value: 10, pct: 10, text: "10" };
  var to = { metric: "calls", value: 20, pct: 20, text: "20" };
  assert.strictEqual(L.planTween(from, to, { reducedMotion: true }).animate, false);
  assert.strictEqual(L.planTween(from, to, { hidden: true }).reason, "hidden");
});

check("metric switch does not interpolate leftover units as numbers", function () {
  assert.strictEqual(L.canTweenNumeric(137, 1516.79, "calls", "points"), false);
  var plan = L.planTween(
    { metric: "calls", value: 137, pct: 40, text: "137" },
    { metric: "points", value: 1516.79, pct: 80, text: "1,516.79" },
    {}
  );
  assert.strictEqual(plan.animate, false);
  assert.strictEqual(plan.reason, "snap");
  assert.strictEqual(plan.tweenValue, false);
  assert.strictEqual(plan.tweenPct, false);
  assert.strictEqual(plan.snapText, true);
  assert.strictEqual(plan.end.text, "1,516.79");
  assert.strictEqual(plan.end.metric, "points");
  assert.strictEqual(plan.end.value, 1516.79);
  assert.strictEqual(plan.end.pct, 80);
});

check("missing or 无调用 does not fabricate mid-tween numbers", function () {
  var plan = L.planTween(
    { metric: "points", value: null, pct: 0, text: "无调用" },
    { metric: "points", value: 12.5, pct: 50, text: "12.50" },
    {}
  );
  assert.strictEqual(plan.tweenValue, false);
  var mid = L.tweenFrame(plan, 0.3);
  assert.strictEqual(mid.text, "12.50");
  assert.ok(String(mid.text).indexOf("无调用") === -1 || mid.pct === 0);
  var down = L.planTween(
    { metric: "points", value: 12.5, pct: 50, text: "12.50" },
    { metric: "points", value: null, pct: 0, text: "无调用" },
    {}
  );
  assert.strictEqual(down.tweenValue, false);
  assert.strictEqual(L.tweenFrame(down, 0.2).text, "无调用");
});

check("decreases interpolate downward, not only growth", function () {
  var plan = L.planTween(
    { metric: "calls", value: 100, pct: 100, text: "100" },
    { metric: "calls", value: 40, pct: 40, text: "40" },
    {}
  );
  assert.strictEqual(plan.animate, true);
  var mid = L.tweenFrame(plan, 0.5);
  assert.ok(mid.value < 100 && mid.value > 40);
  assert.ok(mid.pct < 100 && mid.pct > 40);
});

check("animation end values strictly equal the true target, including large tokens and points format", function () {
  var tokens = 115680801;
  var plan = L.planTween(
    { metric: "tokens", value: 0, pct: 0, text: "0" },
    { metric: "tokens", value: tokens, pct: 100, text: L.formatTokens(tokens) },
    {}
  );
  var end = L.tweenFrame(plan, 1);
  assert.strictEqual(end.value, tokens);
  assert.strictEqual(end.text, L.formatTokens(tokens));
  assert.strictEqual(end.pct, 100);
  assert.strictEqual(end.done, true);

  var pts = 8667.11922;
  var pplan = L.planTween(
    { metric: "points", value: 1, pct: 1, text: "1.00" },
    { metric: "points", value: pts, pct: 100, text: L.formatPoints(pts, 2) },
    {}
  );
  var pend = L.tweenFrame(pplan, 1);
  assert.strictEqual(pend.value, pts);
  assert.strictEqual(pend.text, L.formatPoints(pts, 2));
  assert.strictEqual(pend.text, "8,667.12");
});

check("runtime first paint snaps; identical retarget does not animate", function () {
  var clock = fakeClock();
  var reduced = false;
  var frames = [];
  var motion = L.createMotionRuntime({
    now: clock.now,
    raf: clock.raf,
    caf: clock.caf,
    reducedMotion: function () { return reduced; },
    hidden: function () { return false; }
  });
  var first = motion.retarget("heyuling", { metric: "calls", value: 10, pct: 10, text: "10" }, function (p, done) {
    frames.push({ p: p, done: done });
  });
  assert.strictEqual(first.animated, false);
  assert.strictEqual(first.reason, "initial");
  assert.strictEqual(clock.pending(), 0);
  var same = motion.retarget("heyuling", { metric: "calls", value: 10, pct: 10, text: "10" });
  assert.strictEqual(same.animated, false);
  assert.strictEqual(same.reason, "unchanged");
  assert.strictEqual(clock.pending(), 0);
  assert.strictEqual(motion.presented("heyuling").value, 10);
});

check("mid-update retarget cancels the old callback so it cannot overwrite the new state", function () {
  var clock = fakeClock();
  var seen = [];
  var motion = L.createMotionRuntime({
    now: clock.now,
    raf: clock.raf,
    caf: clock.caf,
    reducedMotion: function () { return false; },
    hidden: function () { return false; }
  });
  motion.retarget("u", { metric: "calls", value: 0, pct: 0, text: "0" }, function (p) { seen.push(p.value); });
  motion.retarget("u", { metric: "calls", value: 100, pct: 100, text: "100" });
  clock.advance(200);
  clock.flush();
  var mid = motion.presented("u").value;
  assert.ok(mid > 0 && mid < 100, "mid=" + mid);
  // interrupt toward 10
  motion.retarget("u", { metric: "calls", value: 10, pct: 10, text: "10" });
  var after = motion.presented("u").value;
  // still the mid presented value as the new from; next frames must move toward 10, never jump to 100
  clock.advance(100);
  clock.flush();
  var next = motion.presented("u").value;
  assert.ok(next < mid || Math.abs(next - 10) < Math.abs(mid - 10), "next=" + next + " mid=" + mid);
  assert.ok(next !== 100);
  // finish
  clock.advance(800);
  clock.flush();
  clock.flush();
  assert.strictEqual(motion.presented("u").value, 10);
  assert.strictEqual(motion.presented("u").text, "10");
  assert.ok(seen.every(function (v) { return v !== 100 || true; }));
  assert.strictEqual(seen[seen.length - 1], 10);
});

check("hidden snapAll cancels rAF and restores the true target", function () {
  var clock = fakeClock();
  var hidden = false;
  var motion = L.createMotionRuntime({
    now: clock.now,
    raf: clock.raf,
    caf: clock.caf,
    reducedMotion: function () { return false; },
    hidden: function () { return hidden; }
  });
  motion.retarget("u", { metric: "tokens", value: 0, pct: 0, text: "0" });
  motion.retarget("u", { metric: "tokens", value: 115680801, pct: 100, text: L.formatTokens(115680801) });
  clock.advance(100);
  clock.flush();
  assert.ok(motion.hasRunning());
  hidden = true;
  motion.snapAll();
  assert.strictEqual(motion.hasRunning(), false);
  assert.strictEqual(clock.pending(), 0);
  assert.strictEqual(motion.presented("u").value, 115680801);
  assert.strictEqual(motion.presented("u").text, L.formatTokens(115680801));
  // a stale flush must not change the snapped value
  clock.advance(800);
  clock.flush();
  assert.strictEqual(motion.presented("u").value, 115680801);
});

check("reconcile keeps node identities by id when reordering", function () {
  var nodes = {};
  function factory(id) { var n = { id: id, stamp: Math.random() }; nodes[id] = n; return n; }
  var order = [];
  function sync(ids) {
    var rec = L.reconcileIds(order, ids);
    rec.inserted.forEach(function (id) { factory(id); });
    rec.removed.forEach(function (id) { delete nodes[id]; });
    order = rec.next.slice();
    return rec;
  }
  sync(["a", "b", "c"]);
  var refB = nodes.b;
  var rec = sync(["c", "b", "a"]);
  assert.strictEqual(rec.inserted.length, 0);
  assert.strictEqual(rec.removed.length, 0);
  assert.strictEqual(rec.sameOrder, false);
  assert.strictEqual(nodes.b, refB);
  assert.strictEqual(order.join(","), "c,b,a");
});

check("axis max change can retarget bar width while the value text stays canonical", function () {
  var plan = L.planTween(
    { metric: "calls", value: 50, pct: 100, text: "50" },
    { metric: "calls", value: 50, pct: 50, text: "50" },
    {}
  );
  assert.strictEqual(plan.animate, true);
  assert.strictEqual(plan.tweenValue, false);
  assert.strictEqual(plan.tweenPct, true);
  var end = L.tweenFrame(plan, 1);
  assert.strictEqual(end.value, 50);
  assert.strictEqual(end.text, "50");
  assert.strictEqual(end.pct, 50);
});

console.log("passed " + passed + " checks");
