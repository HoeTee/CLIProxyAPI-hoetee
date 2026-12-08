package glmrates

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"golang.org/x/sync/singleflight"
)

const maxDocumentBytes = 1 << 20

type HTTPDoer interface {
	Do(*http.Request) (*http.Response, error)
}

type Store struct {
	mu               sync.RWMutex
	refreshes        singleflight.Group
	path             string
	sourceURL        string
	extractorURL     string
	current          Snapshot
	nowFunc          func() time.Time
	extractorFactory func(string, string, HTTPDoer) Extractor
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, current: Snapshot{Catalog: bootstrapCatalog(), Bootstrap: true}}
	if path == "" {
		return s, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, s.fail(fmt.Errorf("read GLM rate catalog: %w", err))
	}
	raw, errRead := io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
	errClose := f.Close()
	if errRead != nil || errClose != nil || len(raw) > maxDocumentBytes {
		return s, s.fail(errors.New("stored GLM rate catalog could not be read"))
	}
	var catalog Catalog
	if err = json.Unmarshal(raw, &catalog); err == nil {
		err = validateCatalog(catalog, true)
	}
	if err != nil {
		return s, s.fail(fmt.Errorf("stored GLM rate catalog is invalid: %w", err))
	}
	s.current = Snapshot{Catalog: catalog, LastSuccessAt: catalog.UpdatedAt}
	return s, nil
}

// SetSourceURL overrides the GLM official pricing document URL.
// Passing an empty string resets the store to the built-in DocumentURL.
func (s *Store) SetSourceURL(raw string) error {
	if s == nil {
		return nil
	}
	if raw != "" {
		if err := ValidateSourceURL(raw); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.sourceURL = raw
	s.mu.Unlock()
	return nil
}

// SetExtractorURL overrides the optional AI rate-parser helper endpoint URL.
// Passing an empty string resets the store to the environment or built-in default.
func (s *Store) SetExtractorURL(raw string) error {
	if s == nil {
		return nil
	}
	if raw != "" {
		if err := ValidateSourceURL(raw); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.extractorURL = raw
	s.mu.Unlock()
	return nil
}

// SourceURL returns the active effective GLM official pricing document URL.
func (s *Store) SourceURL() string {
	if s != nil {
		s.mu.RLock()
		source := s.sourceURL
		s.mu.RUnlock()
		if source != "" {
			return source
		}
	}
	return DocumentURL
}

// ConfiguredSourceURL returns the explicitly configured GLM pricing document URL override,
// or an empty string when using the built-in default.
func (s *Store) ConfiguredSourceURL() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sourceURL
}

// ExtractorURL returns the active effective AI rate-parser helper endpoint URL:
// store override, then DEEPSEEK_EXTRACTOR_URL environment variable, then DefaultExtractorURL.
func (s *Store) ExtractorURL() string {
	if s != nil {
		s.mu.RLock()
		override := s.extractorURL
		s.mu.RUnlock()
		if override != "" {
			return override
		}
	}
	if envURL, err := LoadDeepSeekExtractionURL(); err == nil && envURL != "" {
		return envURL
	}
	return DefaultExtractorURL
}

func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.current
	out.Catalog = cloneCatalog(out.Catalog)
	return out
}

func (s *Store) RatesAt(at time.Time) (quotameter.Rates, error) {
	snapshot := s.Snapshot()
	if err := validateCatalog(snapshot.Catalog, !snapshot.Bootstrap); err != nil {
		return quotameter.Rates{}, err
	}
	return catalogRates(snapshot.Catalog, at), nil
}

func (s *Store) fail(err error) error {
	s.mu.Lock()
	s.current.LastError = err.Error()
	s.mu.Unlock()
	return err
}

func (s *Store) now() time.Time {
	if s.nowFunc != nil {
		return s.nowFunc().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) Sync(ctx context.Context, client HTTPDoer) (Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return s.Snapshot(), err
	}
	targetURL := s.SourceURL()
	result := s.refreshes.DoChan(targetURL, func() (any, error) {
		s.mu.Lock()
		s.current.LastCheckedAt = s.now()
		s.mu.Unlock()
		return s.refresh(ctx, targetURL, client)
	})
	select {
	case <-ctx.Done():
		return s.Snapshot(), ctx.Err()
	case checked := <-result:
		return checked.Val.(Snapshot), checked.Err
	}
}

