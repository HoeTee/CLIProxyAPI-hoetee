const arkEmbeddingBase = "https://ark.cn-beijing.volces.com/api/v3";
const arkEmbeddingModel = "doubao-embedding-vision-251215";
const arkPlanEmbeddingModel = "doubao-embedding-vision";

function arkOperationsFor(protocol) {
  return arkOperations.filter(operation => (operation.protocol || arkProtocol) === protocol);
}

function arkEmbeddingRateText(rate) {
  if (!rate) return arkText("Verified rate unavailable", "缺少已核验费率");
  return arkText("Text ", "文本 ") + rate.cny_per_million_text_tokens + " · " +
    arkText("Image ", "图片 ") + rate.cny_per_million_image_tokens + " CNY / " +
    arkText("million tokens", "百万 Token");
}

// Embeddings run on an Agent Plan connection in AFP or on a PAYG connection in CNY.
// Each billing protocol sends its own upstream model family ID first.
const arkEmbeddingOperations = [arkProtocol, arkPAYG].flatMap(protocol => {
  const model = protocol === arkPAYG ? arkEmbeddingModel : arkPlanEmbeddingModel;
  return [
    {id: "embeddings", label: () => arkText("Text embeddings", "文本向量"), Probe: ArkTextEmbeddingProbe},
    {id: "multimodal-embeddings", label: () => arkText("Multimodal embeddings", "图文联合向量"), Probe: ArkMultimodalEmbeddingProbe},
  ].map(operation => ({...operation, protocol, family: "embedding", familyLabel: () => arkText("Embeddings", "向量"),
    model, models: [model, model === arkEmbeddingModel ? arkPlanEmbeddingModel : arkEmbeddingModel]}));
});

function ArkTextEmbeddingProbe(props) {
  return y.createElement(ArkEmbeddingProbe, props);
}

function ArkMultimodalEmbeddingProbe(props) {
  return y.createElement(ArkEmbeddingProbe, {...props, multimodal: true});
}

function ArkEmbeddingProbe({disabled, result, run, multimodal = false, protocol = arkPAYG}) {
  const create = y.createElement;
  const [text, setText] = y.useState("");
  const [image, setImage] = y.useState("");
  const input = [];
  if (text.trim()) input.push({type: "text", text});
  if (multimodal && image.trim()) input.push({type: "image_url", image_url: {url: image.trim()}});
  return create("div", {className: "console-form console-editor-form", style: {display: "grid", gap: 14, justifyItems: "stretch"}},
    create("label", {className: "console-field"}, arkText("Test text", "测试文本"),
      create("textarea", {className: "input", value: text, disabled, onChange: event => setText(event.target.value)})),
    multimodal && create("label", {className: "console-field"}, arkText("Image URL or data URL", "图片 URL 或 data URL"),
      create("input", {className: "input", value: image, disabled, onChange: event => setImage(event.target.value)})),
    create("button", {type: "button", className: "btn", style: {justifySelf: "start", marginTop: 4}, disabled: disabled || !input.length,
      onClick: () => run({input: multimodal ? input : text, dimensions: 1024})},
      protocol === arkPAYG ? arkText("Test embedding (billed in CNY)", "测试向量（按 CNY 计费）") :
        arkText("Test embedding (uses AFP)", "测试向量（消耗 AFP）")),
    result?.dimensions && create("p", {role: "status"}, result.dimensions + arkText(" dimensions", " 维") +
      " · " + arkText("Text ", "文本 ") + result.input_tokens.text_tokens + " · " +
      arkText("Image ", "图片 ") + result.input_tokens.image_tokens + " Token"));
}
