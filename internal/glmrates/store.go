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
	result := s.refreshes.DoChan(DocumentURL, func() (any, error) {
		s.mu.Lock()
		s.current.LastCheckedAt = s.now()
		s.mu.Unlock()
		return s.refresh(ctx, client)
	})
	select {
	case <-ctx.Done():
		return s.Snapshot(), ctx.Err()
	case checked := <-result:
		return checked.Val.(Snapshot), checked.Err
	}
}

func (s *Store) refresh(ctx context.Context, client HTTPDoer) (Snapshot, error) {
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
	if client == nil {
		client = &http.Client{}
	}
	if base, ok := client.(*http.Client); ok {
		trusted := *base
		trusted.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !trustedDocumentURL(req.URL) {
				return errors.New("GLM rate document redirected outside the official origin")
			}
			return nil
		}
		client = &trusted
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, DocumentURL, nil)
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
	if resp.Request != nil && !trustedDocumentURL(resp.Request.URL) {
		return failed(errors.New("GLM rate document response is outside the official origin"))
	}
	if errRead != nil || errClose != nil || len(raw) > maxDocumentBytes {
		return failed(errors.New("official GLM rate document could not be read"))
	}
	observedAt := s.now()
	previousSnapshot := s.Snapshot()
	if extraction.enabled {
		digest := fmt.Sprintf("%x", sha256.Sum256(raw))
		if !previousSnapshot.Bootstrap && previousSnapshot.Catalog.DocumentSHA256 == digest &&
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
		factory := s.extractorFactory
		if factory == nil {
			factory = NewDeepSeekExtractor
		}
		catalog, err = factory(extraction.apiKey, extraction.model, client).Extract(ctx, raw, observedAt)
	} else {
		catalog, err = ParseDocument(raw, observedAt)
	}
	if err != nil {
		return failed(err)
	}
	if err = validateCatalog(catalog, true); err != nil {
		return failed(errors.New("extracted GLM rate catalog is invalid"))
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
	return u != nil && u.Scheme == "https" && u.Host == "docs.bigmodel.cn" && u.User == nil && u.Path == "/cn/coding-plan/overview.md"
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
