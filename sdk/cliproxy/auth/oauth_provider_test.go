package auth

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
)

func TestOAuthInstancePermissionRoutesOnlyItsCredential(t *testing.T) {
	manager := NewManager(nil, nil, nil)
	manager.SetConfig(&config.Config{})
	executor := &forceMappingExecutor{id: "claude"}
	manager.RegisterExecutor(executor)
	first := &Auth{ID: "instance-permission-first", Provider: "claude", Prefix: "first", Status: StatusActive,
		Metadata: map[string]any{"provider_id": NewOAuthProviderID("claude", "first"), "provider_name": "First workspace", "access_token": "fixture-token"}}
	second := &Auth{ID: "instance-permission-second", Provider: "claude", Prefix: "second", Status: StatusActive,
		Metadata: map[string]any{"provider_id": NewOAuthProviderID("claude", "second"), "provider_name": "Second workspace", "access_token": "fixture-token"}}
	for _, auth := range []*Auth{first, second} {
		if _, err := manager.Register(context.Background(), auth); err != nil {
			t.Fatal(err)
		}
		if err := registry.GetGlobalRegistry().RegisterClientScoped(auth.ID, auth.Provider, auth.OAuthProviderID(), []*registry.ModelInfo{{ID: auth.Prefix + "-gpt-6.2-sol"}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(auth.ID) })
	}
	opts := cliproxyexecutor.Options{Metadata: map[string]any{sdkaccess.ClientProvidersMetadataKey: first.OAuthProviderID()}}
	response, err := manager.Execute(context.Background(), []string{"claude"}, cliproxyexecutor.Request{Model: "first-gpt-6.2-sol"}, opts)
	if err != nil || !strings.Contains(string(response.Payload), "first-gpt-6.2-sol") {
		t.Fatalf("allowed OAuth instance could not execute: %v %s", err, response.Payload)
	}
	if _, err := manager.Execute(context.Background(), []string{"claude"}, cliproxyexecutor.Request{Model: "second-gpt-6.2-sol"}, opts); err == nil {
		t.Fatal("same-protocol OAuth instance bypassed the selected instance permission")
	}
	if got := executor.ExecuteModels(); len(got) != 1 || got[0] != "gpt-6.2-sol" {
		t.Fatalf("execution leaked into another instance or retained the public prefix: %v", got)
	}
	stream, err := manager.ExecuteStream(context.Background(), []string{"claude"}, cliproxyexecutor.Request{Model: "first-gpt-6.2-sol"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	for chunk := range stream.Chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
	}
	if got := executor.StreamModels(); len(got) != 1 || got[0] != "gpt-6.2-sol" {
		t.Fatalf("stream did not resolve the instance prefix: %v", got)
	}
}

func TestOAuthInstanceIdentitySurvivesMetadataRefresh(t *testing.T) {
	id := NewOAuthProviderID("gemini-cli", "saved-credential")
	auth := &Auth{Provider: "gemini-cli", Metadata: map[string]any{"provider_id": id, "provider_name": "Original", "access_token": "old"}}
	refreshed := &Auth{Provider: "gemini-cli", Metadata: map[string]any{"access_token": "new"}}
	MergeExistingAuthMetadata(refreshed, auth.Metadata)
	refreshed.Metadata["provider_name"] = "Renamed"
	if refreshed.OAuthProviderID() != id || refreshed.OAuthProviderName() != "Renamed" || refreshed.Provider != "gemini-cli" {
		t.Fatal("refresh or rename changed the provider identity or executor protocol")
	}
	refreshed.Provider = "claude"
	if refreshed.OAuthProviderID() != "" {
		t.Fatal("instance from another protocol was accepted")
	}
}

func TestOAuthInstanceCreationOrderFromPersistedMetadata(t *testing.T) {
	for _, value := range []any{uint64(12), uint(12), int(12), int64(12), float64(12), json.Number("12")} {
		a := &Auth{Metadata: map[string]any{"provider_created_order": value}}
		if got := a.OAuthProviderCreationOrder(); got != 12 {
			t.Fatalf("order for %T = %d", value, got)
		}
	}
	for _, value := range []any{float64(1.2), float64(-2), json.Number("-1"), "invalid", nil} {
		a := &Auth{Metadata: map[string]any{"provider_created_order": value}}
		if got := a.OAuthProviderCreationOrder(); got != 0 {
			t.Fatalf("invalid order for %v = %d", value, got)
		}
	}
}
