package auth

import (
	"reflect"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestResolveExecutionModelNamesInspectsAliasesWithoutRotating(t *testing.T) {
	manager := NewManager(nil, nil, nil)
	cfg := &config.Config{OpenAICompatibility: []config.OpenAICompatibility{{Name: "glm-coding-plan", Models: []config.OpenAICompatibilityModel{
		{Name: "glm-5.3", Alias: "team-glm"}, {Name: "glm-5.3-flash", Alias: "team-glm"},
	}}}}
	manager.SetConfig(cfg)
	credential := &Auth{ID: "pure-model-inspection", Provider: "openai-compatible-glm-coding-plan", Prefix: "team",
		Attributes: map[string]string{"api_key": "isolated-inspection-key", "compat_name": "glm-coding-plan", "provider_key": "openai-compatible-glm-coding-plan"}}
	first := manager.ResolveExecutionModel(credential, "team-team-glm")
	names := manager.ResolveExecutionModelNames(credential, "team-team-glm")
	if !reflect.DeepEqual(names, []string{"glm-5.3", "glm-5.3-flash"}) {
		t.Fatalf("incorrect canonical pool: %v", names)
	}
	next := manager.ResolveExecutionModel(credential, "team-team-glm")
	if first == next || first != "glm-5.3" || next != "glm-5.3-flash" {
		t.Fatalf("inspection changed execution rotation: first=%q next=%q", first, next)
	}
	if names := manager.ResolveExecutionModelNames(credential, "team-literal-model"); !reflect.DeepEqual(names, []string{"literal-model"}) {
		t.Fatalf("literal prefix was not stripped: %v", names)
	}
}

func TestResolveExecutionModelNamesUsesSelectedConfigIndex(t *testing.T) {
	manager := NewManager(nil, nil, nil)
	manager.SetConfig(&config.Config{OpenAICompatibility: []config.OpenAICompatibility{
		{Name: "glm-coding-plan", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3", Alias: "shared"}}},
		{Name: "glm-coding-plan", Models: []config.OpenAICompatibilityModel{{Name: "glm-5.3-flash", Alias: "shared"}}},
	}})
	credential := &Auth{ID: "selected-config", Provider: "openai-compatible-glm-coding-plan",
		Attributes: map[string]string{"api_key": "isolated-inspection-key", "source": "config:glm-coding-plan[local-test]", "config_index": "1", "compat_name": "glm-coding-plan", "provider_key": "openai-compatible-glm-coding-plan"}}
	if names := manager.ResolveExecutionModelNames(credential, "shared"); !reflect.DeepEqual(names, []string{"glm-5.3-flash"}) {
		t.Fatalf("inspection used another credential's model configuration: %v", names)
	}
}
