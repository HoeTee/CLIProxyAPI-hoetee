#!/usr/bin/env node
"use strict";
var assert = require("assert");
var fs = require("fs");
var path = require("path");
var vm = require("vm");
var L = require("./client-logic.js");

var passed = 0;
function check(name, fn) {
  fn();
  passed += 1;
  console.log("ok  " + name);
}

function createEl(tag) {
  var attrs = {};
  var kids = [];
  var el = {
    tagName: String(tag).toUpperCase(),
    children: kids,
    parentNode: null,
    className: "",
    textContent: "",
    style: {},
    _hiddenFlag: false,
    classList: {
      toggle: function (name, on) {
        var parts = el.className ? el.className.split(/\s+/) : [];
        var has = parts.indexOf(name) >= 0;
        if (on === false || (on == null && has)) {
          el.className = parts.filter(function (p) { return p !== name; }).join(" ");
        } else if (!has && on !== false) {
          parts.push(name);
          el.className = parts.join(" ").trim();
        }
      }
    },
    setAttribute: function (k, v) {
      attrs[k] = v == null ? "" : String(v);
      if (k === "hidden") el._hiddenFlag = true;
    },
    getAttribute: function (k) {
      return Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null;
    },
    hasAttribute: function (k) {
      return Object.prototype.hasOwnProperty.call(attrs, k);
    },
    removeAttribute: function (k) {
      delete attrs[k];
      if (k === "hidden") el._hiddenFlag = false;
    },
    appendChild: function (child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = el;
      kids.push(child);
      return child;
    },
    removeChild: function (child) {
      var i = kids.indexOf(child);
      if (i < 0) throw new Error("NotFoundError");
      kids.splice(i, 1);
      child.parentNode = null;
      return child;
    },
    insertBefore: function (child, ref) {
      if (ref == null) return el.appendChild(child);
      if (ref.parentNode !== el) {
        var err = new Error("Failed to execute 'insertBefore': The node before which the new node is to be inserted is not a child of this node.");
        err.name = "NotFoundError";
        throw err;
      }
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = el;
      kids.splice(kids.indexOf(ref), 0, child);
      return child;
    },
    querySelector: function (sel) {
      var all = el.querySelectorAll(sel);
      return all[0] || null;
    },
    querySelectorAll: function (sel) {
      var out = [];
      function walk(node) {
        node.children.forEach(function (c) {
          if (match(c, sel)) out.push(c);
          walk(c);
        });
      }
      walk(el);
      return out;
    }
  };
  Object.defineProperty(el, "hidden", {
    get: function () { return el._hiddenFlag; },
    set: function (v) {
      if (v) el.setAttribute("hidden", "");
      else el.removeAttribute("hidden");
    }
  });
  Object.defineProperty(el, "firstChild", {
    get: function () { return kids[0] || null; }
  });
  return el;
}

function match(el, sel) {
  if (sel.charAt(0) === ".") return (" " + el.className + " ").indexOf(" " + sel.slice(1) + " ") >= 0;
  if (sel.charAt(0) === "#") return el.getAttribute("id") === sel.slice(1);
  return el.tagName === sel.toUpperCase();
}

function computedDisplay(person, detail) {
  // Exact page rule: .person:has(#detail[hidden]) { display: none; }
  if (detail.hasAttribute("hidden") || detail.hidden) return "none";
  return "block";
}

function buildSkeleton(detail) {
  while (detail.children.length) detail.removeChild(detail.firstChild);
  var h2 = createEl("h2");
  var hours = createEl("div");
  hours.className = "hours";
  var h3 = createEl("h3");
  hours.appendChild(h3);
  var note = createEl("p");
  note.className = "note";
  note.textContent = "footnote";
  detail.appendChild(h2);
  detail.appendChild(hours);
  detail.appendChild(note);
  return { h2: h2, hours: hours, h3: h3, note: note };
}

check("the regression: inserting a bucket against a sibling note throws and would leave the section hidden", function () {
  var person = createEl("section");
  person.className = "person";
  var detail = createEl("div");
  detail.setAttribute("id", "detail");
  detail.hidden = true;
  person.appendChild(detail);
  var sk = buildSkeleton(detail);
  var hour = createEl("div");
  hour.className = "hour";
  var threw = false;
  try {
    sk.hours.insertBefore(hour, sk.note);
  } catch (err) {
    threw = true;
    assert.strictEqual(err.name, "NotFoundError");
  }
  assert.strictEqual(threw, true);
  // This is what the browser QA saw: row can be selected, but :has([hidden]) keeps the ancestor gone.
  assert.strictEqual(computedDisplay(person, detail), "none");
  assert.strictEqual(L.sectionVisibleForDetail(person, detail), false);
});

