package management

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
)

func newArkCatalogTestRouter(t *testing.T, entries []config.OpenAICompatibility, withStore bool) *gin.Engine {
	t.Helper()
	cfg := &config.Config{
		OpenAICompatibility: entries,
	}
	h := NewHandler(cfg, "", nil)
	if withStore {
		store, err := providerrates.Open(filepath.Join(t.TempDir(), "ark-official-rates.json"))
		if err != nil {
			t.Fatalf("open provider rate store: %v", err)
		}
		h.SetOfficialRateStore(store)
	}
	router := gin.New()
	router.POST("/v0/management/ark-upstreams/:provider/:operation", h.PostArkUpstreamOperation)
	return router
}

func callArkOperation(t *testing.T, router *gin.Engine, provider, operation, body string) map[string]json.RawMessage {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v0/management/ark-upstreams/"+provider+"/"+operation, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /ark-upstreams/%s/%s returned %d: %s", provider, operation, rec.Code, rec.Body.String())
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response JSON: %v (body=%s)", err, rec.Body.String())
	}
	return out
}

func assertAllArkPlanOfficialModalities(t *testing.T, official []arkDiscoveredModel) {
	t.Helper()
	if len(official) == 0 {
		t.Fatal("expected non-empty official_models")
	}

	seen := make(map[string][]string, len(official))
	for i, model := range official {
		if model.ID == "" {
			t.Fatalf("official_models[%d] has empty ID", i)
		}
		if i > 0 && official[i-1].ID >= model.ID {
			t.Fatalf("official_models not strictly sorted & deduplicated at %d: %q >= %q", i, official[i-1].ID, model.ID)
		}
		if _, dup := seen[model.ID]; dup {
			t.Fatalf("duplicate model ID %q in official_models", model.ID)
		}
		if !slices.IsSorted(model.Operations) {
			t.Fatalf("operations for %q are not sorted: %v", model.ID, model.Operations)
		}
		seen[model.ID] = model.Operations
	}

	expected := map[string][]string{
		// Chat modality
		"doubao-seed-2.1-pro": {"chat"},
		"glm-5.4":             {"chat"},
		"kimi-k3":             {"chat"},
		// Image modality
		arkplan.Model:             {"image-generation"},
		"doubao-seedream-5.0-pro": {"image-generation"},
		"doubao-seedream-5.5":     {"image-generation"},
		// Embedding modality
		arkplan.PlanEmbeddingModel: {"embeddings", "multimodal-embeddings"},
		arkplan.EmbeddingModel:     {"embeddings", "multimodal-embeddings"},
		// Video modality (deduplicated across 480p/720p/1080p/4k)
		"doubao-seedance-2.0":       {"video-generation"},
		"doubao-seedance-2.0-fast":  {"video-generation"},
		"doubao-seedance-2.0-mini":  {"video-generation"},
		"doubao-seedance-2.5":       {"video-generation"},
		"doubao-seedance-2.5-flash": {"video-generation"},
		// Audio modality (TTS + ASR)
		arkplan.SpeechModel: {"speech"},
		arkplan.ASRModel:    {"realtime-audio", "transcription"},
	}
	for id, wantOps := range expected {
		gotOps, ok := seen[id]
		if !ok {
			t.Fatalf("expected official model %q to be present, got %+v", id, official)
		}
		if !slices.Equal(gotOps, wantOps) {
			t.Fatalf("official model %q operations = %v, want %v", id, gotOps, wantOps)
		}
	}

	// Confirm every video model appears exactly once despite multiple resolution rate rows.
	videoCount := 0
	for _, model := range official {
		if slices.Contains(model.Operations, string(config.OperationVideoGeneration)) {
			videoCount++
		}
	}
	if videoCount != 5 {
		t.Fatalf("expected 5 deduplicated video models, got %d (%+v)", videoCount, official)
	}
}