func (s *Store) refresh(ctx context.Context, targetURL string, client HTTPDoer) (Snapshot, error) {
	failed := func(err error) (Snapshot, error) {
		s.fail(err)
		return s.Snapshot(), err
	}
	if err := ctx.Err(); err != nil {
		return failed(err)
	}
	extraction, err := loadExtractorConfig()
	if err != nil {
		return failed(err)
	}
	s.mu.RLock()
	targetExtractorURL := s.extractorURL
	s.mu.RUnlock()
	if extraction.enabled && s.extractorFactory == nil && targetExtractorURL == "" {
		var errURL error
		targetExtractorURL, errURL = LoadDeepSeekExtractionURL()
		if errURL != nil {
			return failed(errURL)
		}
	}
	if client == nil {
		client = &http.Client{}
	}
	if base, ok := client.(*http.Client); ok {
		trusted := *base
		trusted.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !trustedDocumentURLFor(req.URL, targetURL) {
				return errors.New("GLM rate document redirected outside the official origin")
			}
			return nil
		}
		client = &trusted
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return failed(err)
	}
	req.Header.Set("Accept", "text/markdown, text/plain;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return failed(errors.New("official GLM rate document request failed"))
	}
	if resp == nil || resp.Body == nil {
		return failed(errors.New("official GLM rate document response is missing"))
	}
	raw, errRead := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	errClose := resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return failed(fmt.Errorf("official GLM rate document returned HTTP %d", resp.StatusCode))
	}
	if resp.Request != nil && !trustedDocumentURLFor(resp.Request.URL, targetURL) {
		return failed(errors.New("GLM rate document response is outside the official origin"))
	}
	if errRead != nil || errClose != nil || len(raw) > maxDocumentBytes {
		return failed(errors.New("official GLM rate document could not be read"))
	}
	observedAt := s.now()
	previousSnapshot := s.Snapshot()
	if extraction.enabled {
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		if !previousSnapshot.Bootstrap && previousSnapshot.Catalog.Source == targetURL &&
			previousSnapshot.Catalog.DocumentSHA256 == digest &&
			validateCatalog(previousSnapshot.Catalog, true) == nil {
			if err = ctx.Err(); err != nil {
				return failed(err)
			}
			s.mu.Lock()
			s.current.LastError = ""
			s.current.LastSuccessAt = observedAt
			s.mu.Unlock()
			return s.Snapshot(), nil
		}
	}
	var catalog Catalog
	if extraction.enabled {
		if s.extractorFactory != nil {
			catalog, err = s.extractorFactory(extraction.apiKey, extraction.model, client).Extract(ctx, raw, observedAt)
		} else {
			extractor := NewDeepSeekExtractorWithURL(extraction.apiKey, extraction.model, targetExtractorURL, client)
			if withSource, ok := extractor.(interface {
				ExtractWithSource(context.Context, []byte, time.Time, string) (Catalog, error)
			}); ok {
				catalog, err = withSource.ExtractWithSource(ctx, raw, observedAt, targetURL)
			} else {
				catalog, err = extractor.Extract(ctx, raw, observedAt)
			}
		}
	} else {
		catalog, err = ParseDocumentWithSource(raw, observedAt, targetURL)
	}
	if err != nil {
		return failed(err)
	}
	if err = validateCatalog(catalog, true); err != nil {
		return failed(errors.New("extracted GLM rate catalog is invalid"))
	}
	if catalog.Source != targetURL {
		return failed(errors.New("extracted GLM rate catalog does not match the configured source"))
	}
	if catalog.DocumentSHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		return failed(errors.New("extracted GLM rate catalog does not match the downloaded document"))
	}
	if err = ctx.Err(); err != nil {
		return failed(err)
	}
	previous := s.Snapshot().Catalog
	for model, priorRate := range previous.Models {
		if _, ok := catalog.Models[model]; !ok {
			return failed(fmt.Errorf("official GLM document omitted previously verified model %q", model))
		}
		if previous.DocumentSHA256 == catalog.DocumentSHA256 && priorRate.Promotion != nil {
			rate := catalog.Models[model]
			rate.Promotion = priorRate.Promotion
			catalog.Models[model] = rate
		}
	}
	if err = s.save(catalog); err != nil {
		return failed(err)
	}
	s.mu.Lock()
	s.current = Snapshot{Catalog: catalog, LastCheckedAt: s.current.LastCheckedAt, LastSuccessAt: observedAt}
	s.mu.Unlock()
	return s.Snapshot(), nil
}

func trustedDocumentURL(u *url.URL) bool {
	return trustedDocumentURLFor(u, DocumentURL)
}

func trustedDocumentURLFor(u *url.URL, target string) bool {
	if u == nil || u.User != nil || u.Fragment != "" {
		return false
	}
	base, err := url.Parse(target)
	if err != nil || ValidateSourceURL(target) != nil {
		return false
	}
	if u.Scheme != base.Scheme {
		return false
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return false
	}
	return strings.EqualFold(u.Host, base.Host)
}

func (s *Store) save(c Catalog) (err error) {
	if s.path == "" {
		return nil
	}
	if err = os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return fmt.Errorf("create GLM rate storage: %w", err)
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".glm-rates-*")
	if err != nil {
		return fmt.Errorf("create GLM rate snapshot: %w", err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	errClose := f.Close()
	if err == nil {
		err = errClose
	}
	if err != nil {
		return fmt.Errorf("write GLM rate snapshot: %w", err)
	}
	if err = os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("publish GLM rate snapshot: %w", err)
	}
	return nil
}
