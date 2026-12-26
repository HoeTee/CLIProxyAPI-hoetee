package auth

import "strings"

// RestoreOAuthSourceProfile copies the gateway-managed profile onto a
// credential decoded by a provider plugin.
func RestoreOAuthSourceProfile(credential *Auth, source map[string]any) {
	if credential.Metadata == nil {
		credential.Metadata = make(map[string]any)
	}
	if prefix, ok := source["prefix"].(string); ok {
		credential.Prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	}
	delete(credential.Metadata, "model_aliases")
	delete(credential.Metadata, "model-aliases")
	for _, key := range []string{
		"provider_id", "provider_name", "provider_created_order", "provider_setup_pending",
		"oauth_provider", "excluded_models", "excluded-models", "selected_models", "selected-models", "model_aliases", "model-aliases",
	} {
		if value, exists := source[key]; exists {
			credential.Metadata[key] = value
		}
	}
	SetOAuthModelAliasesAttribute(credential, ExtractModelAliases(source))
}
