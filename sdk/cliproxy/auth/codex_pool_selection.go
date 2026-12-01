package auth

import (
	"context"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

type codexPoolEligibilityKey struct{}
type codexPoolEligibility struct {
	cfg      *config.Config
	clientID string
}

func (e *codexPoolEligibility) denial(auth *Auth) string {
	if auth.Provider != "codex" {
		return ""
	}
	account := auth.ID
	if auth.Attributes["quota_account_id"] != "" {
		account = auth.Attributes["quota_account_id"]
	}
	return e.cfg.CodexClientAccountDenial(e.clientID, account)
}

func (m *Manager) withCodexPoolEligibility(ctx context.Context, opts cliproxyexecutor.Options) context.Context {
	cfg := m.runtimeConfigSnapshot()
	if cfg == nil || cfg.Home.Enabled {
		return ctx
	}
	pools, err := cfg.CodexPools()
	root, rootErr := cfg.QuotaPolicy("codex")
	if err != nil || (len(pools) == 0 && (rootErr != nil || !root.Enabled || root.AccountID == "")) {
		return ctx
	}
	id, _ := opts.Metadata[cliproxyexecutor.ClientIDMetadataKey].(string)
	return context.WithValue(ctx, codexPoolEligibilityKey{}, &codexPoolEligibility{cfg: cfg, clientID: id})
}
