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
