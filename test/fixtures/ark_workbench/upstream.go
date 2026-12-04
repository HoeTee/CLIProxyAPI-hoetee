package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/tidwall/gjson"
)

type documentTransport []byte

func (body documentTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func seedRates() error {
	store, err := providerrates.Open("/preview/data/official-rate-catalog.json")
	if err != nil {
		return err
	}
	for _, fixture := range []struct{ profile, file, appendix string }{
		{arkplan.Protocol, "rates.md", videoRates},
		{arkplan.EmbeddingProtocol, "pricing.md", ""},
	} {
		document, err := os.ReadFile("/fixtures/" + fixture.file)
		if err != nil {
			return err
		}
		client := &http.Client{Transport: documentTransport(append(document, fixture.appendix...))}
		if _, err := store.Sync(context.Background(), fixture.profile, client); err != nil {
			return fmt.Errorf("seed controlled %s rates: %w", fixture.profile, err)
		}
	}
	return nil
}

const videoRates = `
### 视频生成模型
> AFP 计算公式 = 消耗的 token / 10,000 × 抵扣系数
|模型名称|输出条件|输入条件|抵扣系数|
|---|---|---|---|
|doubao-seedance-2.0|输出视频分辨率为 480p，720p|输入包含视频|140|
|^^|输出视频分辨率为 480p，720p|输入不含视频|230|
|^^|输出视频分辨率为 1080p|输入包含视频|155|
|^^|输出视频分辨率为 1080p|输入不含视频|255|
### End
`

type upstream struct {
	keys  map[string]string
	wav   []byte
	mu    sync.Mutex
	tasks map[string]string
}

func (u *upstream) acceptsPlan(key string) bool {
	return key == u.keys["plan"] || key == u.keys["plan-replacement"] || key == u.keys["extra"]
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/health" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if strings.HasPrefix(path, "/api/v3/plan/") {
		if !u.acceptsPlan(r.Header.Get("X-Api-Key")) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		u.audio(w, r)
		return
	}
	protocol := "payg"
	if strings.HasPrefix(path, "/api/plan/v3/") {
		protocol = "plan"
	} else if strings.HasPrefix(path, "/chat/") {
		protocol = "chat"
	}
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if key != u.keys[protocol] && !(protocol == "plan" && u.acceptsPlan(key)) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	raw, _ := io.ReadAll(r.Body)
	switch path {
	case "/api/plan/v3/models", "/api/v3/models":
		models := []string{arkplan.Model, "doubao-seedance-2.0", arkplan.SpeechModel, arkplan.ASRModel}
		if protocol == "payg" {
			models = []string{arkplan.EmbeddingModel}
		}
		data := make([]map[string]string, 0, len(models))
		for _, model := range models {
			data = append(data, map[string]string{"id": model})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	case "/api/plan/v3/images/generations":
		if gjson.GetBytes(raw, "model").String() != arkplan.Model || gjson.GetBytes(raw, "prompt").String() == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"url":"https://fixture.invalid/generated.png"}]}`)
	case "/api/v3/embeddings/multimodal":
		embedding(w, raw)
	case "/chat/chat/completions":
		fmt.Fprint(w, `{"id":"fixture-chat","object":"chat.completion","model":"fixture-chat","choices":[{"index":0,"message":{"role":"assistant","content":"fixture chat ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":3,"total_tokens":7}}`)
	default:
		if strings.HasPrefix(path, "/api/plan/v3/contents/generations/tasks") {
			u.video(w, r, raw, key)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func embedding(w http.ResponseWriter, raw []byte) {
	dim := int(gjson.GetBytes(raw, "dimensions").Int())
	parts := gjson.GetBytes(raw, "input").Array()
	if (dim != 1024 && dim != 2048) || len(parts) == 0 || gjson.GetBytes(raw, "model").String() != arkplan.EmbeddingModel {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	first := parts[0].Get("text").String()
	value, text, image := "0.25", 7, 0
	if first == "beta" {
		value, text = "-0.5", 11
	}
	if len(parts) == 2 && first == "joint" && parts[1].Get("image_url.url").String() == "https://fixture.invalid/image.png" {
		text, image = 4, 100
	}
	fmt.Fprintf(w, `{"model":%q,"data":{"object":"embedding","embedding":[%s]},"usage":{"prompt_tokens":%d,"total_tokens":%d,"prompt_tokens_details":{"text_tokens":%d,"image_tokens":%d}}}`,
		arkplan.EmbeddingModel, value+strings.Repeat(",0", dim-1), text+image, text+image, text, image)
}

func (u *upstream) video(w http.ResponseWriter, r *http.Request, raw []byte, key string) {
	const base = "/api/plan/v3/contents/generations/tasks"
	u.mu.Lock()
	defer u.mu.Unlock()
	if r.URL.Path == base && r.Method == http.MethodPost {
		if gjson.GetBytes(raw, "model").String() != "doubao-seedance-2.0" || gjson.GetBytes(raw, "resolution").String() != "480p" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		id := fmt.Sprintf("cgt-%d", len(u.tasks)+1)
		u.tasks[id] = key
		fmt.Fprintf(w, `{"id":%q}`, id)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, base+"/")
	if u.tasks[id] != key {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	fmt.Fprintf(w, `{"id":%q,"model":"doubao-seedance-2-0-260128","status":"succeeded","resolution":"480p","content":{"video_url":"https://fixture.invalid/video.mp4"},"usage":{"completion_tokens":200000,"total_tokens":200000}}`, id)
}

func (u *upstream) audio(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/v3/plan/tts/unidirectional":
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		_ = enc.Encode(map[string]any{"code": 0, "data": u.wav[44:]})
		fmt.Fprintln(w, `{"code":20000000,"usage":{"text_words":7}}`)
	case "/api/v3/plan/sauc/bigmodel_nostream", "/api/v3/plan/sauc/bigmodel_async":
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = socket.Close() }()
		if _, frame, err := socket.ReadMessage(); err != nil || len(frame) < 12 || frame[1] != 0x11 || speechFrame(socket, false, "{}") != nil {
			return
		}
		for {
			_, frame, err := socket.ReadMessage()
			if err != nil || len(frame) < 12 {
				return
			}
			if frame[1] == 0x23 {
				break
			}
			if frame[1] != 0x21 || speechFrame(socket, false, `{"result":{"text":"语音"}}`) != nil {
				return
			}
		}
		_ = speechFrame(socket, true, `{"audio_info":{"duration":73},"result":{"text":"语音验收通过"}}`)
		_, _, _ = socket.ReadMessage()
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func speechFrame(socket *websocket.Conn, final bool, body string) error {
	header := []byte{0x11, 0x91, 0x10, 0, 0, 0, 0, 1}
	if final {
		header[1] = 0x93
		binary.BigEndian.PutUint32(header[4:], ^uint32(0))
	}
	header = binary.BigEndian.AppendUint32(header, uint32(len(body)))
	return socket.WriteMessage(websocket.BinaryMessage, append(header, body...))
}

func run() error {
	const address = "127.0.0.1:19999"
	if len(os.Args) > 1 && os.Args[1] == "health" {
		response, err := (&http.Client{Timeout: time.Second}).Get("http://" + address + "/health")
		if err != nil {
			return err
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode != http.StatusNoContent {
			return fmt.Errorf("fixture is not ready")
		}
		return nil
	}
	if err := seedRates(); err != nil {
		return err
	}
	wav, err := os.ReadFile("/fixtures/sample.wav")
	if err != nil {
		return err
	}
	keys := make(map[string]string)
	data, err := os.ReadFile("/preview/upstream.json")
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	for _, name := range []string{"plan", "plan-replacement", "payg", "chat", "extra", "quota-ak"} {
		if keys[name] == "" {
			return fmt.Errorf("missing controlled credential for %s", name)
		}
	}
	quota, err := startQuotaFixture(keys["quota-ak"])
	if err != nil {
		return fmt.Errorf("start controlled Ark management: %w", err)
	}
	defer func() { _ = quota.Close() }()
	return http.ListenAndServe(address, &upstream{keys: keys, wav: wav, tasks: make(map[string]string)})
}

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
