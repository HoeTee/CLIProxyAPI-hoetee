package providerrates

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
)

func TestArkEmbeddingRatePublication(t *testing.T) {
	fixture := os.Getenv("ARK_EMBEDDINGS_OFFICIAL_PRICE_FILE")
	if fixture == "" {
		fixture = filepath.Join("..", "..", "test", "fixtures", "ark_embeddings", "pricing.md")
	}
	body, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: arkRateTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != officialURLs[arkplan.EmbeddingProtocol] {
			t.Errorf("unexpected embedding rate URL %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}
	if _, err := store.Sync(context.Background(), arkplan.EmbeddingProtocol, client); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	rate, ok := reopened.ArkEmbeddingRateAt(time.Now())
	if !ok || rate.Model != arkplan.EmbeddingModel || rate.Text.String() != "0.7" || rate.Image.String() != "1.8" || rate.Version == "" {
		t.Fatalf("unexpected verified embedding rate: %+v", rate)
	}
	if _, ok := reopened.ArkEmbeddingRateAt(rate.ValidUntil); ok {
		t.Fatal("expired embedding rate can still be used")
	}
	t.Logf("verified %s from %s (%s), %s text and %s image CNY per million tokens", rate.Model, rate.Source,
		rate.Version, rate.Text.String(), rate.Image.String())
}
