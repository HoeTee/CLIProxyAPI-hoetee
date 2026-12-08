package glmrates

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreCustomSourceURLPersistsAndSurvivesRestart(t *testing.T) {
	t.Setenv(extractorAPIKeyEnv, "")
	t.Setenv(extractorURLEnv, "")

	raw := officialDocument(t)
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/overview.md", http.StatusFound)
			return
		}
		if r.URL.Path == "/cross-origin" {
			http.Redirect(w, r, "https://example.invalid/overview.md", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "glm-rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.SourceURL() != DocumentURL || store.ConfiguredSourceURL() != "" {
		t.Fatalf("unexpected default source URL: effective=%q configured=%q", store.SourceURL(), store.ConfiguredSourceURL())
	}

	// Reject unsafe URLs without changing state.
	for _, bad := range []string{
		"http://example.com/overview.md",
		"https://user:pass@docs.bigmodel.cn/overview.md",
		"https://docs.bigmodel.cn/overview.md#frag",
		"https://docs.bigmodel.cn/overview.md ",
		"ftp://docs.bigmodel.cn/overview.md",
	} {
		if err = store.SetSourceURL(bad); err == nil {
			t.Fatalf("SetSourceURL(%q) succeeded, want error", bad)
		}
	}
	if store.SourceURL() != DocumentURL {
		t.Fatalf("failed SetSourceURL mutated active URL to %q", store.SourceURL())
	}

	customURL := server.URL + "/overview.md"
	if err = store.SetSourceURL(customURL); err != nil {
		t.Fatalf("SetSourceURL(%q) failed: %v", customURL, err)
	}
	if store.SourceURL() != customURL || store.ConfiguredSourceURL() != customURL {
		t.Fatalf("unexpected custom source URL: effective=%q configured=%q", store.SourceURL(), store.ConfiguredSourceURL())
	}

	snap, err := store.Sync(context.Background(), server.Client())
	if err != nil {
		t.Fatalf("Sync with custom loopback URL failed: %v", err)
	}
	if snap.Bootstrap || snap.Catalog.Source != customURL || requests != 1 {
		t.Fatalf("unexpected synced snapshot: bootstrap=%v source=%q requests=%d", snap.Bootstrap, snap.Catalog.Source, requests)
	}
	if snap.Catalog.Models["glm-5.4"].Input != "4.6" {
		t.Fatalf("unexpected model rate: %+v", snap.Catalog.Models["glm-5.4"])
	}

	// Verify persisted snapshot survives Open(path) restart cleanly.
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open(path) failed on custom-source snapshot: %v", err)
	}
	if reopened.Snapshot().Bootstrap || reopened.Snapshot().Catalog.Source != customURL {
		t.Fatalf("reopened snapshot lost custom source: %+v", reopened.Snapshot())
	}
	rates, err := reopened.RatesAt(time.Now())
	if err != nil {
		t.Fatalf("RatesAt failed after restart: %v", err)
	}
	if rates.Source != customURL {
		t.Fatalf("RatesAt source = %q, want %q", rates.Source, customURL)
	}

	// Same-host redirect on loopback is allowed and re-publishes with new configured URL.
	redirectURL := server.URL + "/redirect"
	if err = store.SetSourceURL(redirectURL); err != nil {
		t.Fatal(err)
	}
	snap2, err := store.Sync(context.Background(), server.Client())
	if err != nil {
		t.Fatalf("Sync with same-host loopback redirect failed: %v", err)
	}
	if snap2.Catalog.Source != redirectURL {
		t.Fatalf("expected updated source %q, got %q", redirectURL, snap2.Catalog.Source)
	}

	// Cross-origin redirect must fail and retain last verified catalog.
	crossOriginURL := server.URL + "/cross-origin"
	if err = store.SetSourceURL(crossOriginURL); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Sync(context.Background(), server.Client()); err == nil {
		t.Fatal("cross-origin redirect was unexpectedly accepted")
	}
	if store.Snapshot().Catalog.Source != redirectURL {
		t.Fatalf("cross-origin failure replaced prior catalog source: %q", store.Snapshot().Catalog.Source)
	}

	// Resetting to empty string restores default DocumentURL.
	if err = store.SetSourceURL(""); err != nil {
		t.Fatal(err)
	}
	if store.SourceURL() != DocumentURL || store.ConfiguredSourceURL() != "" {
		t.Fatalf("resetting source URL failed: effective=%q configured=%q", store.SourceURL(), store.ConfiguredSourceURL())
	}
}

