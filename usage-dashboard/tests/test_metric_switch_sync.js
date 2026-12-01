#!/usr/bin/env node
"use strict";
/**
 * Offline reproduction for metric switch desync:
 * tab (aria-pressed / class) can move to 调用次数 while overview
 * total, row values, axis, and detail hours still show Token text
 * if apply() waits on rAF to rewrite labels, or if a later poll
 * interleaves a tween.
 */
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
    pending: function () { return Object.keys(cbs).length; },
    stall: function () {
      Object.keys(cbs).forEach(function (k) { delete cbs[k]; });
    }
  };
}

var users = [
  { id: "example_4", name: "示例用户 4", calls: 295, points: "4813.03398", tokens: 50041093, tokens_partial: false, hours: [
    { hour: "10:00", calls: 100, charged_points: 1000, total_tokens: 20000, status: "complete", in_progress: false },
    { hour: "11:00", calls: 195, charged_points: 3813.03398, total_tokens: 50021093, status: "in_progress", in_progress: true }
  ]},
  { id: "example_2", name: "示例用户 2", calls: 0, points: null, tokens: null, hours: [
    { hour: "10:00", calls: 0, charged_points: null, total_tokens: null, status: "complete", in_progress: false }
  ]},
  { id: "example_5", name: "示例用户 5", calls: 327, points: "3520.7178", tokens: 36608566, hours: [
    { hour: "10:00", calls: 327, charged_points: 3520.7178, total_tokens: 36608566, status: "complete", in_progress: false }
  ]}
];
var totals = { calls: 622, points: "8333.75178", tokens: 86649659 };

function unitOf(text) {
  if (text == null) return "empty";
  if (String(text).indexOf("Token") !== -1) return "tokens";
  if (String(text).indexOf("积分") !== -1) return "points";
  if (String(text).indexOf("次") !== -1 || String(text).indexOf("无调用") !== -1) return "calls";
  return "other:" + text;
}