check("after a successful open, detail and its person ancestor are displayed with content", function () {
  var person = createEl("section");
  person.className = "person";
  var detail = createEl("div");
  detail.setAttribute("id", "detail");
  detail.hidden = true;
  person.appendChild(detail);
  assert.strictEqual(computedDisplay(person, detail), "none");

  var user = {
    id: "heyuling",
    name: "何雨玲",
    calls: 4,
    hours: [
      { hour: "10:00", calls: 4, charged_points: "12.5", total_tokens: 2000, tokens_recorded: true, points_recorded: true, status: "complete" }
    ]
  };
  var sk = buildSkeleton(detail);
  sk.h2.textContent = user.name;
  var model = L.detailBuckets(user, "today", "calls");
  var created = {};
  L.syncBucketRowElements(sk.hours, model.rows, created, function (row) {
    var el = createEl("div");
    el.className = "hour";
    el.setAttribute("data-key", row.key);
    el.textContent = row.label + " " + row.display;
    created[row.key] = el;
    return el;
  });
  L.setPanelHidden(detail, false);

  assert.strictEqual(detail.hidden, false);
  assert.strictEqual(detail.hasAttribute("hidden"), false);
  assert.strictEqual(computedDisplay(person, detail), "block");
  assert.strictEqual(L.sectionVisibleForDetail(person, detail), true);
  assert.strictEqual(L.isPanelHidden(detail), false);
  assert.strictEqual(sk.h2.textContent, "何雨玲");
  assert.ok(sk.hours.children.length >= 2); // h3 + at least one hour
  var hour = sk.hours.querySelector(".hour");
  assert.ok(hour, "hour row should exist");
  assert.ok(hour.textContent.indexOf("10:00") !== -1);
  assert.ok(hour.textContent.indexOf("4") !== -1);
  // note remains a sibling of hours, not a child
  assert.strictEqual(sk.note.parentNode, detail);
  assert.ok(sk.hours.children.indexOf(sk.note) === -1);
  assert.strictEqual(sk.hours.children[0], sk.h3);
});

check("closing hides the panel again and the :has ancestor rule would collapse the section", function () {
  var person = createEl("section");
  var detail = createEl("div");
  person.appendChild(detail);
  L.setPanelHidden(detail, false);
  assert.strictEqual(L.sectionVisibleForDetail(person, detail), true);
  L.setPanelHidden(detail, true);
  assert.strictEqual(detail.hidden, true);
  assert.strictEqual(detail.hasAttribute("hidden"), true);
  assert.strictEqual(computedDisplay(person, detail), "none");
  assert.strictEqual(L.sectionVisibleForDetail(person, detail), false);
});

check("reusing the same detail DOM to open another user keeps the ancestor visible", function () {
  var person = createEl("section");
  var detail = createEl("div");
  person.appendChild(detail);
  L.setPanelHidden(detail, true);
  var sk = buildSkeleton(detail);
  function open(user) {
    sk.h2.textContent = user.name;
    var model = L.detailBuckets(user, "today", "calls");
    var existing = {};
    sk.hours.querySelectorAll(".hour").forEach(function (el) {
      existing[el.getAttribute("data-key")] = el;
    });
    L.syncBucketRowElements(sk.hours, model.rows, existing, function (row) {
      var el = createEl("div");
      el.className = "hour";
      el.setAttribute("data-key", row.key);
      el.textContent = row.display;
      return el;
    });
    L.setPanelHidden(detail, false);
  }
  open({ id: "heyuling", name: "何雨玲", calls: 4, hours: [{ hour: "10:00", calls: 4, status: "complete" }] });
  open({ id: "panjiawan", name: "潘佳莞", calls: 6, hours: [{ hour: "11:00", calls: 6, status: "in_progress", in_progress: true }] });
  assert.strictEqual(sk.h2.textContent, "潘佳莞");
  assert.strictEqual(computedDisplay(person, detail), "block");
  assert.strictEqual(L.sectionVisibleForDetail(person, detail), true);
  var keys = sk.hours.querySelectorAll(".hour").map(function (el) { return el.getAttribute("data-key"); });
  assert.deepStrictEqual(keys, ["11:00"]);
});

