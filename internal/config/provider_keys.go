package config

import (
	"strings"
)

func (cfg *Config) ValidateOpenAICompatibilityNames() error {
	if err := cfg.ValidateCompatibilityOperations(); err != nil {
		return err
	}
	return cfg.ValidateProviderNamespaces()
}

// ProviderKey remains stable when a configured provider is renamed.
func (p OpenAICompatibility) ProviderKey() string {
	if p.ProviderID != "" {
		return p.ProviderID
	}
	return OpenAICompatibleProviderKey(p.Name)
}

const openAICompatibleProviderPrefix = "openai-compatible-"

// OpenAICompatibleProviderKey returns the routing key for a configured OpenAI-compatible provider.
func OpenAICompatibleProviderKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return "openai-compatibility"
	}
	if name == "openai-compatibility" || strings.HasPrefix(name, openAICompatibleProviderPrefix) {
		return name
	}
	return openAICompatibleProviderPrefix + name
}
