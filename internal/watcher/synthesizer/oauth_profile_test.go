package synthesizer

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func TestOAuthInstancePluginChildrenRetainSourceProfile(t *testing.T) {
	dir := t.TempDir()
	sourceID := coreauth.NewOAuthProviderID("gemini-cli", "source")
	shared := map[string]any{"access_token": "fixture"}
	ctx := &SynthesisContext{AuthDir: dir, Config: &config.Config{}, Now: time.Now(), PluginAuthParser: multiAuthParserFunc(func(context.Context, pluginapi.AuthParseRequest) ([]*coreauth.Auth, bool, error) {
		return []*coreauth.Auth{{ID: "first-project", Provider: "gemini-cli", Metadata: shared}, {ID: "second-project", Provider: "gemini-cli", Metadata: shared}}, true, nil
	})}
	raw := []byte(fmt.Sprintf(`{"type":"gemini-cli","provider_id":%q,"provider_name":"Company","provider_created_order":19,"provider_setup_pending":true,"prefix":"company"}`, sourceID))
	auths, err := SynthesizeAuthFile(ctx, filepath.Join(dir, "gemini.json"), raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(auths) != 2 {
		t.Fatalf("children = %d", len(auths))
	}
	for _, a := range auths {
		if a.OAuthProviderID() != sourceID || a.OAuthProviderName() != "Company" || a.OAuthProviderCreationOrder() != 19 || !a.OAuthProviderSetupPending() || a.Prefix != "company" {
			t.Fatalf("source profile lost: %+v", a)
		}
	}
	auths[0].Metadata["provider_name"] = "Changed"
	if auths[1].OAuthProviderName() != "Company" {
		t.Fatal("virtual children share mutable profile map")
	}
	if _, exists := shared["provider_id"]; exists {
		t.Fatal("plugin parser metadata mutated")
	}
}
