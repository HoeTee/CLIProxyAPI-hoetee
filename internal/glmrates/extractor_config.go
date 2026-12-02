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
const defaultExtractorModel = "deepseek-flash"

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
