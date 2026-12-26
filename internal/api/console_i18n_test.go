package api

import (
	"os/exec"
	"testing"
)

func TestConsoleLocalizationAndFeedback(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable for console localization checks")
	}
	const script = `
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const resources = {};
const locales = ['en', 'zh-CN', 'zh-TW', 'ru'];
let selected = 'zh-CN';
let notificationID = 0;
let notificationState = {notifications: [{id: 'host', message: 'original', type: 'info'}]};
const fl = {
  get resolvedLanguage() { return selected; },
  addResourceBundle(locale, namespace, pack) {
    assert.equal(namespace, 'console');
    assert.ok(locales.includes(locale));
    const existing = resources[locale] ??= {};
    for (const [key, value] of Object.entries(pack)) {
      assert.ok(!Object.hasOwn(existing, key), 'duplicate locale key ' + key);
      assert.equal(typeof value, 'string', locale + ' ' + key);
      assert.ok(value.length > 0, locale + ' ' + key);
      existing[key] = value;
    }
  },
  t(key, options) {
    assert.equal(options.ns, 'console');
    assert.equal(options.keySeparator, false);
    return resources[selected][key]?.replace(/{{(\w+)}}/g, (_, name) => options.replace[name]) ?? key;
  }
};
const context = vm.createContext({
  fl, pl: read => read({language: selected}), wc: () => 'console-' + ++notificationID,
  Kc: {setState: update => {notificationState = {...notificationState, ...update(notificationState)};}}
});
for (const file of ['console_i18n.js', 'console_feedback.js', 'quota_locale.js', 'quick_start_panel.js', 'client_import_panel.js']) {
  vm.runInContext(fs.readFileSync(file, 'utf8'), context);
}
assert.deepEqual(locales.map(locale=>resources[locale]['selection.selectAll']),['Select all','选择全部','選擇全部','Выбрать все']);
assert.deepEqual(locales.map(locale=>resources[locale]['selection.deselectAll']),['Deselect all','取消全选','取消全選','Снять выбор']);
assert.deepEqual(['allPermissions','unrestricted','disabledProvider','singleCreate','import','manageExisting'].map(key=>resources['zh-CN']['users.'+key]),
  ['全部权限','未限制','{{provider}}（已停用）','单个新增','Excel 批量导入','管理现有用户']);
for (const locale of locales) {
  for (const key of ["oauth.editPlanSettings","oauth.cancelled","oauth.cancelFailed"]) {
    assert.ok(resources[locale][key]?.trim(), locale + " " + key);
    if (locale !== "en") assert.notEqual(resources[locale][key], resources.en[key]);
  }
  for (const key of ["oauth.aliasLabel","oauth.aliasHint","oauth.aliasPlaceholder","oauth.aliasInvalid","oauth.aliasDuplicate","providers.finalModelID","providers.upstreamModelID"]) {
    assert.ok(resources[locale][key]?.trim(), locale + " " + key);
  }
  for (const key of ['editConflict','latestUnavailable','reloadUser','keepDraft','discardImportKeys','importControl',
      'bulkChoicesRemoved','bulkReplaceWarning','bulkAdded','bulkRevoked']) {
    const message = resources[locale]['users.'+key];
    assert.ok(message?.trim(), locale+' '+key);
    if (locale !== 'en') assert.notEqual(message,resources.en['users.'+key],locale+' '+key);
  }
  assert.match(resources[locale]['users.importControl'], /{{field}}/);
  assert.match(resources[locale]['users.discardImportKeys'], /API/);
  assert.deepEqual(Object.keys(resources[locale]).sort(), Object.keys(resources.en).sort());
  for (const [key, text] of Object.entries(resources[locale])) {
    const placeholders = str => Array.from(str.matchAll(/{{(\w+)}}/g), match => match[1]).sort();
    assert.deepEqual(placeholders(text), placeholders(resources.en[key]), locale + ' ' + key);
  }
}
const execute = expression => vm.runInContext(expression, context);
execute('consoleNotify("users.rotateConfirm", {user: "Alice & Bob"}, "warning")');
execute('consoleNotify("users.rotateConfirm", {user: "Alice & Bob"}, "warning")');
assert.equal(notificationState.notifications.length, 2);
assert.equal(notificationState.notifications[0].message, 'original');
const warning = notificationState.notifications[1];
assert.equal(warning.type, 'warning');
assert.ok(warning.duration > 3500);
context.warning = warning;
const rendered = new Set();
for (const locale of locales) {
  selected = locale;
  assert.equal(execute('useConsoleLocale()'), locale);
  const message = execute('consoleText(warning.consoleMessage.key, warning.consoleMessage.params)');
  assert.match(message, /Alice & Bob/);
  rendered.add(message);
}
assert.equal(rendered.size, 4);
assert.equal(notificationState.notifications[1], warning);
assert.match(execute('consoleNumber(1234.5)'), /1\s234,5/);
assert.match(execute('consoleDate(new Date("2026-11-18T16:30:00Z"), {timeZone:"Asia/Shanghai", hour:"2-digit", minute:"2-digit",hourCycle:"h23"})'), /00:30/);
`
	if output, errRun := exec.Command(node, "-e", script).CombinedOutput(); errRun != nil {
		t.Fatalf("console localization checks: %v\n%s", errRun, output)
	}
}
