package providerrates

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
)

type arkRateTransport func(*http.Request) (*http.Response, error)

func (f arkRateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestArkRatePublication(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "fixture-extractor")
	t.Setenv("DEEPSEEK_EXTRACTOR_MODEL", "deepseek-chat")
	raw, err := os.ReadFile("testdata/ark-image.md")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "official-rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	body, proposed, rateStatus := string(raw), `{"row":1,"afp":"60"}`, http.StatusOK
	client := &http.Client{Transport: arkRateTransport(func(r *http.Request) (*http.Response, error) {
		status, text := rateStatus, body
		switch r.URL.Host {
		case "api.deepseek.com":
			status, text = http.StatusOK, fmt.Sprintf(`{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, proposed)
		case "ark.volcengine.com":
		default:
			t.Errorf("unexpected rate request %s", r.URL)
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text))}, nil
	})}
	ctx := context.Background()
	if _, err := store.Sync(ctx, arkplan.Protocol, client); err != nil {
		t.Fatal(err)
	}
	rate, ok := store.ArkRateAt(time.Now())
	if !ok || rate.PerOutput.String() != "60" || rate.Version == "" {
		t.Fatalf("missing verified rate: %+v", rate)
	}
	if _, ok := store.ArkRateAt(rate.ValidUntil); ok {
		t.Fatal("expired rate may still be used")
	}
	for _, failure := range []struct {
		name, body, candidate string
		status                int
	}{
		{"wrong extraction", strings.ReplaceAll(string(raw), "|60 |", "|61 |"), proposed, 200},
		{"missing row", strings.ReplaceAll(string(raw), arkplan.Model, "another-model"), proposed, 200},
		{"unsupported condition", strings.ReplaceAll(string(raw), "成功生成的图片", "限时优惠"), proposed, 200},
		{"download failure", body, proposed, 503},
	} {
		t.Run(failure.name, func(t *testing.T) {
			body, proposed, rateStatus = failure.body, failure.candidate, failure.status
			if _, err := store.Sync(ctx, arkplan.Protocol, client); err == nil {
				t.Fatal("invalid rate source was accepted")
			}
			reopened, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			recovered, ok := reopened.ArkRateAt(time.Now())
			if !ok || recovered.Version != rate.Version || !recovered.ValidUntil.Equal(rate.ValidUntil) {
				t.Fatalf("last successful rate was lost: %+v", recovered)
			}
		})
	}
}

func TestArkBootstrapRatesServeFreshStores(t *testing.T) {
	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	flash, ok := store.ArkRateAt(at)
	if !ok || flash.PerOutput.String() != "60" || flash.Version != arkBootstrapVersion || flash.Source != officialURLs[arkplan.Protocol] ||
		!flash.ValidFrom.Equal(at.Add(-time.Hour)) || !flash.ValidUntil.Equal(at.Add(arkVerificationTTL)) {
		t.Fatalf("unexpected bootstrap flash rate: %+v", flash)
	}
	for model, expected := range map[string]string{arkplan.Model: "60", "doubao-seedream-5.0-pro": "150", "doubao-seedream-5.5": "65"} {
		if rate, ok := store.ArkImageRateAt(model, at); !ok || rate.PerOutput.String() != expected || rate.Version != arkBootstrapVersion {
			t.Errorf("%s served %+v, %t; want %s AFP from the built-in table", model, rate, ok, expected)
		}
	}
	if _, ok := store.ArkImageRateAt("doubao-seedream-4.0", at); ok {
		t.Error("an unsupported image model received a built-in rate")
	}
	for model, row := range bootstrapArkChatTable {
		if rate, ok := store.ArkChatRateAt(model, at); !ok || rate.Model != model || rate.Input.String() != row[0] || rate.Output.String() != row[1] ||
			rate.Version != arkBootstrapVersion || !rate.ValidUntil.Equal(at.Add(arkVerificationTTL)) {
			t.Errorf("%s served %+v, %t; want %s/%s AFP per 10k tokens", model, rate, ok, row[0], row[1])
		}
	}
	for _, model := range append(arkplan.ChatModels(), arkplan.PlanEmbeddingModel, arkplan.EmbeddingModel) {
		if _, ok := store.ArkChatRateAt(model, at); !ok {
			t.Errorf("%s has no built-in chat rate", model)
		}
	}
	if _, ok := store.ArkChatRateAt("gpt-5", at); ok {
		t.Error("a model outside the Agent Plan received a built-in chat rate")
	}
	video, ok := store.ArkVideoRateAt(at)
	if !ok || video.Version != arkBootstrapVersion || video.Source != officialURLs[arkplan.Protocol] {
		t.Fatalf("no built-in video tariff: %+v, %t", video, ok)
	}
	for _, row := range []struct {
		model, resolution string
		inputVideo        bool
		afp               string
	}{
		{"doubao-seedance-2.5", "720p", false, "5250"},
		{"doubao-seedance-2.5", "480p", true, "3150"},
		{"doubao-seedance-2.5", "1080p", true, "3450"},
		{"doubao-seedance-2.5-flash", "480p", true, "2100"},
		{"doubao-seedance-2.0", "720p", false, "3450"},
		{"doubao-seedance-2.0", "1080p", false, "3825"},
		{"doubao-seedance-2.0", "4k", true, "1200"},
		{"doubao-seedance-2.0-fast", "720p", false, "2775"},
		{"doubao-seedance-2.0-mini", "480p", true, "1050"},
		{"doubao-seedance-2.5", "4k", false, ""},
		{"doubao-seedance-2.0-mini", "1080p", false, ""},
	} {
		got, priced := arkplan.VideoCharge(video.Freeze(row.model, row.inputVideo), row.resolution, 150000)
		if row.afp == "" && priced || row.afp != "" && (!priced || got.String() != row.afp) {
			t.Errorf("%+v produced %s, priced=%t", row, got, priced)
		}
	}
	for model, expected := range map[string]struct {
		quantity int64
		afp      string
	}{arkplan.SpeechModel: {7, "0.945"}, arkplan.ASRModel: {73, "0.009125"}} {
		rate, ok := store.ArkAudioRateAt(model, at)
		charge, valid := rate.Charge(model, expected.quantity)
		if !ok || rate.Version != arkBootstrapVersion || !valid || charge.String() != expected.afp {
			t.Errorf("%s served %+v and charged %s; want %s AFP", model, rate, charge, expected.afp)
		}
	}
	if _, ok := store.ArkAudioRateAt("doubao-seed-tts-1.0", at); ok {
		t.Error("an unknown voice model received a built-in rate")
	}
	embedding, ok := store.ArkEmbeddingRateAt(at)
	if !ok || embedding.Model != arkplan.EmbeddingModel || embedding.Text.String() != "0.7" || embedding.Image.String() != "1.8" ||
		embedding.Version != arkBootstrapVersion || embedding.Source != officialURLs[arkplan.EmbeddingProtocol] {
		t.Fatalf("unexpected built-in PAYG embedding rate: %+v, %t", embedding, ok)
	}
}

func TestArkLiveRatesSupersedeBootstrapAndKeepExpiry(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "fixture-extractor")
	t.Setenv("DEEPSEEK_EXTRACTOR_MODEL", "deepseek-chat")
	raw, err := os.ReadFile("testdata/ark-image.md")
	if err != nil {
		t.Fatal(err)
	}
	body, status := string(raw), http.StatusOK
	client := &http.Client{Transport: arkRateTransport(func(r *http.Request) (*http.Response, error) {
		text, code := body, status
		switch r.URL.Host {
		case "api.deepseek.com":
			text, code = fmt.Sprintf(`{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, `{"row":1,"afp":"60"}`), http.StatusOK
		case "ark.volcengine.com":
		default:
			t.Errorf("unexpected rate request %s", r.URL)
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text))}, nil
	})}
	path := filepath.Join(t.TempDir(), "official-rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if rate, ok := store.ArkRateAt(at); !ok || rate.Version != arkBootstrapVersion {
		t.Fatalf("a fresh store did not serve the built-in rate: %+v, %t", rate, ok)
	}
	status = http.StatusServiceUnavailable
	if _, err = store.Sync(context.Background(), arkplan.Protocol, client); err == nil {
		t.Fatal("an unavailable official source was accepted")
	}
	if rate, ok := store.ArkRateAt(at); !ok || rate.Version != arkBootstrapVersion {
		t.Fatalf("a failed first sync withdrew the built-in rate: %+v, %t", rate, ok)
	}
	status = http.StatusOK
	if _, err = store.Sync(context.Background(), arkplan.Protocol, client); err != nil {
		t.Fatal(err)
	}
	rate, ok := store.ArkRateAt(at)
	if !ok || rate.Version == arkBootstrapVersion || !strings.HasPrefix(rate.Version, "official-") || rate.PerOutput.String() != "60" {
		t.Fatalf("the synced rate did not supersede the built-in rate: %+v, %t", rate, ok)
	}
	if pro, ok := store.ArkImageRateAt("doubao-seedream-5.0-pro", at); !ok || pro.Version != arkBootstrapVersion || pro.PerOutput.String() != "150" {
		t.Fatalf("Seedream Pro lost its built-in rate beside a valid synced catalog: %+v, %t", pro, ok)
	}
	if chat, ok := store.ArkChatRateAt("doubao-seed-2.1-pro", at); !ok || chat.Version != arkBootstrapVersion {
		t.Fatalf("chat rates must stay available without a synced chat record: %+v, %t", chat, ok)
	}
	if video, ok := store.ArkVideoRateAt(at); !ok || video.Version != arkBootstrapVersion {
		t.Fatalf("video rates must stay available without a synced video record: %+v, %t", video, ok)
	}
	if audio, ok := store.ArkAudioRateAt(arkplan.SpeechModel, at); !ok || audio.Version != arkBootstrapVersion {
		t.Fatalf("voice rates must stay available without a synced voice record: %+v, %t", audio, ok)
	}
	for _, outside := range []time.Time{rate.ValidUntil, rate.ValidUntil.Add(time.Hour), rate.ValidFrom.Add(-time.Nanosecond)} {
		if _, ok := store.ArkRateAt(outside); ok {
			t.Fatalf("the synced rate was served at %s, outside its validity window", outside)
		}
		if _, ok := store.ArkImageRateAt("doubao-seedream-5.5", outside); ok {
			t.Fatalf("an expired synced catalog still served a built-in Seedream 5.5 rate at %s", outside)
		}
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.ArkRateAt(rate.ValidUntil); ok {
		t.Fatal("a reloaded store forgot the strict expiry of the synced rate")
	}
	if recovered, ok := reopened.ArkRateAt(at); !ok || recovered.Version != rate.Version {
		t.Fatalf("a reloaded store lost the synced rate: %+v, %t", recovered, ok)
	}
}

func TestArkRateSyncIgnoresUnavailableDeepSeekExtractor(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "expired-extractor-key")
	t.Setenv("DEEPSEEK_EXTRACTOR_MODEL", "deepseek-chat")
	raw, err := os.ReadFile("testdata/ark-image.md")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: arkRateTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.deepseek.com":
			return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":"invalid api key"}`))}, nil
		case "ark.volcengine.com":
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
		default:
			t.Fatalf("unexpected request %s", r.URL)
			return nil, nil
		}
	})}
	store, err := Open(filepath.Join(t.TempDir(), "official-rates.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Sync(context.Background(), arkplan.Protocol, client); err != nil {
		t.Fatalf("official Ark markdown sync should succeed even when optional DeepSeek extractor returns 401: %v", err)
	}
	rate, ok := store.ArkRateAt(time.Now())
	if !ok || rate.PerOutput.String() != "60" || !strings.HasPrefix(rate.Version, "official-") {
		t.Fatalf("unexpected synced rate: %+v, %t", rate, ok)
	}
}
