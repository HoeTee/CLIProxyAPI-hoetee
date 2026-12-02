package auth

import (
	"context"
	"slices"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
)

func TestCompatibilityOperationsFilterAliasPool(t *testing.T) {
	ctx := context.Background()
	const provider = "openai-compatible-operation-fixture"
	const public = "work-shared-model"
	m := NewManager(nil, nil, nil)
	entry := config.OpenAICompatibility{
		Name: "operation-fixture", Prefix: "work", BaseURL: "https://fixture.invalid",
		Models: []config.OpenAICompatibilityModel{
			{Name: "chat-upstream", Alias: "shared-model"},
			{Name: "generate-upstream", Alias: "shared-model", Operations: []config.ModelOperation{config.OperationImageGeneration}},
			{Name: "edit-upstream", Alias: "shared-model", Operations: []config.ModelOperation{config.OperationImageEdit}},
			{Name: "legacy-image-upstream", Alias: "legacy", Image: true},
		},
	}
	m.SetConfig(&config.Config{OpenAICompatibility: []config.OpenAICompatibility{entry}})
	executor := &forceMappingExecutor{id: provider}
	m.RegisterExecutor(executor)
	credential := &Auth{ID: "operation-fixture-key", Provider: provider, Prefix: "work", Status: StatusActive, Attributes: map[string]string{
		"source": "config:operation-fixture", "api_key": "fixture-key", "compat_name": entry.Name, "provider_key": provider,
	}}
	reg := registry.GetGlobalRegistry()
	reg.RegisterClient(credential.ID, provider, []*registry.ModelInfo{{ID: public}, {ID: "work-legacy"}})
	t.Cleanup(func() { reg.UnregisterClient(credential.ID) })
	if _, err := m.Register(ctx, credential); err != nil {
		t.Fatal(err)
	}
	for _, input := range []struct{ model, format, path, want string }{
		{public, "openai", "/v1/chat/completions", "chat-upstream"},
		{public, "openai-image", "/v1/images/generations", "generate-upstream"},
		{public, "openai-image", "/v1/images/edits", "edit-upstream"},
		{"work-legacy", "openai-image", "/v1/images/edits", "legacy-image-upstream"},
		{"work-legacy", "openai-image", "/v1/images/generations", "legacy-image-upstream"},
	} {
		options := cliproxyexecutor.Options{
			SourceFormat: translator.FromString(input.format),
			Metadata:     map[string]any{cliproxyexecutor.RequestPathMetadataKey: input.path},
		}
		if _, err := m.Execute(ctx, []string{provider}, cliproxyexecutor.Request{Model: input.model}, options); err != nil {
			t.Fatal(err)
		}
		if got := executor.ExecuteModels(); !slices.Equal(got[len(got)-1:], []string{input.want}) {
			t.Fatalf("%s dispatched %v instead of %s", input.path, got, input.want)
		}
	}
}