check("official page no longer inserts hour rows before a sibling note, and still uses :has + hidden", function () {
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  assert.ok(html.indexOf(".person:has(#detail[hidden])") !== -1);
  assert.ok(html.indexOf("id=\"detail\"") !== -1);
  assert.ok(html.indexOf("host.insertBefore(el, note)") === -1);
  assert.ok(html.indexOf("syncBucketRowElements") !== -1);
  assert.ok(html.indexOf("syncOrderedElements") !== -1);
  assert.ok(html.indexOf("rowsEl.appendChild(rowMap[id].el)") === -1);
  assert.ok(html.indexOf("setPanelHidden") !== -1);
  assert.ok(html.indexOf("createMotionRuntime") !== -1);
});

check("only opening the row reveals its inline detail, and closing restores the trigger", function () {
  var html = fs.readFileSync(path.join(__dirname, "..", "app", "static", "index.html"), "utf8");
  var rows = createEl("div"), trigger = createEl("button"), next = createEl("button");
  var panel = createEl("section"), detail = createEl("div");
  panel.appendChild(detail);
  rows.appendChild(trigger);
  rows.appendChild(next);
  trigger.setAttribute("data-id", "sample");
  trigger.after = function (el) { rows.insertBefore(el, next); };
  rows.after = function (el) { rows.removeChild(el); };
  Object.defineProperty(trigger, "nextElementSibling", {get: function () { return rows.children[1]; }});
  detail.replaceChildren = function () { while (detail.firstChild) detail.removeChild(detail.firstChild); };
  var top = 690, interactions = [], close;
  trigger.getBoundingClientRect = function () { return { top: top }; };
  trigger.scrollIntoView = function () { top = 12; interactions.push("reveal"); };
  trigger.focus = function (opts) { assert.strictEqual(opts.preventScroll, true); interactions.push("focus"); };
  trigger.closest = function () { return trigger; };
  rows.addEventListener = function (_, listener) { rows.click = listener; };
  var ui = vm.createContext({
    L: L, rowsEl: rows, detailEl: detail, personEl: panel,
    rowMap: {sample: {el: trigger}}, openId: null, detailUserId: null, openerTop: 0,
    data: {users: [{id: "sample"}]},
    buildDetail: function (user) {
      ui.detailUserId = user.id;
      var sk = buildSkeleton(detail);
      sk.hours.getBoundingClientRect = function () { return {bottom: top + 250}; };
    },
    patchDetail: function () {},
    document: {getElementById: function () {
      return {addEventListener: function (_, handler) { close = handler; }};
    }},
    window: {innerHeight: 844, scrollBy: function (opts) { interactions.push(opts.top); }},
  });
  function runSection(begin, end) {
    var start = html.indexOf(begin);
    vm.runInContext(html.slice(start, html.indexOf(end, start)), ui);
  }
  runSection("  function setExpanded(", "  function renderAxis(");
  runSection("  function renderDetail()", "  function updateMetricUnit()");
  runSection("  function closeDetail()", '  document.addEventListener("visibilitychange"');
  rows.click({target: trigger});
  assert.strictEqual(trigger.nextElementSibling, panel);
  assert.strictEqual(trigger.getAttribute("aria-expanded"), "true");
  ui.renderDetail();
  assert.deepStrictEqual(interactions, ["reveal"]);
  close();
  assert.deepStrictEqual(interactions, ["reveal", "focus", -678]);
  assert.strictEqual(trigger.getAttribute("aria-expanded"), "false");
  assert.strictEqual(trigger.nextElementSibling, next);
  assert.strictEqual(detail.hidden, true);
  assert.strictEqual(detail.firstChild, null);
});

