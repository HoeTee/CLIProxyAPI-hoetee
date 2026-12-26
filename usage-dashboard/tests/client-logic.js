/* Shared time + poll + period helpers. Copied into the HTML; tested from Node. */
(function (root, factory) {
  var api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  root.UsageLiveLogic = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  var SHANGHAI_LABEL = "Asia/Shanghai";
  var SHANGHAI_OFFSET_MS = 8 * 3600 * 1000;
  var PERIODS = ["today", "week", "month"];

  function pad2(n) {
    return n < 10 ? "0" + n : String(n);
  }

  function hasExplicitZone(s) {
    return /Z$/i.test(s) || /[+-]\d{2}:?\d{2}$/.test(s);
  }

  function shanghaiParts(iso) {
    if (iso == null || iso === "") return null;
    var s = String(iso).trim();
    var ms, date, m;
    if (hasExplicitZone(s)) {
      ms = Date.parse(s);
      if (isNaN(ms)) return null;
      date = new Date(ms + SHANGHAI_OFFSET_MS);
      return {
        y: date.getUTCFullYear(),
        mo: date.getUTCMonth() + 1,
        d: date.getUTCDate(),
        h: date.getUTCHours(),
        mi: date.getUTCMinutes(),
        s: date.getUTCSeconds()
      };
    }
    m = s.match(/^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2}))?/);
    if (m) {
      return { y: +m[1], mo: +m[2], d: +m[3], h: +m[4], mi: +m[5], s: +(m[6] || 0) };
    }
    ms = Date.parse(s);
    if (isNaN(ms)) return null;
    date = new Date(ms + SHANGHAI_OFFSET_MS);
    return {
      y: date.getUTCFullYear(),
      mo: date.getUTCMonth() + 1,
      d: date.getUTCDate(),
      h: date.getUTCHours(),
      mi: date.getUTCMinutes(),
      s: date.getUTCSeconds()
    };
  }

  function formatShanghai(iso, withSeconds) {
    var p = shanghaiParts(iso);
    if (!p) return iso || "";
    var core = p.y + "-" + pad2(p.mo) + "-" + pad2(p.d) + " " + pad2(p.h) + ":" + pad2(p.mi);
    if (withSeconds !== false) {
      var fraction = String(iso).match(/:\d{2}(\.\d{1,9})(?:Z|[+-]\d{2}:?\d{2})?$/i);
      core += ":" + pad2(p.s) + (fraction && Number(fraction[1]) ? fraction[1] : "");
    }
    return core;
  }

  function formatShanghaiLabel(iso, withSeconds) {
    var t = formatShanghai(iso, withSeconds);
    return t ? t + "（" + SHANGHAI_LABEL + "）" : "";
  }

  function formatShanghaiRange(payload) {
    var from = (payload && payload.from) || "";
    var to = (payload && (payload.to || payload.fetched_at)) || "";
    var a = shanghaiParts(from);
    var b = shanghaiParts(to);
    if (!a || !b) {
      return formatShanghai(from, false) + "–" + formatShanghai(to, false) + "（" + SHANGHAI_LABEL + "）";
    }
    return a.y + "-" + pad2(a.mo) + "-" + pad2(a.d) + " " + pad2(a.h) + ":" + pad2(a.mi) + "–" + pad2(b.h) + ":" + pad2(b.mi) + "（" + SHANGHAI_LABEL + "）";
  }

  function nextPollDelayMs(opts) {
    opts = opts || {};
    var interval = opts.intervalMs == null ? 10000 : opts.intervalMs;
    if (opts.visible === false) return null;
    if (opts.failed) return opts.backoffMs == null ? interval : opts.backoffMs;
    var started = opts.startedAt;
    var ended = opts.endedAt;
    if (started == null || ended == null) return interval;
    return Math.max(0, interval - (ended - started));
  }

  function shouldClearOpenId(prevFrom, nextFrom) {
    if (!prevFrom || !nextFrom) return false;
    var a = shanghaiParts(prevFrom);
    var b = shanghaiParts(nextFrom);
    if (!a || !b) return String(prevFrom).slice(0, 10) !== String(nextFrom).slice(0, 10);
    return a.y !== b.y || a.mo !== b.mo || a.d !== b.d;
  }

  function formatDurationMs(ms) {
    if (ms == null || isNaN(ms)) return "";
    var sec = ms / 1000;
    if (sec < 10) return sec.toFixed(1).replace(/\.0$/, "") + " 秒";
    return sec.toFixed(1) + " 秒";
  }

  function shanghaiMs(parts) {
    return Date.UTC(parts.y, parts.mo - 1, parts.d, parts.h - 8, parts.mi || 0, parts.s || 0);
  }

  function periodWindow(period, nowIso) {
    var p = shanghaiParts(nowIso);
    if (!p) return null;
    if (PERIODS.indexOf(period) < 0) return null;
    var start = { y: p.y, mo: p.mo, d: p.d, h: 0, mi: 0, s: 0 };
    if (period === "week") {
      var dow = new Date(Date.UTC(p.y, p.mo - 1, p.d)).getUTCDay();
      var mondayOffset = (dow + 6) % 7;
      var mon = new Date(Date.UTC(p.y, p.mo - 1, p.d - mondayOffset));
      start = { y: mon.getUTCFullYear(), mo: mon.getUTCMonth() + 1, d: mon.getUTCDate(), h: 0, mi: 0, s: 0 };
    } else if (period === "month") {
      start = { y: p.y, mo: p.mo, d: 1, h: 0, mi: 0, s: 0 };
    }
    return {
      from: start.y + "-" + pad2(start.mo) + "-" + pad2(start.d) + "T00:00:00+08:00",
      to: p.y + "-" + pad2(p.mo) + "-" + pad2(p.d) + "T" + pad2(p.h) + ":" + pad2(p.mi) + ":" + pad2(p.s) + "+08:00"
    };
  }

  function coverageInfo(periodFrom, coverageStart) {
    var a = shanghaiParts(periodFrom);
    var c = coverageStart ? shanghaiParts(coverageStart) : null;
    if (!a) return { coverageComplete: false, unknownBeforeCoverage: true };
    if (!c) return { coverageComplete: true, unknownBeforeCoverage: false, recordedFrom: periodFrom };
    var complete = shanghaiMs(c) <= shanghaiMs({ y: a.y, mo: a.mo, d: a.d, h: a.h, mi: a.mi, s: a.s });
    return {
      coverageComplete: complete,
      unknownBeforeCoverage: !complete,
      recordedFrom: complete ? periodFrom : coverageStart
    };
  }

  function coverageNote(payload) {
    // Coverage metadata stays on the payload. The UI no longer renders completeness notes.
    return "";
  }

  function shouldApplyPayload(state, incoming, seq) {
    if (!incoming) return false;
    if (seq != null && state.seq != null && seq !== state.seq) return false;
    if (incoming.period && state.period && incoming.period !== state.period) return false;
    return true;
  }

  function parsePeriodParam(value) {
    if (value == null) return null;
    var t = String(value).trim().toLowerCase();
    return PERIODS.indexOf(t) >= 0 ? t : null;
  }

  function bucketSumCalls(user, key) {
    key = key || "hours";
    var list = (user && user[key]) || [];
    var sum = 0;
    for (var i = 0; i < list.length; i++) {
      if (list[i].status === "outside_coverage") continue;
      if (list[i].calls == null) continue;
      sum += list[i].calls;
    }
    return sum;
  }


  function pad2md(n) { return pad2(n); }

  function shortCutoff(iso) {
    var p = shanghaiParts(iso);
    if (!p) return "";
    return pad2(p.h) + ":" + pad2(p.mi);
  }

  function shortPeriodRange(payload) {
    if (!payload) return "";
    var period = payload.period || "today";
    var a = shanghaiParts(payload.from);
    var b = shanghaiParts(payload.to || payload.fetched_at);
    if (!a || !b) return "";
    var cut = shortCutoff(payload.to || payload.fetched_at);
    var start = pad2(a.mo) + "/" + pad2(a.d);
    var end = pad2(b.mo) + "/" + pad2(b.d);
    if (period === "today") return "今天 " + start + " · 截止 " + cut;
    if (period === "week") return "本周 " + start + "–" + end + " · 截止 " + cut;
    return "本月 " + start + "–" + end + " · 截止 " + cut;
  }

  function shortStatusLine(kind, fetchedAt, lastOkAt) {
    var cut = shortCutoff(fetchedAt);
    if (kind === "live") return "实时 · " + cut;
    if (kind === "fail") {
      var last = shortCutoff(lastOkAt || fetchedAt);
      return last ? "连接失败 · 上次 " + last : "连接失败";
    }
    return cut ? "离线快照 · " + cut : "离线快照";
  }

  function shortCoverageLine(payload) {
    return "";
  }

  function slotTime(iso) {
    return shortCutoff(iso) || "--:--";
  }

  function slotDash(value) {
    return value ? value : "—";
  }

  function statusKindLabel(kind) {
    if (kind === "live") return "实时";
    if (kind === "snapshot-ready") return "用量快照";
    if (kind === "snapshot-stale") return "快照待更新";
    if (kind === "snapshot-pending") return "等待快照";
    if (kind === "fail") return "连接失败";
    if (kind === "loading") return "加载中";
    if (kind === "unconfigured") return "未配置";
    if (kind === "empty") return "暂无可用数据";
    return "离线快照";
  }

  function classifyUsageHttp(status, body) {
    var err = null;
    if (body && typeof body === "object") err = body.error;
    else if (typeof body === "string") {
      try { err = JSON.parse(body).error; } catch (e) { err = null; }
    }
    if (status === 200) return "ok";
    if (status === 503 && err === "server_not_configured") return "unconfigured";
    if (status === 503 && err === "snapshot_pending") return "snapshot-pending";
    return "fail";
  }

  function resolveStatusKind(opts) {
    opts = opts || {};
    if (!opts.servedHere) return "snapshot";
    if (opts.unconfigured) return "unconfigured";
    if (opts.failureKind === "snapshot-pending") return "snapshot-pending";
    if (opts.loading && !opts.hasLastSuccess && !opts.requestFailed) return "loading";
    if (opts.connected && !opts.requestFailed) {
      if (opts.data && opts.data.snapshot_generated_at) {
        return opts.data.snapshot_stale ? "snapshot-stale" : "snapshot-ready";
      }
      return "live";
    }
    if (opts.requestFailed) return "fail";
    if (opts.loading) return "loading";
    return "snapshot";
  }

  function calendarDate(parts) {
    return parts.y + "年" + pad2(parts.mo) + "月" + pad2(parts.d) + "日";
  }

  function statusSlots(kind, payload, lastOkAt) {
    payload = payload || {};
    var period = payload.period || "today";
    var periodLabel = period === "week" ? "本周" : period === "month" ? "本月" : "今天";
    var a = shanghaiParts(payload.from);
    var b = shanghaiParts(payload.to || payload.fetched_at);
    var dates = "—";
    if (a && b) {
      var start = calendarDate(a);
      var end = calendarDate(b);
      dates = period === "today" ? start : start + "–" + end;
    }
    var cutoffIso = payload.to || payload.fetched_at;
    var updatedIso;
    if (kind === "snapshot-ready" || kind === "snapshot-stale") updatedIso = payload.snapshot_generated_at;
    else if (kind === "live") updatedIso = payload.fetched_at || lastOkAt || cutoffIso;
    else if (kind === "snapshot") updatedIso = payload.fetched_at || cutoffIso;
    else updatedIso = lastOkAt || null;
    return {
      period: periodLabel,
      dates: dates,
      cutoff: b ? formatShanghai(cutoffIso) : "—",
      kind: statusKindLabel(kind),
      updated: updatedIso ? slotTime(updatedIso) : "—"
    };
  }

  function helpSlots(payload, opts) {
    opts = opts || {};
    payload = payload || {};
    var toIso = payload.to || payload.fetched_at;
    var consist = "—";
    if (payload.consistency) {
      if (payload.consistency.days_sum_equals_calls === false || payload.consistency.hours_sum_equals_calls === false) consist = "不一致";
      else consist = "一致";
    }
    return {
      from: payload.from ? formatShanghai(payload.from) : "—",
      to: toIso ? formatShanghai(toIso) : "—",
      fetch: slotDash(formatDurationMs(payload.upstream_ms)),
      cache: (payload.served_from_cache && payload.cache_age_ms != null && payload.cache_age_ms >= 1000)
        ? slotDash(formatDurationMs(payload.cache_age_ms))
        : "—",
      consistency: consist
    };
  }

  function bucketNumeric(bucket, metric) {
    if (!bucket || bucket.status === "outside_coverage") return null;
    if (metric === "calls") {
      return bucket.calls == null ? null : Number(bucket.calls);
    }
    if (metric === "points") {
      var p = bucket.charged_points != null ? bucket.charged_points : bucket.points;
      if (p == null || p === "") return null;
      var n = Number(p);
      return isNaN(n) ? null : n;
    }
    if (metric === "tokens") {
      var t = bucket.total_tokens != null ? bucket.total_tokens : bucket.tokens;
      if (t == null || t === "") return null;
      var tn = Number(t);
      return isNaN(tn) ? null : tn;
    }
    return null;
  }

  function formatBucketNumber(metric, value) {
    if (value == null || isNaN(value)) return "";
    if (metric === "points") return formatPoints(value, 2);
    if (metric === "tokens") return formatTokens(value);
    return formatInt(value);
  }

  function metricUnit(metric) {
    if (metric === "points") return "积分";
    if (metric === "tokens") return "Token";
    return "次";
  }

  function formatMetricText(metric, value) {
    if (value == null || !isFinite(Number(value))) return "无调用";
    if (metric === "points") return formatPoints(value, 2) + " 积分";
    if (metric === "tokens") return formatTokens(value) + " Token";
    return formatInt(value) + " 次";
  }

  function bucketDisplay(bucket, metric) {
    if (!bucket) return "";
    if (bucket.status === "outside_coverage") return "—";
    if (metric === "calls") {
      if (bucket.calls == null) return "—";
      if (Number(bucket.calls) === 0) return "0 次";
      return formatInt(bucket.calls) + " 次";
    }
    var n = bucketNumeric(bucket, metric);
    if (n == null) return bucket.calls ? "—" : "无调用";
    return formatMetricText(metric, n);
  }

  function detailTitle(period, metric) {
    var unit = metric === "points" ? "已扣积分" : metric === "tokens" ? "总 Token" : "调用次数";
    if (period === "today") return "当日逐小时" + unit;
    if (period === "week") return "本周按日" + unit;
    return "本月按日" + unit;
  }

  function detailBuckets(user, period, metric) {
    var list = period === "today" ? ((user && user.hours) || []) : ((user && user.days) || []);
    var max = 0;
    for (var i = 0; i < list.length; i++) {
      var v = bucketNumeric(list[i], metric);
      if (v != null && v > max) max = v;
    }
    var scale = max || 1;
    var rows = [];
    for (var j = 0; j < list.length; j++) {
      var b = list[j];
      var num = bucketNumeric(b, metric);
      var gap = b.status === "outside_coverage";
      var missing = !gap && metric !== "calls" && num == null;
      rows.push({
        key: period === "today" ? b.hour : (b.date || b.label),
        label: period === "today" ? b.hour : b.label,
        display: bucketDisplay(b, metric),
        value: num,
        width: (gap || num == null) ? 0 : Math.round(1000 * num / scale) / 10,
        gap: gap,
        missing: missing,
        inProgress: !!b.in_progress,
        partial: b.status === "partial",
        mark: b.in_progress ? "（进行中）" : ""
      });
    }
    return { title: detailTitle(period, metric), max: max, rows: rows };
  }


  var MOTION_MS = 750;
  var EASE_X1 = 0.22;
  var EASE_Y1 = 1;
  var EASE_X2 = 0.36;
  var EASE_Y2 = 1;

  function _bezX(t, x1, x2) {
    return 3 * x1 * (1 - t) * (1 - t) * t + 3 * x2 * (1 - t) * t * t + t * t * t;
  }
  function _bezY(t, y1, y2) {
    return 3 * y1 * (1 - t) * (1 - t) * t + 3 * y2 * (1 - t) * t * t + t * t * t;
  }
  function _bezXd(t, x1, x2) {
    return 3 * x1 * (1 - t) * (1 - t) + 6 * (x2 - x1) * (1 - t) * t + 3 * (1 - x2) * t * t;
  }

  function easeApple(t) {
    if (t <= 0) return 0;
    if (t >= 1) return 1;
    var x1 = EASE_X1, x2 = EASE_X2, y1 = EASE_Y1, y2 = EASE_Y2;
    var u = t;
    for (var i = 0; i < 8; i++) {
      var d = _bezXd(u, x1, x2);
      if (Math.abs(d) < 1e-6) break;
      u -= (_bezX(u, x1, x2) - t) / d;
      if (u < 0) u = 0;
      else if (u > 1) u = 1;
    }
    return _bezY(u, y1, y2);
  }

  function lerp(from, to, t) {
    return from + (to - from) * t;
  }

  function almostEqual(a, b, eps) {
    if (a === b) return true;
    if (a == null || b == null) return false;
    return Math.abs(Number(a) - Number(b)) <= (eps == null ? 1e-9 : eps);
  }

  function numericEqual(a, b, metric) {
    if (a == null && b == null) return true;
    if (a == null || b == null) return false;
    var x = Number(a), y = Number(b);
    if (!isFinite(x) || !isFinite(y)) return false;
    if (metric === "points") return Math.round(x * 100) === Math.round(y * 100);
    return x === y;
  }

  function canTweenNumeric(fromVal, toVal, fromMetric, toMetric) {
    if (fromMetric && toMetric && fromMetric !== toMetric) return false;
    if (fromVal == null || toVal == null) return false;
    return isFinite(Number(fromVal)) && isFinite(Number(toVal));
  }

  function formatInt(n) {
    return Math.round(Number(n)).toLocaleString("zh-CN");
  }

  function formatPoints(n, d) {
    var x = Number(n);
    if (!isFinite(x)) return "—";
    var digits = d == null ? 2 : d;
    return x.toLocaleString("zh-CN", { minimumFractionDigits: digits, maximumFractionDigits: digits });
  }

  function formatTokens(n) {
    if (n == null) return "无调用";
    if (n >= 10000) return (n / 10000).toLocaleString("zh-CN", { maximumFractionDigits: 1 }) + "万";
    return formatInt(n);
  }

  function metricValue(user, key) {
    if (!user) return null;
    if (key === "calls") return user.calls || 0;
    if (key === "points") return user.points == null ? null : Number(user.points);
    return user.tokens == null ? null : Number(user.tokens);
  }

  function displayValue(user, key) {
    if (!user) return "";
    if (key === "calls") return formatInt(user.calls || 0) + " 次";
    if (user.calls === 0 && metricValue(user, key) == null) return "无调用";
    if (key === "points") {
      if (user.points == null) return "—";
      return formatPoints(user.points, 2) + " 积分";
    }
    if (user.tokens == null) return "—";
    return formatTokens(user.tokens) + " Token";
  }

  function formatMetricNumber(metric, value) {
    if (value == null || !isFinite(Number(value))) return "无调用";
    if (metric === "points") return formatPoints(value, 2);
    if (metric === "tokens") return formatTokens(value);
    return formatInt(value);
  }

  function canonicalDisplay(metric, rawValue, meta) {
    if (meta && meta.missingText) return meta.missingText;
    if (rawValue == null || (meta && meta.zeroCalls)) return "无调用";
    if (metric === "points") return formatPoints(rawValue, 2);
    if (metric === "tokens") return formatTokens(rawValue);
    return formatInt(rawValue);
  }

  function sortUsers(users, key) {
    return (users || []).slice().sort(function (a, b) {
      var av = metricValue(a, key), bv = metricValue(b, key);
      var am = av == null, bm = bv == null;
      if (am !== bm) return am ? 1 : -1;
      if (!am && !bm && av !== bv) return bv - av;
      return 0;
    });
  }

  function niceMax(max) {
    if (max <= 0) return 1;
    var pow = Math.pow(10, Math.floor(Math.log10(max)));
    var n = max / pow;
    var nice = n <= 1 ? 1 : n <= 2 ? 2 : n <= 2.5 ? 2.5 : n <= 5 ? 5 : 10;
    return nice * pow;
  }

  function barPct(value, top) {
    if (value == null || top == null || top <= 0) return 0;
    var n = Number(value);
    if (!isFinite(n) || n <= 0) return 0;
    return Math.max(0, Math.min(100, 100 * n / top));
  }

  function formatAxisTick(metric, n) {
    if (n == null || !isFinite(Number(n)) || Number(n) === 0) return "0";
    if (metric === "tokens") {
      return (Number(n) / 10000).toLocaleString("zh-CN", { maximumFractionDigits: 1 }) + "万";
    }
    if (metric === "points") return formatPoints(n, 0);
    return formatInt(n);
  }

  function axisTicks(metric, max) {
    if (max == null || !isFinite(Number(max)) || Number(max) <= 0) {
      return { top: 0, ticks: [{ pos: 0, label: "0" }, { pos: 100, label: "0" }] };
    }
    var top = niceMax(Number(max));
    return {
      top: top,
      ticks: [
        { pos: 0, label: "0" },
        { pos: 50, label: formatAxisTick(metric, top / 2) },
        { pos: 100, label: formatAxisTick(metric, top) }
      ]
    };
  }

  function planTween(fromState, toState, flags) {
    flags = flags || {};
    fromState = fromState || {};
    toState = toState || {};
    var sameMetric = !!(fromState.metric && toState.metric && fromState.metric === toState.metric);
    var sameValue = sameMetric && numericEqual(fromState.value, toState.value, toState.metric);
    var samePct = almostEqual(fromState.pct || 0, toState.pct || 0, 0.05);
    var sameText = fromState.text === toState.text;
    if (sameMetric && sameValue && samePct && sameText) {
      return { animate: false, reason: "unchanged", tweenValue: false, tweenPct: false, snapText: false, end: toState };
    }
    if (flags.reducedMotion || flags.hidden) {
      return { animate: false, reason: flags.hidden ? "hidden" : "reduced", tweenValue: false, tweenPct: false, snapText: true, end: toState };
    }
    var tweenValue = sameMetric && canTweenNumeric(fromState.value, toState.value, fromState.metric, toState.metric);
    var tweenPct = sameMetric && isFinite(Number(fromState.pct)) && isFinite(Number(toState.pct));
    var needsPct = !samePct && tweenPct;
    var needsVal = tweenValue && !sameValue;
    if (!needsPct && !needsVal) {
      return { animate: false, reason: "snap", tweenValue: false, tweenPct: false, snapText: true, end: toState };
    }
    return {
      animate: true,
      reason: "tween",
      tweenValue: needsVal,
      tweenPct: needsPct,
      snapText: !needsVal,
      from: fromState,
      end: toState,
      durationMs: flags.durationMs == null ? MOTION_MS : flags.durationMs
    };
  }

  function tweenFrame(plan, t) {
    var p = t >= 1 ? 1 : easeApple(t);
    var end = plan.end;
    var from = plan.from || {};
    var value = end.value;
    var pct = end.pct;
    var text = end.text;
    if (t < 1 && plan.tweenValue) value = lerp(Number(from.value), Number(end.value), p);
    if (t < 1 && plan.tweenPct) pct = lerp(Number(from.pct) || 0, Number(end.pct) || 0, p);
    if (t >= 1) {
      value = end.value;
      pct = end.pct;
      text = end.text;
    } else if (plan.snapText) {
      text = end.text;
    } else if (plan.tweenValue) {
      text = formatMetricText(end.metric, value);
    }
    return { value: value, pct: pct, text: text, metric: end.metric, done: t >= 1 };
  }

  function createMotionRuntime(hooks) {
    hooks = hooks || {};
    var gen = 0;
    var rafId = 0;
    var tracks = Object.create(null);
    function now() {
      return hooks.now ? hooks.now() : (typeof performance !== "undefined" ? performance.now() : Date.now());
    }
    function raf(fn) {
      return hooks.raf ? hooks.raf(fn) : requestAnimationFrame(fn);
    }
    function caf(id) {
      if (hooks.caf) hooks.caf(id);
      else if (typeof cancelAnimationFrame === "function") cancelAnimationFrame(id);
    }
    function flags() {
      return {
        reducedMotion: hooks.reducedMotion ? !!hooks.reducedMotion() : false,
        hidden: hooks.hidden ? !!hooks.hidden() : false,
        durationMs: hooks.durationMs == null ? MOTION_MS : hooks.durationMs
      };
    }
    function stopLoop() {
      if (rafId) {
        caf(rafId);
        rafId = 0;
      }
    }
    function applyPresented(track, presented, done) {
      track.presented = {
        value: presented.value,
        pct: presented.pct,
        text: presented.text,
        metric: presented.metric
      };
      if (!track.onFrame) return;
      try {
        track.onFrame(track.presented, done);
      } catch (err) {
        // A paint callback must not abort apply() or the motion loop.
      }
    }
    function snapTrack(track) {
      if (!track || !track.to) return;
      applyPresented(track, {
        value: track.to.value,
        pct: track.to.pct,
        text: track.to.text,
        metric: track.to.metric
      }, true);
      track.plan = null;
      track.running = false;
    }
    function tick() {
      rafId = 0;
      var my = gen;
      var tnow = now();
      var any = false;
      Object.keys(tracks).forEach(function (key) {
        if (my !== gen) return;
        var track = tracks[key];
        if (!track.running || !track.plan) return;
        var dur = track.plan.durationMs || MOTION_MS;
        var t = dur <= 0 ? 1 : (tnow - track.start) / dur;
        try {
          if (t >= 1) {
            snapTrack(track);
            return;
          }
          any = true;
          applyPresented(track, tweenFrame(track.plan, t), false);
        } catch (err) {
          try {
            snapTrack(track);
          } catch (err2) {
            track.running = false;
            track.plan = null;
          }
        }
      });
      if (my === gen && any) rafId = raf(tick);
    }
    function startLoop() {
      if (!rafId) rafId = raf(tick);
    }
    function retarget(key, toState, onFrame) {
      var fl = flags();
      var track = tracks[key];
      if (!track) {
        track = tracks[key] = {
          key: key,
          presented: { value: null, pct: 0, text: "", metric: null },
          initialized: false,
          running: false,
          token: 0
        };
      }
      if (onFrame) track.onFrame = onFrame;
      if (!track.initialized) {
        track.initialized = true;
        track.to = toState;
        applyPresented(track, {
          value: toState.value,
          pct: toState.pct,
          text: toState.text,
          metric: toState.metric
        }, true);
        track.running = false;
        track.plan = null;
        return { animated: false, reason: "initial" };
      }
      var from = {
        value: track.presented.value,
        pct: track.presented.pct,
        text: track.presented.text,
        metric: track.presented.metric
      };
      var plan = planTween(from, toState, fl);
      track.to = toState;
      if (!plan.animate) {
        snapTrack(track);
        return { animated: false, reason: plan.reason };
      }
      track.token += 1;
      track.plan = plan;
      track.plan.from = from;
      track.from = from;
      track.start = now();
      track.running = true;
      applyPresented(track, tweenFrame(plan, 0), false);
      startLoop();
      return { animated: true, reason: "tween", token: track.token };
    }
    function presented(key) {
      return tracks[key] ? tracks[key].presented : null;
    }
    function snapAll() {
      gen += 1;
      stopLoop();
      Object.keys(tracks).forEach(function (key) {
        snapTrack(tracks[key]);
      });
    }
    function cancel() {
      gen += 1;
      stopLoop();
      Object.keys(tracks).forEach(function (key) {
        tracks[key].running = false;
        tracks[key].plan = null;
      });
    }
    function hasRunning() {
      return Object.keys(tracks).some(function (key) { return tracks[key].running; });
    }
    return {
      retarget: retarget,
      presented: presented,
      snapAll: snapAll,
      cancel: cancel,
      reset: function () {
        cancel();
        Object.keys(tracks).forEach(function (key) { delete tracks[key]; });
      },
      hasRunning: hasRunning,
      generation: function () { return gen; },
      tracks: tracks
    };
  }

  function reconcileIds(existingOrder, nextOrder) {
    var prev = existingOrder || [];
    var next = nextOrder || [];
    var prevSet = new Set(prev);
    var nextSet = new Set(next);
    var kept = next.filter(function (id) { return prevSet.has(id); });
    var inserted = next.filter(function (id) { return !prevSet.has(id); });
    var removed = prev.filter(function (id) { return !nextSet.has(id); });
    var sameOrder = prev.length === next.length && prev.every(function (id, i) { return id === next[i]; });
    return { kept: kept, inserted: inserted, removed: removed, sameOrder: sameOrder, next: next };
  }


  function setPanelHidden(el, hidden) {
    if (!el) return;
    if (hidden) {
      if (!el.hidden) el.hidden = true;
      if (el.setAttribute && (!el.hasAttribute || !el.hasAttribute("hidden"))) el.setAttribute("hidden", "");
    } else {
      if (el.hidden) el.hidden = false;
      if (el.removeAttribute && (!el.hasAttribute || el.hasAttribute("hidden"))) el.removeAttribute("hidden");
    }
  }

  function isPanelHidden(el) {
    if (!el) return true;
    if (el.hidden) return true;
    if (el.hasAttribute && el.hasAttribute("hidden")) return true;
    return false;
  }

  // Models the page rule `.person:has(#detail[hidden]) { display: none; }`
  function sectionVisibleForDetail(sectionEl, detailEl) {
    if (!sectionEl || !detailEl) return false;
    return !isPanelHidden(detailEl);
  }

  function syncOrderedElements(parent, orderedEls, startIndex) {
    if (!parent) return 0;
    var offset = startIndex || 0;
    var moves = 0;
    for (var i = 0; i < orderedEls.length; i++) {
      var target = orderedEls[i];
      if (!target) continue;
      var current = parent.children ? parent.children[offset + i] : null;
      if (current !== target) {
        if (current) parent.insertBefore(target, current);
        else parent.appendChild(target);
        moves += 1;
      }
    }
    return moves;
  }

  function syncBucketRowElements(host, rows, existingMap, createEl) {
    if (!host) throw new Error("hours host missing");
    var existing = existingMap || Object.create(null);
    if (!existingMap) {
      var list = host.querySelectorAll ? host.querySelectorAll(".hour") : [];
      for (var i = 0; i < list.length; i++) {
        existing[list[i].getAttribute("data-key")] = list[i];
      }
    }
    var used = Object.create(null);
    var els = [];
    (rows || []).forEach(function (row) {
      used[row.key] = true;
      var el = Object.hasOwn(existing, row.key) ? existing[row.key] : null;
      if (!el) el = createEl(row);
      els.push(el);
    });
    Object.keys(existing).forEach(function (key) {
      if (used[key]) return;
      var stale = existing[key];
      if (stale && stale.parentNode) stale.parentNode.removeChild(stale);
    });
    // The note sits beside `.hours`, not inside it. Never insertBefore(note).
    var title = host.querySelector ? host.querySelector("h3") : null;
    var offset = 0;
    if (title && title.parentNode === host) {
      if (host.firstChild !== title) {
        host.insertBefore(title, host.firstChild);
      }
      offset = 1;
    }
    syncOrderedElements(host, els, offset);
    return els;
  }


  var LIVE_CACHE_TTL_MS = 10000;

  function emptyPeriodEntry() {
    return {
      liveData: null,
      liveFetchedAtMs: null,
      lastLiveOkAt: null,
      failed: false,
      failedKind: null,
      backoffMs: 10000,
      backoffUntilMs: 0,
      inflight: null,
      token: 0
    };
  }

  function isLiveCacheFresh(entry, now, ttlMs) {
    if (!entry || !entry.liveData || entry.fromSnapshot) return false;
    if (entry.liveFetchedAtMs == null || !isFinite(Number(entry.liveFetchedAtMs))) return false;
    var ttl = ttlMs == null ? LIVE_CACHE_TTL_MS : ttlMs;
    return (Number(now) - Number(entry.liveFetchedAtMs)) < ttl;
  }

  function shouldFetchPeriod(entry, opts) {
    opts = opts || {};
    var now = opts.now;
    var ttl = opts.ttlMs == null ? LIVE_CACHE_TTL_MS : opts.ttlMs;
    if (opts.force) return { fetch: true, reason: "force" };
    if (!entry || !entry.liveData) return { fetch: true, reason: "missing" };
    if (isLiveCacheFresh(entry, now, ttl)) return { fetch: false, reason: "fresh" };
    if (entry.failed && entry.backoffUntilMs && now < entry.backoffUntilMs) {
      return { fetch: false, reason: "backoff" };
    }
    if (entry.failed) return { fetch: true, reason: "retry" };
    return { fetch: true, reason: "expired" };
  }

  function createLiveBoard(hooks) {
    hooks = hooks || {};
    var ttlMs = hooks.ttlMs == null ? LIVE_CACHE_TTL_MS : hooks.ttlMs;
    var pollIntervalMs = hooks.pollIntervalMs == null ? 10000 : hooks.pollIntervalMs;
    var abortMs = hooks.abortMs == null ? 30000 : hooks.abortMs;
    var snapshots = hooks.snapshots || {};
    var period = hooks.period || "today";
    var visible = hooks.visible !== false;
    var store = {};
    var list = PERIODS.slice();
    list.forEach(function (p) { store[p] = emptyPeriodEntry(); });
    var timer = 0;
    var listeners = [];
    var fetchLog = [];
    var nowFn = function () { return hooks.now ? hooks.now() : Date.now(); };

    function canFetch() {
      return hooks.canFetch ? !!hooks.canFetch() : true;
    }
    function emit() {
      var v = view();
      listeners.forEach(function (fn) { fn(v); });
    }
    function view() {
      var e = store[period] || emptyPeriodEntry();
      var live = !!e.liveData;
      var data = live ? e.liveData : (snapshots[period] || { users: [], totals: {}, period: period });
      var loading = !!e.inflight;
      var requestFailed = !!(e.failed && !e.inflight);
      var unconfigured = !!(e.failedKind === "unconfigured");
      var connected = live && !requestFailed;
      var lastLiveOkAt = e.lastLiveOkAt || null;
      var kind = resolveStatusKind({
        servedHere: canFetch(),
        data: data,
        failureKind: e.failedKind,
        loading: loading,
        hasLastSuccess: !!lastLiveOkAt,
        connected: connected,
        requestFailed: requestFailed,
        unconfigured: unconfigured
      });
      return {
        period: period,
        data: data,
        live: live,
        fromSnapshot: !live,
        loading: loading,
        connected: connected,
        requestFailed: requestFailed,
        unconfigured: unconfigured,
        lastLiveOkAt: lastLiveOkAt,
        kind: kind,
        users: data.users || [],
        order: sortUsers(data.users, "calls"),
        fresh: isLiveCacheFresh(e, nowFn(), ttlMs),
        fetchLog: fetchLog.slice(),
        inflightPeriods: list.filter(function (p) { return !!(store[p] && store[p].inflight); })
      };
    }
    function clearTimer() {
      if (timer && hooks.clearTimeout) hooks.clearTimeout(timer);
      timer = 0;
    }
    function armPoll() {
      clearTimer();
      if (!visible || !canFetch() || !hooks.setTimeout) return;
      var e = store[period];
      var delay = pollIntervalMs;
      if (e.failed && e.backoffUntilMs) delay = Math.max(0, e.backoffUntilMs - nowFn());
      else if (e.liveFetchedAtMs != null) delay = Math.max(0, ttlMs - (nowFn() - e.liveFetchedAtMs));
      timer = hooks.setTimeout(function () {
        timer = 0;
        requestPeriod(period, { force: false, reason: "poll" });
      }, delay);
    }
    function requestPeriod(p, opts) {
      opts = opts || {};
      if (!canFetch()) return { started: false, reason: "offline" };
      if (list.indexOf(p) < 0) return { started: false, reason: "invalid" };
      var e = store[p];
      if (e.inflight) return { started: false, reason: "inflight", merged: true };
      var decision = shouldFetchPeriod(e, { now: nowFn(), ttlMs: ttlMs, force: !!opts.force });
      if (!decision.fetch) {
        if (p === period) armPoll();
        return { started: false, reason: decision.reason };
      }
      var token = ++e.token;
      var startedAt = nowFn();
      fetchLog.push({ period: p, reason: opts.reason || decision.reason, at: startedAt });
      var abortCtl = null;
      if (typeof AbortController !== "undefined") abortCtl = new AbortController();
      else if (hooks.AbortController) abortCtl = new hooks.AbortController();
      var abortTimer = 0;
      if (abortCtl && hooks.setTimeout) {
        abortTimer = hooks.setTimeout(function () {
          try { abortCtl.abort(); } catch (err) {}
        }, abortMs);
      }
      e.inflight = { token: token, startedAt: startedAt };
      if (p === period) emit();
      var req;
      try {
        req = Promise.resolve(hooks.fetch(p, abortCtl ? abortCtl.signal : undefined));
      } catch (err) {
        req = Promise.reject(err);
      }
      req = req.then(function (payload) {
          if (e.token !== token) return;
          if (!payload || !payload.users) throw new Error("bad payload");
          if (payload.period && payload.period !== p) throw new Error("period mismatch");
          e.liveData = payload;
          e.liveFetchedAtMs = nowFn();
          e.lastLiveOkAt = payload.snapshot_generated_at || payload.fetched_at || payload.to || e.lastLiveOkAt;
          e.failed = false;
          e.failedKind = null;
          e.backoffMs = 10000;
          e.backoffUntilMs = 0;
          e.inflight = null;
          if (abortTimer && hooks.clearTimeout) hooks.clearTimeout(abortTimer);
          emit();
          if (p === period) armPoll();
        })
        .catch(function (err) {
          if (e.token !== token) return;
          e.inflight = null;
          if (abortTimer && hooks.clearTimeout) hooks.clearTimeout(abortTimer);
          e.failed = true;
          e.failedKind = (err && err.usageKind) ? err.usageKind : "fail";
          if (e.failedKind === "snapshot-pending" || e.failedKind === "unconfigured") {
            e.liveData = null;
            e.liveFetchedAtMs = null;
            e.lastLiveOkAt = null;
            e.backoffMs = pollIntervalMs;
          } else {
            e.backoffMs = Math.min((e.backoffMs || 10000) * 2, 60000);
          }
          e.backoffUntilMs = nowFn() + e.backoffMs;
          emit();
          if (p === period) armPoll();
        });
      e.inflight.promise = req;
      return { started: true, reason: opts.reason || decision.reason, promise: req };
    }

    return {
      start: function () {
        emit();
        return requestPeriod(period, { force: true, reason: "init" });
      },
      setPeriod: function (next) {
        if (!next || next === period) return { changed: false };
        period = next;
        emit();
        requestPeriod(period, { force: false, reason: "period-switch" });
        return { changed: true };
      },
      setVisible: function (v) {
        visible = !!v;
        if (!visible) {
          clearTimer();
          return;
        }
        requestPeriod(period, { force: true, reason: "visible" });
      },
      view: view,
      subscribe: function (fn) {
        listeners.push(fn);
        return function () {
          listeners = listeners.filter(function (x) { return x !== fn; });
        };
      },
      requestPeriod: requestPeriod,
      store: store,
      fetchLog: fetchLog,
      shouldFetch: function (p, force) {
        return shouldFetchPeriod(store[p], { now: nowFn(), ttlMs: ttlMs, force: !!force });
      }
    };
  }


  return {
    SHANGHAI_LABEL: SHANGHAI_LABEL,
    PERIODS: PERIODS,
    shanghaiParts: shanghaiParts,
    formatShanghai: formatShanghai,
    formatShanghaiLabel: formatShanghaiLabel,
    formatShanghaiRange: formatShanghaiRange,
    nextPollDelayMs: nextPollDelayMs,
    shouldClearOpenId: shouldClearOpenId,
    formatDurationMs: formatDurationMs,
    periodWindow: periodWindow,
    coverageInfo: coverageInfo,
    coverageNote: coverageNote,
    shouldApplyPayload: shouldApplyPayload,
    parsePeriodParam: parsePeriodParam,
    LIVE_CACHE_TTL_MS: LIVE_CACHE_TTL_MS,
    emptyPeriodEntry: emptyPeriodEntry,
    isLiveCacheFresh: isLiveCacheFresh,
    shouldFetchPeriod: shouldFetchPeriod,
    createLiveBoard: createLiveBoard,
    bucketSumCalls: bucketSumCalls,
    shortCutoff: shortCutoff,
    shortPeriodRange: shortPeriodRange,
    shortStatusLine: shortStatusLine,
    shortCoverageLine: shortCoverageLine,
    statusKindLabel: statusKindLabel,
    classifyUsageHttp: classifyUsageHttp,
    resolveStatusKind: resolveStatusKind,
    statusSlots: statusSlots,
    helpSlots: helpSlots,
    bucketNumeric: bucketNumeric,
    bucketDisplay: bucketDisplay,
    metricUnit: metricUnit,
    formatMetricText: formatMetricText,
    formatAxisTick: formatAxisTick,
    axisTicks: axisTicks,
    detailTitle: detailTitle,
    detailBuckets: detailBuckets,
    MOTION_MS: MOTION_MS,
    easeApple: easeApple,
    lerp: lerp,
    numericEqual: numericEqual,
    canTweenNumeric: canTweenNumeric,
    planTween: planTween,
    tweenFrame: tweenFrame,
    createMotionRuntime: createMotionRuntime,
    reconcileIds: reconcileIds,
    formatInt: formatInt,
    formatPoints: formatPoints,
    formatTokens: formatTokens,
    metricValue: metricValue,
    displayValue: displayValue,
    formatMetricNumber: formatMetricNumber,
    canonicalDisplay: canonicalDisplay,
    sortUsers: sortUsers,
    niceMax: niceMax,
    barPct: barPct,
    setPanelHidden: setPanelHidden,
    isPanelHidden: isPanelHidden,
    sectionVisibleForDetail: sectionVisibleForDetail,
    syncOrderedElements: syncOrderedElements,
    syncBucketRowElements: syncBucketRowElements
  };
});
