package management

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestProviderOverviewModelOperations(t *testing.T) {
	const (
		arkProviderID    = "openai-compatible-ark-ops"
		paygProviderID   = "openai-compatible-ark-payg-ops"
		compatProviderID = "openai-compatible-generic-ops"
		arkAuthID        = "overview-ops-ark-auth"
		paygAuthID       = "overview-ops-payg-auth"
		compatAuthID     = "overview-ops-compat-auth"
	)

	cfg := &config.Config{
		OpenAICompatibility: []config.OpenAICompatibility{
			{
				Name:       "Ark Plan Ops",
				ProviderID: arkProviderID,
				Protocol:   arkplan.Protocol,
				BaseURL:    "https://ark.cn-beijing.volces.com/api/plan/v3",
				Prefix:     "ark",
				Models: []config.OpenAICompatibilityModel{
					{Name: "doubao-seed-2-0-pro", Alias: "chat-pro", Operations: []config.ModelOperation{config.OperationChat}},
					{Name: "doubao-embedding-vision", Operations: []config.ModelOperation{config.OperationEmbeddings}},
					{Name: "doubao-embedding-vision", Operations: []config.ModelOperation{config.OperationMultimodalEmbeddings}},
					{Name: "doubao-seedream-4-5", Operations: []config.ModelOperation{config.OperationImageGeneration}},
					{Name: "doubao-seedance-2.0", Operations: []config.ModelOperation{config.OperationVideoGeneration}},
					{Name: "doubao-seed-tts-2.0", Alias: "voice-tts", Operations: []config.ModelOperation{config.OperationSpeech}},
					{Name: "doubao-seed-asr-2.0", Alias: "voice-asr", Operations: []config.ModelOperation{config.OperationTranscription}},
					{Name: "doubao-seed-asr-2.0", Alias: "voice-asr", Operations: []config.ModelOperation{config.OperationRealtimeAudio}},
					{Name: "doubao-seed-asr-2.0", Alias: "paused-asr", Disabled: true, Operations: []config.ModelOperation{config.OperationTranscription}},
				},
			},
			{
				Name:       "Ark PAYG Ops",
				ProviderID: paygProviderID,
				Protocol:   arkplan.EmbeddingProtocol,
				BaseURL:    arkplan.EmbeddingBaseURL,
				Models: []config.OpenAICompatibilityModel{
					{Name: arkplan.EmbeddingModel, Alias: "payg-embed", Operations: []config.ModelOperation{config.OperationEmbeddings}},
				},
			},
			{
				Name:       "Generic Compat Ops",
				ProviderID: compatProviderID,
				BaseURL:    "https://compat.example.invalid/v1",
				Models: []config.OpenAICompatibilityModel{
					{Name: "gpt-chat"},
					{Name: "gpt-image-1", Alias: "legacy-image", Image: true},
				},
			},
		},
	}

	manager := coreauth.NewManager(nil, nil, nil)
	for _, auth := range []*coreauth.Auth{
		{
			ID:       arkAuthID,
			Provider: arkProviderID,
			Prefix:   "ark",
			Status:   coreauth.StatusActive,
			Attributes: map[string]string{
				"compat_name":  "Ark Plan Ops",
				"provider_key": arkProviderID,
				"config_index": "0",
			},
		},
		{
			ID:       paygAuthID,
			Provider: paygProviderID,
			Status:   coreauth.StatusActive,
			Attributes: map[string]string{
				"compat_name":  "Ark PAYG Ops",
				"provider_key": paygProviderID,
				"config_index": "1",
			},
		},
		{
			ID:       compatAuthID,
			Provider: compatProviderID,
			Status:   coreauth.StatusActive,
			Attributes: map[string]string{
				"compat_name":  "Generic Compat Ops",
				"provider_key": compatProviderID,
				"config_index": "2",
			},
		},
	} {
		if _, err := manager.Register(t.Context(), auth); err != nil {
			t.Fatal(err)
		}
	}

	reg := registry.GetGlobalRegistry()
	reg.RegisterClient(arkAuthID, arkProviderID, []*registry.ModelInfo{
		{ID: "ark-chat-pro", MetadataModelID: "doubao-seed-2-0-pro", RouteModelID: "chat-pro"},
		{ID: "ark/doubao-embedding-vision", MetadataModelID: "doubao-embedding-vision"},
		{ID: "ark-doubao-seedream-4-5", MetadataModelID: "doubao-seedream-4-5", RouteModelID: "doubao-seedream-4-5"},
		{ID: "ark-doubao-seedance-2.0"},
		{ID: "ark-voice-tts", MetadataModelID: "doubao-seed-tts-2.0", RouteModelID: "voice-tts"},
		{ID: "ark-voice-asr", MetadataModelID: "doubao-seed-asr-2.0", RouteModelID: "voice-asr"},
	})
	reg.RegisterClient(paygAuthID, paygProviderID, []*registry.ModelInfo{
		{ID: "payg-embed"},
	})
	reg.RegisterClient(compatAuthID, compatProviderID, []*registry.ModelInfo{
		{ID: "gpt-chat", MetadataModelID: "gpt-chat"},
		{ID: "legacy-image", MetadataModelID: "gpt-image-1", Type: registry.OpenAIImageModelType},
	})
	t.Cleanup(func() {
		reg.UnregisterClient(arkAuthID)
		reg.UnregisterClient(paygAuthID)
		reg.UnregisterClient(compatAuthID)
	})

	h := NewHandlerWithoutConfigFilePath(cfg, manager)
	router := gin.New()
	router.GET("/provider-overview", h.GetProviderOverview)
	response := policyCall(t, router, http.MethodGet, "/provider-overview", "", http.StatusOK)

	var providers []overviewProvider
	if err := json.Unmarshal(response["providers"], &providers); err != nil {
		t.Fatal(err)
	}

	routesByProvider := make(map[string]map[string]overviewModelRoute)
	for _, provider := range providers {
		routes := make(map[string]overviewModelRoute)
		for _, cred := range provider.Credentials {
			for _, route := range cred.ModelRoutes {
				routes[route.Public] = route
			}
		}
		routesByProvider[provider.ID] = routes
	}

	wantArk := map[string]overviewModelRoute{
		"ark-chat-pro":                {Upstream: "doubao-seed-2-0-pro", Public: "ark-chat-pro", Operations: []string{"chat"}},
		"ark/doubao-embedding-vision": {Upstream: "doubao-embedding-vision", Public: "ark/doubao-embedding-vision", Operations: []string{"embeddings", "multimodal-embeddings"}},
		"ark-doubao-seedream-4-5":     {Upstream: "doubao-seedream-4-5", Public: "ark-doubao-seedream-4-5", Operations: []string{"image-generation"}},
		"ark-doubao-seedance-2.0":     {Upstream: "doubao-seedance-2.0", Public: "ark-doubao-seedance-2.0", Operations: []string{"video-generation"}},
		"ark-voice-tts":               {Upstream: "doubao-seed-tts-2.0", Public: "ark-voice-tts", Operations: []string{"speech"}},
		"ark-voice-asr":               {Upstream: "doubao-seed-asr-2.0", Public: "ark-voice-asr", Operations: []string{"realtime-audio", "transcription"}},
	}
	if !reflect.DeepEqual(routesByProvider[arkProviderID], wantArk) {
		t.Fatalf("ark model_routes = %+v, want %+v", routesByProvider[arkProviderID], wantArk)
	}

	wantPAYG := map[string]overviewModelRoute{
		"payg-embed": {Upstream: arkplan.EmbeddingModel, Public: "payg-embed", Operations: []string{"embeddings"}},
	}
	if !reflect.DeepEqual(routesByProvider[paygProviderID], wantPAYG) {
		t.Fatalf("payg model_routes = %+v, want %+v", routesByProvider[paygProviderID], wantPAYG)
	}

	wantCompat := map[string]overviewModelRoute{
		"gpt-chat":     {Upstream: "gpt-chat", Public: "gpt-chat"},
		"legacy-image": {Upstream: "gpt-image-1", Public: "legacy-image", Operations: []string{"image-generation"}},
	}
	if !reflect.DeepEqual(routesByProvider[compatProviderID], wantCompat) {
		t.Fatalf("compat model_routes = %+v, want %+v", routesByProvider[compatProviderID], wantCompat)
	}
}
