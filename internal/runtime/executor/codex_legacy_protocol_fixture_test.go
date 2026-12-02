package executor

import (
	"context"
	"net/http"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

// Legacy protocol fixtures exercise retained translators and transport helpers.
// They are test-only: production Execute entrypoints require verified Plan
// authorization or a bound monitored OAuth pool. Public accounting tests use
// the real constructors.
type legacyCodexProtocolFixture struct{ *CodexExecutor }

func (e *legacyCodexProtocolFixture) HttpRequest(ctx context.Context, a *coreauth.Auth, r *http.Request) (*http.Response, error) {
	return e.httpRequestLegacy(ctx, a, r)
}

func newLegacyCodexProtocolFixture(cfg *config.Config) *legacyCodexProtocolFixture {
	return &legacyCodexProtocolFixture{NewCodexExecutor(cfg)}
}
func (e *legacyCodexProtocolFixture) Execute(ctx context.Context, a *coreauth.Auth, r coreexecutor.Request, o coreexecutor.Options) (coreexecutor.Response, error) {
	return e.executeLegacyCodex(ctx, a, r, o)
}
func (e *legacyCodexProtocolFixture) ExecuteStream(ctx context.Context, a *coreauth.Auth, r coreexecutor.Request, o coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	return e.executeLegacyCodexStream(ctx, a, r, o)
}

type legacyCodexWebsocketProtocolFixture struct{ *CodexWebsocketsExecutor }

func (e *legacyCodexWebsocketProtocolFixture) HttpRequest(ctx context.Context, a *coreauth.Auth, r *http.Request) (*http.Response, error) {
	return e.CodexExecutor.httpRequestLegacy(ctx, a, r)
}

func newLegacyCodexWebsocketProtocolFixture(cfg *config.Config) *legacyCodexWebsocketProtocolFixture {
	return &legacyCodexWebsocketProtocolFixture{NewCodexWebsocketsExecutor(cfg)}
}
func (e *legacyCodexWebsocketProtocolFixture) Execute(ctx context.Context, a *coreauth.Auth, r coreexecutor.Request, o coreexecutor.Options) (coreexecutor.Response, error) {
	return e.executeLegacy(ctx, a, r, o)
}
func (e *legacyCodexWebsocketProtocolFixture) ExecuteStream(ctx context.Context, a *coreauth.Auth, r coreexecutor.Request, o coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	return e.executeStreamLegacy(ctx, a, r, o)
}

type legacyCodexAutoProtocolFixture struct{ *CodexAutoExecutor }

func (e *legacyCodexAutoProtocolFixture) HttpRequest(ctx context.Context, a *coreauth.Auth, r *http.Request) (*http.Response, error) {
	return e.httpExec.httpRequestLegacy(ctx, a, r)
}

func newLegacyCodexAutoProtocolFixture(cfg *config.Config) *legacyCodexAutoProtocolFixture {
	return &legacyCodexAutoProtocolFixture{NewCodexAutoExecutor(cfg)}
}
func (e *legacyCodexAutoProtocolFixture) Execute(ctx context.Context, a *coreauth.Auth, r coreexecutor.Request, o coreexecutor.Options) (coreexecutor.Response, error) {
	if coreexecutor.DownstreamWebsocket(ctx) && codexWebsocketsEnabled(a) {
		return e.wsExec.executeLegacy(ctx, a, r, o)
	}
	if coreexecutor.RequiredUpstreamWebsocket(ctx) {
		return coreexecutor.Response{}, coreexecutor.NewUpstreamWebsocketReplayRequiredError()
	}
	return e.httpExec.executeLegacyCodex(ctx, a, r, o)
}
func (e *legacyCodexAutoProtocolFixture) ExecuteStream(ctx context.Context, a *coreauth.Auth, r coreexecutor.Request, o coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	if coreexecutor.DownstreamWebsocket(ctx) && codexWebsocketsEnabled(a) {
		return e.wsExec.executeStreamLegacy(ctx, a, r, o)
	}
	if coreexecutor.RequiredUpstreamWebsocket(ctx) {
		return nil, coreexecutor.NewUpstreamWebsocketReplayRequiredError()
	}
	return e.httpExec.executeLegacyCodexStream(ctx, a, r, o)
}
