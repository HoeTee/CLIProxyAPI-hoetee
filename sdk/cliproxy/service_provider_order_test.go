package cliproxy

import (
	"testing"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
)

func TestProviderModelRegistrationUsesPersistentOrderAndStableFallback(t *testing.T) {
	cfg := &config.Config{}
	cfg.OpenAICompatibility = []internalconfig.OpenAICompatibility{{Name: "later", ProviderID: "later", CreatedOrder: 20}, {Name: "first", ProviderID: "first", CreatedOrder: 10}}
	s := &Service{cfg: cfg}
	auth := func(id, owner string) *coreauth.Auth {
		return &coreauth.Auth{ID: id, Provider: owner, Attributes: map[string]string{"compat_name": owner, "provider_key": owner}}
	}
	groups := s.modelRegistrationAuthGroups([]*coreauth.Auth{auth("unknown-z", "unknown-z"), auth("second-key", "first"), auth("later-key", "later"), auth("unknown-a", "unknown-a"), auth("first-key", "first")})
	want := []string{"first", "later", "unknown-a", "unknown-z"}
	if len(groups) != len(want) {
		t.Fatalf("groups = %+v", groups)
	}
	for i := range want {
		if groups[i].owner != want[i] {
			t.Fatalf("group %d owner = %q, want %q", i, groups[i].owner, want[i])
		}
	}
	if len(groups[0].auths) != 2 || groups[0].auths[0].ID != "first-key" || groups[0].auths[1].ID != "second-key" {
		t.Fatalf("provider key group was not stable: %+v", groups[0].auths)
	}
}