function createPage(clock) {
  var state = {
    metric: "calls",
    period: "today",
    openId: "example_2",
    pressed: { calls: "true", points: "false", tokens: "false" },
    totalText: "",
    axis: [],
    rows: {},
    detailOn: {},
    detailHours: {},
    detailTitle: ""
  };
  users.forEach(function (u) {
    state.rows[u.id] = { text: "", pct: 0 };
  });
  var motion = L.createMotionRuntime({
    now: clock.now,
    raf: clock.raf,
    caf: clock.caf,
    reducedMotion: function () { return false; },
    hidden: function () { return false; },
    durationMs: L.MOTION_MS
  });

  function currentMax() {
    var max = 0;
    users.forEach(function (u) {
      var v = L.metricValue(u, state.metric);
      if (v != null && v > max) max = v;
    });
    return max;
  }
  function totalState() {
    var metric = state.metric;
    if (metric === "calls") {
      return { value: totals.calls || 0, text: "合计 " + L.formatMetricText("calls", totals.calls || 0) };
    }
    if (metric === "points") {
      var p = totals.points == null ? null : Number(totals.points);
      return { value: p, text: p == null ? "合计 无已扣积分" : "合计 " + L.formatMetricText("points", p) };
    }
    var tok = totals.tokens == null ? null : Number(totals.tokens);
    return { value: tok, text: tok == null ? "合计 无 Token 记录" : "合计 " + L.formatMetricText("tokens", tok) };
  }
  function renderAxis() {
    var scale = L.axisTicks(state.metric, currentMax());
    state.axis = scale.ticks.map(function (t) { return t.label; });
    return scale.top;
  }
  function patchDetail(u) {
    var model = L.detailBuckets(u, state.period, state.metric);
    state.detailTitle = model.title;
    state.detailOn = { calls: state.metric === "calls", points: state.metric === "points", tokens: state.metric === "tokens" };
    model.rows.forEach(function (r) {
      // Same page contract: retarget hour rows. Text must follow current metric
      // even if rAF is later stalled.
      motion.retarget("detail:" + u.id + ":" + r.key, {
        metric: state.metric,
        value: r.value,
        pct: r.width,
        text: r.display
      }, function (presented, done) {
        state.detailHours[r.key] = done ? r.display : presented.text;
      });
    });
  }
  function apply() {
    var metric = state.metric;
    var top = renderAxis();
    users.forEach(function (u) {
      var v = L.metricValue(u, metric);
      var quiet = u.calls === 0 || v == null;
      var pct = L.barPct(quiet ? null : v, top);
      var text = L.displayValue(u, metric);
      motion.retarget("row:" + u.id, {
        metric: metric,
        value: quiet ? null : v,
        pct: pct,
        text: text
      }, function (presented) {
        state.rows[u.id].text = presented.text;
        state.rows[u.id].pct = presented.pct;
      });
    });
    var tot = totalState();
    motion.retarget("total", { metric: metric, value: tot.value, pct: 0, text: tot.text }, function (presented, done) {
      if (done || presented.value == null || (presented.text && presented.text.indexOf("无") !== -1)) {
        state.totalText = presented.text;
        return;
      }
      state.totalText = "合计 " + L.formatMetricText(metric, presented.value);
      if (done) state.totalText = presented.text;
    });
    state.pressed = {
      calls: metric === "calls" ? "true" : "false",
      points: metric === "points" ? "true" : "false",
      tokens: metric === "tokens" ? "true" : "false"
    };
    var open = users.filter(function (u) { return u.id === state.openId; })[0];
    if (open) patchDetail(open);
  }
  function clickMetric(next) {
    state.metric = next;
    apply();
  }
  function poll() {
    // A later /api/usage success path calls apply() again with the live metric.
    apply();
  }
  function inspect() {
    var rowUnits = {};
    Object.keys(state.rows).forEach(function (id) {
      rowUnits[id] = unitOf(state.rows[id].text);
    });
    var hourUnits = {};
    Object.keys(state.detailHours).forEach(function (k) {
      hourUnits[k] = unitOf(state.detailHours[k]);
    });
    return {
      metric: state.metric,
      pressed: state.pressed,
      total: state.totalText,
      totalUnit: unitOf(state.totalText),
      rows: state.rows,
      rowUnits: rowUnits,
      axis: state.axis.slice(),
      axisHasWan: state.axis.some(function (l) { return String(l).indexOf("万") !== -1; }),
      detailTitle: state.detailTitle,
      detailOn: Object.assign({}, state.detailOn),
      hours: Object.assign({}, state.detailHours),
      hourUnits: hourUnits
    };
  }
  function assertSynced(expectedMetric, when) {
    var info = inspect();
    var prefix = (when || "state") + " metric=" + expectedMetric;
    assert.strictEqual(info.metric, expectedMetric, prefix + " live metric");
    assert.strictEqual(info.pressed[expectedMetric], "true", prefix + " tab pressed");
    assert.strictEqual(info.pressed.calls === "true" ? 1 : 0, expectedMetric === "calls" ? 1 : 0);
    assert.strictEqual(info.pressed.tokens === "true" ? 1 : 0, expectedMetric === "tokens" ? 1 : 0);
    assert.strictEqual(info.totalUnit, expectedMetric === "points" ? "points" : expectedMetric, prefix + " total unit, text=" + info.total);
    Object.keys(info.rowUnits).forEach(function (id) {
      var expected = expectedMetric;
      if (id === "example_2" && expectedMetric !== "calls") expected = "calls"; // 无调用
      if (id === "example_2" && expectedMetric === "calls") expected = "calls";
      assert.strictEqual(info.rowUnits[id], expected, prefix + " row " + id + " text=" + info.rows[id].text);
    });
    if (expectedMetric === "tokens") {
      assert.ok(info.axisHasWan || info.axis.join(",") === "0,0", prefix + " axis should use token scale: " + info.axis);
    } else if (expectedMetric === "calls") {
      assert.strictEqual(info.axisHasWan, false, prefix + " calls axis must not keep 万 ticks: " + info.axis);
      info.axis.forEach(function (lab) {
        assert.ok(String(lab).indexOf("Token") === -1, prefix + " axis " + lab);
      });
    }
    if (expectedMetric === "tokens") {
      assert.ok(info.detailTitle.indexOf("Token") !== -1, prefix + " detail title " + info.detailTitle);
    } else if (expectedMetric === "calls") {
      assert.ok(info.detailTitle.indexOf("调用次数") !== -1, prefix + " detail title " + info.detailTitle);
      assert.ok(info.detailTitle.indexOf("Token") === -1, prefix + " detail title still Token: " + info.detailTitle);
    }
    assert.strictEqual(info.detailOn[expectedMetric], true, prefix + " detail on-class");
    Object.keys(info.hourUnits).forEach(function (k) {
      var expected = expectedMetric;
      // 示例用户 2 hours are zero: calls → "0 次", tokens/points → "无调用"
      if (state.openId === "example_2" && expectedMetric !== "calls") expected = "calls";
      assert.strictEqual(info.hourUnits[k], expected, prefix + " hour " + k + " text=" + info.hours[k]);
    });
    return info;
  }
  return { clickMetric: clickMetric, poll: poll, apply: apply, inspect: inspect, assertSynced: assertSynced, state: state, motion: motion };
}

check("planTween snaps across metrics instead of tweening leftover token percentages", function () {
  var plan = L.planTween(
    { metric: "tokens", value: 50041093, pct: 88.1, text: "5,004.1万 Token" },
    { metric: "calls", value: 295, pct: 60, text: "295 次" },
    {}
  );
  assert.strictEqual(plan.animate, false);
  assert.strictEqual(plan.reason, "snap");
  assert.strictEqual(plan.tweenValue, false);
  assert.strictEqual(plan.tweenPct, false);
  assert.strictEqual(plan.snapText, true);
  assert.strictEqual(plan.end.text, "295 次");
  assert.strictEqual(plan.end.metric, "calls");
});

