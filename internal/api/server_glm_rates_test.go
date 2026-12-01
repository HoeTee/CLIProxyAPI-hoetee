package api

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
)

func TestServerInstallsIsolatedGLMRateSources(t *testing.T) {
	first, second := newTestServer(t), newTestServer(t)
	if first.glmRateStore == nil || second.glmRateStore == nil || first.glmRateStore == second.glmRateStore {
		t.Fatal("server instances share or omit their rate stores")
	}
	if first.cfg.GLMRateSource == nil || second.cfg.GLMRateSource == nil {
		t.Fatal("server did not install its runtime source")
	}
	if filepath.Dir(first.configFilePath) == filepath.Dir(second.configFilePath) {
		t.Fatal("test servers unexpectedly share persistence directories")
	}
	for _, server := range []*Server{first, second} {
		rates, err := server.cfg.GLMRateSource(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rates.Price("glm-5.3", "standard"); err != nil {
			t.Fatal("verified bootstrap model unavailable", err)
		}
		if _, err := rates.Price("glm-5.4", "standard"); err == nil {
			t.Fatal("new model activated without a verified document")
		}
	}
}

func TestServerReloadRetainsGLMRateStoreWithoutMutatingInput(t *testing.T) {
	server := newTestServer(t)
	incoming := &config.Config{AuthDir: server.cfg.AuthDir}
	if !server.UpdateClientsContext(context.Background(), incoming) {
		t.Fatal("configuration reload failed")
	}
	if incoming.GLMRateSource != nil {
		t.Fatal("reload mutated caller's config")
	}
	if server.cfg.GLMRateSource == nil {
		t.Fatal("reload lost runtime source")
	}
	rates, err := server.cfg.GLMRateSource(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rates.Version != server.glmRateStore.Snapshot().Catalog.Version {
		t.Fatal("reload detached runtime from its persisted rate store")
	}
}

func TestServerUsesServiceGLMRateStore(t *testing.T) {
	store, err := glmrates.Open("")
	if err != nil {
		t.Fatal(err)
	}
	server := newTestServerWithOptions(t, WithGLMRateStore(store))
	if server.glmRateStore != store {
		t.Fatal("HTTP server replaced the service catalog")
	}
	rates, err := server.cfg.GLMRateSource(time.Now())
	if err != nil || rates.Version != store.Snapshot().Catalog.Version {
		t.Fatal("HTTP server source was detached from the shared catalog", err)
	}
}
