const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

let resources;
const context = vm.createContext({URL, consoleRegister: value => { resources = value; }});
vm.runInContext(fs.readFileSync("quick_start_panel.js", "utf8"), context);
assert.deepEqual(Object.keys(resources).sort(), ["en", "ru", "zh-CN", "zh-TW"]);
for (const locale of Object.keys(resources)) {
  assert.deepEqual(Object.keys(resources[locale]), Object.keys(resources.en));
  assert.ok(Object.values(resources[locale]).every(value => value.trim()));
}

const {quickStartBase: base, quickStartRequest: request, quickStartExample: example,
  quickStartClientConfig: client} = context;
assert.equal(base("HTTPS://example.test/team/v1///"), "https://example.test/team/v1");
assert.equal(base("https://example.test/team/"), "https://example.test/team/v1");
assert.equal(base("http://[::1]:8317/"), "http://[::1]:8317/v1");
for (const input of ["", "/team/v1", "//example.test", "https:example.test", "https:///example.test",
  "ftp://example.test", "https://user:secret@example.test", "https://@example.test", "https://example.test?",
  "https://example.test#fragment", "https://example.test/\nfile", "https://example.test\\bad", "https://example.test/v1/models",
  "https://example.test/v1/chat/completions/", "https://example.test/v1/responses", "https://example.test/management.html"]) {
  assert.equal(base(input), null, input);
}
const blank = request("deepseek", "https://example.test", "  ", false);
assert.equal(blank.error, "requiredModel");
assert.equal(blank.endpoint, "https://example.test/v1/chat/completions");
assert.equal(example("curl", blank), "");
assert.equal(client(blank, "deepseek"), "");
assert.equal(request("deepseek", "https://example.test", "model\nx", false).error, "invalidModel");

const origin = process.argv[2];
const specialModel = "模型-😀-'\"; $(printf changed) \\ %!<>`";
const fixtureDefinitions = [
  ["chat", "glm-coding-plan", "/chat/中文 '[1-9]", false],
  ["chat-stream", "deepseek", "/chat-stream/", true],
  ["responses", "codex", "/responses/v1/", false],
  ["http-error", "glm-coding-plan", "/http-error", false],
  ["redirect", "glm-coding-plan", "/redirect", false],
];
const fixtures = fixtureDefinitions.map(([name, provider, prefix, stream]) => {
  const spec = request(provider, origin + prefix, specialModel, stream);
  assert.equal(spec.model, specialModel);
  assert.ok(!spec.error);
  assert.match(spec.endpoint, /\/v1\/(?:chat\/completions|responses)$/);
  if (provider === "codex") {
    assert.equal(spec.body.store, false);
    assert.equal(spec.body.stream, true);
    assert.equal(spec.body.input[0].content[0].text, "Hello");
    assert.equal(client(spec, provider), "");
  } else {
    assert.equal(spec.body.messages[0].role, "user");
    assert.equal(spec.body.stream, stream);
    const config = JSON.parse(client(spec, provider));
    assert.equal(config.models[0].url, spec.endpoint);
    assert.equal(config.models[0].apiKey, "${CLIPROXY_API_KEY}");
  }
  const examples = Object.fromEntries(["curl", "python", "typescript", "go"].map(lang => [lang, example(lang, spec)]));
  return {name, spec, examples};
});
process.stdout.write(JSON.stringify(fixtures));
