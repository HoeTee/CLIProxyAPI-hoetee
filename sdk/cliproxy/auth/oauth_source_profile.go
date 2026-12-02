package auth

// RestoreOAuthSourceProfile copies the gateway-managed profile onto a
// credential decoded by a provider plugin.
func RestoreOAuthSourceProfile(credential *Auth, source map[string]any) {
	if credential.Metadata == nil {
		credential.Metadata = make(map[string]any)
	}
	for _, key := range []string{
		"provider_id", "provider_name", "provider_created_order", "provider_setup_pending",
		"oauth_provider", "excluded_models", "excluded-models",
	} {
		if value, exists := source[key]; exists {
			credential.Metadata[key] = value
		}
	}
}