func TestArkCatalogDiscoveryLiveUpstream200(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer ark-plan-key" {
			t.Errorf("unexpected Authorization header: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"doubao-seed-2.1-pro"},{"id":"doubao-seed-2.1-pro"},{"id":"custom-endpoint-model"}]}`))
	}))
	defer upstream.Close()

	router := newArkCatalogTestRouter(t, []config.OpenAICompatibility{{
		Name:       "Ark Plan",
		ProviderID: "ark-plan-live",
		Protocol:   arkplan.Protocol,
		BaseURL:    upstream.URL,
		APIKeyEntries: []config.OpenAICompatibilityAPIKey{
			{APIKey: "ark-plan-key"},
		},
		ArkPlan: &arkplan.Settings{AccountID: "acct-plan-live"},
	}}, true)

	resp := callArkOperation(t, router, "ark-plan-live", "catalog", `{"key_index":0}`)

	var state string
	var status int
	var models []string
	var official []arkDiscoveredModel
	if err := json.Unmarshal(resp["state"], &state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if err := json.Unmarshal(resp["status"], &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if err := json.Unmarshal(resp["models"], &models); err != nil {
		t.Fatalf("decode models: %v", err)
	}
	if err := json.Unmarshal(resp["official_models"], &official); err != nil {
		t.Fatalf("decode official_models: %v", err)
	}

	if state != "available" || status != http.StatusOK {
		t.Fatalf("got state=%q status=%d, want available/200", state, status)
	}
	if want := []string{"doubao-seed-2.1-pro", "custom-endpoint-model"}; !slices.Equal(models, want) {
		t.Fatalf("upstream models = %v, want %v", models, want)
	}
	assertAllArkPlanOfficialModalities(t, official)
}

func TestArkCatalogDiscoveryUpstream401And404StillReturnOfficialModels(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		wantState  string
	}{
		{
			name:       "agent plan 401 unauthorized",
			statusCode: http.StatusUnauthorized,
			wantState:  "authentication_error",
		},
		{
			name:       "agent plan 404 not found",
			statusCode: http.StatusNotFound,
			wantState:  "upstream_error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(`{"error":"access denied"}`))
			}))
			defer upstream.Close()

			router := newArkCatalogTestRouter(t, []config.OpenAICompatibility{{
				Name:       "Ark Plan",
				ProviderID: "ark-plan-err",
				Protocol:   arkplan.Protocol,
				BaseURL:    upstream.URL,
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{
					{APIKey: "ark-agent-plan-key"},
				},
				ArkPlan: &arkplan.Settings{AccountID: "acct-plan-err"},
			}}, true)

			resp := callArkOperation(t, router, "ark-plan-err", "catalog", `{"key_index":0}`)

			var state string
			var status int
			var official []arkDiscoveredModel
			if err := json.Unmarshal(resp["state"], &state); err != nil {
				t.Fatalf("decode state: %v", err)
			}
			if err := json.Unmarshal(resp["status"], &status); err != nil {
				t.Fatalf("decode status: %v", err)
			}
			if err := json.Unmarshal(resp["official_models"], &official); err != nil {
				t.Fatalf("decode official_models: %v", err)
			}

			if state != tc.wantState || status != tc.statusCode {
				t.Fatalf("got state=%q status=%d, want %q/%d", state, status, tc.wantState, tc.statusCode)
			}
			if _, hasModels := resp["models"]; hasModels {
				t.Fatalf("expected no upstream models field on status %d, got %s", tc.statusCode, string(resp["models"]))
			}
			assertAllArkPlanOfficialModalities(t, official)
		})
	}
}

func TestArkCatalogDiscoveryNetworkErrorStillReturnsOfficialModels(t *testing.T) {
	closedServer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedServer.URL
	closedServer.Close()

	router := newArkCatalogTestRouter(t, []config.OpenAICompatibility{{
		Name:       "Ark Plan",
		ProviderID: "ark-plan-neterr",
		Protocol:   arkplan.Protocol,
		BaseURL:    closedURL,
		APIKeyEntries: []config.OpenAICompatibilityAPIKey{
			{APIKey: "ark-agent-plan-key"},
		},
		ArkPlan: &arkplan.Settings{AccountID: "acct-plan-neterr"},
	}}, true)

	resp := callArkOperation(t, router, "ark-plan-neterr", "catalog", `{"key_index":0}`)

	var state string
	var official []arkDiscoveredModel
	if err := json.Unmarshal(resp["state"], &state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if err := json.Unmarshal(resp["official_models"], &official); err != nil {
		t.Fatalf("decode official_models: %v", err)
	}

	if state != "network_error" {
		t.Fatalf("state = %q, want network_error", state)
	}
	assertAllArkPlanOfficialModalities(t, official)
}

func TestArkCatalogDiscoveryPAYGReturnsOfficialEmbeddingModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	for _, withStore := range []bool{true, false} {
		name := "with_store"
		if !withStore {
			name = "without_store"
		}
		t.Run(name, func(t *testing.T) {
			router := newArkCatalogTestRouter(t, []config.OpenAICompatibility{{
				Name:       "Ark PAYG",
				ProviderID: "ark-payg-1",
				Protocol:   arkplan.EmbeddingProtocol,
				BaseURL:    upstream.URL,
				APIKeyEntries: []config.OpenAICompatibilityAPIKey{
					{APIKey: "ark-payg-key"},
				},
				ArkPAYG: &arkplan.EmbeddingPAYGSettings{AccountID: "acct-payg-1"},
			}}, withStore)

			resp := callArkOperation(t, router, "ark-payg-1", "catalog", `{"key_index":0}`)

			var state string
			var status int
			var official []arkDiscoveredModel
			if err := json.Unmarshal(resp["state"], &state); err != nil {
				t.Fatalf("decode state: %v", err)
			}
			if err := json.Unmarshal(resp["status"], &status); err != nil {
				t.Fatalf("decode status: %v", err)
			}
			if err := json.Unmarshal(resp["official_models"], &official); err != nil {
				t.Fatalf("decode official_models: %v", err)
			}

			if state != "authentication_error" || status != http.StatusUnauthorized {
				t.Fatalf("got state=%q status=%d, want authentication_error/401", state, status)
			}
			want := []arkDiscoveredModel{{
				ID:         arkplan.EmbeddingModel,
				Operations: []string{string(config.OperationEmbeddings), string(config.OperationMultimodalEmbeddings)},
			}}
			if len(official) != len(want) || official[0].ID != want[0].ID || !slices.Equal(official[0].Operations, want[0].Operations) {
				t.Fatalf("official_models = %+v, want %+v", official, want)
			}
		})
	}
}

