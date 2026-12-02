#!/usr/bin/env node
"use strict";
var assert = require("assert");
var L = require("./client-logic.js");

var passed = 0;
function check(name, fn) {
  return Promise.resolve()
    .then(fn)
    .then(function () {
      passed += 1;
      console.log("ok  " + name);
    });
}

function snapshotPeriod(period, fetchedAt, users, totals) {
  return {
    ok: true,
    live: false,
    period: period,
    users: users,
    totals: totals,
    fetched_at: fetchedAt,
    from: fetchedAt.replace(/T.*/, "T00:00:00+08:00"),
    to: fetchedAt
  };
}

var snapTodayUsers = [
  { id: "a", name: "甲", calls: 10, points: "1", tokens: 100 },
  { id: "b", name: "乙", calls: 5, points: "2", tokens: 50 }
];
var liveTodayUsers = [
  { id: "a", name: "甲", calls: 30, points: "8", tokens: 900 },
  { id: "b", name: "乙", calls: 40, points: "9", tokens: 800 }
];
var liveWeekUsers = [
  { id: "a", name: "甲", calls: 90, points: "20", tokens: 3000 },
  { id: "b", name: "乙", calls: 20, points: "4", tokens: 400 }
];

var snapshots = {
  today: snapshotPeriod("today", "2026-11-20T13:21:36+08:00", snapTodayUsers, { calls: 15, points: "3", tokens: 150 }),
  week: snapshotPeriod("week", "2026-11-20T13:21:49+08:00", [
    { id: "a", name: "甲", calls: 3, points: "1", tokens: 10 },
    { id: "b", name: "乙", calls: 50, points: "2", tokens: 20 }
  ], { calls: 53, points: "3", tokens: 30 }),
  month: snapshotPeriod("month", "2026-11-20T13:21:51+08:00", snapTodayUsers, { calls: 15, points: "3", tokens: 150 })
};

function fakeClock() {
  var t = 1;
  var id = 1;
  var timers = {};
  return {
    now: function () { return t; },
    advance: function (ms) {
      t += ms;
      var due = Object.keys(timers).filter(function (k) { return timers[k].at <= t; });
      due.forEach(function (k) {
        var fn = timers[k].fn;
        delete timers[k];
        fn();
      });
    },
    setTimeout: function (fn, ms) {
      var n = id++;
      timers[n] = { fn: fn, at: t + (ms || 0) };
      return n;
    },
    clearTimeout: function (n) { delete timers[n]; },
    pending: function () { return Object.keys(timers).length; }
  };
}

function deferred() {
  var d = {};
  d.promise = new Promise(function (resolve, reject) {
    d.resolve = resolve;
    d.reject = reject;
  });
  return d;
}

function livePayload(period, fetchedAt, users, totals) {
  return {
    ok: true,
    live: true,
    period: period,
    users: users,
    totals: totals,
    fetched_at: fetchedAt,
    from: fetchedAt.replace(/T.*/, "T00:00:00+08:00"),
    to: fetchedAt
  };
}

function names(users) {
  return (users || []).map(function (u) { return u.id; });
}

var chain = Promise.resolve();

chain = chain.then(function () {
  return check("embedded snapshot is never a fresh live cache and init always fetches the default period", function () {
    var clock = fakeClock();
    var pending = {};
    var views = [];
    var board = L.createLiveBoard({
      snapshots: snapshots,
      now: clock.now,
      setTimeout: clock.setTimeout,
      clearTimeout: clock.clearTimeout,
      ttlMs: 10000,
      fetch: function (period) {
        pending[period] = deferred();
        return pending[period].promise;
      }
    });
    board.subscribe(function (v) { views.push(v); });
    var start = board.start();
    assert.strictEqual(start.started, true);
    assert.strictEqual(start.reason, "init");
    var first = board.view();
    assert.strictEqual(first.fromSnapshot, true);
    assert.strictEqual(first.kind, "loading");
    assert.strictEqual(first.data.fetched_at, "2026-11-20T13:21:36+08:00");
    assert.deepStrictEqual(names(first.order), ["a", "b"]);
    assert.ok(!L.isLiveCacheFresh({ liveData: snapshots.today, liveFetchedAtMs: clock.now(), fromSnapshot: true }, clock.now(), 10000));
    assert.strictEqual(L.shouldFetchPeriod(L.emptyPeriodEntry(), { now: clock.now() }).reason, "missing");
    pending.today.resolve(livePayload("today", "2026-11-21T19:10:00+08:00", liveTodayUsers, { calls: 70, points: "17", tokens: 1700 }));
    return start.promise.then(function () {
      var v = board.view();
      assert.strictEqual(v.live, true);
      assert.strictEqual(v.fromSnapshot, false);
      assert.strictEqual(v.kind, "live");
      assert.strictEqual(v.lastLiveOkAt, "2026-11-21T19:10:00+08:00");
      assert.strictEqual(v.data.totals.calls, 70);
      assert.deepStrictEqual(names(v.order), ["b", "a"], "live today ranking should sort by calls");
      assert.notStrictEqual(v.data.fetched_at, snapshots.today.fetched_at);
      assert.ok(v.fetchLog.length === 1 && v.fetchLog[0].period === "today");
    });
  });
});