func TestStoreCustomExtractorURLIsHonoredAndEnvPrecedence(t *testing.T) {
	raw, proposal := extractionFixture(t)
	proposalJSON := string(proposalBytes(t, proposal))

	docServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}))
	defer docServer.Close()

	var extractorHits int
	extractorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		extractorHits++
		if r.Header.Get("Authorization") != "Bearer fixture-extractor-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		resp, _ := json.Marshal(map[string]any{
			"choices": []any{
				map[string]any{
					"finish_reason": "stop",
					"message":       map[string]any{"content": proposalJSON},
				},
			},
		})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(resp)
	}))
	defer extractorServer.Close()

	t.Setenv(extractorAPIKeyEnv, "fixture-extractor-key")
	t.Setenv(extractorModelEnv, "deepseek-flash")
	t.Setenv(extractorURLEnv, "")

	path := filepath.Join(t.TempDir(), "glm-rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.ExtractorURL() != DefaultExtractorURL {
		t.Fatalf("default ExtractorURL = %q, want %q", store.ExtractorURL(), DefaultExtractorURL)
	}

	// Invalid extractor URL rejected.
	if err = store.SetExtractorURL("http://untrusted.example.com/chat/completions"); err == nil {
		t.Fatal("SetExtractorURL accepted non-loopback http URL")
	}

	// Environment variable takes effect when store override is empty.
	envEndpoint := extractorServer.URL + "/env/chat/completions"
	t.Setenv(extractorURLEnv, envEndpoint)
	if got := store.ExtractorURL(); got != envEndpoint {
		t.Fatalf("ExtractorURL with env = %q, want %q", got, envEndpoint)
	}

	// Store override takes precedence over env.
	overrideEndpoint := extractorServer.URL + "/override/chat/completions"
	if err = store.SetExtractorURL(overrideEndpoint); err != nil {
		t.Fatalf("SetExtractorURL failed: %v", err)
	}
	if got := store.ExtractorURL(); got != overrideEndpoint {
		t.Fatalf("ExtractorURL with override = %q, want %q", got, overrideEndpoint)
	}

	docURL := docServer.URL + "/overview.md"
	if err = store.SetSourceURL(docURL); err != nil {
		t.Fatal(err)
	}
	store.nowFunc = func() time.Time { return time.Date(2026, 11, 24, 8, 0, 0, 0, time.UTC) }

	snap, err := store.Sync(context.Background(), docServer.Client())
	if err != nil {
		t.Fatalf("Sync with custom doc + custom extractor URL failed: %v", err)
	}
	if extractorHits != 1 {
		t.Fatalf("extractorHits = %d, want 1", extractorHits)
	}
	if snap.Catalog.Source != docURL {
		t.Fatalf("synced catalog source = %q, want %q", snap.Catalog.Source, docURL)
	}

	// Same doc + same source hits cache and skips extractor.
	if _, err = store.Sync(context.Background(), docServer.Client()); err != nil {
		t.Fatal(err)
	}
	if extractorHits != 1 {
		t.Fatalf("expected cache hit with same URL+digest, extractorHits = %d", extractorHits)
	}

	// Changing configured URL with identical body bypasses cache and re-publishes with new source.
	docURL2 := docServer.URL + "/overview-v2.md"
	if err = store.SetSourceURL(docURL2); err != nil {
		t.Fatal(err)
	}
	snap2, err := store.Sync(context.Background(), docServer.Client())
	if err != nil {
		t.Fatalf("Sync after source URL change failed: %v", err)
	}
	if extractorHits != 2 || snap2.Catalog.Source != docURL2 {
		t.Fatalf("expected re-sync on URL change: hits=%d source=%q", extractorHits, snap2.Catalog.Source)
	}

	// Verify persisted snapshot survives restart.
	reopened, err := Open(path)
	if err != nil || reopened.Snapshot().Catalog.Source != docURL2 {
		t.Fatalf("reopened store failed or lost source: err=%v source=%q", err, reopened.Snapshot().Catalog.Source)
	}

	// Clearing store override falls back to env, and invalid env is rejected by LoadDeepSeekExtractionURL.
	if err = store.SetExtractorURL(""); err != nil {
		t.Fatal(err)
	}
	if got := store.ExtractorURL(); got != envEndpoint {
		t.Fatalf("ExtractorURL after reset = %q, want %q", got, envEndpoint)
	}
	t.Setenv(extractorURLEnv, "http://invalid-remote.example.com/v1")
	if _, err = LoadDeepSeekExtractionURL(); err == nil {
		t.Fatal("LoadDeepSeekExtractionURL accepted non-loopback http URL")
	}
	if !strings.HasPrefix(DefaultExtractorURL, "https://") {
		t.Fatalf("unexpected DefaultExtractorURL: %q", DefaultExtractorURL)
	}
}
