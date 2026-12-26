package management

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestProviderOverviewOAuthAliasesHaveExplicitOperations(t *testing.T) {
	for _, provider := range []string{"codex", "claude", "gemini-cli", "kimi", "kimi-ai", "antigravity", "devin", "xai", "meta"} {
		t.Run(provider, func(t *testing.T) {
			manager := coreauth.NewManager(nil, nil, nil)
			id := "overview-" + provider + ".json"
			auth := &coreauth.Auth{ID: id, FileName: id, Provider: provider, Status: coreauth.StatusActive,
				Metadata: map[string]any{"type": provider, "access_token": "fixture", "auth_kind": "oauth"}}
			if _, err := manager.Register(t.Context(), auth); err != nil {
				t.Fatal(err)
			}
			reg := registry.GetGlobalRegistry()
			reg.RegisterClient(id, provider, []*registry.ModelInfo{
				{ID: "team-tts", MetadataModelID: "writer"}, {ID: "embedding-bot", RouteModelID: "reader"},
				{ID: "sora-main"}, {ID: "picture", Type: registry.OpenAIImageModelType},
			})
			t.Cleanup(func() { reg.UnregisterClient(id) })
			h := NewHandlerWithoutConfigFilePath(&config.Config{}, manager)
			router := gin.New()
			router.GET("/provider-overview", h.GetProviderOverview)
			result := policyCall(t, router, http.MethodGet, "/provider-overview", "", http.StatusOK)
			var providers []overviewProvider
			if err := json.Unmarshal(result["providers"], &providers); err != nil {
				t.Fatal(err)
			}
			var got []overviewModelRoute
			for _, row := range providers {
				for _, cred := range row.Credentials {
					got = append(got, cred.ModelRoutes...)
				}
			}
			want := []overviewModelRoute{
				{Public: "embedding-bot", Upstream: "reader", Operations: []string{"chat"}},
				{Public: "picture", Upstream: "picture", Operations: []string{"image-generation"}},
				{Public: "sora-main", Upstream: "sora-main", Operations: []string{"chat"}},
				{Public: "team-tts", Upstream: "writer", Operations: []string{"chat"}},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("routes = %+v, want %+v", got, want)
			}
		})
	}
}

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
					{Name: "raw-writer", Alias: "writer"},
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
		{ID: "writer", MetadataModelID: "raw-writer"},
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
		"writer":       {Upstream: "raw-writer", Public: "writer"},
		"gpt-chat":     {Upstream: "gpt-chat", Public: "gpt-chat"},
		"legacy-image": {Upstream: "gpt-image-1", Public: "legacy-image", Operations: []string{"image-generation"}},
	}
	if !reflect.DeepEqual(routesByProvider[compatProviderID], wantCompat) {
		t.Fatalf("compat model_routes = %+v, want %+v", routesByProvider[compatProviderID], wantCompat)
	}
	for _, provider := range providers {
		if len(provider.UnavailableModels) != 0 {
			t.Fatalf("expected no unavailable_models when all configured models are registered, got %+v for %s", provider.UnavailableModels, provider.ID)
		}
	}
}