chain = chain.then(function () {
  return check("fresh target-period cache is reused on switch; no extra fetch", function () {
    var clock = fakeClock();
    var pending = {};
    var board = L.createLiveBoard({
      snapshots: snapshots,
      now: clock.now,
      setTimeout: clock.setTimeout,
      clearTimeout: clock.clearTimeout,
      ttlMs: 10000,
      fetch: function (period) {
        pending[period] = deferred();
        return pending[period].promise;
      }
    });
    var start = board.start();
    pending.today.resolve(livePayload("today", "2026-11-21T19:10:00+08:00", liveTodayUsers, { calls: 70 }));
    return start.promise.then(function () {
      var weekReq = board.setPeriod("week");
      assert.strictEqual(weekReq.changed, true);
      assert.ok(pending.week, "week missing should fetch");
      // While week is loading, snapshot week is shown and ranked by week snapshot numbers (乙 first)
      var mid = board.view();
      assert.strictEqual(mid.period, "week");
      assert.strictEqual(mid.fromSnapshot, true);
      assert.deepStrictEqual(names(mid.order), ["b", "a"]);
      pending.week.resolve(livePayload("week", "2026-11-21T19:10:02+08:00", liveWeekUsers, { calls: 110 }));
      return pending.week.promise;
    }).then(function () {
      var weekLive = board.view();
      assert.strictEqual(weekLive.live, true);
      assert.deepStrictEqual(names(weekLive.order), ["a", "b"], "week live ranking follows week calls");
      var todayFetches = board.fetchLog.filter(function (x) { return x.period === "today"; }).length;
      var weekFetches = board.fetchLog.filter(function (x) { return x.period === "week"; }).length;
      board.setPeriod("today");
      var back = board.view();
      assert.strictEqual(back.period, "today");
      assert.strictEqual(back.live, true);
      assert.deepStrictEqual(names(back.order), ["b", "a"]);
      assert.strictEqual(board.fetchLog.filter(function (x) { return x.period === "today"; }).length, todayFetches);
      assert.strictEqual(board.fetchLog.filter(function (x) { return x.period === "week"; }).length, weekFetches);
      clock.advance(2000);
      board.setPeriod("week");
      assert.strictEqual(board.view().live, true);
      assert.strictEqual(board.fetchLog.filter(function (x) { return x.period === "week"; }).length, weekFetches);
    });
  });
});

chain = chain.then(function () {
  return check("expired or failed-with-backoff-elapsed cache is refetched; backoff holds retries", function () {
    var clock = fakeClock();
    var pending = {};
    var board = L.createLiveBoard({
      snapshots: snapshots,
      now: clock.now,
      setTimeout: clock.setTimeout,
      clearTimeout: clock.clearTimeout,
      ttlMs: 10000,
      fetch: function (period) {
        pending[period] = deferred();
        return pending[period].promise;
      }
    });
    var start = board.start();
    pending.today.resolve(livePayload("today", "2026-11-21T19:10:00+08:00", liveTodayUsers, { calls: 70 }));
    return start.promise.then(function () {
      clock.advance(10000);
      assert.ok(board.view().inflightPeriods.indexOf("today") !== -1, "10s poll should refetch after TTL");
      assert.ok(board.fetchLog.some(function (x) { return x.reason === "poll"; }));
      var pollPromise = board.store.today.inflight.promise;
      pending.today.reject(Object.assign(new Error("http 502"), { usageKind: "fail" }));
      return pollPromise;
    }).then(function () {
      var failed = board.view();
      assert.strictEqual(failed.requestFailed, true);
      assert.strictEqual(failed.kind, "fail");
      assert.strictEqual(failed.live, true, "last good live data stays visible");
      var count = board.fetchLog.length;
      var blocked = board.requestPeriod("today", { force: false, reason: "poll" });
      assert.strictEqual(blocked.started, false);
      assert.strictEqual(blocked.reason, "backoff");
      assert.strictEqual(board.fetchLog.length, count);
      clock.advance(20000);
      assert.ok(board.view().inflightPeriods.indexOf("today") !== -1, "backoff elapsed should auto-retry");
      var retryPromise = board.store.today.inflight.promise;
      pending.today.resolve(livePayload("today", "2026-11-21T19:11:00+08:00", liveTodayUsers, { calls: 71 }));
      return retryPromise;
    }).then(function () {
      assert.strictEqual(board.view().kind, "live");
      assert.strictEqual(board.view().data.totals.calls, 71);
    });
  });
});

