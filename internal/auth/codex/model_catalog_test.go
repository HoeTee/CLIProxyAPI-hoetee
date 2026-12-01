package codex

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type catalogTestTransport func(*http.Request) *http.Response

func (f catalogTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp := f(r)
	resp.Request = r
	return resp, nil
}

func catalogTestResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCodexReleaseDiscoveryFallbackOrder(t *testing.T) {
	const releaseURL = "https://github.com/openai/codex/releases/tag/rust-v0.200.1"
	tests := []struct {
		name     string
		github   string
		npm      string
		proposal string
		want     CatalogVersion
		calls    string
	}{
		{"github", `{"tag_name":"rust-v0.200.1","draft":false,"prerelease":false}`, "", "", CatalogVersion{"0.200.1", GitHubLatestRelease}, "github"},
		{"npm", `{"tag_name":"rust-v0.200.1-rc.1","draft":false,"prerelease":true}`, `{"name":"@openai/codex","version":"0.200.2"}`, "", CatalogVersion{"0.200.2", NPMLatestRelease}, "github,npm"},
		{"verified deepseek", `{"tag_name":"unknown","draft":false,"prerelease":false}`, `{}`, "0.200.1", CatalogVersion{"0.200.1", GitHubReleasePage}, "github,npm,page,release,deepseek"},
		{"invented deepseek", `{}`, `{}`, "0.999.9", CatalogVersion{}, "github,npm,page,release,deepseek"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			client := &http.Client{Transport: catalogTestTransport(func(r *http.Request) *http.Response {
				if r.Header.Get("Authorization") != "" {
					t.Fatal("release lookup received OAuth credentials")
				}
				switch r.URL.String() {
				case GitHubLatestRelease:
					calls = append(calls, "github")
					return catalogTestResponse(200, tt.github)
				case NPMLatestRelease:
					calls = append(calls, "npm")
					return catalogTestResponse(200, tt.npm)
				case GitHubReleasePage:
					calls = append(calls, "page")
					resp := catalogTestResponse(302, "")
					resp.Header.Set("Location", releaseURL)
					return resp
				case releaseURL:
					calls = append(calls, "release")
					return catalogTestResponse(200, "<head><title>Release 0.200.1</title></head>")
				default:
					t.Fatalf("unexpected release endpoint %s", r.URL)
					return nil
				}
			})}
			got, err := ResolveCatalogVersion(context.Background(), client, func(_ context.Context, link, title string) (string, string, error) {
				calls = append(calls, "deepseek")
				if link != releaseURL || title != "Release 0.200.1" {
					t.Fatalf("incorrect extraction evidence %q %q", link, title)
				}
				return tt.proposal, link, nil
			})
			if got != tt.want || (err != nil) != (tt.want.Version == "") || strings.Join(calls, ",") != tt.calls {
				t.Fatalf("result = %+v, %v, called %v", got, err, calls)
			}
		})
	}
}

func TestCodexAccountModelCatalogRespectsAccountAndVisibility(t *testing.T) {
	client := &http.Client{Transport: catalogTestTransport(func(r *http.Request) *http.Response {
		if r.URL.String() != OAuthModelEndpoint+"?client_version=0.200.1" || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("ChatGPT-Account-ID") != "workspace-fixture" {
			t.Fatal("catalog request missed client version or OAuth workspace scope")
		}
		return catalogTestResponse(200, `{"models":[{"slug":"custom-listed-model","visibility":"list","context_window":90000},{"slug":"hidden-model","visibility":"hide"}]}`)
	})}
	models, err := FetchOAuthCatalog(context.Background(), client, "fixture", "workspace-fixture", "0.200.1")
	if err != nil || len(models) != 1 || models[0].Slug != "custom-listed-model" || models[0].ContextWindow != 90000 {
		t.Fatalf("listed models = %+v, %v", models, err)
	}
}
