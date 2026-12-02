package access

import (
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/provideridentity"
)

const ClientProvidersMetadataKey = "client_allowed_providers"

// ClientAllowsProvider compares a runtime provider with the client's configured provider IDs.
func ClientAllowsProvider(allowed, provider string) bool {
	if allowed == "" {
		return true
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	switch provider {
	case "openai-compatible-deepseek":
		provider = "deepseek"
	case "openai-compatible-glm-coding-plan":
		provider = "glm-coding-plan"
	}
	for candidate := range strings.SplitSeq(allowed, ",") {
		if provider == "codex" && strings.HasPrefix(candidate, "codex-pool-") {
			return true
		}
		if candidate == provider {
			return true
		}
	}
	return false
}

// ClientAllowsProtocol is the coarse executor filter; credential selection still checks the exact instance.
func ClientAllowsProtocol(allowed, protocol string) bool {
	if ClientAllowsProvider(allowed, protocol) {
		return true
	}
	for candidate := range strings.SplitSeq(allowed, ",") {
		if instanceProtocol := provideridentity.Protocol(strings.TrimSpace(candidate)); instanceProtocol != "" && instanceProtocol == provideridentity.NormalizeProtocol(protocol) {
			return true
		}
	}
	return false
}

func ClientExplicitlyAllowsProvider(allowed, provider string) bool {
	if allowed == "" {
		return true
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	for candidate := range strings.SplitSeq(allowed, ",") {
		if strings.ToLower(strings.TrimSpace(candidate)) == provider {
			return true
		}
	}
	return false
}
