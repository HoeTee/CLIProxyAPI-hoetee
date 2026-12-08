package providerrates

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"golang.org/x/sync/singleflight"
)

const (
	CodexPersonal = "codex-personal"
	CodexBusiness = "codex-business"
	DeepSeek      = "deepseek"

	maxDocumentBytes = 4 << 20
	maxCatalogBytes  = 1 << 20
)

var officialURLs = map[string]string{
	CodexPersonal:             "https://learn.chatgpt.com/docs/pricing.md",
	CodexBusiness:             "https://help.openai.com/en/articles/11481834-chatgpt-rate-card-business-enterpriseedu-credit-based-pricing",
	DeepSeek:                  "https://api-docs.deepseek.com/zh-cn/quick_start/pricing/",
	arkplan.EmbeddingProtocol: "https://ark.volcengine.com/region:cn-beijing/docs/model-pricing.md",
	arkplan.Protocol:          "https://ark.volcengine.com/region:cn-beijing/docs/agent-plan-personal-afp-credits-billing-rules.md",
}

// DefaultSourceURL returns the built-in official pricing URL for profile.
func DefaultSourceURL(profile string) string {
	return officialURLs[profile]
}

// DefaultExtractorURL returns the built-in AI rate-parser helper endpoint URL.
func DefaultExtractorURL() string {
	return extractionURL
}

type Snapshot struct {
	Profile       string    `json:"profile"`
	Source        string    `json:"source"`
	Version       string    `json:"version,omitempty"`
	UpdatedAt     time.Time `json:"updated_at,omitzero"`
	LastCheckedAt time.Time `json:"last_checked_at,omitzero"`
	LastSuccessAt time.Time `json:"last_success_at,omitzero"`
	LastError     string    `json:"last_error,omitempty"`
}

type catalog struct {
	Snapshot
	DocumentSHA256 string                       `json:"document_sha256"`
	Standard       map[string]quotameter.Price  `json:"standard"`
	Peak           map[string]quotameter.Price  `json:"peak,omitempty"`
	ArkEmbedding   *arkplan.EmbeddingRate       `json:"ark_embedding,omitempty"`
	Ark            *arkplan.Rate                `json:"ark,omitempty"`
	ArkVideo       *arkVideoCatalog             `json:"ark_video,omitempty"`
	ArkAudio       map[string]arkplan.AudioRate `json:"ark_audio,omitempty"`
}

type Store struct {
	path         string
	refreshes    singleflight.Group
	publishMu    sync.Mutex
	mu           sync.RWMutex
	sources      map[string]string
	extractorURL string
	rates        map[string]catalog
	checks       map[string]refreshStatus
}

type refreshStatus struct {
	checkedAt time.Time
	successAt time.Time
	err       string
}

func Open(path string) (*Store, error) {
	store := &Store{path: path, sources: map[string]string{}, rates: map[string]catalog{}, checks: map[string]refreshStatus{}}
	if path == "" {
		return store, nil
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return store, errors.New("official rate catalog could not be opened")
	}
	body, readErr := io.ReadAll(io.LimitReader(file, maxCatalogBytes+1))
	closeErr := file.Close()
	if readErr != nil || closeErr != nil || len(body) > maxCatalogBytes {
		return store, errors.New("official rate catalog could not be read")
	}
	var records map[string]catalog
	if err = json.Unmarshal(body, &records); err != nil || records == nil {
		return store, errors.New("stored official rate catalog is invalid")
	}
	for profile, record := range records {
		if err = validateCatalog(profile, record); err != nil {
			return store, err
		}
	}
	store.rates = records
	return store, nil
}

// SetSources atomically validates and applies custom official pricing URL overrides
// for known profiles and the optional AI rate-parser helper endpoint URL.
// Empty values clear the corresponding override back to its built-in default.
func (s *Store) SetSources(overrides map[string]string, extractorURL string) error {
	if s == nil {
		return nil
	}
	nextSources := make(map[string]string)
	for profile, raw := range overrides {
		if _, known := officialURLs[profile]; !known {
			return fmt.Errorf("unknown official rate profile %q", profile)
		}
		if raw == "" {
			continue
		}
		if err := glmrates.ValidateSourceURL(raw); err != nil {
			return fmt.Errorf("invalid official rate source URL for %s: %w", profile, err)
		}
		nextSources[profile] = raw
	}
	if extractorURL != "" {
		if err := glmrates.ValidateSourceURL(extractorURL); err != nil {
			return fmt.Errorf("invalid extractor URL: %w", err)
		}
	}
	s.mu.Lock()
	s.sources = nextSources
	s.extractorURL = extractorURL
	s.mu.Unlock()
	return nil
}

// SourceURL returns the active effective official pricing URL for profile.
func (s *Store) SourceURL(profile string) string {
	if s != nil {
		s.mu.RLock()
		override := s.sources[profile]
		s.mu.RUnlock()
		if override != "" {
			return override
		}
	}
	return officialURLs[profile]
}

