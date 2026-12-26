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

const {
  quickStartBase: base,
  quickStartRequest: request,
  quickStartExample: example,
  quickStartClientConfig: client,
  quickStartModelOperations: modelOperations,
  quickStartDefaultModel: defaultModel,
  quickStartGroupModels: groupModels,
  quickStartFormatUnavailablePreview: formatUnavailablePreview,
} = context;

assert.equal(base("HTTPS://example.test/team/v1///"), "https://example.test/team/v1");
assert.equal(base("https://example.test/team/"), "https://example.test/team/v1");
assert.equal(base("http://[::1]:8317/"), "http://[::1]:8317/v1");
for (const input of [
  "", "/team/v1", "//example.test", "https:example.test", "https:///example.test",
  "ftp://example.test", "https://user:secret@example.test", "https://@example.test", "https://example.test?",
  "https://example.test#fragment", "https://example.test/\nfile", "https://example.test\\bad",
  "https://example.test/v1/models", "https://example.test/v1/chat/completions/", "https://example.test/v1/responses",
  "https://example.test/v1/embeddings", "https://example.test/v1/embeddings/multimodal",
  "https://example.test/v1/images/generations", "https://example.test/v1/images/edits",
  "https://example.test/v1/video/tasks", "https://example.test/v1/audio/speech",
  "https://example.test/v1/audio/transcriptions", "https://example.test/v1/audio/realtime",
  "https://example.test/management.html", "https://example.test/v0/management",
]) {
  assert.equal(base(input), null, input);
}

const blank = request("deepseek", "https://example.test", "  ", false);
assert.equal(blank.error, "requiredModel");
assert.equal(blank.endpoint, "https://example.test/v1/chat/completions");
assert.equal(example("curl", blank), "");
assert.equal(client(blank, "deepseek"), "");
assert.equal(request("deepseek", "https://example.test", "model\nx", false).error, "invalidModel");

// Verify model operation resolution from provider overview routes and fallback heuristics.
const sampleProvider = {
  id: "ark",
  credentials: [
    {
      disabled: false,
      model_routes: [
        {public: "ark/doubao-embedding-vision", upstream: "doubao-embedding-vision", operations: ["embeddings", "multimodal-embeddings"]},
        {public: "text-embed-only", upstream: "text-embedding-3-small", operations: ["embeddings"]},
        {public: "ark-asr", upstream: "doubao-seed-asr-2.0", operations: ["transcription", "realtime-audio"]},
        {public: "ark-tts", upstream: "doubao-seed-tts-2.0", operations: ["speech"]},
        {public: "ark-video", upstream: "doubao-seedance-2.0", operations: ["video-generation"]},
        {public: "ark-image", upstream: "doubao-seedream-4-5", operations: ["image-generation"]},
      ],
    },
  ],
};
const ops = (provider, model) => Array.from(modelOperations(provider, model));
assert.deepEqual(ops(sampleProvider, "ark/doubao-embedding-vision"), ["embeddings", "multimodal-embeddings"]);
assert.deepEqual(ops(sampleProvider, "text-embed-only"), ["embeddings"]);
assert.deepEqual(ops(sampleProvider, "ark-asr"), ["transcriptions", "realtime"]);
assert.deepEqual(ops(sampleProvider, "ark-tts"), ["speech"]);
assert.deepEqual(ops(sampleProvider, "ark-video"), ["video-generation"]);
assert.deepEqual(ops(sampleProvider, "ark-image"), ["image-generation"]);
assert.deepEqual(ops(null, "doubao-embedding-vision"), ["embeddings", "multimodal-embeddings"]);
assert.deepEqual(ops(null, "text-embedding-3-large"), ["embeddings"]);
assert.deepEqual(ops(null, "doubao-seedream-4-5"), ["image-generation"]);
assert.deepEqual(ops(null, "doubao-seedance-2.0"), ["video-generation"]);
assert.deepEqual(ops(null, "doubao-seed-tts-2.0"), ["speech"]);
assert.deepEqual(ops(null, "doubao-seed-asr-2.0"), ["transcriptions"]);
assert.deepEqual(ops(null, "gpt-realtime"), ["realtime"]);
assert.deepEqual(ops(null, "gpt-5.4"), ["chat"]);

