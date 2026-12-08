package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	configaccess "github.com/router-for-me/CLIProxyAPI/v7/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/watcher/synthesizer"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/tidwall/gjson"
)

const (
	arkAudioFixtureProvider = "openai-compatible-ark-voice-fixture"
	arkAudioFixtureSpeech   = "/v1/audio/speech"
	arkAudioFixtureFile     = "/v1/audio/transcriptions"
	arkAudioFixtureRealtime = "/v1/audio/realtime?model=lab-live&max_duration_ms=400"
)

func TestArkAudioGateway(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	t.Setenv("USAGE_BOARD_KEY", "audio-fixture-board")
	t.Setenv("USAGE_BOARD_TENANTS", "studio,elsewhere")
	t.Setenv("ARK_AUDIO_FIXTURE_AK", "audio-fixture-ak")
	t.Setenv("ARK_AUDIO_FIXTURE_SK", "audio-fixture-sk")
	dir := t.TempDir()
	fixtures := filepath.Join("..", "..", "test", "fixtures", "ark_audio")
	wav, err := os.ReadFile(filepath.Join(fixtures, "sample.wav"))
	if err != nil {
		t.Fatal(err)
	}
	sampleText, err := os.ReadFile(filepath.Join(fixtures, "sample.txt"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(sampleText))
	rates, err := os.ReadFile(filepath.Join(fixtures, "rates.md"))
	if err != nil {
		t.Fatal(err)
	}
	cancelStarted := make(chan struct{})
	cancelFileStarted := make(chan struct{})
	stopWithoutAudio := make(chan struct{}, 2)
	upstreamCloses := make(chan struct{}, 8)
	var upstreamCalls atomic.Int32
	upgrader := websocket.Upgrader{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		if r.Header.Get("X-Api-Key") != "audio-fixture-inference" || r.Header.Get("Authorization") != "" ||
			r.Header.Get("X-Api-Request-Id") == "" {
			t.Error("voice adapter sent unexpected authentication headers")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v3/plan/tts/unidirectional":
			raw, _ := io.ReadAll(r.Body)
			if r.Header.Get("X-Api-Resource-Id") != "seed-tts-2.0" ||
				r.Header.Get("X-Control-Require-Usage-Tokens-Return") != "text_words" ||
				gjson.GetBytes(raw, "req_params.speaker").String() != arkplan.DefaultSpeaker ||
				gjson.GetBytes(raw, "model").Exists() {
				t.Error("speech request did not match the Ark contract")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			input := gjson.GetBytes(raw, "req_params.text").String()
			if input == "reject" {
				http.Error(w, "fixture private upstream error", http.StatusTooManyRequests)
				return
			}
			format := gjson.GetBytes(raw, "req_params.audio_params.format").String()
			data := wav[44:]
			switch format {
			case "pcm":
				if gjson.GetBytes(raw, "req_params.audio_params.sample_rate").Int() != 24000 {
					t.Error("expected native PCM at 24 kHz")
				}
			case "mp3":
				data = []byte{0xff, 0xfb, 0x90, 0x64}
			case "ogg_opus":
				data = []byte("OggS-controlled-container")
			default:
				t.Errorf("unexpected synthesis format %s", format)
			}
			w.Header().Set("Content-Type", "application/json")
			enc := json.NewEncoder(w)
			_ = enc.Encode(map[string]any{"code": 0, "data": data[:2]})
			if input == "cancel" {
				w.(http.Flusher).Flush()
				close(cancelStarted)
				<-r.Context().Done()
				return
			}
			_ = enc.Encode(map[string]any{"code": 0, "data": data[2:]})
			if input == "no usage" {
				fmt.Fprintln(w, `{"code":20000000}`)
				return
			}
			fmt.Fprintln(w, `{"code":20000000,"usage":{"text_words":7}}`)
		case "/api/v3/plan/sauc/bigmodel_nostream", "/api/v3/plan/sauc/bigmodel_async":
			if r.Header.Get("X-Api-Resource-Id") != "volc.seedasr.sauc.duration" ||
				r.Header.Get("X-Api-Sequence") != "-1" ||
				r.Header.Get("X-Api-Connect-Id") != r.Header.Get("X-Api-Request-Id") {
				t.Error("ASR request did not match the Ark contract")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			socket, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = socket.Close() }()
			_ = socket.SetReadDeadline(time.Now().Add(8 * time.Second))
			stream := strings.HasSuffix(r.URL.Path, "_async")
			format := "wav"
			if stream {
				format = "pcm"
			}
			head, request, err := readArkAudioFixtureFrame(socket)
			if err != nil || head[1] != 0x11 || !gjson.GetBytes(request, "audio.format").Exists() ||
				gjson.GetBytes(request, "audio.format").String() != format ||
				gjson.GetBytes(request, "request.model_name").String() != "bigmodel" {
				t.Errorf("bad ASR config frame: %v", err)
				return
			}
			if writeArkAudioFixtureResponse(socket, false, `{}`) != nil {
				return
			}
			var audio []byte
			for {
				head, chunk, err := readArkAudioFixtureFrame(socket)
				if err != nil {
					if len(audio) == 0 {
						stopWithoutAudio <- struct{}{}
					}
					return
				}
				audio = append(audio, chunk...)
				if !stream && len(audio) > 44 && audio[44] == 0x7e {
					close(cancelFileStarted)
					_, _, _ = socket.ReadMessage()
					return
				}
				if stream && len(audio) > 0 && audio[0] == 0x7f {
					_ = socket.WriteMessage(websocket.BinaryMessage, []byte{0x11, 0x90})
					return
				}
				if head[1] == 0x23 {
					if (!stream && !bytes.Equal(audio, wav)) || (stream && !bytes.Equal(audio, wav[44:])) {
						t.Error("unexpected ASR audio payload")
					}
					break
				}
				if head[1] != 0x21 || writeArkAudioFixtureResponse(socket, false, `{"result":{"text":"语音"}}`) != nil {
					return
				}
			}
			if writeArkAudioFixtureResponse(socket, true, `{"audio_info":{"duration":73},"result":{"text":"语音验收通过"}}`) != nil {
				return
			}
			_, _, err = socket.ReadMessage()
			if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
				upstreamCloses <- struct{}{}
			} else {
				t.Errorf("expected clean upstream close, got %v", err)
			}
		default:
			t.Errorf("unexpected upstream voice path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	path := filepath.Join(dir, "config.yml")
	raw := fmt.Sprintf(`
auth-dir: %q
remote-management: {secret-key: audio-fixture-admin}
tenants: [{id: studio, name: Studio}, {id: elsewhere, name: Elsewhere}]
clients:
  - {id: voice-user, api-key: audio-fixture-user, tenant-id: studio, allowed-providers: [%s]}
  - {id: empty-user, api-key: audio-fixture-empty, tenant-id: studio, allowed-providers: [%s]}
  - {id: denied-user, api-key: audio-fixture-denied, tenant-id: elsewhere, allowed-providers: [codex]}
usage-board:
  providers: {%s: true}
openai-compatibility:
  - name: ark-voice-fixture
    prefix: lab
    protocol: ark-agent-plan
    base-url: %q
    api-key-entries: [{api-key: audio-fixture-inference}]
    ark-plan:
      account-id: audio-fixture-large
      access-key-env: ARK_AUDIO_FIXTURE_AK
      secret-key-env: ARK_AUDIO_FIXTURE_SK
      monthly-allocations: {voice-user: "10", empty-user: "0"}
`, filepath.ToSlash(filepath.Join(dir, "auths")), arkAudioFixtureProvider, arkAudioFixtureProvider, arkAudioFixtureProvider, upstream.URL+"/api/plan/v3")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	configaccess.Register(&cfg.SDKConfig)
	manager := coreauth.NewManager(nil, &coreauth.FillFirstSelector{}, nil)
	var gateway *Server
	apply := func(next *config.Config) {
		manager.SetConfig(next)
		auths, err := synthesizer.NewConfigSynthesizer().Synthesize(&synthesizer.SynthesisContext{
			Config: next, Now: time.Now(), AuthDir: next.AuthDir, IDGenerator: synthesizer.NewStableIDGenerator(),
		})
		if err != nil || len(auths) != 1 {
			t.Errorf("voice fixture auth synthesis: %v, count %d", err, len(auths))
			return
		}
		auth := auths[0]
		entry := next.OpenAICompatibility[0]
		manager.RegisterExecutor(executor.NewOpenAICompatExecutor(auth.Provider, next))
		var models []*registry.ModelInfo
		for _, row := range entry.Models {
			models = append(models, &registry.ModelInfo{ID: entry.Prefix + "-" + row.Alias, Type: "openai", Object: "model"})
		}
		registry.GetGlobalRegistry().RegisterClient(auth.ID, auth.Provider, models)
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(auth.ID) })
		if _, err := manager.Register(context.Background(), auth); err != nil {
			t.Error(err)
		}
		manager.RefreshSchedulerAll()
	}
	gateway = NewServer(cfg, manager, sdkaccess.NewManager(), path, WithLocalManagementPassword("audio-fixture-admin"),
		WithUsageHistory(filepath.Join(dir, "audio-usage.db")), WithConfigReloadHook(func(_ context.Context, next *config.Config) {
			gateway.UpdateClients(next)
			apply(next)
		}))
	var gatewayStopped bool
	t.Cleanup(func() {
		configaccess.Register(nil)
		if !gatewayStopped {
			if err := gateway.Stop(context.Background()); err != nil {
				t.Error(err)
			}
		}
	})
	apply(cfg)
	// A fresh store serves the built-in voice coefficients. The fixture withdraws them to exercise the admission failure.
	var audioRateMissing atomic.Bool
	bootstrapAudioRate := gateway.arkRuntime.AudioRateAt
	gateway.arkRuntime.AudioRateAt = func(model string, at time.Time) (arkplan.AudioRate, bool) {
		if audioRateMissing.Load() || bootstrapAudioRate == nil {
			return arkplan.AudioRate{}, false
		}
		return bootstrapAudioRate(model, at)
	}
	const admin = "audio-fixture-admin"
	const user = "audio-fixture-user"
	const mgmt = "/v0/management"
	probe := mgmt + "/ark-upstreams/" + arkAudioFixtureProvider
	models := fmt.Sprintf(`[{"name":%q,"alias":"tts","operations":["speech"]},{"name":%q,"alias":"asr","operations":["transcription"]},{"name":%q,"alias":"live","operations":["realtime-audio"]}]`, arkplan.SpeechModel, arkplan.ASRModel, arkplan.ASRModel)
	modelSave := func(rows string) string {
		return fmt.Sprintf(`{"provider_id":%q,"expected_models":[],"value":{"models":%s}}`, arkAudioFixtureProvider, rows)
	}
	do := func(ctx context.Context, method, path, key, contentType string, body io.Reader) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, body).WithContext(ctx)
		request.RemoteAddr = "127.0.0.1:12345"
		if key != "" {
			request.Header.Set("Authorization", "Bearer "+key)
		}
		request.Header.Set("Content-Type", contentType)
		out := httptest.NewRecorder()
		gateway.Handler().ServeHTTP(out, request)
		return out
	}
	ctx := context.Background()
	jsonRequest := func(method, path, key, body string) *httptest.ResponseRecorder {
		return do(ctx, method, path, key, "application/json", strings.NewReader(body))
	}
	expect := func(out *httptest.ResponseRecorder, status int, body string) {
		t.Helper()
		if out.Code != status || !strings.Contains(out.Body.String(), body) {
			t.Fatalf("expected HTTP %d with %q, got %d %.512s", status, body, out.Code, out.Body.Bytes())
		}
	}
	expect(jsonRequest(http.MethodPatch, mgmt+"/openai-compatibility", admin,
		modelSave(strings.Replace(models, arkplan.SpeechModel, "unsupported-voice-model", 1))), 400, "unsupported operation")
	browser := os.Getenv("ARK_AUDIO_BROWSER_VERIFY") == "1"
	if !browser {
		expect(jsonRequest(http.MethodPatch, mgmt+"/openai-compatibility", admin,
			modelSave(models)), 200, "ok")
		expect(jsonRequest(http.MethodPatch, probe+"/allocations/voice-user", admin,
			`{"expected_allocation":"10","allocation":"10"}`), 200, `"allocation":"10"`)
	}
	speechJSON := func(model, input, format string) string {
		payload, _ := json.Marshal(arkplan.SpeechInput{Model: model, Input: input, Voice: arkplan.DefaultSpeaker, Format: format})
		return string(payload)
	}
	speech := func(key, model, input, format string) *httptest.ResponseRecorder {
		return jsonRequest(http.MethodPost, arkAudioFixtureSpeech, key, speechJSON(model, input, format))
	}
	if !browser {
		// The built-in coefficient is published before any sync, so a new connection never waits for a rate catalog.
		expect(jsonRequest(http.MethodGet, probe, admin, ""), 200, `"coefficient":"1350","version":"bootstrap-`)
		audioRateMissing.Store(true)
		expect(speech(user, "lab-tts", text, "wav"), 503, "ark_rate_unavailable")
		audioRateMissing.Store(false)
	}
	transport := arkFixtureTransport(func(r *http.Request) (*http.Response, error) {
		raw := string(rates)
		if r.URL.Host == "ark.cn-beijing.volcengineapi.com" {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "HMAC-SHA256 Credential=audio-fixture-ak/") {
				t.Error("quota API used the wrong credential scope")
			}
			now := time.Now().UTC()
			switch r.URL.Query().Get("Action") {
			case "GetPersonalPlan":
				raw = fmt.Sprintf(`{"Result":{"PlanType":"Large","Status":"Running","EndTime":%q}}`, now.Add(time.Hour).Format(time.RFC3339))
			case "GetAFPUsage":
				window := fmt.Sprintf(`{"Quota":"100","Used":"0","SubscribeTime":%d,"ResetTime":%d}`, now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli())
				raw = fmt.Sprintf(`{"Result":{"PlanType":"Large","AFPDaily":%s,"AFPMonthly":%s}}`, window, window)
			default:
				t.Error("unexpected Ark account operation")
			}
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	official := &http.Client{Transport: transport}
	if _, err := gateway.officialRateStore.Sync(ctx, arkplan.Protocol, official); err != nil {
		t.Fatal(err)
	}
	if err := gateway.arkRuntime.Refresh(ctx, *cfg.OpenAICompatibility[0].ArkPlan, official); err != nil {
		t.Fatal(err)
	}
	preview := httptest.NewServer(gateway.Handler())
	defer preview.Close()
	if browser {
		browserCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(browserCtx, "node", "test/fixtures/ark_audio/browser.mjs", preview.URL, dir)
		cmd.Dir = filepath.Join("..", "..")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("audio browser fixture: %v\n%s", err, output)
		}
		t.Logf("audio browser fixture:\n%s", output)
	}
	expect(jsonRequest(http.MethodGet, probe, admin, ""), 200, `"coefficient":"1350"`)
	expect(jsonRequest(http.MethodGet, mgmt+"/openai-compatibility", admin, ""), 200, `"operations":["realtime-audio"]`)
	expect(jsonRequest(http.MethodPost, probe+"/speech", admin, strings.TrimSuffix(speechJSON(arkplan.SpeechModel, text, "wav"), "}")+`,"key_index":0}`),
		200, `"text_words":7`)
	transcribeProbe, _ := json.Marshal(map[string]any{"model": arkplan.ASRModel, "key_index": 0, "wav": wav})
	for _, op := range []string{"transcription", "realtime-audio"} {
		expect(jsonRequest(http.MethodPost, probe+"/"+op, admin, string(transcribeProbe)), 200, `"duration_ms":73`)
	}
	before := upstreamCalls.Load()
	expect(speech("", "lab-tts", text, "wav"), 401, "")
	expect(speech("audio-fixture-denied", "lab-tts", text, "wav"), 403, "provider_not_allowed")
	expect(speech("audio-fixture-empty", "lab-tts", text, "wav"), 429, "ark_allocation_exhausted")
	expect(speech(user, "lab-asr", text, "wav"), 400, "model_operation_not_supported")
	expect(speech(user, "lab-tts", text, "flac"), 400, "ark_audio_request_invalid")
	expect(jsonRequest(http.MethodPost, "/v1/chat/completions", user,
		`{"model":"lab-tts","messages":[{"role":"user","content":"hello"}]}`), 400, "model_operation_not_supported")
	if upstreamCalls.Load() != before {
		t.Fatal("a rejected audio request reached the data plane")
	}
	expect(speech(user, "lab-tts", "reject", "wav"), 429, "ark_audio_quota_error")
	expect(speech(user, "lab-tts", "no usage", "wav"), 502, "ark_audio_invalid_response")
	wave := speech(user, "lab-tts", text, "wav")
	expect(wave, 200, "RIFF")
	if wave.Header().Get("Content-Type") != "audio/wav" || len(wave.Body.Bytes()) != len(wav) ||
		binary.LittleEndian.Uint32(wave.Body.Bytes()[24:]) != 24000 || !bytes.Equal(wave.Body.Bytes()[44:], wav[44:]) {
		t.Fatal("speech WAV response does not contain the configured encoding and exact samples")
	}
	for _, format := range []string{"mp3", "opus", "pcm"} {
		out := speech(user, "lab-tts", text, format)
		expect(out, 200, "")
		if out.Header().Get("Content-Type") != arkplan.SpeechContentType(format) || out.Body.Len() == 0 {
			t.Fatalf("unexpected output format for %s", format)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	cancelDone := make(chan struct{})
	go func() {
		defer close(cancelDone)
		do(canceled, http.MethodPost, arkAudioFixtureSpeech, user, "application/json", strings.NewReader(speechJSON("lab-tts", "cancel", "wav")))
	}()
	waitArkAudioFixture(t, cancelStarted)
	cancel()
	waitArkAudioFixture(t, cancelDone)

	transcribe := func(ctx context.Context, format string, sample []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		_ = form.WriteField("model", "lab-asr")
		_ = form.WriteField("response_format", format)
		file, _ := form.CreateFormFile("file", "sample.wav")
		_, _ = file.Write(sample)
		_ = form.Close()
		return do(ctx, http.MethodPost, arkAudioFixtureFile, user, form.FormDataContentType(), &body)
	}
	expect(transcribe(ctx, "json", []byte("not WAV")), 400, "file must be a PCM16")
	expect(transcribe(ctx, "json", wav), 200, `{"text":"语音验收通过"}`)
	expect(transcribe(ctx, "text", wav), 200, "语音验收通过")
	canceledFile, cancelFile := context.WithCancel(ctx)
	t.Cleanup(cancelFile)
	cutFile := bytes.Clone(wav)
	cutFile[44] = 0x7e
	canceledFileResult := make(chan *httptest.ResponseRecorder, 1)
	go func() { canceledFileResult <- transcribe(canceledFile, "json", cutFile) }()
	waitArkAudioFixture(t, cancelFileStarted)
	cancelFile()
	select {
	case out := <-canceledFileResult:
		expect(out, 499, "")
	case <-time.After(5 * time.Second):
		t.Fatal("file transcription did not cancel")
	}
	wsURL := "ws" + strings.TrimPrefix(preview.URL, "http") + arkAudioFixtureRealtime
	dial := func(key string, want int) *websocket.Conn {
		t.Helper()
		socket, response, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Authorization": {"Bearer " + key}})
		if want != http.StatusSwitchingProtocols {
			if err == nil || response == nil || response.StatusCode != want {
				t.Fatalf("realtime upgrade should be denied with %d, got %v (%v)", want, response, err)
			}
			_ = response.Body.Close()
			return nil
		}
		if err != nil {
			t.Fatalf("realtime upgrade: %v (%v)", err, response)
		}
		_ = socket.SetReadDeadline(time.Now().Add(5 * time.Second))
		t.Cleanup(func() { _ = socket.Close() })
		expectArkAudioEvent(t, socket, "session.ready", "")
		return socket
	}
	dial("audio-fixture-denied", 403)
	dial("audio-fixture-empty", 429)
	noAudio := dial(user, 101)
	_ = noAudio.Close()
	waitArkAudioFixture(t, stopWithoutAudio)
	writePCM := func(socket *websocket.Conn, data []byte) {
		t.Helper()
		midpoint := len(data) / 2
		for _, frame := range [][]byte{data[:midpoint], data[midpoint:]} {
			if err := socket.WriteMessage(websocket.BinaryMessage, frame); err != nil {
				t.Fatal(err)
			}
		}
	}
	dropped := dial(user, 101)
	writePCM(dropped, wav[44:])
	expectArkAudioEvent(t, dropped, "transcript.partial", "语音")
	_ = dropped.Close()

	failed := dial(user, 101)
	writePCM(failed, []byte{0x7f, 0, 0, 0})
	expectArkAudioEvent(t, failed, "error", "")
	if _, _, err := failed.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseInternalServerErr) {
		t.Fatalf("expected abnormal upstream frame to close downstream with 1011, got %v", err)
	}
	reconnected := dial(user, 101)
	writePCM(reconnected, wav[44:])
	expectArkAudioEvent(t, reconnected, "transcript.partial", "语音")
	if err := reconnected.WriteJSON(map[string]string{"type": "finish"}); err != nil {
		t.Fatal(err)
	}
	final := expectArkAudioEvent(t, reconnected, "transcript.done", "语音验收通过")
	if gjson.GetBytes(final, "duration_ms").Int() != 73 {
		t.Fatal("realtime result did not use upstream duration")
	}
	if _, _, err := reconnected.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("expected clean downstream close, got %v", err)
	}
	for range 5 {
		waitArkAudioFixture(t, upstreamCloses)
	}
	query := "?provider=" + arkAudioFixtureProvider + "&tenant=studio&unit=AFP&billing_status="
	history := jsonRequest(http.MethodGet, mgmt+"/usage-history/requests"+query+"settled", admin, "")
	expect(history, 200, `"text_words":7`)
	expect(history, 200, `"audio_duration_ms":73`)
	expect(history, 200, `"version":"official-`)
	if strings.Count(history.Body.String(), `"charged":"0.945"`) != 4 ||
		strings.Count(history.Body.String(), `"charged":"0.009125"`) != 3 ||
		strings.Contains(history.Body.String(), "denied-user") || strings.Contains(history.Body.String(), "empty-user") {
		t.Fatalf("unexpected voice billing entries: %s", history.Body)
	}
	pending := jsonRequest(http.MethodGet, mgmt+"/usage-history/requests"+query+"pending", admin, "")
	expect(pending, 200, "ark_audio_outcome_unknown")
	if strings.Contains(pending.Body.String(), `"state":"settled"`) {
		t.Fatal("interrupted voice request had a settled charge")
	}
	board := jsonRequest(http.MethodGet, "/v0/usage-board/usage-history/summary"+query+"settled", "audio-fixture-board", "")
	expect(board, 200, `"charged_by_unit":{"AFP":"3.807375"}`)
	expect(board, 200, `"client_id":"voice-user"`)
	expect(board, 200, `"tenant_id":"studio"`)
	other := jsonRequest(http.MethodGet, "/v0/usage-board/usage-history/summary"+strings.Replace(query, "studio", "elsewhere", 1)+"settled", "audio-fixture-board", "")
	expect(other, 200, "")
	if strings.Contains(other.Body.String(), "voice-user") || strings.Contains(other.Body.String(), "3.807375") {
		t.Fatalf("voice billing leaked across tenants: %s", other.Body)
	}
	active := dial(user, 101)
	stopCtx, stopGateway := context.WithTimeout(ctx, 5*time.Second)
	defer stopGateway()
	if err := gateway.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	gatewayStopped = true
	if _, _, err := active.ReadMessage(); err == nil {
		t.Fatal("gateway shutdown left the realtime socket open")
	}
	waitArkAudioFixture(t, stopWithoutAudio)
	t.Log("verified four speech responses at 0.945 AFP, three ASR results at 0.009125 AFP, and 3.807375 AFP for voice-user/studio")
}

func waitArkAudioFixture(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("audio fixture did not reach its expected lifecycle event")
	}
}

