package providerrates

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestStoreSetSourcesValidationAndDefaults(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_URL", "")

	store, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{CodexPersonal, CodexBusiness, DeepSeek, arkplan.Protocol, arkplan.EmbeddingProtocol} {
		if got := store.SourceURL(profile); got != DefaultSourceURL(profile) || got == "" {
			t.Fatalf("default SourceURL(%q) = %q, want %q", profile, got, DefaultSourceURL(profile))
		}
	}
	if got := store.ExtractorURL(); got != DefaultExtractorURL() || got != extractionURL {
		t.Fatalf("default ExtractorURL() = %q, want %q", got, DefaultExtractorURL())
	}

	// Set a valid override first so we can verify invalid calls are atomic.
	validURL := "http://127.0.0.1:18080/codex-personal.md"
	if err = store.SetSources(map[string]string{CodexPersonal: validURL}, "http://localhost:18081/chat/completions"); err != nil {
		t.Fatalf("SetSources with valid loopback URLs failed: %v", err)
	}
	if got := store.Snapshot(CodexPersonal).Source; got != validURL {
		t.Fatalf("unsynced Snapshot().Source = %q, want %q", got, validURL)
	}

	invalidCases := []struct {
		name         string
		overrides    map[string]string
		extractorURL string
	}{
		{"non-loopback http profile", map[string]string{DeepSeek: "http://example.com/pricing/"}, ""},
		{"credentials in profile", map[string]string{CodexPersonal: "https://user:pass@example.com/pricing.md"}, ""},
		{"fragment in profile", map[string]string{CodexBusiness: "https://example.com/rates#sec"}, ""},
		{"whitespace in profile", map[string]string{arkplan.Protocol: " https://example.com/ark.md"}, ""},
		{"unknown profile", map[string]string{"unknown-provider": "https://example.com/rates.md"}, ""},
		{"non-loopback http extractor", nil, "http://api.example.com/chat/completions"},
		{"credentials in extractor", nil, "https://user:pass@api.deepseek.com/chat/completions"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := store.SetSources(tc.overrides, tc.extractorURL); err == nil {
				t.Fatalf("SetSources succeeded for invalid case %q", tc.name)
			}
			// Prior valid overrides remain intact.
			if got := store.SourceURL(CodexPersonal); got != validURL {
				t.Fatalf("failed SetSources mutated CodexPersonal URL to %q", got)
			}
			if got := store.ExtractorURL(); got != "http://localhost:18081/chat/completions" {
				t.Fatalf("failed SetSources mutated ExtractorURL to %q", got)
			}
		})
	}

	// ConfiguredSources returns a defensive copy.
	configured := store.ConfiguredSources()
	if configured[CodexPersonal] != validURL || len(configured) != 1 {
		t.Fatalf("unexpected ConfiguredSources(): %+v", configured)
	}
	configured[CodexPersonal] = "https://mutated.example.com"
	if store.SourceURL(CodexPersonal) != validURL {
		t.Fatal("mutating ConfiguredSources() leaked into store")
	}

	// Resetting clears all overrides back to built-in defaults.
	if err = store.SetSources(nil, ""); err != nil {
		t.Fatal(err)
	}
	if store.SourceURL(CodexPersonal) != DefaultSourceURL(CodexPersonal) || store.ExtractorURL() != DefaultExtractorURL() {
		t.Fatalf("resetting sources did not restore defaults: codex=%q extractor=%q", store.SourceURL(CodexPersonal), store.ExtractorURL())
	}
	if len(store.ConfiguredSources()) != 0 {
		t.Fatalf("ConfiguredSources() not empty after reset: %+v", store.ConfiguredSources())
	}
}

