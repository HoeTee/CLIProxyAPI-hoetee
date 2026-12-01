package handlers

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/provideridentity"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
)

func TestClientModelVisibilityUsesOAuthInstanceOwnership(t *testing.T) {
	reg := registry.GetGlobalRegistry()
	first, second := provideridentity.New("claude", "first"), provideridentity.New("claude", "second")
	for _, entry := range []struct{ client, owner, model string }{{"visibility-first", first, "first-oauth-model"}, {"visibility-second", second, "second-oauth-model"}} {
		if err := reg.RegisterClientScoped(entry.client, "claude", entry.owner, []*registry.ModelInfo{{ID: entry.model}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { reg.UnregisterClient(entry.client) })
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("accessMetadata", map[string]string{sdkaccess.ClientProvidersMetadataKey: first})
	if !ClientCanSeeModel(ctx, "first-oauth-model") || ClientCanSeeModel(ctx, "second-oauth-model") {
		t.Fatal("model visibility did not isolate OAuth providers using the same protocol")
	}
}

func TestClientModelVisibilityUsesExactCodexPoolOwnership(t *testing.T) {
	reg := registry.GetGlobalRegistry()
	for _, owner := range []string{"codex", "codex-pool-first", "codex-pool-second"} {
		client := "visibility-" + owner
		if err := reg.RegisterClientScoped(client, "codex", owner, []*registry.ModelInfo{{ID: client}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { reg.UnregisterClient(client) })
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("accessMetadata", map[string]string{sdkaccess.ClientProvidersMetadataKey: "codex-pool-first"})
	if !ClientCanSeeModel(ctx, "visibility-codex-pool-first") || ClientCanSeeModel(ctx, "visibility-codex") || ClientCanSeeModel(ctx, "visibility-codex-pool-second") {
		t.Fatal("named Codex pool permission leaked another pool catalog")
	}
	ctx.Set("accessMetadata", map[string]string{sdkaccess.ClientProvidersMetadataKey: "codex"})
	if !ClientCanSeeModel(ctx, "visibility-codex") {
		t.Fatal("explicit legacy Codex permission lost root catalog")
	}
}