func TestArkImageGenerationProbeOmitsOfficialModels(t *testing.T) {
	t.Run("http 200 image response", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/images/generations" {
				t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"url":"https://example.com/out.png"}]}`))
		}))
		defer upstream.Close()

		router := newArkCatalogTestRouter(t, []config.OpenAICompatibility{{
			Name:       "Ark Plan",
			ProviderID: "ark-plan-img",
			Protocol:   arkplan.Protocol,
			BaseURL:    upstream.URL,
			APIKeyEntries: []config.OpenAICompatibilityAPIKey{
				{APIKey: "ark-plan-key"},
			},
			Models: []config.OpenAICompatibilityModel{{
				Name:       arkplan.Model,
				Operations: []config.ModelOperation{config.OperationImageGeneration},
			}},
			ArkPlan: &arkplan.Settings{AccountID: "acct-plan-img"},
		}}, true)

		body := `{"key_index":0,"model":"` + arkplan.Model + `","prompt":"test image"}`
		resp := callArkOperation(t, router, "ark-plan-img", "image-generation", body)
		if _, exists := resp["official_models"]; exists {
			t.Fatalf("image-generation probe must not include official_models, got %s", string(resp["official_models"]))
		}
		var state string
		if err := json.Unmarshal(resp["state"], &state); err != nil || state != "available" {
			t.Fatalf("state = %q (err=%v), want available", state, err)
		}
	})

	t.Run("network error image response", func(t *testing.T) {
		closedServer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		closedURL := closedServer.URL
		closedServer.Close()

		router := newArkCatalogTestRouter(t, []config.OpenAICompatibility{{
			Name:       "Ark Plan",
			ProviderID: "ark-plan-img-neterr",
			Protocol:   arkplan.Protocol,
			BaseURL:    closedURL,
			APIKeyEntries: []config.OpenAICompatibilityAPIKey{
				{APIKey: "ark-plan-key"},
			},
			Models: []config.OpenAICompatibilityModel{{
				Name:       arkplan.Model,
				Operations: []config.ModelOperation{config.OperationImageGeneration},
			}},
			ArkPlan: &arkplan.Settings{AccountID: "acct-plan-img-neterr"},
		}}, true)

		body := `{"key_index":0,"model":"` + arkplan.Model + `","prompt":"test image"}`
		resp := callArkOperation(t, router, "ark-plan-img-neterr", "image-generation", body)
		if _, exists := resp["official_models"]; exists {
			t.Fatalf("image-generation probe network_error must not include official_models, got %s", string(resp["official_models"]))
		}
		var state string
		if err := json.Unmarshal(resp["state"], &state); err != nil || state != "network_error" {
			t.Fatalf("state = %q (err=%v), want network_error", state, err)
		}
	})
}

func TestArkOfficialCatalogModelsHelperNilStoreAndUnknownProtocol(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	if got := arkOfficialCatalogModels(nil, arkplan.Protocol, now); len(got) != 0 {
		t.Fatalf("nil store for ark-agent-plan = %+v, want empty slice", got)
	}
	if got := arkOfficialCatalogModels(nil, "unknown-protocol", now); len(got) != 0 {
		t.Fatalf("unknown protocol = %+v, want empty slice", got)
	}
	payg := arkOfficialCatalogModels(nil, arkplan.EmbeddingProtocol, now)
	if len(payg) != 1 || payg[0].ID != arkplan.EmbeddingModel ||
		!slices.Equal(payg[0].Operations, []string{string(config.OperationEmbeddings), string(config.OperationMultimodalEmbeddings)}) {
		t.Fatalf("nil store for ark-payg = %+v, want default embedding model", payg)
	}
}
