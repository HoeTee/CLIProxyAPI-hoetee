package glmrates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fixtureExtractor func(context.Context, []byte, time.Time) (Catalog, error)

func (f fixtureExtractor) Extract(ctx context.Context, raw []byte, at time.Time) (Catalog, error) {
	return f(ctx, raw, at)
}

func TestModelSynchronizationCachesVerifiedDocumentsAndReloadsConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rates.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "glm-rate-extractor.json")
	if err = os.WriteFile(legacy, []byte(`{`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(extractorAPIKeyEnv, "first-fixture")
	t.Setenv(extractorModelEnv, "")
	calls := 0
	var keys, models []string
	store.extractorFactory = func(key, model string, _ HTTPDoer) Extractor {
		keys, models = append(keys, key), append(models, model)
		return fixtureExtractor(func(_ context.Context, raw []byte, at time.Time) (Catalog, error) {
			calls++
			return ParseDocument(raw, at)
		})
	}
	raw := officialDocument(t)
	first, err := store.Sync(context.Background(), serveDocument(raw))
	if err != nil || calls != 1 || first.Bootstrap {
		t.Fatal("enabled model extraction was not used", err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(first)
	if err != nil || bytes.Contains(encoded, []byte("first-fixture")) || bytes.Contains(stored, []byte("first-fixture")) {
		t.Fatal("extractor credential reached the catalog or snapshot", err)
	}
	var public map[string]json.RawMessage
	if err = json.Unmarshal(encoded, &public); err != nil || len(public) != 4 ||
		public["catalog"] == nil || public["bootstrap"] == nil ||
		public["last_checked_at"] == nil || public["last_success_at"] == nil {
		t.Fatal("unexpected rate snapshot fields", err)
	}
	store.fail(errors.New("earlier temporary failure"))
	cached, err := store.Sync(context.Background(), serveDocument(raw))
	afterCache, _ := os.ReadFile(path)
	if err != nil || calls != 1 || cached.LastError != "" || !reflect.DeepEqual(first.Catalog, cached.Catalog) || !bytes.Equal(stored, afterCache) {
		t.Fatal("same-document cache called the model, changed frozen catalog or retained old error", err)
	}
	t.Setenv(extractorAPIKeyEnv, "second-fixture")
	t.Setenv(extractorModelEnv, "second-model")
	changed := bytes.Replace(raw, []byte("<td>4.6</td>"), []byte("<td>4.7</td>"), 1)
	if _, err = store.Sync(context.Background(), serveDocument(changed)); err != nil || calls != 2 ||
		!reflect.DeepEqual(keys, []string{"first-fixture", "second-fixture"}) || !reflect.DeepEqual(models, []string{"deepseek-flash", "second-model"}) {
		t.Fatal("model/key rotation did not take effect on changed document", err)
	}
	if err = os.WriteFile(legacy, []byte(`{"enabled":true,"api_key":"legacy-fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(extractorAPIKeyEnv, "")
	changed = bytes.Replace(changed, []byte("<td>4.7</td>"), []byte("<td>4.8</td>"), 1)
	last, err := store.Sync(context.Background(), serveDocument(changed))
	if err != nil || calls != 2 || last.Catalog.Models["glm-5.4"].Input != "4.8" {
		t.Fatal("explicit disable did not preserve deterministic parsing", err)
	}
}

func TestModelFailuresAndInvalidSettingsRetainDurableCatalog(t *testing.T) {
	t.Setenv(extractorAPIKeyEnv, "")
	t.Setenv(extractorModelEnv, "")
	path := filepath.Join(t.TempDir(), "rates.json")
	store, _ := Open(path)
	raw := officialDocument(t)
	if _, err := store.Sync(context.Background(), serveDocument(raw)); err != nil {
		t.Fatal(err)
	}
	before := store.Snapshot()
	stored, _ := os.ReadFile(path)
	assertRetained := func(err error) {
		t.Helper()
		after, _ := os.ReadFile(path)
		current := store.Snapshot()
		if err == nil || current.LastError == "" || !reflect.DeepEqual(before.Catalog, current.Catalog) || !bytes.Equal(stored, after) {
			t.Fatal("failed model sync replaced prior catalog", err)
		}
	}
	t.Setenv(extractorAPIKeyEnv, "invalid fixture")
	_, err := store.Sync(context.Background(), serveDocument(raw))
	assertRetained(err)
	t.Setenv(extractorAPIKeyEnv, "fixture-secret")
	store.extractorFactory = func(_, _ string, _ HTTPDoer) Extractor {
		return fixtureExtractor(func(context.Context, []byte, time.Time) (Catalog, error) {
			return Catalog{}, errors.New("model response rejected")
		})
	}
	changed := bytes.Replace(raw, []byte("<td>4.6</td>"), []byte("<td>4.7</td>"), 1)
	_, err = store.Sync(context.Background(), serveDocument(changed))
	assertRetained(err)
	if strings.Contains(store.Snapshot().LastError, "fixture-secret") {
		t.Fatal("secret exposed in rate result")
	}
	store.extractorFactory = func(_, _ string, _ HTTPDoer) Extractor {
		return fixtureExtractor(func(context.Context, []byte, time.Time) (Catalog, error) { return Catalog{}, nil })
	}
	_, err = store.Sync(context.Background(), serveDocument(changed))
	assertRetained(err)
	store.extractorFactory = func(_, _ string, _ HTTPDoer) Extractor {
		return fixtureExtractor(func(_ context.Context, _ []byte, at time.Time) (Catalog, error) { return ParseDocument(raw, at) })
	}
	_, err = store.Sync(context.Background(), serveDocument(changed))
	assertRetained(err)
	store.extractorFactory = func(_, _ string, _ HTTPDoer) Extractor {
		return fixtureExtractor(func(_ context.Context, body []byte, at time.Time) (Catalog, error) { return ParseDocument(body, at) })
	}
	blocked := filepath.Join(filepath.Dir(path), "directory.json")
	if err = os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	store.path = blocked
	_, err = store.Sync(context.Background(), serveDocument(changed))
	assertRetained(err)
}
