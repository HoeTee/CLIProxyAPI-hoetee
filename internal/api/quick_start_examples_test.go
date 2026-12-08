package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

type quickStartFixture struct {
	Name string
	Spec struct {
		Endpoint     string
		Method       string
		Operation    string
		Model        string
		Body         map[string]any
		Headers      map[string]string
		Stream       bool
		Multipart    bool
		BinaryOutput string
	}
	Examples map[string]string
}

func TestQuickStartGeneratedExamples(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required to generate Quick Start fixtures")
	}
	for _, lang := range []struct {
		id, filename string
		runner       func() string
	}{
		{"curl", "request.sh", quickStartBashRunner},
		{"python", "request.py", quickStartPythonRunner},
		{"typescript", "request.ts", func() string { return quickStartTypeScriptRunner(node) }},
		{"go", "request.go", func() string { return quickStartFindRunner("go") }},
	} {
		t.Run(lang.id, func(t *testing.T) {
			runner := lang.runner()
			if runner == "" {
				t.Skipf("runtime unavailable for %s", lang.id)
			}
			if lang.id == "python" && exec.Command(runner, "-c", "import requests").Run() != nil {
				t.Skip("Python requests is required to run the generated example")
			}
			var fixtures []quickStartFixture
			var active quickStartFixture
			var fixtureMu sync.Mutex
			requests := make(chan error, 2)
			fixtureAudio := []byte("ID3fixture-audio")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fixtureMu.Lock()
				fixture := active
				fixtureMu.Unlock()
				requests <- validateQuickStartRequest(r, fixture)
				switch fixture.Name {
				case "redirect":
					w.Header().Set("Location", "/must-not-follow")
					w.WriteHeader(http.StatusTemporaryRedirect)
					_, _ = io.WriteString(w, "fixture redirect")
				case "http-error":
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = io.WriteString(w, "fixture error")
				default:
					if fixture.Spec.BinaryOutput != "" {
						w.Header().Set("Content-Type", "audio/mpeg")
						_, _ = w.Write(fixtureAudio)
						return
					}
					if fixture.Spec.Stream {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "data: fixture SSE\n\n")
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"reply":"fixture JSON"}`)
				}
			}))
			defer server.Close()
			output, errGenerate := exec.Command(node, "testdata/quick_start/generate.cjs", server.URL).CombinedOutput()
			if errGenerate != nil {
				t.Fatalf("generate examples: %v\n%s", errGenerate, output)
			}
			if errDecode := json.Unmarshal(output, &fixtures); errDecode != nil {
				t.Fatal(errDecode)
			}
			for _, fixture := range fixtures {
				fixtureMu.Lock()
				active = fixture
				fixtureMu.Unlock()
				t.Run(fixture.Name, func(t *testing.T) {
					t.Setenv("NO_PROXY", "127.0.0.1,localhost")
					dir := t.TempDir()
					if fixture.Spec.Multipart {
						if errWav := os.WriteFile(filepath.Join(dir, "sample.wav"), quickStartFixtureWAV(), 0o600); errWav != nil {
							t.Fatal(errWav)
						}
					}
					example := strings.ReplaceAll(fixture.Examples[lang.id], "YOUR_API_KEY", "quick-start-fixture-user-key")
					if errWrite := os.WriteFile(filepath.Join(dir, lang.filename), []byte(example), 0o600); errWrite != nil {
						t.Fatal(errWrite)
					}
					args := []string{lang.filename}
					if lang.id == "go" {
						args = append([]string{"run"}, args...)
					}
					ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, runner, args...)
					cmd.Dir = dir
					output, errRun := cmd.CombinedOutput()
					want, wantFailure := "fixture JSON", false
					switch fixture.Name {
					case "redirect":
						want, wantFailure = "fixture redirect", true
					case "http-error":
						want, wantFailure = "fixture error", true
					default:
						if fixture.Spec.BinaryOutput != "" {
							want = "Saved " + fixture.Spec.BinaryOutput
						} else if fixture.Spec.Stream {
							want = "data: fixture SSE"
						}
					}
					// cURL's --fail-with-body treats a redirect as a complete 3xx response.
					if fixture.Name == "redirect" && lang.id == "curl" {
						wantFailure = false
					}
					if (errRun != nil) != wantFailure || !bytes.Contains(output, []byte(want)) {
						t.Fatalf("example: %v\n%s", errRun, output)
					}
					if fixture.Spec.BinaryOutput != "" {
						gotAudio, errAudio := os.ReadFile(filepath.Join(dir, fixture.Spec.BinaryOutput))
						if errAudio != nil || !bytes.Equal(gotAudio, fixtureAudio) {
							t.Fatalf("binary output mismatch: err=%v got=%q want=%q", errAudio, gotAudio, fixtureAudio)
						}
					}
					select {
					case requestErr := <-requests:
						if requestErr != nil {
							t.Fatal(requestErr)
						}
					default:
						t.Fatal("example did not reach the fixture server")
					}
					select {
					case unexpected := <-requests:
						t.Fatalf("unexpected additional request: %v", unexpected)
					default:
					}
				})
			}
		})
	}
}

func validateQuickStartRequest(request *http.Request, fixture quickStartFixture) error {
	endpoint, err := url.Parse(fixture.Spec.Endpoint)
	if err != nil {
		return err
	}
	if request.Method != http.MethodPost || request.URL.Path != endpoint.Path || request.URL.RawQuery != "" {
		return fmt.Errorf("unexpected request %s %s for %s", request.Method, request.URL, endpoint)
	}
	if request.Header.Get("Authorization") != "Bearer quick-start-fixture-user-key" {
		return fmt.Errorf("fixture did not receive the expected user key")
	}
	for name, expected := range fixture.Spec.Headers {
		if request.Header.Get(name) != expected {
			return fmt.Errorf("unexpected %s header: got %q want %q", name, request.Header.Get(name), expected)
		}
	}
	if fixture.Spec.Multipart {
		if errParse := request.ParseMultipartForm(1 << 20); errParse != nil {
			return fmt.Errorf("parse multipart form: %w", errParse)
		}
		if gotModel := request.PostFormValue("model"); gotModel != fixture.Spec.Model {
			return fmt.Errorf("unexpected multipart model: got %q want %q", gotModel, fixture.Spec.Model)
		}
		file, _, errFile := request.FormFile("file")
		if errFile != nil {
			return fmt.Errorf("missing multipart audio file: %w", errFile)
		}
		defer func() { _ = file.Close() }()
		wav, errRead := io.ReadAll(file)
		if errRead != nil {
			return errRead
		}
		if _, errDur := arkplan.WAVDurationMS(wav); errDur != nil {
			return fmt.Errorf("invalid multipart WAV: %w", errDur)
		}
		return nil
	}
	raw, errRead := io.ReadAll(request.Body)
	if errRead != nil {
		return errRead
	}
	var body map[string]any
	if errDecode := json.Unmarshal(raw, &body); errDecode != nil {
		return errDecode
	}
	if !reflect.DeepEqual(fixture.Spec.Body, body) {
		return fmt.Errorf("request body changed: %+v", body)
	}
	if strings.HasPrefix(fixture.Name, "codex-chat") {
		model, _ := body["model"].(string)
		target := helps.PlanRequestContext{Upstream: helps.PlanUpstreamOfficialPlanSession, Model: model, Source: sdktranslator.FormatOpenAI}
		if _, errPrepare := helps.PreparePlanRequest(raw, target); errPrepare != nil {
			return fmt.Errorf("official Plan rejects the generated example: %w", errPrepare)
		}
	}
	switch fixture.Spec.Operation {
	case "embeddings":
		if _, errEmbed := arkplan.ParseEmbeddingRequest(raw, arkplan.EmbeddingText); errEmbed != nil {
			return fmt.Errorf("Ark text embeddings rejects the generated example: %w", errEmbed)
		}
	case "multimodal-embeddings":
		if _, errEmbed := arkplan.ParseEmbeddingRequest(raw, arkplan.EmbeddingMultimodal); errEmbed != nil {
			return fmt.Errorf("Ark multimodal embeddings rejects the generated example: %w", errEmbed)
		}
	case "video-generation":
		if _, _, errVideo := arkplan.DecodeVideoRequest(raw); errVideo != nil {
			return fmt.Errorf("Ark video tasks rejects the generated example: %w", errVideo)
		}
	case "speech":
		var input arkplan.SpeechInput
		if errUnmarshal := json.Unmarshal(raw, &input); errUnmarshal != nil {
			return errUnmarshal
		}
		if errSpeech := input.Validate(); errSpeech != nil {
			return fmt.Errorf("Ark speech rejects the generated example: %w", errSpeech)
		}
	}
	return nil
}

// quickStartFixtureWAV builds a minimal 16 kHz mono PCM16 WAV clip (10 ms) for multipart ASR tests.
func quickStartFixtureWAV() []byte {
	const pcmBytes = 320
	buf := bytes.NewBuffer(make([]byte, 0, 44+pcmBytes))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+pcmBytes))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint32(16000))
	_ = binary.Write(buf, binary.LittleEndian, uint32(32000))
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(pcmBytes))
	buf.Write(make([]byte, pcmBytes))
	return buf.Bytes()
}

func quickStartFindRunner(names ...string) string {
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func quickStartBashRunner() string {
	if runtime.GOOS == "windows" {
		path := filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe")
		if _, err := os.Stat(path); err == nil {
			return path
		}
		other := quickStartFindRunner("bash")
		if strings.HasPrefix(strings.ToLower(other), strings.ToLower(os.Getenv("SystemRoot"))+`\`) {
			return ""
		}
		return other
	}
	return quickStartFindRunner("bash")
}

func quickStartPythonRunner() string {
	if runtime.GOOS == "windows" {
		return quickStartFindRunner("python", "python3")
	}
	return quickStartFindRunner("python3", "python")
}

func quickStartTypeScriptRunner(node string) string {
	output, err := exec.Command(node, "--version").Output()
	if err != nil {
		return ""
	}
	version := strings.TrimPrefix(strings.TrimSpace(string(output)), "v")
	var major, minor int
	if n, _ := fmt.Sscanf(version, "%d.%d", &major, &minor); n == 2 && (major > 22 || major == 22 && minor >= 18) {
		return node
	}
	return ""
}

func TestQuickStartModelSelectorAndEndpointGuidance(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required to test Quick Start UI")
	}
	const script = `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

let resources = {};
let hooks = [];
let hookIndex = 0;
let inventoryState = {
  pending: false,
  error: false,
  data: {
    providers: [
      {
        id: "ark-agent-plan",
        name: "Volcengine Ark",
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
      },
      {
        id: "deepseek",
        name: "DeepSeek",
        credentials: [
          {
            disabled: false,
            models: ["deepseek-chat", "deepseek-reasoner"],
            model_routes: [
              {public: "deepseek-chat", upstream: "deepseek-chat", operations: ["chat"]},
              {public: "deepseek-reasoner", upstream: "deepseek-reasoner", operations: ["chat"]},
            ],
          },
        ],
      },
    ],
  },
};

const context = vm.createContext({
  URL,
  Set,
  Map,
  window: {location: {origin: "http://127.0.0.1:8317"}, setTimeout: () => {}},
  E9: {page: "page"},
  Yi: "link",
  panelOverviewPath: "/provider-overview",
  consoleRegister: value => { resources = value; },
  consoleText: (key, params = {}) => (resources["zh-CN"]?.[key] ?? key).replace(/{{(\w+)}}/g, (_, name) => params[name] ?? ""),
  consoleNotify: () => {},
  useConsoleLocale: () => "zh-CN",
  usePanelRead: () => inventoryState,
  Om: selector => selector({connectionStatus: "connected", apiBase: "http://127.0.0.1:8317"}),
  y: {
    createElement: (type, props, ...children) => ({type, props: {...props, children}}),
    useState(initial) {
      const idx = hookIndex++;
      if (!(idx in hooks)) {
        hooks[idx] = typeof initial === "function" ? initial() : initial;
      }
      return [hooks[idx], next => { hooks[idx] = typeof next === "function" ? next(hooks[idx]) : next; }];
    },
    useEffect() {},
  },
});

vm.runInContext(fs.readFileSync("quick_start_panel.js", "utf8"), context);

function walk(node) {
  if (!node || typeof node !== "object") return [];
  return [node, ...(node.props?.children ?? []).flat(Infinity).flatMap(walk)];
}

function render() {
  hookIndex = 0;
  return vm.runInContext("PanelQuickStart()", context);
}

// 1. Default Ark render uses <select> (never <datalist>), defaults to Chat model, and groups all 5 modalities.
let tree = render();
let nodes = walk(tree);
assert.equal(nodes.filter(n => n.type === "datalist").length, 0, "PanelQuickStart must not render <datalist>");
const modelSelect = nodes.find(n => n.type === "select" && n.props?.id === "quick-start-model-select");
assert.ok(modelSelect, "PanelQuickStart must render model <select>");
assert.equal(modelSelect.props.value, "ark-doubao-seed-2.1-pro", "Ark should default to Chat model");

const optgroups = walk(modelSelect).filter(n => n.type === "optgroup");
assert.equal(optgroups.length, 5, "Ark should group models into 5 modality optgroups");
const optionValues = walk(modelSelect).filter(n => n.type === "option").map(n => n.props.value);
assert.deepEqual(optionValues, [
  "ark-doubao-seed-2.1-pro",
  "ark-doubao-seedream-5.0-flash",
  "ark-doubao-seedance-2.0",
  "ark-doubao-embedding-vision",
  "ark-doubao-seed-tts-2.0",
  "__custom__",
]);
assert.equal(nodes.find(n => n.type === "input" && n.props?.id === "quick-start-custom-model"), undefined, "Custom input should stay hidden until __custom__ is selected");

// 2. Selecting __custom__ reveals custom text input; typing updates request; picking a listed model hides it.
modelSelect.props.onChange({target: {value: "__custom__"}});
tree = render();
nodes = walk(tree);
assert.equal(nodes.find(n => n.type === "select" && n.props?.id === "quick-start-model-select").props.value, "__custom__");
const customInput = nodes.find(n => n.type === "input" && n.props?.id === "quick-start-custom-model");
assert.ok(customInput, "Custom text input must appear when __custom__ is selected");
customInput.props.onChange({target: {value: "my-custom-ark-model"}});
tree = render();
nodes = walk(tree);
assert.equal(nodes.find(n => n.type === "input" && n.props?.id === "quick-start-custom-model").props.value, "my-custom-ark-model");

// 3. Selecting Ark Video model hides custom input and renders POST + GET + DELETE follow-up endpoints & Idempotency-Key note.
nodes.find(n => n.type === "select" && n.props?.id === "quick-start-model-select").props.onChange({target: {value: "ark-doubao-seedance-2.0"}});
tree = render();
nodes = walk(tree);
assert.equal(nodes.find(n => n.type === "input" && n.props?.id === "quick-start-custom-model"), undefined);
const videoEndpoint = nodes.find(n => n.props?.className === "quick-start-endpoint");
const videoText = JSON.stringify(videoEndpoint);
assert.ok(videoText.includes("http://127.0.0.1:8317/v1/video/tasks"), "video primary endpoint missing");
assert.ok(videoText.includes("Idempotency-Key"), "video Idempotency-Key note missing");
assert.ok(videoText.includes("http://127.0.0.1:8317/v1/video/tasks/{id}"), "video follow-up endpoint missing");
const videoMethods = walk(videoEndpoint).filter(n => n.props?.className === "quick-start-method").map(n => n.props["data-method"]);
assert.deepEqual(videoMethods, ["POST", "GET", "DELETE"]);

// 4. Selecting Ark Embeddings model shows text embeddings endpoint + multimodal guidance note.
nodes.find(n => n.type === "select" && n.props?.id === "quick-start-model-select").props.onChange({target: {value: "ark-doubao-embedding-vision"}});
tree = render();
nodes = walk(tree);
const embedEndpoint = nodes.find(n => n.props?.className === "quick-start-endpoint");
const embedText = JSON.stringify(embedEndpoint);
assert.ok(embedText.includes("http://127.0.0.1:8317/v1/embeddings"), "embeddings primary endpoint missing");
assert.ok(embedText.includes("/embeddings/multimodal"), "embeddings multimodal switch hint missing");

// 5. Switching to a single-modality provider (DeepSeek) renders flat options with no <optgroup>.
const providerSelect = nodes.filter(n => n.type === "select")[0];
providerSelect.props.onChange({target: {value: "deepseek"}});
tree = render();
nodes = walk(tree);
const dsModelSelect = nodes.find(n => n.type === "select" && n.props?.id === "quick-start-model-select");
assert.equal(walk(dsModelSelect).filter(n => n.type === "optgroup").length, 0, "Single-modality provider should render flat options");
assert.deepEqual(walk(dsModelSelect).filter(n => n.type === "option").map(n => n.props.value), [
  "deepseek-chat",
  "deepseek-reasoner",
  "__custom__",
]);

// 6. When inventory fails or has no models, PanelQuickStart falls back to a direct text <input>.
hooks = [];
inventoryState = {pending: false, error: true, data: null};
tree = render();
nodes = walk(tree);
assert.equal(nodes.find(n => n.type === "select" && n.props?.id === "quick-start-model-select"), undefined);
assert.ok(nodes.some(n => n.type === "input" && n.props?.type !== "url" && n.props?.type !== "checkbox"), "Fallback text input must appear when models list is empty");
`
	if output, errRun := exec.Command(node, "-e", script).CombinedOutput(); errRun != nil {
		t.Fatalf("Quick Start selector & endpoint UI test failed: %v\n%s", errRun, output)
	}
}
