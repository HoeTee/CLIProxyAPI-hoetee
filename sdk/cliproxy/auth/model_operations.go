package auth

import (
	"context"
	"slices"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

type modelOperationKey struct{}
type modelOperationCheck func(*Auth, string) bool

func (m *Manager) withModelOperation(ctx context.Context, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) context.Context {
	if m.HomeEnabled() {
		return ctx
	}
	operation := config.CompatibilityRequestOperation(opts.SourceFormat.String(),
		stringMetadataValue(opts.Metadata, cliproxyexecutor.RequestPathMetadataKey))
	legacy := operation == config.OperationChat || operation == config.OperationImageGeneration || operation == config.OperationImageEdit
	route := authSelectionModelFromOptions(opts, req.Model)
	check := modelOperationCheck(func(auth *Auth, upstream string) bool {
		if !isConfiguredOpenAICompatAuth(auth) {
			return legacy
		}
		entry := resolveOpenAICompatConfigForAuth(m.loadAPIKeyModelRouting().config, auth, auth.Attributes["provider_key"], auth.Attributes["compat_name"])
		if entry == nil {
			return legacy && auth.AuthSourceKind() != AuthSourceConfig
		}
		if len(entry.Models) == 0 {
			return entry.ArkPlan == nil && entry.ArkPAYG == nil && operation == config.OperationChat
		}
		model := rewriteModelForAuth(route, auth)
		_, keys := modelAliasLookupCandidates(model)
		for _, configured := range entry.Models {
			if !configured.SupportsOperation(operation) {
				continue
			}
			if upstream != "" && !strings.EqualFold(upstream, configured.Name) && !configuredUpstreamFallbackMatches(configured.Name, upstream) {
				continue
			}
			for _, key := range keys {
				if strings.EqualFold(key, configured.Alias) || strings.EqualFold(key, configured.Name) {
					return true
				}
			}
		}
		return false
	})
	return context.WithValue(ctx, modelOperationKey{}, check)
}

func (m *Manager) preparedExecutionModelsForOperation(ctx context.Context, auth *Auth, route string) ([]string, bool, OAuthModelAliasResult, *apiKeyModelRoutingSnapshot) {
	models, pooled, alias, routing := m.preparedExecutionModelsWithAlias(auth, route)
	if check := modelOperationFromContext(ctx); check != nil {
		models = slices.DeleteFunc(models, func(model string) bool { return !check(auth, model) })
	}
	return models, pooled, alias, routing
}

func modelOperationFromContext(ctx context.Context) modelOperationCheck {
	if ctx != nil {
		check, _ := ctx.Value(modelOperationKey{}).(modelOperationCheck)
		return check
	}
	return nil
}
