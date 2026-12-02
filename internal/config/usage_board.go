package config

// UsageBoardConfig holds the provider allowlist. A missing block is migrated
// once from the installed providers. A present empty list denies all providers.
type UsageBoardConfig struct {
	Providers map[string]bool `yaml:"providers" json:"providers"`
}