func readArkAudioFixtureFrame(socket *websocket.Conn) ([]byte, []byte, error) {
	kind, frame, err := socket.ReadMessage()
	if err != nil {
		return nil, nil, err
	}
	if kind != websocket.BinaryMessage || len(frame) < 12 || frame[0] != 0x11 || frame[2]&0xf != 1 ||
		int(binary.BigEndian.Uint32(frame[8:])) != len(frame)-12 ||
		(frame[1]&2 != 0) != (int32(binary.BigEndian.Uint32(frame[4:])) < 0) {
		return nil, nil, fmt.Errorf("invalid voice frame header")
	}
	r, err := gzip.NewReader(bytes.NewReader(frame[12:]))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(r)
	return frame[:12], data, err
}

func writeArkAudioFixtureResponse(socket *websocket.Conn, final bool, body string) error {
	header := []byte{0x11, 0x91, 0x10, 0, 0, 0, 0, 1}
	if final {
		header[1] = 0x93
		binary.BigEndian.PutUint32(header[4:], ^uint32(0))
	}
	header = binary.BigEndian.AppendUint32(header, uint32(len(body)))
	return socket.WriteMessage(websocket.BinaryMessage, append(header, body...))
}

func expectArkAudioEvent(t *testing.T, socket *websocket.Conn, kind, transcript string) []byte {
	t.Helper()
	_, frame, err := socket.ReadMessage()
	if err != nil || gjson.GetBytes(frame, "type").String() != kind ||
		(transcript != "" && gjson.GetBytes(frame, "text").String() != transcript) {
		t.Fatalf("expected %s (%s), got %.512s (%v)", kind, transcript, frame, err)
	}
	return frame
}
