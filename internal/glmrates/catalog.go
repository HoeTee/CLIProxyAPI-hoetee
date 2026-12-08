package glmrates

import (
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const DocumentURL = "https://docs.bigmodel.cn/cn/coding-plan/overview.md"
const maxSourceURLLength = 2048

// ValidateSourceURL verifies that raw is a safe HTTPS URL (or loopback HTTP URL)
// without embedded credentials, fragments, whitespace, or control characters.
func ValidateSourceURL(raw string) error {
	if raw == "" {
		return errors.New("rate source URL must not be empty")
	}
	if len(raw) > maxSourceURLLength {
		return fmt.Errorf("rate source URL exceeds maximum length of %d characters", maxSourceURLLength)
	}
	if !utf8.ValidString(raw) {
		return errors.New("rate source URL must be valid UTF-8")
	}
	if strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return errors.New("rate source URL must not contain whitespace or control characters")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("rate source URL is malformed: %w", err)
	}
	if parsed.User != nil {
		return errors.New("rate source URL must not include credentials")
	}
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return errors.New("rate source URL must not include a fragment")
	}
	host := parsed.Hostname()
	if host == "" || parsed.Opaque != "" {
		return errors.New("rate source URL must include a hostname")
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(host) {
			return nil
		}
		return errors.New("http rate source URL is only allowed for loopback hosts")
	default:
		return errors.New("rate source URL scheme must be https (or http for loopback hosts)")
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type ModelRate struct {
	Input     string          `json:"input"`
	Cached    string          `json:"cached"`
	Output    string          `json:"output"`
	Promotion *ModelPromotion `json:"promotion,omitempty"`
}

type ModelPromotion struct {
	StartsAt       time.Time `json:"starts_at"`
	EndsAt         time.Time `json:"ends_at"`
	OriginalInput  string    `json:"original_input"`
	OriginalCached string    `json:"original_cached"`
	OriginalOutput string    `json:"original_output"`
}

type PeakWindow struct {
	UTCOffsetMinutes int            `json:"utc_offset_minutes"`
	Weekdays         []time.Weekday `json:"weekdays"`
	StartMinute      int            `json:"start_minute"`
	EndMinute        int            `json:"end_minute"`
}

type Catalog struct {
	FormatVersion     int                  `json:"format_version"`
	Version           string               `json:"version"`
	Source            string               `json:"source"`
	DocumentSHA256    string               `json:"document_sha256"`
	UpdatedAt         time.Time            `json:"updated_at"`
	Unit              string               `json:"unit"`
	Divisor           int64                `json:"divisor"`
	Models            map[string]ModelRate `json:"models"`
	ToolRates         map[string]string    `json:"tool_rates"`
	Peak              PeakWindow           `json:"peak"`
	OffPeakMultiplier string               `json:"off_peak_multiplier"`
}

type Snapshot struct {
	Catalog       Catalog   `json:"catalog"`
	Bootstrap     bool      `json:"bootstrap"`
	LastCheckedAt time.Time `json:"last_checked_at,omitzero"`
	LastSuccessAt time.Time `json:"last_success_at,omitzero"`
	LastError     string    `json:"last_error,omitempty"`
}

var decimalPattern = regexp.MustCompile(`^(?:0|[1-9][0-9]*)(?:\.[0-9]+)?$`)
var modelPattern = regexp.MustCompile(`(?i)^glm-[0-9]+(?:\.[0-9]+)?(?:-[a-z0-9]+)*$`)
var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validDecimal(value string) bool {
	if len(value) > 80 || !decimalPattern.MatchString(value) {
		return false
	}
	n, ok := new(big.Rat).SetString(value)
	return ok && n.Sign() >= 0
}

func validateCatalog(c Catalog, persisted bool) error {
	if c.FormatVersion != 1 || c.Unit != "points" || c.Divisor <= 0 || c.Divisor > 1_000_000_000 || len(c.Models) == 0 {
		return errors.New("invalid GLM rate catalog format, unit or divisor")
	}
	if ValidateSourceURL(c.Source) != nil || c.Version == "" || c.UpdatedAt.IsZero() {
		return errors.New("GLM rate catalog provenance is missing")
	}
	if persisted && (!hashPattern.MatchString(c.DocumentSHA256) || c.Version != "glm-doc-"+c.DocumentSHA256) {
		return errors.New("GLM rate catalog document version is invalid")
	}
	for model, p := range c.Models {
		if !modelPattern.MatchString(model) || model != strings.ToLower(model) || !validDecimal(p.Input) || !validDecimal(p.Cached) || !validDecimal(p.Output) {
			return fmt.Errorf("invalid GLM model coefficients for %q", model)
		}
		if promotion := p.Promotion; promotion != nil {
			if promotion.StartsAt.IsZero() || !promotion.StartsAt.Before(promotion.EndsAt) || promotion.EndsAt.Sub(promotion.StartsAt) > 366*24*time.Hour ||
				!validDecimal(promotion.OriginalInput) || !validDecimal(promotion.OriginalCached) || !validDecimal(promotion.OriginalOutput) {
				return fmt.Errorf("invalid GLM model promotion for %q", model)
			}
		}
	}
	if len(c.ToolRates) != 3 {
		return errors.New("GLM tool coefficients are incomplete")
	}
	for _, tool := range []string{"mcp_search", "mcp_read", "mcp_repo"} {
		if !validDecimal(c.ToolRates[tool]) {
			return errors.New("GLM tool coefficient is missing or invalid")
		}
	}
	if !validDecimal(c.OffPeakMultiplier) {
		return errors.New("GLM off-peak multiplier is invalid")
	}
	multiplier, _ := new(big.Rat).SetString(c.OffPeakMultiplier)
	if multiplier.Sign() <= 0 || multiplier.Cmp(big.NewRat(1, 1)) > 0 {
		return errors.New("GLM off-peak multiplier is outside its range")
	}
	p := c.Peak
	if p.UTCOffsetMinutes < -14*60 || p.UTCOffsetMinutes > 14*60 || p.StartMinute < 0 || p.StartMinute >= p.EndMinute || p.EndMinute > 24*60 || len(p.Weekdays) == 0 {
		return errors.New("GLM peak window is invalid")
	}
	seen := map[time.Weekday]bool{}
	for _, day := range p.Weekdays {
		if day < time.Sunday || day > time.Saturday || seen[day] {
			return errors.New("GLM peak weekdays are invalid")
		}
		seen[day] = true
	}
	return nil
}

func cloneCatalog(c Catalog) Catalog {
	models := make(map[string]ModelRate, len(c.Models))
	for model, p := range c.Models {
		if p.Promotion != nil {
			promotion := *p.Promotion
			p.Promotion = &promotion
		}
		models[model] = p
	}
	tools := make(map[string]string, len(c.ToolRates))
	for tool, p := range c.ToolRates {
		tools[tool] = p
	}
	c.Models, c.ToolRates = models, tools
	c.Peak.Weekdays = append([]time.Weekday(nil), c.Peak.Weekdays...)
	return c
}

func bootstrapCatalog() Catalog {
	observedAt, _ := time.Parse("2006-01-02", strings.TrimPrefix(quotameter.CurrentRateVersion, "official-"))
	legacy := quotameter.Rates{Provider: "glm-coding-plan", Version: quotameter.CurrentRateVersion, DispatchAt: observedAt}
	_ = legacy.Freeze()
	c := Catalog{FormatVersion: 1, Version: legacy.Version, Source: DocumentURL, UpdatedAt: observedAt,
		Unit: "points", Models: map[string]ModelRate{}, ToolRates: legacy.ToolRates,
		Peak: PeakWindow{UTCOffsetMinutes: 8 * 60, Weekdays: []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}, StartMinute: 14 * 60, EndMinute: 18 * 60}}
	for key, p := range legacy.Catalog {
		c.Models[strings.TrimSuffix(key, ":standard")] = ModelRate{Input: p.Input, Cached: p.Cached, Output: p.Output}
		c.Divisor, c.OffPeakMultiplier = p.Divisor, p.Multiplier
	}
	return c
}