func TestProviderOverviewUnavailableModels(t *testing.T) {
	const (
		glmProviderID   = "glm-coding-plan"
		glmAuthID       = "overview-unavail-glm-auth"
		otherProviderID = "openai-compatible-other-unavail"
		otherAuthID     = "overview-unavail-other-auth"
	)

	verifiedRates := quotameter.Rates{
		Provider: "glm-coding-plan",
		Version:  quotameter.CurrentRateVersion,
		Catalog: map[string]quotameter.Price{
			"glm-5.3:standard":       {Input: "6.9", Cached: "1.7", Output: "24", Divisor: 10000, Multiplier: "1"},
			"glm-5.3-flash:standard": {Input: "2.3", Cached: "0.56", Output: "8", Divisor: 10000, Multiplier: "1"},
		},
	}

	cfg := &config.Config{
		GLMRateSource: func(time.Time) (quotameter.Rates, error) {
			return verifiedRates, nil
		},
		OpenAICompatibility: []config.OpenAICompatibility{
			{
				Name:    "glm-coding-plan",
				BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4",
				Models: []config.OpenAICompatibilityModel{
					{Name: "glm-5.3"},
					{Name: "glm-5.3-flash"},
					{Name: "glm-5.4"},
					{Name: "glm-4.7", Alias: "glm-4.7-alias"},
					{Name: "glm-4.6", Disabled: true},
				},
			},
			{
				Name:       "Other Compat",
				ProviderID: otherProviderID,
				BaseURL:    "https://other.example.invalid/v1",
				Prefix:     "custom",
				Models: []config.OpenAICompatibilityModel{
					{Name: "registered-chat"},
					{Name: "missing-chat"},
				},
			},
		},
	}

	manager := coreauth.NewManager(nil, nil, nil)
	for _, auth := range []*coreauth.Auth{
		{
			ID:       glmAuthID,
			Provider: "openai-compatible-glm-coding-plan",
			Status:   coreauth.StatusActive,
			Attributes: map[string]string{
				"compat_name":  "glm-coding-plan",
				"provider_key": "openai-compatible-glm-coding-plan",
				"config_index": "0",
			},
		},
		{
			ID:       otherAuthID,
			Provider: otherProviderID,
			Prefix:   "custom",
			Status:   coreauth.StatusActive,
			Attributes: map[string]string{
				"compat_name":  "Other Compat",
				"provider_key": otherProviderID,
				"config_index": "1",
			},
		},
	} {
		if _, err := manager.Register(t.Context(), auth); err != nil {
			t.Fatal(err)
		}
	}

	reg := registry.GetGlobalRegistry()
	reg.RegisterClient(glmAuthID, "openai-compatible-glm-coding-plan", []*registry.ModelInfo{
		{ID: "glm-5.3", MetadataModelID: "glm-5.3"},
		{ID: "glm-5.3-flash", MetadataModelID: "glm-5.3-flash"},
	})
	reg.RegisterClient(otherAuthID, otherProviderID, []*registry.ModelInfo{
		{ID: "custom-registered-chat", MetadataModelID: "registered-chat"},
	})
	t.Cleanup(func() {
		reg.UnregisterClient(glmAuthID)
		reg.UnregisterClient(otherAuthID)
	})

	h := NewHandlerWithoutConfigFilePath(cfg, manager)
	router := gin.New()
	router.GET("/provider-overview", h.GetProviderOverview)
	response := policyCall(t, router, http.MethodGet, "/provider-overview", "", http.StatusOK)

	var providers []overviewProvider
	if err := json.Unmarshal(response["providers"], &providers); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]overviewProvider, len(providers))
	for _, provider := range providers {
		byID[provider.ID] = provider
	}

	glm, ok := byID[glmProviderID]
	if !ok {
		t.Fatalf("missing %s in providers: %+v", glmProviderID, providers)
	}
	if len(glm.Credentials) != 1 || !reflect.DeepEqual(glm.Credentials[0].Models, []string{"glm-5.3", "glm-5.3-flash"}) {
		t.Fatalf("glm registered models = %+v, want [glm-5.3 glm-5.3-flash]", glm.Credentials)
	}
	wantGLMUnavailable := []overviewUnavailableModel{
		{Public: "glm-4.7-alias", Upstream: "glm-4.7", Reason: "missing_verified_rate"},
		{Public: "glm-5.4", Upstream: "glm-5.4", Reason: "missing_verified_rate"},
	}
	if !reflect.DeepEqual(glm.UnavailableModels, wantGLMUnavailable) {
		t.Fatalf("glm unavailable_models = %+v, want %+v", glm.UnavailableModels, wantGLMUnavailable)
	}

	other, ok := byID[otherProviderID]
	if !ok {
		t.Fatalf("missing %s in providers: %+v", otherProviderID, providers)
	}
	wantOtherUnavailable := []overviewUnavailableModel{
		{Public: "custom-missing-chat", Upstream: "missing-chat", Reason: "not_registered"},
	}
	if !reflect.DeepEqual(other.UnavailableModels, wantOtherUnavailable) {
		t.Fatalf("other unavailable_models = %+v, want %+v", other.UnavailableModels, wantOtherUnavailable)
	}

	// Once all configured models are registered, unavailable_models must be omitted from JSON.
	reg.RegisterClient(glmAuthID, "openai-compatible-glm-coding-plan", []*registry.ModelInfo{
		{ID: "glm-5.3", MetadataModelID: "glm-5.3"},
		{ID: "glm-5.3-flash", MetadataModelID: "glm-5.3-flash"},
		{ID: "glm-5.4", MetadataModelID: "glm-5.4"},
		{ID: "glm-4.7-alias", MetadataModelID: "glm-4.7"},
	})
	responseAll := policyCall(t, router, http.MethodGet, "/provider-overview", "", http.StatusOK)
	var rawProviders []map[string]any
	if err := json.Unmarshal(responseAll["providers"], &rawProviders); err != nil {
		t.Fatal(err)
	}
	for _, raw := range rawProviders {
		if raw["id"] == glmProviderID {
			if _, exists := raw["unavailable_models"]; exists {
				t.Fatalf("expected unavailable_models to be omitted when all models are registered, got %+v", raw["unavailable_models"])
			}
		}
	}
}
