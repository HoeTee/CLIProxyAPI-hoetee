package auth

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

// CanonicalCredentialMetadataKey returns the canonical snake_case name for
// credential metadata keys that previously also accepted config-style aliases.
func CanonicalCredentialMetadataKey(key string) string {
	switch key {
	case "api-key":
		return "api_key"
	case "base-url":
		return "base_url"
	case "disable-cooling":
		return "disable_cooling"
	case "excluded-models":
		return "excluded_models"
	case "fingerprint-profile":
		return "fingerprint_profile"
	case "model-aliases":
		return "model_aliases"
	case "proxy-url":
		return "proxy_url"
	case "request-retry":
		return "request_retry"
	case "request-scoped-errors":
		return "request_scoped_errors"
	case "selected-models":
		return "selected_models"
	case "tool-prefix-disabled":
		return "tool_prefix_disabled"
	default:
		return key
	}
}

// ValidateSelectedModelID trims and validates one model ID for selected_models.
// Commas, whitespace, and control characters are rejected to prevent
// Metadata/Attributes serialization drift or invalid registry identifiers.
func ValidateSelectedModelID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("selected_models entries must be non-empty model IDs")
	}
	if len(trimmed) > 128 {
		return "", errors.New("selected_models entry exceeds 128 characters")
	}
	for _, r := range trimmed {
		if r == ',' || unicode.IsSpace(r) || r < 0x20 || r == 0x7f {
			return "", errors.New("selected_models entries cannot contain commas, whitespace, or control characters")
		}
	}
	return trimmed, nil
}

// ExtractSelectedModels reads per-account selected model IDs from auth metadata,
// trimming whitespace and deduplicating case-insensitively while preserving order.
func ExtractSelectedModels(metadata map[string]any) []string {
	if metadata == nil {
		return nil
	}
	raw, ok := metadata["selected_models"]
	if !ok {
		raw, ok = metadata["selected-models"]
	}
	if !ok || raw == nil {
		return nil
	}
	var items []string
	switch v := raw.(type) {
	case []string:
		items = v
	case []any:
		items = make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				items = append(items, s)
			}
		}
	default:
		return nil
	}
	return NormalizeModelSelection(items)
}

// NormalizeModelSelection validates, trims, and deduplicates model IDs
// case-insensitively while preserving order. Invalid entries are skipped.
func NormalizeModelSelection(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		trimmed, err := ValidateSelectedModelID(item)
		if err != nil {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SelectedModelsFromAuth returns the effective per-account selected models from
// attributes (preferred) or metadata.
func SelectedModelsFromAuth(a *Auth) []string {
	if a == nil {
		return nil
	}
	if a.Attributes != nil {
		if raw, ok := a.Attributes["selected_models"]; ok {
			if strings.TrimSpace(raw) == "" {
				return nil
			}
			return NormalizeModelSelection(strings.Split(raw, ","))
		}
	}
	return ExtractSelectedModels(a.Metadata)
}

// NormalizeCredentialMetadata rewrites recognized legacy keys to their
// canonical snake_case names. An explicitly present canonical value wins.
func NormalizeCredentialMetadata(metadata map[string]any) {
	for key, value := range metadata {
		canonical := CanonicalCredentialMetadataKey(key)
		if canonical == key {
			continue
		}
		if _, exists := metadata[canonical]; !exists {
			metadata[canonical] = value
		}
		delete(metadata, key)
	}
}

// ExtractModelAliases reads both credential spellings, preferring the canonical key.
func ExtractModelAliases(metadata map[string]any) []config.OAuthModelAlias {
	raw, ok := metadata["model_aliases"]
	if !ok {
		raw = metadata["model-aliases"]
	}
	if raw == nil {
		return nil
	}
	data, err := json.Marshal(raw)
	var entries []config.OAuthModelAlias
	if err != nil || json.Unmarshal(data, &entries) != nil {
		return nil
	}
	return config.CredentialModelAliases(entries)
}