func catalogRates(c Catalog, at time.Time) quotameter.Rates {
	local := at.In(time.FixedZone("GLM tariff", c.Peak.UTCOffsetMinutes*60))
	multiplier := c.OffPeakMultiplier
	minute := local.Hour()*60 + local.Minute()
	for _, day := range c.Peak.Weekdays {
		if local.Weekday() == day && minute >= c.Peak.StartMinute && minute < c.Peak.EndMinute {
			multiplier = "1"
		}
	}
	r := quotameter.Rates{Provider: "glm-coding-plan", Version: c.Version, Source: c.Source, DispatchAt: at,
		Catalog: make(map[string]quotameter.Price, len(c.Models)), ToolRates: make(map[string]string, len(c.ToolRates))}
	for model, p := range c.Models {
		if promotion := p.Promotion; promotion != nil && (at.Before(promotion.StartsAt) || !at.Before(promotion.EndsAt)) {
			p.Input, p.Cached, p.Output = promotion.OriginalInput, promotion.OriginalCached, promotion.OriginalOutput
		}
		r.Catalog[model+":standard"] = quotameter.Price{Input: p.Input, Cached: p.Cached, Output: p.Output, Divisor: c.Divisor, Multiplier: multiplier}
	}
	for tool, rate := range c.ToolRates {
		r.ToolRates[tool] = rate
	}
	return r
}
