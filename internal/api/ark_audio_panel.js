const arkAudioOperations = [
  {id: "speech", label: () => arkText("Speech synthesis", "语音合成"), model: "doubao-seed-tts-2.0", models: ["doubao-seed-tts-2.0"], Probe: ArkSpeechProbe},
  {id: "transcription", label: () => arkText("File transcription", "文件转写"), model: "doubao-seed-asr-2.0", models: ["doubao-seed-asr-2.0"], Probe: ArkTranscriptionProbe},
  {id: "realtime-audio", label: () => arkText("Realtime transcription", "实时转写"), model: "doubao-seed-asr-2.0", models: ["doubao-seed-asr-2.0"], Probe: ArkTranscriptionProbe},
].map(operation => ({...operation, family: "audio", familyLabel: () => arkText("Audio", "语音")}));

function arkAudioRateText(rate, model) {
  if (!rate) return consoleText("rates.pending");
  const unit = model === "doubao-seed-tts-2.0" ? arkText("10,000 characters", "万字符") : arkText("hour", "小时");
  return quotaPretty(rate.coefficient) + " AFP / " + unit + " · " +
    arkText("Verified until", "核验有效期至") + " " + arkStamp(rate.valid_until);
}

function ArkSpeechProbe({disabled, result, run}) {
  const create = y.createElement;
  const [input, setInput] = y.useState("");
  const [voice, setVoice] = y.useState("zh_female_vv_uranus_bigtts");
  return create("div", {className: "console-form console-editor-form", style: {display: "grid", gap: 14, justifyItems: "stretch"}},
    create("label", {className: "console-field"}, arkText("Test text", "测试文本"),
      create("textarea", {className: "input", value: input, maxLength: 1024, disabled, onChange: event => setInput(event.target.value)})),
    create("label", {className: "console-field"}, arkText("Ark speaker ID", "Ark 音色 ID"),
      create("input", {className: "input", value: voice, disabled, onChange: event => setVoice(event.target.value)})),
    create("button", {className: "btn", type: "button", style: {justifySelf: "start", marginTop: 4}, disabled: disabled || !input.trim() || !voice.trim(),
      onClick: () => run({input, voice: voice.trim(), response_format: "wav"})},
      arkText("Synthesize test audio (uses AFP)", "测试合成（消耗 AFP）")),
    result?.audio && result.content_type === "audio/wav" &&
      create("audio", {controls: true, src: "data:audio/wav;base64," + result.audio, "aria-label": arkText("Synthesized audio", "合成音频")}),
    result?.text_words != null && create("p", null, arkText("Billable characters", "计费字符数") + " · " + result.text_words));
}

function ArkTranscriptionProbe({disabled, result, run}) {
  const create = y.createElement;
  const [file, setFile] = y.useState(null);
  const [reading, setReading] = y.useState(false);
  const [error, setError] = y.useState("");
  const submit = () => {
    const reader = new FileReader();
    setReading(true);
    reader.onerror = () => {
      setError(arkText("The WAV file could not be read.", "无法读取 WAV 文件。"));
      setReading(false);
    };
    reader.onload = async () => {
      try {
        await run({wav: String(reader.result).split(",")[1]});
      } finally {
        setReading(false);
      }
    };
    reader.readAsDataURL(file);
  };
  const change = event => {
    const uploaded = event.target.files?.[0];
    const tooLarge = uploaded?.size > 60000 * 32 + 65536;
    setFile(tooLarge ? null : uploaded || null);
    setError(tooLarge ? arkText("The WAV file exceeds the upload limit.", "WAV 文件超出上传限制。") : "");
  };
  return create("div", {className: "console-form console-editor-form", style: {display: "grid", gap: 14, justifyItems: "stretch"}},
    create("label", {className: "console-field"}, arkText("WAV sample (16 kHz, mono, PCM16, up to 60 s)", "WAV 样本（16 kHz，单声道，PCM16，最长 60 秒）"),
      create("input", {className: "input", type: "file", accept: ".wav,audio/wav", disabled: disabled || reading, onChange: change})),
    create("button", {className: "btn", type: "button", style: {justifySelf: "start", marginTop: 4}, disabled: disabled || reading || !file, onClick: submit},
      arkText("Transcribe test audio (uses AFP)", "测试转写（消耗 AFP）")),
    error && create("p", {role: "alert"}, error),
    result?.text != null && create("p", {className: "console-help"}, result.text),
    result?.duration_ms != null && create("p", null, arkText("Audio duration", "音频时长") + " · " + result.duration_ms + " ms"));
}
