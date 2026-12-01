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
    id: "example_4",
    name: "示例用户 4",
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
  assert.strictEqual(sk.h2.textContent, "示例用户 4");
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
  open({ id: "example_4", name: "示例用户 4", calls: 4, hours: [{ hour: "10:00", calls: 4, status: "complete" }] });
  open({ id: "example_5", name: "示例用户 5", calls: 6, hours: [{ hour: "11:00", calls: 6, status: "in_progress", in_progress: true }] });
  assert.strictEqual(sk.h2.textContent, "示例用户 5");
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
  assert.ok(html.indexOf("setPanelHidden") !== -1);
  assert.ok(html.indexOf("createMotionRuntime") !== -1);
});

console.log("passed " + passed + " checks");