check("prototype-named users render, expand, reorder and return across period changes", function () {
  const html = fs.readFileSync(path.join(__dirname, "../app/static/index.html"), "utf8");
  const ids = ["constructor", "toString", "__proto__", "valueOf", "hasOwnProperty"];
  function user(id, calls) {
    return {id, name: "User " + id, calls, hours: [{hour: "10:00", calls}], days: [{date: "2026-12-01", label: "12/01", calls}]};
  }
  const snapshots = {
    today: {period: "today", users: ids.map((id, i) => user(id, ids.length - i))},
    week: {period: "week", users: [user("constructor", 8), user("toString", 9)]}
  };
  function element(tag) {
    const el = createEl(tag);
    el.addEventListener = (type, fn) => { el[type] = fn; };
    el.contains = node => el.children.includes(node);
    el.closest = () => el;
    el.getBoundingClientRect = () => ({top: 0, bottom: 50});
    el.toggleAttribute = (key, on) => on ? el.setAttribute(key, "") : el.removeAttribute(key);
    el.replaceChildren = () => { while (el.firstChild) el.removeChild(el.firstChild); };
    el.append = el.appendChild;
    Object.defineProperty(el, "nextElementSibling", {get: () => el.parentNode.children[el.parentNode.children.indexOf(el) + 1]});
    el.after = node => el.parentNode.insertBefore(node, el.nextElementSibling);
    return el;
  }
  const elements = new Map();
  function getElementById(id) {
    if (!elements.has(id)) elements.set(id, element("div"));
    return elements.get(id);
  }
  const rows = getElementById("rows"), detail = getElementById("detail"), person = getElementById("person");
  const root = element("main");
  root.append(rows);
  root.append(person);
  person.append(detail);
  Object.defineProperty(detail, "innerHTML", {set: () => buildSkeleton(detail)});
  getElementById("snapshot").textContent = JSON.stringify(snapshots);
  getElementById("language-toggle").querySelector = () => element("span");
  const buttons = Object.keys(snapshots).map(period => {
    const button = element("button");
    button.setAttribute("data-period", period);
    return button;
  });
  const ui = vm.createContext({
    location: {protocol: "file:"}, window: {innerHeight: 800, matchMedia: () => ({matches: true})},
    document: {documentElement: {}, getElementById, createElement: element, addEventListener() {},
      querySelectorAll: selector => selector === "[data-period]" ? buttons : []}
  });
  for (const script of html.matchAll(/<script>([\s\S]*?)<\/script>/g)) vm.runInContext(script[1], ui);
  const order = () => rows.querySelectorAll(".row").map(el => el.getAttribute("data-id"));
  function expand(button, id, calls, key) {
    assert.strictEqual(button.querySelector(".name").textContent, "User " + id);
    assert.strictEqual(button.querySelector(".value").textContent, String(calls));
    rows.click({target: button});
    assert.strictEqual(button.nextElementSibling, person);
    assert.strictEqual(button.getAttribute("aria-expanded"), "true");
    assert.strictEqual(detail.hidden, false);
    assert.strictEqual(detail.querySelector("h2").textContent, "User " + id);
    assert.strictEqual(detail.querySelector(".hours").children[1].getAttribute("data-key"), key);
  }
  assert.deepStrictEqual(order(), ids);
  const [first, second] = rows.children;
  expand(first, "constructor", 5, "10:00");
  expand(second, "toString", 4, "10:00");
  buttons[1].click();
  assert.strictEqual(detail.hidden, true);
  assert.deepStrictEqual(order(), ["toString", "constructor"]);
  assert.strictEqual(rows.firstChild, second);
  expand(second, "toString", 9, "2026-12-01");
  expand(first, "constructor", 8, "2026-12-01");
  buttons[0].click();
  assert.deepStrictEqual(order(), ids);
  assert.strictEqual(detail.hidden, true);

  for (const logic of [L, ui.UsageLiveLogic]) {
    const rec = logic.reconcileIds(["constructor", "__proto__", "valueOf"], ["toString", "constructor", "hasOwnProperty"]);
    assert.deepStrictEqual(Array.from(rec.kept), ["constructor"]);
    assert.deepStrictEqual(Array.from(rec.inserted), ["toString", "hasOwnProperty"]);
    assert.deepStrictEqual(Array.from(rec.removed), ["__proto__", "valueOf"]);
    assert.strictEqual(rec.sameOrder, false);
  }
});

check("prototype-named bucket keys are reused and removed independently", function () {
  const host = createEl("div");
  const rows = ["constructor", "__proto__", "toString"].map(key => ({key}));
  const created = L.syncBucketRowElements(host, rows, {}, row => {
    const el = createEl("div");
    el.className = "hour";
    el.setAttribute("data-key", row.key);
    return el;
  });
  L.syncBucketRowElements(host, [rows[2], rows[1]], null, () => assert.fail("recreated an existing bucket"));
  assert.deepStrictEqual(host.children, [created[2], created[1]]);
  assert.strictEqual(created[0].parentNode, null);
});

