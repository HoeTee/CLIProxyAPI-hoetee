package api

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestManagementBrandingDocument(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "fixture-management-key")
	t.Setenv("MANAGEMENT_STATIC_PATH", "")
	t.Setenv("WRITABLE_PATH", "")
	t.Setenv("writable_path", "")
	server := newTestServer(t)
	if err := os.WriteFile(server.configFilePath, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, validator string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("If-None-Match", validator)
		if method == http.MethodPut {
			req.Header.Set("Authorization", "Bearer fixture-management-key")
			req.Header.Set("Content-Type", "application/json")
		}
		res := httptest.NewRecorder()
		server.engine.ServeHTTP(res, req)
		return res
	}
	document := func(validator string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		res := request(http.MethodGet, "/management.html", "", validator)
		if res.Code != wantStatus {
			t.Fatalf("document status = %d, want %d", res.Code, wantStatus)
		}
		return res
	}
	save := func(branding config.ConsoleBranding) {
		t.Helper()
		payload, err := json.Marshal(branding)
		if err != nil {
			t.Fatal(err)
		}
		res := request(http.MethodPut, "/v1/management/console-branding", string(payload), "")
		if res.Code != http.StatusOK {
			t.Fatalf("save = %d: %s", res.Code, res.Body)
		}
	}
	checkHead := func(res *httptest.ResponseRecorder, title, mime, icon string, branding config.ConsoleBranding) {
		t.Helper()
		head, _, found := strings.Cut(res.Body.String(), `<script type="module"`)
		if !found || strings.Count(head, `rel="icon"`) != 1 {
			t.Fatal("the document must declare one icon before the module")
		}
		for _, marker := range []string{"<title>" + html.EscapeString(title) + "</title>",
			`rel="icon" type="` + mime + `" href="` + icon} {
			if !strings.Contains(head, marker) {
				t.Errorf("head is missing %q", marker)
			}
		}
		_, raw, found := strings.Cut(head, `<script id="console-branding" type="application/json">`)
		raw, _, closed := strings.Cut(raw, "</script>")
		var snapshot config.ConsoleBranding
		if !found || !closed || json.Unmarshal([]byte(raw), &snapshot) != nil || snapshot != branding {
			t.Fatalf("invalid branding snapshot: %q", raw)
		}
		if strings.Contains(head, "fixture-management-key") {
			t.Fatal("document exposed the management credential")
		}
	}

	initial := document("", http.StatusOK)
	checkHead(initial, defaultConsoleTitle, defaultConsoleIconType, "data:image/svg+xml,", config.ConsoleBranding{})
	etag := initial.Header().Get("ETag")
	if etag == "" || initial.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatal("document must revalidate with a private cache")
	}
	document(etag, http.StatusNotModified)

	const logo = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/lO8AAAAASUVORK5CYII="
	branding := config.ConsoleBranding{Title: "Desk </title><script>&", LoginTitle: "Entry </script>", Logo: logo}
	save(branding)
	updated := document(etag, http.StatusOK)
	checkHead(updated, branding.Title, "image/png", logo, branding)
	changedETag := updated.Header().Get("ETag")
	if changedETag == etag {
		t.Fatal("branding changes must invalidate the document")
	}
	document(changedETag, http.StatusNotModified)

	branding = config.ConsoleBranding{LoginTitle: "Entry", LoginLogo: logo}
	save(branding)
	checkHead(document(changedETag, http.StatusOK), branding.LoginTitle, "image/png", logo, branding)
	save(config.ConsoleBranding{})
	document(etag, http.StatusNotModified)
}
