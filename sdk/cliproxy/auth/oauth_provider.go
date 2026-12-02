package auth

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/provideridentity"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreusage "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
)

func NewOAuthProviderID(protocol, credentialID string) string {
	return provideridentity.New(protocol, credentialID)
}

func (a *Auth) OAuthProviderID() string {
	if a == nil || a.Metadata == nil || a.AuthKind() == AuthKindAPIKey {
		return ""
	}
	id, _ := a.Metadata["provider_id"].(string)
	id = strings.TrimSpace(id)
	if provideridentity.Valid(id) && provideridentity.Protocol(id) == provideridentity.NormalizeProtocol(a.Provider) {
		return id
	}
	if a.Provider == "codex" && (id == "codex" || strings.HasPrefix(id, "codex-pool-")) {
		return id
	}
	return ""
}

func (a *Auth) OAuthProviderName() string {
	if a == nil || a.Metadata == nil {
		return ""
	}
	name, _ := a.Metadata["provider_name"].(string)
	return strings.TrimSpace(name)
}

func (a *Auth) OAuthProviderCreationOrder() uint64 {
	if a == nil {
		return 0
	}
	value := a.Metadata["provider_created_order"]
	switch order := value.(type) {
	case uint64:
		return order
	case uint:
		return uint64(order)
	case int:
		if order > 0 {
			return uint64(order)
		}
	case int64:
		if order > 0 {
			return uint64(order)
		}
	case json.Number:
		parsed, _ := strconv.ParseUint(string(order), 10, 64)
		return parsed
	case float64:
		if order > 0 && order < 18446744073709551616 && float64(uint64(order)) == order {
			return uint64(order)
		}
	}
	return 0
}

func (a *Auth) OAuthProviderSetupPending() bool {
	if a == nil {
		return false
	}
	pending, _ := a.Metadata["provider_setup_pending"].(bool)
	return pending
}

func oauthProviderAllowed(allowed string, auth *Auth) bool {
	if auth == nil || auth.OAuthProviderSetupPending() {
		return false
	}
	if allowed == "" {
		return true
	}
	if id := auth.OAuthProviderID(); id != "" {
		return sdkaccess.ClientExplicitlyAllowsProvider(allowed, id) || sdkaccess.ClientExplicitlyAllowsProvider(allowed, auth.Provider)
	}
	for candidate := range strings.SplitSeq(allowed, ",") {
		if protocol := provideridentity.Protocol(strings.TrimSpace(candidate)); protocol != "" && protocol == provideridentity.NormalizeProtocol(auth.Provider) {
			return sdkaccess.ClientExplicitlyAllowsProvider(allowed, auth.Provider)
		}
	}
	return true
}

func withOAuthProviderHistory(ctx context.Context, auth *Auth) context.Context {
	instance := ""
	if id := auth.OAuthProviderID(); provideridentity.Valid(id) {
		instance = id
	}
	return coreusage.WithHistoryProviderInstance(ctx, instance)
}