check("repeated 10s poll with unchanged detail rows performs zero DOM moves (preserves scroll anchor)", function () {
  var detail = createEl("div");
  var sk = buildSkeleton(detail);
  var user = {
    id: "alice",
    name: "Alice",
    calls: 6,
    hours: [
      { hour: "08:00", calls: 2, status: "complete" },
      { hour: "09:00", calls: 4, status: "in_progress", in_progress: true }
    ]
  };
  var model = L.detailBuckets(user, "today", "calls");
  var existing = {};
  L.syncBucketRowElements(sk.hours, model.rows, existing, function (row) {
    var el = createEl("div");
    el.className = "hour";
    el.setAttribute("data-key", row.key);
    existing[row.key] = el;
    return el;
  });

  var mutations = 0;
  var origAppend = sk.hours.appendChild;
  var origInsert = sk.hours.insertBefore;
  var origRemove = sk.hours.removeChild;
  sk.hours.appendChild = function (c) { mutations += 1; return origAppend(c); };
  sk.hours.insertBefore = function (c, ref) { mutations += 1; return origInsert(c, ref); };
  sk.hours.removeChild = function (c) { mutations += 1; return origRemove(c); };

  // Re-sync identical rows as happens twice per 10s poll.
  L.syncBucketRowElements(sk.hours, model.rows, existing, function () {
    throw new Error("should not recreate existing row");
  });
  assert.strictEqual(mutations, 0);
  assert.strictEqual(sk.hours.children[0], sk.h3);

  // Appending one new hour touches only the newly added node (1 mutation, not N+1).
  var nextUser = {
    id: "alice",
    name: "Alice",
    calls: 7,
    hours: user.hours.concat([{ hour: "10:00", calls: 1, status: "in_progress", in_progress: true }])
  };
  var nextModel = L.detailBuckets(nextUser, "today", "calls");
  L.syncBucketRowElements(sk.hours, nextModel.rows, existing, function (row) {
    var el = createEl("div");
    el.className = "hour";
    el.setAttribute("data-key", row.key);
    existing[row.key] = el;
    return el;
  });
  assert.strictEqual(mutations, 1);
  assert.strictEqual(sk.hours.children[0], sk.h3);
  assert.strictEqual(sk.hours.children.length, 4);
});

check("syncOrderedElements leaves unchanged row order untouched and uses minimal moves on reorder", function () {
  var rowsEl = createEl("div");
  var a = createEl("button");
  var b = createEl("button");
  var c = createEl("button");
  rowsEl.appendChild(a);
  rowsEl.appendChild(b);
  rowsEl.appendChild(c);

  var mutations = 0;
  var origInsert = rowsEl.insertBefore;
  var origAppend = rowsEl.appendChild;
  rowsEl.insertBefore = function (node, ref) { mutations += 1; return origInsert(node, ref); };
  rowsEl.appendChild = function (node) { mutations += 1; return origAppend(node); };

  assert.strictEqual(L.syncOrderedElements(rowsEl, [a, b, c], 0), 0);
  assert.strictEqual(mutations, 0);

  // Swap b and c -> only 1 DOM move instead of re-appending all 3 rows.
  assert.strictEqual(L.syncOrderedElements(rowsEl, [a, c, b], 0), 1);
  assert.strictEqual(mutations, 1);
  assert.deepStrictEqual(rowsEl.children, [a, c, b]);
});

check("setPanelHidden skips redundant attribute writes when visibility is unchanged", function () {
  var detail = createEl("div");
  L.setPanelHidden(detail, false);
  var writes = 0;
  var origSet = detail.setAttribute;
  var origRemove = detail.removeAttribute;
  detail.setAttribute = function (k, v) { writes += 1; return origSet(k, v); };
  detail.removeAttribute = function (k) { writes += 1; return origRemove(k); };

  L.setPanelHidden(detail, false);
  assert.strictEqual(writes, 0);
  L.setPanelHidden(detail, true);
  assert.strictEqual(writes, 1);
  L.setPanelHidden(detail, true);
  assert.strictEqual(writes, 1);
});

console.log("passed " + passed + " checks");
