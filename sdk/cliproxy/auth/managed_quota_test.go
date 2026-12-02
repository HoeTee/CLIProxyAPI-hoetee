package auth

import (
	"testing"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

type unmeteredProviderFixture struct{ ProviderExecutor }

func TestManagedProviderCannotBypassIdentityOrAccountingContract(t *testing.T) {
	for _, provider := range []string{"codex", "deepseek", "glm-coding-plan", "openai-compatible-deepseek", "openai-compatible-glm-coding-plan"} {
		t.Run(provider, func(t *testing.T) {
			compatible := &mockCustomErrorExecutor{}
			if err := validateManagedQuotaExecutor(provider, compatible, cliproxyexecutor.Options{}); err == nil {
				t.Fatal("unattributed legacy request admitted")
			}
			opts := managedQuotaFixtureOptions(cliproxyexecutor.Options{})
			if err := validateManagedQuotaExecutor(provider, unmeteredProviderFixture{compatible}, opts); err == nil {
				t.Fatal("legacy executor omitted accounting")
			}
			if err := validateManagedQuotaExecutor(provider, compatible, opts); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := validateManagedQuotaExecutor("claude", unmeteredProviderFixture{}, cliproxyexecutor.Options{}); err != nil {
		t.Fatal("unrelated provider contract changed")
	}
}