chain = chain.then(function () {
  return check("in-flight requests are merged; stale responses cannot overwrite the current period, but still fill their own cache", function () {
    var clock = fakeClock();
    var pending = {};
    var board = L.createLiveBoard({
      snapshots: snapshots,
      now: clock.now,
      setTimeout: clock.setTimeout,
      clearTimeout: clock.clearTimeout,
      ttlMs: 10000,
      fetch: function (period) {
        pending[period] = deferred();
        return pending[period].promise;
      }
    });
    var start = board.start();
    assert.strictEqual(board.requestPeriod("today", { force: true }).reason, "inflight");
    board.setPeriod("week");
    assert.deepStrictEqual(board.view().inflightPeriods.sort(), ["today", "week"]);
    var staleToday = livePayload("today", "2026-11-21T19:09:00+08:00", liveTodayUsers, { calls: 70 });
    pending.today.resolve(staleToday);
    return pending.today.promise.then(function () {
      var v = board.view();
      assert.strictEqual(v.period, "week");
      assert.notStrictEqual(v.data.period, "today");
      assert.strictEqual(board.store.today.liveData.totals.calls, 70);
      pending.week.resolve(livePayload("week", "2026-11-21T19:10:05+08:00", liveWeekUsers, { calls: 110 }));
      return pending.week.promise;
    }).then(function () {
      assert.strictEqual(board.view().period, "week");
      assert.strictEqual(board.view().live, true);
      assert.strictEqual(board.view().data.totals.calls, 110);
      board.setPeriod("today");
      assert.strictEqual(board.view().live, true);
      assert.strictEqual(board.view().data.period, "today");
      assert.deepStrictEqual(names(board.view().order), ["b", "a"]);
    });
  });
});

chain = chain.then(function () {
  return check("hidden pages pause polling; becoming visible issues a timely fetch without dropping the current period", function () {
    var clock = fakeClock();
    var pending = {};
    var board = L.createLiveBoard({
      snapshots: snapshots,
      now: clock.now,
      setTimeout: clock.setTimeout,
      clearTimeout: clock.clearTimeout,
      ttlMs: 10000,
      fetch: function (period) {
        pending[period] = deferred();
        return pending[period].promise;
      }
    });
    var start = board.start();
    pending.today.resolve(livePayload("today", "2026-11-21T19:10:00+08:00", liveTodayUsers, { calls: 70 }));
    return start.promise.then(function () {
      var before = board.fetchLog.length;
      board.setVisible(false);
      clock.advance(20000);
      assert.strictEqual(board.fetchLog.length, before, "hidden must not poll");
      board.setVisible(true);
      assert.ok(pending.today, "visible resume should fetch current period");
      var last = board.fetchLog[board.fetchLog.length - 1];
      assert.strictEqual(last.period, "today");
      assert.strictEqual(last.reason, "visible");
      pending.today.resolve(livePayload("today", "2026-11-21T19:12:00+08:00", liveTodayUsers, { calls: 72 }));
      return pending.today.promise;
    }).then(function () {
      assert.strictEqual(board.view().lastLiveOkAt, "2026-11-21T19:12:00+08:00");
      assert.strictEqual(board.view().period, "today");
    });
  });
});

chain = chain.then(function () {
  return check("status slots do not treat snapshot fetched_at as a live update time", function () {
    var snap = snapshots.today;
    var loading = L.statusSlots("loading", snap, null);
    assert.strictEqual(loading.kind, "加载中");
    assert.strictEqual(loading.updated, "—");
    var fail = L.statusSlots("fail", snap, null);
    assert.strictEqual(fail.kind, "连接失败");
    assert.strictEqual(fail.updated, "—");
    var failPrev = L.statusSlots("fail", snap, "2026-11-21T19:10:00+08:00");
    assert.strictEqual(failPrev.updated, "19:10");
    var live = L.statusSlots("live", livePayload("today", "2026-11-21T19:10:00+08:00", liveTodayUsers, { calls: 70 }), "2026-11-21T19:10:00+08:00");
    assert.strictEqual(live.updated, "19:10");
    var snapSlots = L.statusSlots("snapshot", snap, null);
    assert.strictEqual(snapSlots.updated, "13:21");
    assert.strictEqual(snapSlots.kind, "离线快照");
  });
});

chain.then(function () {
  console.log("passed " + passed + " refresh-init tests");
}).catch(function (err) {
  console.error(err);
  process.exit(1);
});