func TestStoreCustomLoopbackSourcesSyncPersistAndRestart(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	t.Setenv("DEEPSEEK_EXTRACTOR_URL", "")

	arkImageRaw, err := os.ReadFile("testdata/ark-image.md")
	if err != nil {
		t.Fatal(err)
	}
	arkEmbeddingRaw, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "ark_embeddings", "pricing.md"))
	if err != nil {
		t.Fatal(err)
	}
	deepSeekPage := `<p>北京时间周一至周五（不含中国法定节假日）9:00 - 12:00、14:00 - 18:00 为高峰时段。</p><table>
<tr><th>模型</th><th>deepseek-flash<sup>(1)</sup></th><th>deepseek-v4-pro</th></tr>
<tr><th rowspan="6">价格</th><td rowspan="2">百万tokens输入 (缓存命中)</td><td>空闲时段</td><td>0.02元</td><td>0.15元</td></tr>
<tr><td>高峰时段</td><td>0.04元</td><td>0.30元</td></tr>
<tr><td rowspan="2">百万tokens输入 (缓存未命中)</td><td>空闲时段</td><td>1元</td><td>4.5元</td></tr>
<tr><td>高峰时段</td><td>2元</td><td>9元</td></tr>
<tr><td rowspan="2">百万tokens输出</td><td>空闲时段</td><td>4元</td><td>13.5元</td></tr>
<tr><td>高峰时段</td><td>8元</td><td>27元</td></tr>
</table>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-personal.md", "/codex-personal-v2.md":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(personalSpeedTable + ordinaryTable))
		case "/deepseek":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(deepSeekPage))
		case "/ark-plan.md":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(arkImageRaw)
		case "/ark-payg.md":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(arkEmbeddingRaw)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "official-rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	overrides := map[string]string{
		CodexPersonal:             server.URL + "/codex-personal.md",
		DeepSeek:                  server.URL + "/deepseek",
		arkplan.Protocol:          server.URL + "/ark-plan.md",
		arkplan.EmbeddingProtocol: server.URL + "/ark-payg.md",
	}
	if err = store.SetSources(overrides, ""); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	for profile, wantURL := range overrides {
		snap, errSync := store.Sync(ctx, profile, server.Client())
		if errSync != nil {
			t.Fatalf("Sync(%s) with custom loopback URL failed: %v", profile, errSync)
		}
		if snap.Source != wantURL || snap.Version == "" {
			t.Fatalf("Sync(%s) snapshot = %+v, want source %q", profile, snap, wantURL)
		}
	}

	// Changing CodexPersonal URL with identical content re-publishes with the new source.
	overrides[CodexPersonal] = server.URL + "/codex-personal-v2.md"
	if err = store.SetSources(overrides, ""); err != nil {
		t.Fatal(err)
	}
	snapV2, err := store.Sync(ctx, CodexPersonal, server.Client())
	if err != nil || snapV2.Source != overrides[CodexPersonal] {
		t.Fatalf("re-sync after URL change failed: err=%v snap=%+v", err, snapV2)
	}

	// Restart from persisted file without setting overrides first: persisted snapshots must validate and keep their recorded sources.
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open(path) failed on custom-source provider catalogs: %v", err)
	}
	for profile, wantURL := range overrides {
		if got := reopened.Snapshot(profile).Source; got != wantURL {
			t.Errorf("reopened Snapshot(%s).Source = %q, want %q", profile, got, wantURL)
		}
	}
	if rate, ok := reopened.ArkRateAt(time.Now()); !ok || rate.Source != overrides[arkplan.Protocol] || rate.PerOutput.String() != "60" {
		t.Fatalf("reopened ArkRateAt = %+v, ok=%v", rate, ok)
	}
	if emb, ok := reopened.ArkEmbeddingRateAt(time.Now()); !ok || emb.Source != overrides[arkplan.EmbeddingProtocol] || emb.Text.String() != "0.7" {
		t.Fatalf("reopened ArkEmbeddingRateAt = %+v, ok=%v", emb, ok)
	}
	codexRates, ok := reopened.RatesAt(CodexPersonal, quotameter.Rates{Provider: "codex", DispatchAt: time.Now()})
	if !ok || codexRates.Source != overrides[CodexPersonal] {
		t.Fatalf("reopened CodexPersonal RatesAt = %+v, ok=%v", codexRates, ok)
	}
}

func TestStoreCustomExtractorURLHonoredOnCodexFallback(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "fixture-codex-extractor-key")
	t.Setenv("DEEPSEEK_EXTRACTOR_MODEL", "fixture-model")
	t.Setenv("DEEPSEEK_EXTRACTOR_URL", "")

	var extractorHits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-reordered.md":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(personalSpeedTable + reorderedTable))
		case "/custom-extractor":
			extractorHits++
			if r.Header.Get("Authorization") != "Bearer fixture-codex-extractor-key" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			payload, _ := json.Marshal(map[string]any{
				"choices": []map[string]any{
					{
						"finish_reason": "stop",
						"message":       map[string]string{"content": `{"table":0,"model":0,"input":2,"cached":1,"output":3}`},
					},
				},
			})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "official-rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetSources(
		map[string]string{CodexPersonal: server.URL + "/codex-reordered.md"},
		server.URL+"/custom-extractor",
	); err != nil {
		t.Fatal(err)
	}

	snap, err := store.Sync(context.Background(), CodexPersonal, server.Client())
	if err != nil {
		t.Fatalf("CodexPersonal fallback sync with custom extractor URL failed: %v", err)
	}
	if extractorHits != 1 || snap.Source != server.URL+"/codex-reordered.md" {
		t.Fatalf("unexpected fallback result: hits=%d snap=%+v", extractorHits, snap)
	}

	rates, ok := store.RatesAt(CodexPersonal, quotameter.Rates{Provider: "codex", DispatchAt: time.Now()})
	if !ok {
		t.Fatal("missing CodexPersonal rates after fallback sync")
	}
	price, err := rates.Price("gpt-6.2-sol", "standard")
	if err != nil || price.Input != "60" || price.Cached != "4" || price.Output != "260" {
		t.Fatalf("unexpected CodexPersonal price: %+v, err=%v", price, err)
	}
}