// Verify smart default model selection prefers Chat across mixed Ark modalities and keeps backward compatibility.
const arkMixedProvider = {
  id: "ark-agent-plan",
  credentials: [
    {
      disabled: false,
      models: [
        "ark-doubao-embedding-vision",
        "ark-doubao-seed-2.1-pro",
        "ark-doubao-seed-tts-2.0",
        "ark-doubao-seedance-2.0",
        "ark-doubao-seedream-5.0-flash",
      ],
      model_routes: [
        {public: "ark-doubao-embedding-vision", upstream: "doubao-embedding-vision", operations: ["embeddings"]},
        {public: "ark-doubao-seed-2.1-pro", upstream: "doubao-seed-2.1-pro", operations: ["chat"]},
        {public: "ark-doubao-seed-tts-2.0", upstream: "doubao-seed-tts-2.0", operations: ["speech"]},
        {public: "ark-doubao-seedance-2.0", upstream: "doubao-seedance-2.0", operations: ["video-generation"]},
        {public: "ark-doubao-seedream-5.0-flash", upstream: "doubao-seedream-5.0-flash", operations: ["image-generation"]},
      ],
    },
  ],
};
const sortedArkModels = [...arkMixedProvider.credentials[0].models].sort();
assert.equal(defaultModel("ark-agent-plan", sortedArkModels, arkMixedProvider), "ark-doubao-seed-2.1-pro");
assert.equal(defaultModel("ark-agent-plan", sortedArkModels), "ark-doubao-embedding-vision");
assert.equal(defaultModel("ark-payg", ["ark-doubao-embedding-vision"], {
  id: "ark-payg",
  credentials: [{disabled: false, model_routes: [{public: "ark-doubao-embedding-vision", upstream: "doubao-embedding-vision", operations: ["embeddings"]}]}],
}), "ark-doubao-embedding-vision");
assert.equal(defaultModel("codex-pool-business", ["business-auto-review", "business-gpt-6.2-sol"]), "business-gpt-6.2-sol");

// Verify modality grouping orders mixed models sensibly and stays flat for single-modality providers.
const arkCatalog = groupModels(arkMixedProvider, sortedArkModels);
assert.equal(arkCatalog.grouped, true);
assert.deepEqual(Array.from(arkCatalog.groups, group => group.operation), [
  "chat",
  "image-generation",
  "video-generation",
  "embeddings",
  "speech",
]);
const flatCatalog = groupModels({id: "deepseek", credentials: [{disabled: false, model_routes: []}]}, ["deepseek-chat", "deepseek-reasoner"]);
assert.equal(flatCatalog.grouped, false);
assert.equal(flatCatalog.groups.length, 1);

// Verify unavailable-model preview formatting truncates cleanly after 5 items.
const emptyPreview = formatUnavailablePreview([]);
assert.deepEqual(Array.from(emptyPreview.names), []);
assert.equal(emptyPreview.preview, "");
assert.equal(emptyPreview.overflow, 0);
const smallPreview = formatUnavailablePreview([
  {public: "glm-5.1", upstream: "glm-5.1", reason: "missing_verified_rate"},
  {public: "glm-5.2", upstream: "glm-5.2", reason: "missing_verified_rate"},
]);
assert.deepEqual(Array.from(smallPreview.names), ["glm-5.1", "glm-5.2"]);
assert.equal(smallPreview.preview, "glm-5.1, glm-5.2");
assert.equal(smallPreview.overflow, 0);
const overflowPreview = formatUnavailablePreview([
  {public: "glm-4.5"}, {public: "glm-4.5-air"}, {public: "glm-4.6"},
  {public: "glm-4.7"}, {public: "glm-5"}, {public: "glm-5.1"}, {public: "glm-5.4"},
]);
assert.equal(overflowPreview.overflow, 2);
assert.equal(overflowPreview.preview, "glm-4.5, glm-4.5-air, glm-4.6, glm-4.7, glm-5 +2");

