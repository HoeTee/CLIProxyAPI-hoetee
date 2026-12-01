package executor

import "github.com/router-for-me/CLIProxyAPI/v7/internal/config"

// These constructors exist only in the executor test binary. External legacy
// protocol tests can cover retained helpers without exposing a production bypass.
func NewLegacyTestCodexExecutor(cfg *config.Config) *legacyCodexProtocolFixture {
	return newLegacyCodexProtocolFixture(cfg)
}
func NewLegacyTestCodexWebsocketsExecutor(cfg *config.Config) *legacyCodexWebsocketProtocolFixture {
	return newLegacyCodexWebsocketProtocolFixture(cfg)
}
func NewLegacyTestCodexAutoExecutor(cfg *config.Config) *legacyCodexAutoProtocolFixture {
	return newLegacyCodexAutoProtocolFixture(cfg)
}
