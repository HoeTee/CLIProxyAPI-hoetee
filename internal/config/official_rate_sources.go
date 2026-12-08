package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxOfficialRateSourceURLLength = 2048

// OfficialRateSourcesConfig overrides official pricing page URLs and the optional
// AI rate-parser helper endpoint. Empty fields use built-in defaults.
type OfficialRateSourcesConfig struct {
	CodexPersonal string `yaml:"codex-personal,omitempty" json:"codex-personal"`
	CodexBusiness string `yaml:"codex-business,omitempty" json:"codex-business"`
	DeepSeek      string `yaml:"deepseek,omitempty" json:"deepseek"`
	GLMCodingPlan string `yaml:"glm-coding-plan,omitempty" json:"glm-coding-plan"`
	ArkAgentPlan  string `yaml:"ark-agent-plan,omitempty" json:"ark-agent-plan"`
	ArkPAYG       string `yaml:"ark-payg,omitempty" json:"ark-payg"`
	ExtractorURL  string `yaml:"extractor-url,omitempty" json:"extractor-url"`
}

// Normalize returns a copy of OfficialRateSourcesConfig with surrounding whitespace trimmed on all fields.
func (c OfficialRateSourcesConfig) Normalize() OfficialRateSourcesConfig {
	return OfficialRateSourcesConfig{
		CodexPersonal: strings.TrimSpace(c.CodexPersonal),
		CodexBusiness: strings.TrimSpace(c.CodexBusiness),
		DeepSeek:      strings.TrimSpace(c.DeepSeek),
		GLMCodingPlan: strings.TrimSpace(c.GLMCodingPlan),
		ArkAgentPlan:  strings.TrimSpace(c.ArkAgentPlan),
		ArkPAYG:       strings.TrimSpace(c.ArkPAYG),
		ExtractorURL:  strings.TrimSpace(c.ExtractorURL),
	}
}

// Validate checks that every non-empty configured URL is safe and well-formed.
func (c OfficialRateSourcesConfig) Validate() error {
	fields := []struct {
		name  string
		value string
	}{
		{name: "codex-personal", value: c.CodexPersonal},
		{name: "codex-business", value: c.CodexBusiness},
		{name: "deepseek", value: c.DeepSeek},
		{name: "glm-coding-plan", value: c.GLMCodingPlan},
		{name: "ark-agent-plan", value: c.ArkAgentPlan},
		{name: "ark-payg", value: c.ArkPAYG},
		{name: "extractor-url", value: c.ExtractorURL},
	}
	for _, field := range fields {
		if field.value == "" {
			continue
		}
		if err := ValidateOfficialRateSourceURL(field.value); err != nil {
			return fmt.Errorf("official-rate-sources.%s: %w", field.name, err)
		}
	}
	return nil
}

// ProviderOverrides returns a map keyed by provider rate profile name containing trimmed URL values.
func (c OfficialRateSourcesConfig) ProviderOverrides() map[string]string {
	normalized := c.Normalize()
	return map[string]string{
		"codex-personal": normalized.CodexPersonal,
		"codex-business": normalized.CodexBusiness,
		"deepseek":       normalized.DeepSeek,
		"ark-agent-plan": normalized.ArkAgentPlan,
		"ark-payg":       normalized.ArkPAYG,
	}
}

// ValidateOfficialRateSourceURL verifies that raw is a safe HTTPS URL (or loopback HTTP URL)
// without embedded credentials, fragments, whitespace, or control characters.
func ValidateOfficialRateSourceURL(raw string) error {
	if raw == "" {
		return errors.New("URL must not be empty")
	}
	if len(raw) > maxOfficialRateSourceURLLength {
		return fmt.Errorf("URL exceeds maximum length of %d characters", maxOfficialRateSourceURLLength)
	}
	if !utf8.ValidString(raw) {
		return errors.New("URL must be valid UTF-8")
	}
	if strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return errors.New("URL must not contain whitespace or control characters")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("URL is malformed: %w", err)
	}
	if parsed.User != nil {
		return errors.New("URL must not include credentials")
	}
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return errors.New("URL must not include a fragment")
	}
	host := parsed.Hostname()
	if host == "" || parsed.Opaque != "" {
		return errors.New("URL must include a hostname")
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHostname(host) {
			return nil
		}
		return errors.New("http scheme is only allowed for loopback hosts")
	default:
		return errors.New("URL scheme must be https (or http for loopback hosts)")
	}
}

func isLoopbackHostname(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