check("calls → tokens → calls without flushing rAF keeps total, rows, axis, and hours on the live metric", function () {
  var clock = fakeClock();
  var page = createPage(clock);
  page.apply();
  page.assertSynced("calls", "initial");
  page.clickMetric("tokens");
  var mid = page.inspect();
  assert.strictEqual(mid.pressed.tokens, "true");
  page.assertSynced("tokens", "after tokens click, before rAF, 示例用户 2 detail open");
  // Also cover a user whose hours have real Token numbers, not 无调用.
  page.state.openId = "example_4";
  page.apply();
  page.assertSynced("tokens", "示例用户 4 detail open on tokens, before rAF");
  var midHours = page.inspect();
  assert.ok(Object.keys(midHours.hours).length >= 1, "hours rendered");
  Object.keys(midHours.hours).forEach(function (k) {
    assert.ok(String(midHours.hours[k]).indexOf("Token") !== -1, "hour " + k + "=" + midHours.hours[k]);
  });
  assert.ok(String(mid.rows.example_4.text).indexOf("Token") !== -1, mid.rows.example_4.text);
  assert.ok(String(mid.total).indexOf("Token") !== -1, mid.total);
  // Do not flush rAF: this is the stalled-frame case reported as "waited 12s".
  page.clickMetric("calls");
  var after = page.inspect();
  assert.strictEqual(after.pressed.calls, "true");
  assert.strictEqual(after.pressed.tokens, "false");
  page.assertSynced("calls", "after calls click, before rAF");
  assert.ok(String(after.total).indexOf("Token") === -1, "total still Token: " + after.total);
  assert.ok(String(after.rows.example_4.text).indexOf("Token") === -1, "row still Token: " + after.rows.example_4.text);
  assert.ok(String(after.rows.example_5.text).indexOf("次") !== -1, after.rows.example_5.text);
  clock.advance(12000);
  clock.flush();
  page.assertSynced("calls", "after 12s flush");
});

check("poll interleaved with a mid-tween metric switch still converges on the current metric, not the last tab class", function () {
  var clock = fakeClock();
  var page = createPage(clock);
  page.apply();
  page.clickMetric("tokens");
  clock.advance(200);
  clock.flush();
  page.poll(); // still tokens
  page.assertSynced("tokens", "poll during tokens");
  clock.advance(200);
  clock.flush();
  page.clickMetric("calls");
  page.poll(); // poll after the click, rAF may still be pending
  page.assertSynced("calls", "poll after calls click, before rAF");
  clock.advance(10000);
  clock.flush();
  page.poll();
  clock.advance(800);
  clock.flush();
  page.assertSynced("calls", "later poll after tween window");
  var info = page.inspect();
  assert.strictEqual(unitOf(info.total), "calls");
  assert.strictEqual(unitOf(info.rows.example_4.text), "calls");
  assert.strictEqual(unitOf(info.rows.example_5.text), "calls");
  assert.strictEqual(info.rows.example_2.text, "0 次");
});

check("tokens tween mid-flight cannot overwrite a later calls target even if the old rAF is flushed", function () {
  var clock = fakeClock();
  var page = createPage(clock);
  page.apply();
  page.clickMetric("tokens");
  clock.advance(100);
  clock.flush();
  var during = page.inspect();
  assert.strictEqual(during.rowUnits.example_4, "tokens");
  page.clickMetric("calls");
  page.assertSynced("calls", "immediate switch off a running tokens tween");
  clock.advance(800);
  clock.flush();
  clock.flush();
  page.assertSynced("calls", "after stale frames drained");
});

check("one onFrame throw after a metric switch does not leave the other tracks on Token", function () {
  var clock = fakeClock();
  var throws = 0;
  var texts = { a: "", b: "", total: "" };
  var motion = L.createMotionRuntime({
    now: clock.now,
    raf: clock.raf,
    caf: clock.caf,
    durationMs: L.MOTION_MS
  });
  function paintA(p) {
    if (p.metric === "calls" && throws < 1) {
      throws += 1;
      throw new Error("row A paint failed");
    }
    texts.a = p.text;
  }
  function paintB(p) { texts.b = p.text; }
  function paintT(p) { texts.total = p.text; }
  motion.retarget("a", { metric: "tokens", value: 20000, pct: 80, text: "2万 Token" }, paintA);
  motion.retarget("b", { metric: "tokens", value: 10000, pct: 40, text: "1万 Token" }, paintB);
  motion.retarget("total", { metric: "tokens", value: 30000, pct: 0, text: "合计 3万 Token" }, paintT);
  motion.retarget("a", { metric: "calls", value: 10, pct: 50, text: "10 次" }, paintA);
  motion.retarget("b", { metric: "calls", value: 8, pct: 40, text: "8 次" }, paintB);
  motion.retarget("total", { metric: "calls", value: 18, pct: 0, text: "合计 18 次" }, paintT);
  clock.advance(20);
  clock.flush();
  clock.advance(800);
  clock.flush();
  assert.strictEqual(texts.b, "8 次");
  assert.strictEqual(texts.total, "合计 18 次");
  assert.ok(texts.a === "10 次" || texts.a === "2万 Token" || texts.a === "", "a=" + texts.a);
  assert.strictEqual(unitOf(texts.total), "calls");
  assert.strictEqual(unitOf(texts.b), "calls");
});

console.log("passed " + passed + " metric-switch tests");