// ConfiguredSources returns a copy of explicitly configured non-empty profile URL overrides.
func (s *Store) ConfiguredSources() map[string]string {
	out := make(map[string]string)
	if s == nil {
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for profile, raw := range s.sources {
		if raw != "" {
			out[profile] = raw
		}
	}
	return out
}

// ExtractorURL returns the active effective AI rate-parser helper endpoint URL:
// store override, then DEEPSEEK_EXTRACTOR_URL environment variable, then default extractionURL.
func (s *Store) ExtractorURL() string {
	if s != nil {
		s.mu.RLock()
		override := s.extractorURL
		s.mu.RUnlock()
		if override != "" {
			return override
		}
	}
	if envURL, err := glmrates.LoadDeepSeekExtractionURL(); err == nil && envURL != "" {
		return envURL
	}
	return extractionURL
}

func (s *Store) Snapshot(profile string) Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snapshot := s.rates[profile].Snapshot
	snapshot.Profile = profile
	if snapshot.Source == "" {
		if override := s.sources[profile]; override != "" {
			snapshot.Source = override
		} else {
			snapshot.Source = officialURLs[profile]
		}
	}
	status := s.checks[profile]
	snapshot.LastError = status.err
	snapshot.LastCheckedAt = status.checkedAt
	snapshot.LastSuccessAt = status.successAt
	if snapshot.LastSuccessAt.IsZero() {
		snapshot.LastSuccessAt = snapshot.UpdatedAt
	}
	return snapshot
}

// RatePrices returns cloned copies of the verified standard and peak price maps for a profile.
func (s *Store) RatePrices(profile string) (standard map[string]quotameter.Price, peak map[string]quotameter.Price, ok bool) {
	if s == nil {
		return nil, nil, false
	}
	s.mu.RLock()
	record, exists := s.rates[profile]
	s.mu.RUnlock()
	if !exists || len(record.Standard) == 0 {
		return nil, nil, false
	}
	return maps.Clone(record.Standard), maps.Clone(record.Peak), true
}

func (s *Store) RatesAt(profile string, base quotameter.Rates) (quotameter.Rates, bool) {
	s.mu.RLock()
	record, ok := s.rates[profile]
	s.mu.RUnlock()
	if !ok {
		return base, false
	}
	prices := record.Standard
	if profile == DeepSeek {
		if base.Provider != DeepSeek || base.CalendarVersion == "" || base.CalendarSource == "" ||
			base.DispatchAt.Before(base.CalendarValidFrom) || !base.DispatchAt.Before(base.CalendarValidUntil) {
			return base, false
		}
		bj := base.DispatchAt.In(time.FixedZone("Asia/Shanghai", 8*60*60))
		weekday := bj.Weekday() != time.Saturday && bj.Weekday() != time.Sunday
		for _, holiday := range base.Holidays {
			if holiday == bj.Format("2006-01-02") {
				weekday = false
				break
			}
		}
		if weekday && ((bj.Hour() >= 9 && bj.Hour() < 12) || (bj.Hour() >= 14 && bj.Hour() < 18)) {
			prices = record.Peak
		}
		// The price page lists standalone APIs separately from model tool calls.
		// Preserve the configured meter's tool rules when refreshing token rates.
		if base.ToolRates == nil && base.Freeze() != nil {
			return base, false
		}
	} else if base.Provider != "codex" {
		return base, false
	}
	base.Catalog = make(map[string]quotameter.Price, len(prices))
	for key, price := range prices {
		base.Catalog[key] = price
	}
	base.Version, base.Source = record.Version, record.Source
	return base, true
}

func (s *Store) Sync(ctx context.Context, profile string, client *http.Client) (Snapshot, error) {
	if _, ok := officialURLs[profile]; !ok {
		return Snapshot{}, errors.New("unknown official rate profile")
	}
	source := s.SourceURL(profile)
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return s.Snapshot(profile), err
	}
	result := s.refreshes.DoChan(profile, func() (any, error) {
		s.mu.Lock()
		status := s.checks[profile]
		status.checkedAt = time.Now().UTC()
		s.checks[profile] = status
		s.mu.Unlock()

		err := s.refresh(ctx, profile, source, client)
		s.mu.Lock()
		if err == nil {
			status.err = ""
			status.successAt = time.Now().UTC()
		} else {
			status.err = err.Error()
		}
		s.checks[profile] = status
		s.mu.Unlock()
		return nil, err
	})
	select {
	case <-ctx.Done():
		return s.Snapshot(profile), ctx.Err()
	case checked := <-result:
		return s.Snapshot(profile), checked.Err
	}
}

