function ArkVideoProbe({disabled, result, run}) {
  const create = y.createElement;
  const [prompt, setPrompt] = y.useState("");
  const [taskID, setTaskID] = y.useState("");
  const id = taskID || result?.task_id || "";
  return create("div", {className: "console-form console-editor-form", style: {display: "grid", gap: 14, justifyItems: "stretch"}},
    create("label", {className: "console-field"}, arkText("Video prompt", "视频提示词"),
      create("textarea", {className: "input", value: prompt, disabled, onChange: event => setPrompt(event.target.value)})),
    create("button", {className: "btn", type: "button", style: {justifySelf: "start", marginTop: 4}, disabled: disabled || !prompt.trim(),
      onClick: () => { setTaskID(""); run({prompt: prompt.trim()}); }}, arkText("Create video task (uses AFP)", "创建视频任务（消耗 AFP）")),
    create("label", {className: "console-field", style: {marginTop: 8, paddingTop: 14, borderTop: "1px solid var(--console-border)"}}, arkText("Ark task ID", "方舟任务 ID"),
      create("input", {className: "input", value: id, disabled, onChange: event => setTaskID(event.target.value)})),
    create("button", {className: "btn", type: "button", style: {justifySelf: "start", marginTop: 4}, disabled: disabled || !id.trim(),
      onClick: () => run({task_id: id.trim()})}, arkText("Check task", "查询任务")),
    result?.task_status && create("p", {role: "status"},
      result.task_status + (result.usage?.completion_tokens == null ? "" : " · " + result.usage.completion_tokens + " Tokens"))
  );
}

const arkVideoOperation = {
  id: "video-generation",
  family: "video",
  label: () => arkText("Video generation", "视频生成"),
  familyLabel: () => arkText("Video", "视频"),
  model: "doubao-seedance-2.0",
  models: ["doubao-seedance-2.0", "doubao-seedance-2.0-fast", "doubao-seedance-2.0-mini", "doubao-seedance-2.5", "doubao-seedance-2.5-flash"],
  Probe: ArkVideoProbe,
};

function arkVideoRateText(rate, model) {
  const available = Object.keys(rate?.prices || {}).some(key => key.startsWith(model + ":"));
  return available ? arkText("AFP rate verified", "AFP 费率已核验") : arkText("AFP rate unavailable", "AFP 费率尚不可用");
}