// Verify realtime WebSocket endpoint and examples without requiring a live WS runner.
const realtimeSpec = request("ark", "https://example.test/team", "ark-asr", false, "realtime-audio");
assert.equal(realtimeSpec.method, "GET");
assert.equal(realtimeSpec.operation, "realtime");
assert.match(realtimeSpec.endpoint, /^wss:\/\/example\.test\/team\/v1\/audio\/realtime\?model=ark-asr&max_duration_ms=10000$/);
assert.equal(realtimeSpec.supportsStream, false);
assert.equal(realtimeSpec.supportsClientConfig, false);
assert.equal(client(realtimeSpec, "ark"), "");
for (const lang of ["curl", "python", "typescript", "go"]) {
  const code = example(lang, realtimeSpec);
  assert.ok(code.includes("Authorization"), "realtime " + lang);
  assert.ok(code.includes("wss://example.test/team/v1/audio/realtime?model=ark-asr&max_duration_ms=10000"), "realtime url " + lang);
}

const origin = process.argv[2];
const specialModel = "模型-😀-'\"; $(printf changed) \\ %!<>`";
const fixtureDefinitions = [
  ["chat", "glm-coding-plan", "/chat/中文 '[1-9]", false, "chat", specialModel],
  ["chat-stream", "deepseek", "/chat-stream/", true, "chat", specialModel],
  ["codex-chat", "codex", "/codex/v1/", false, "chat", specialModel],
  ["codex-chat-stream", "codex", "/codex-stream/v1/", true, "chat", specialModel],
  ["http-error", "glm-coding-plan", "/http-error", false, "chat", specialModel],
  ["redirect", "glm-coding-plan", "/redirect", false, "chat", specialModel],
  ["embeddings", "ark-payg", "/embed-gw/", false, "embeddings", "ark/doubao-embedding-vision"],
  ["multimodal-embeddings", "ark-agent-plan", "/mm-embeddings/v1", false, "multimodal-embeddings", "ark/doubao-embedding-vision"],
  ["image-generation", "ark-agent-plan", "/image/", false, "image-generation", "ark-doubao-seedream-4-5"],
  ["video-generation", "ark-agent-plan", "/video/v1/", false, "video-generation", "ark-doubao-seedance-2.0"],
  ["speech", "ark-agent-plan", "/speech/", false, "speech", "ark-doubao-seed-tts-2.0"],
  ["transcriptions", "ark-agent-plan", "/transcriptions/", false, "transcription", "ark-doubao-seed-asr-2.0"],
];

const expectedPaths = {
  "chat": /\/v1\/chat\/completions$/,
  "embeddings": /\/v1\/embeddings$/,
  "multimodal-embeddings": /\/v1\/embeddings\/multimodal$/,
  "image-generation": /\/v1\/images\/generations$/,
  "video-generation": /\/v1\/video\/tasks$/,
  "speech": /\/v1\/audio\/speech$/,
  "transcriptions": /\/v1\/audio\/transcriptions$/,
};

const fixtures = fixtureDefinitions.map(([name, provider, prefix, stream, operation, model]) => {
  const spec = request(provider, origin + prefix, model, stream, operation);
  assert.equal(spec.model, model);
  assert.ok(!spec.error, name);
  assert.match(spec.endpoint, expectedPaths[spec.operation], name);
  if (spec.operation === "chat") {
    assert.equal(spec.body.messages[0].role, "user");
    assert.equal(spec.body.stream, stream);
    assert.equal(spec.body.stream_options?.include_usage, stream ? true : undefined);
    assert.equal(spec.supportsStream, true);
    assert.equal(spec.supportsClientConfig, true);
    const config = JSON.parse(client(spec, provider));
    assert.equal(config.models[0].url, spec.endpoint);
    assert.equal(config.models[0].apiKey, "YOUR_API_KEY");
  } else {
    assert.equal(spec.stream, false);
    assert.equal(spec.supportsStream, false);
    assert.equal(spec.supportsClientConfig, false);
    assert.equal(client(spec, provider), "", name + " should not generate client config");
  }
  const examples = Object.fromEntries(["curl", "python", "typescript", "go"].map(lang => [lang, example(lang, spec)]));
  if (spec.operation === "video-generation") {
    for (const lang of ["curl", "python", "typescript", "go"]) {
      assert.ok(examples[lang].includes("GET " + spec.baseURL + "/video/tasks/{id}"), "video follow-up comment missing for " + lang);
    }
  }
  return {name, spec, examples};
});
process.stdout.write(JSON.stringify(fixtures));