func (s *Store) refresh(ctx context.Context, profile, source string, client *http.Client) error {
	body, err := download(ctx, client, source)
	if err != nil {
		return err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	s.mu.RLock()
	previous := s.rates[profile]
	s.mu.RUnlock()
	if previous.DocumentSHA256 == digest && previous.Source == source && profile != arkplan.Protocol && profile != arkplan.EmbeddingProtocol {
		return ctx.Err()
	}
	if profile == arkplan.EmbeddingProtocol {
		record, err := buildArkEmbeddingCatalog(source, digest, body, previous, time.Now().UTC())
		if err != nil {
			return err
		}
		return s.publish(ctx, profile, record)
	}
	if profile == arkplan.Protocol {
		record, err := buildArkCatalog(ctx, client, source, s.ExtractorURL(), digest, body, previous, time.Now().UTC())
		if err != nil {
			return err
		}
		return s.publish(ctx, profile, record)
	}

	doc, err := readDocument(profile, body)
	if err != nil {
		return err
	}
	var standard, peak map[string]quotameter.Price
	if profile == DeepSeek {
		standard, peak, err = parseDeepSeek(doc)
	} else {
		standard, err = parseCodex(profile, doc)
		if err != nil {
			standard, err = s.extractCodex(ctx, client, profile, doc, err)
		}
	}
	if err != nil {
		return err
	}
	version := rateVersion(standard, peak)
	publishedAt := time.Now().UTC()
	if previous.Version == version {
		publishedAt = previous.UpdatedAt
	}
	record := catalog{
		Snapshot:       Snapshot{Profile: profile, Source: source, Version: version, UpdatedAt: publishedAt},
		DocumentSHA256: digest,
		Standard:       standard,
		Peak:           peak,
	}
	return s.publish(ctx, profile, record)
}

func (s *Store) publish(ctx context.Context, profile string, record catalog) error {
	if err := validateCatalog(profile, record); err != nil {
		return err
	}
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if record.Source != s.SourceURL(profile) {
		return errors.New("official rate catalog source does not match configured source")
	}
	s.mu.RLock()
	next := make(map[string]catalog, len(s.rates)+1)
	for key, value := range s.rates {
		next[key] = value
	}
	s.mu.RUnlock()
	for key := range next[profile].Standard {
		if _, exists := record.Standard[key]; !exists {
			return errors.New("official rate catalog omits a previously verified model or mode")
		}
	}
	next[profile] = record
	if err := persist(s.path, next); err != nil {
		return err
	}
	s.mu.Lock()
	s.rates = next
	s.mu.Unlock()
	return nil
}

func rateVersion(standard, peak map[string]quotameter.Price) string {
	body, _ := json.Marshal([2]map[string]quotameter.Price{standard, peak})
	return fmt.Sprintf("official-%x", sha256.Sum256(body))
}

func download(ctx context.Context, client *http.Client, source string) ([]byte, error) {
	var trusted http.Client
	if client != nil {
		trusted = *client
	}
	trusted.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, errors.New("official rate request could not be built")
	}
	resp, err := trusted.Do(req)
	if err != nil {
		return nil, errors.New("official rate document could not be downloaded")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("official rate source returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDocumentBytes+1))
	if err != nil || len(body) == 0 || len(body) > maxDocumentBytes {
		return nil, errors.New("official rate document is empty, too large or could not be read")
	}
	return body, nil
}

func (s *Store) extractCodex(ctx context.Context, client *http.Client, profile string, doc sourceDocument, parseErr error) (map[string]quotameter.Price, error) {
	apiKey, model, enabled, err := glmrates.LoadDeepSeekExtractionConfig()
	if err != nil {
		return nil, fmt.Errorf("%v (optional AI rate-parser helper DEEPSEEK_EXTRACTOR_API_KEY config is invalid)", parseErr)
	}
	if !enabled {
		return nil, parseErr
	}
	s.mu.RLock()
	endpoint := s.extractorURL
	s.mu.RUnlock()
	if endpoint == "" {
		var errURL error
		endpoint, errURL = glmrates.LoadDeepSeekExtractionURL()
		if errURL != nil {
			return nil, fmt.Errorf("%v (optional AI rate-parser helper DEEPSEEK_EXTRACTOR_URL config is invalid)", parseErr)
		}
	}
	prices, errExtract := extractCodexWithURL(ctx, client, profile, doc, apiKey, model, endpoint)
	if errExtract != nil {
		if errExtract.Error() == parseErr.Error() {
			return nil, parseErr
		}
		return nil, fmt.Errorf("%v (%v)", parseErr, errExtract)
	}
	return prices, nil
}

func persist(path string, records map[string]catalog) error {
	if path == "" {
		return nil
	}
	body, err := json.Marshal(records)
	if err != nil || len(body) > maxCatalogBytes {
		return errors.New("official rate catalog could not be encoded")
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("official rate directory could not be created")
	}
	f, err := os.CreateTemp(dir, ".official-rates-*")
	if err != nil {
		return errors.New("official rate catalog could not be staged")
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(body)
	if err == nil {
		err = f.Sync()
	}
	errClose := f.Close()
	if err != nil || errClose != nil {
		return errors.New("official rate catalog could not be written")
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return errors.New("official rate catalog could not be published")
	}
	return nil
}
