package auth

import (
	"context"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

func TestProviderPrefixMapsRawModelAndPublicResponse(t *testing.T) {
	m := NewManager(nil, nil, nil)
	m.SetConfig(&config.Config{CodexKey: []config.CodexKey{{APIKey: "test", Prefix: "rewardee", Models: []config.CodexModel{{Name: "gpt-6.2-sol", Alias: "main"}}}}})
	a := &Auth{ID: "prefix-response", Provider: "codex", Prefix: "rewardee", Attributes: map[string]string{"api_key": "test"}}
	models, _, result, routing := m.preparedExecutionModelsWithAlias(a, "rewardee-main(high)")
	if len(models) != 1 || models[0] != "gpt-6.2-sol(high)" {
		t.Fatalf("upstream models = %v", models)
	}
	result = resolveAttemptAliasResult(routing, a, "rewardee-main(high)", models[0], result)
	resp := cliproxyexecutor.Response{Payload: []byte(`{"model":"gpt-6.2-sol","usage":{"total_tokens":7}}`)}
	rewriteForceMappedResponse(&resp, result)
	if !strings.Contains(string(resp.Payload), `"model":"rewardee-main(high)"`) || !strings.Contains(string(resp.Payload), `"total_tokens":7`) {
		t.Fatalf("response = %s", resp.Payload)
	}
	if got := rewriteModelForAuth("other-gpt-6.2-sol", a); got != "other-gpt-6.2-sol" {
		t.Fatalf("unrelated model changed: %s", got)
	}
}

func TestProviderPrefixRoundTripResponseAndStream(t *testing.T) {
	const provider = "public-prefix-fixture"
	const public = "rewardee-writer"
	m := NewManager(nil, nil, nil)
	m.SetConfig(&config.Config{})
	e := &forceMappingExecutor{id: provider}
	m.RegisterExecutor(e)
	a := &Auth{ID: "prefix-round-trip", Provider: provider, Prefix: "rewardee", Status: StatusActive}
	SetOAuthModelAliasesAttribute(a, []config.OAuthModelAlias{{Name: "gpt-6.2-sol", Alias: "writer"}})
	if _, err := m.Register(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	r := registry.GetGlobalRegistry()
	r.RegisterClient(a.ID, provider, []*registry.ModelInfo{{ID: public}})
	t.Cleanup(func() { r.UnregisterClient(a.ID) })
	response, err := m.Execute(context.Background(), []string{provider}, cliproxyexecutor.Request{Model: public}, cliproxyexecutor.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(response.Payload), `"model":"`+public+`"`) || len(e.ExecuteModels()) != 1 || e.ExecuteModels()[0] != "gpt-6.2-sol" {
		t.Fatalf("nonstream models=%v response=%s", e.ExecuteModels(), response.Payload)
	}
	stream, err := m.ExecuteStream(context.Background(), []string{provider}, cliproxyexecutor.Request{Model: public}, cliproxyexecutor.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var payload strings.Builder
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		payload.Write(chunk.Payload)
	}
	if !strings.Contains(payload.String(), public) || forceMappingPayloadLeaksUpstream(payload.String(), "gpt-6.2-sol") || len(e.StreamModels()) != 1 || e.StreamModels()[0] != "gpt-6.2-sol" {
		t.Fatalf("stream models=%v response=%s", e.StreamModels(), payload.String())
	}
}

func TestProviderPublishedRouteSurvivesRejectedRefresh(t *testing.T) {
	r := registry.GetGlobalRegistry()
	const id = "retained-route-namespace"
	r.RegisterClient(id, "fixture", []*registry.ModelInfo{{ID: "previous-main", RouteModelID: "main", MetadataModelID: "gpt-6.2-sol"}})
	t.Cleanup(func() { r.UnregisterClient(id) })
	a := &Auth{ID: id, Prefix: "new-prefix"}
	if got := rewriteModelForAuth("previous-main(high)", a); got != "main(high)" {
		t.Fatalf("published route lost after namespace refresh failed: %q", got)
	}
}

func TestUnprefixedAPIKeyAliasHidesRawResponse(t *testing.T) {
	m := NewManager(nil, nil, nil)
	m.SetConfig(&config.Config{GeminiKey: []config.GeminiKey{{APIKey: "fixture", Models: []config.GeminiModel{{Name: "raw", Alias: "writer"}}}}})
	a := &Auth{ID: "gemini-alias", Provider: "gemini", Attributes: map[string]string{"api_key": "fixture"}}
	models, _, result, routing := m.preparedExecutionModelsWithAlias(a, "writer")
	if len(models) != 1 || models[0] != "raw" {
		t.Fatal(models)
	}
	result = resolveAttemptAliasResult(routing, a, "writer", models[0], result)
	if !result.ForceMapping || result.OriginalAlias != "writer" {
		t.Fatal(result)
	}
}
