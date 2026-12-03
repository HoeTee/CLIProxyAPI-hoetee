const arkEmbeddingBase = "https://ark.cn-beijing.volces.com/api/v3";
const arkEmbeddingModel = "doubao-embedding-vision-251215";

function arkOperationsFor(protocol) {
  return arkOperations.filter(operation => (operation.protocol || arkProtocol) === protocol);
}

function arkEmbeddingRateText(rate) {
  if (!rate) return arkText("Verified rate unavailable", "缺少已核验费率");
  return arkText("Text ", "文本 ") + rate.cny_per_million_text_tokens + " · " +
    arkText("Image ", "图片 ") + rate.cny_per_million_image_tokens + " CNY / " +
    arkText("million tokens", "百万 Token");
}

const arkEmbeddingOperations = [
  {id: "embeddings", protocol: arkPAYG, family: "embedding", model: arkEmbeddingModel,
    label: () => arkText("Text embeddings", "文本向量"), Probe: ArkTextEmbeddingProbe},
  {id: "multimodal-embeddings", protocol: arkPAYG, family: "embedding", model: arkEmbeddingModel,
    label: () => arkText("Multimodal embeddings", "图文联合向量"), Probe: ArkMultimodalEmbeddingProbe},
].map(operation => ({...operation, familyLabel: () => arkText("Embeddings", "向量")}));

function ArkTextEmbeddingProbe(props) {
  return y.createElement(ArkEmbeddingProbe, props);
}

function ArkMultimodalEmbeddingProbe(props) {
  return y.createElement(ArkEmbeddingProbe, {...props, multimodal: true});
}

function ArkEmbeddingProbe({disabled, result, run, multimodal = false}) {
  const create = y.createElement;
  const [text, setText] = y.useState("");
  const [image, setImage] = y.useState("");
  const input = [];
  if (text.trim()) input.push({type: "text", text});
  if (multimodal && image.trim()) input.push({type: "image_url", image_url: {url: image.trim()}});
  return create("div", {className: "console-form"},
    create("label", {className: "console-field"}, arkText("Test text", "测试文本"),
      create("textarea", {className: "input", value: text, disabled, onChange: event => setText(event.target.value)})),
    multimodal && create("label", {className: "console-field"}, arkText("Image URL or data URL", "图片 URL 或 data URL"),
      create("input", {className: "input", value: image, disabled, onChange: event => setImage(event.target.value)})),
    create("button", {type: "button", className: "btn", disabled: disabled || !input.length,
      onClick: () => run({input: multimodal ? input : text, dimensions: 1024})},
      arkText("Test embedding (billed in CNY)", "测试向量（按 CNY 计费）")),
    result?.dimensions && create("p", {role: "status"}, result.dimensions + arkText(" dimensions", " 维") +
      " · " + arkText("Text ", "文本 ") + result.input_tokens.text_tokens + " · " +
      arkText("Image ", "图片 ") + result.input_tokens.image_tokens + " Token"));
}
