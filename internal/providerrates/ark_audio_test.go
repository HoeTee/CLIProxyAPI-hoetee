package providerrates

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
)

func TestArkAudioVerifiedRates(t *testing.T) {
	t.Setenv("DEEPSEEK_EXTRACTOR_API_KEY", "")
	docPath := os.Getenv("ARK_AUDIO_RATE_DOC")
	if docPath == "" {
		docPath = filepath.Join("..", "..", "test", "fixtures", "ark_audio", "rates.md")
	}
	doc, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatal(err)
	}
	catalogFile := filepath.Join(t.TempDir(), "rates.json")
	store, err := Open(catalogFile)
	if err != nil {
		t.Fatal(err)
	}
	current := string(doc)
	client := &http.Client{Transport: arkAudioRateTransport(func(r *http.Request) (*http.Response, error) {
		if got := r.URL.String(); got != officialURLs[arkplan.Protocol] {
			t.Errorf("voice rates were loaded from %s", got)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(current)), Header: make(http.Header)}, nil
	})}
	if _, err := store.Sync(context.Background(), arkplan.Protocol, client); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		model, expected string
		quantity        int64
	}{{arkplan.SpeechModel, "0.945", 7}, {arkplan.ASRModel, "0.009125", 73}} {
		rate, ok := store.ArkAudioRateAt(row.model, time.Now())
		charge, valid := rate.Charge(row.model, row.quantity)
		if !ok || !valid || charge.String() != row.expected {
			t.Fatalf("%s %d measured units, got %v (%t %t)", row.model, row.quantity, charge, ok, valid)
		}
		if _, ok := store.ArkAudioRateAt(row.model, rate.ValidUntil); ok {
			t.Fatal("expired voice rate remained available")
		}
	}
	old, _ := store.ArkAudioRateAt(arkplan.SpeechModel, time.Now())
	current = strings.Replace(current, "1350 AFP/万字符", "1350 AFP/小时", 1)
	if _, err := store.Sync(context.Background(), arkplan.Protocol, client); err == nil {
		t.Fatal("accepted a different speech billing unit")
	}
	reloaded, err := Open(catalogFile)
	if err != nil {
		t.Fatal(err)
	}
	rate, ok := reloaded.ArkAudioRateAt(arkplan.SpeechModel, time.Now())
	if !ok || rate.Version != old.Version || !rate.ValidUntil.Equal(old.ValidUntil) {
		t.Fatalf("failed sync did not preserve the last verified voice rate: %+v", rate)
	}
}

type arkAudioRateTransport func(*http.Request) (*http.Response, error)

func (f arkAudioRateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
