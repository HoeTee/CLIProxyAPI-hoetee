package glmrates

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const extractorAPIKeyEnv = "DEEPSEEK_EXTRACTOR_API_KEY"
const extractorModelEnv = "DEEPSEEK_EXTRACTOR_MODEL"
const extractorURLEnv = "DEEPSEEK_EXTRACTOR_URL"
const defaultExtractorModel = "deepseek-flash"
const DefaultExtractorURL = deepSeekExtractionURL

var extractorModelPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

type extractorConfig struct {
	enabled bool
	model   string
	apiKey  string
}

// LoadDeepSeekExtractionConfig reads the shared extraction settings from the environment.
func LoadDeepSeekExtractionConfig() (apiKey, model string, enabled bool, err error) {
	cfg, err := loadExtractorConfig()
	return cfg.apiKey, cfg.model, cfg.enabled, err
}

// LoadDeepSeekExtractionURL returns the configured AI rate-parser endpoint URL from
// DEEPSEEK_EXTRACTOR_URL if set, or DefaultExtractorURL otherwise.
func LoadDeepSeekExtractionURL() (string, error) {
	raw := strings.TrimSpace(os.Getenv(extractorURLEnv))
	if raw == "" {
		return DefaultExtractorURL, nil
	}
	if err := ValidateSourceURL(raw); err != nil {
		return "", errors.New("GLM rate extractor URL configuration is invalid")
	}
	return raw, nil
}

func loadExtractorConfig() (extractorConfig, error) {
	key := strings.TrimSpace(os.Getenv(extractorAPIKeyEnv))
	if key == "" {
		return extractorConfig{}, nil
	}
	model := strings.TrimSpace(os.Getenv(extractorModelEnv))
	if model == "" {
		model = defaultExtractorModel
	}
	if !extractorModelPattern.MatchString(model) {
		return extractorConfig{}, errors.New("GLM rate extractor configuration is invalid")
	}
	if !utf8.ValidString(key) || len(key) > 512 || strings.ContainsFunc(key, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return extractorConfig{}, errors.New("GLM rate extractor requires a valid API key")
	}
	return extractorConfig{apiKey: key, model: model, enabled: true}, nil
}
