package cliproxy

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestConfigCommitRetainsGLMRateSourceBeforePublication(t *testing.T) {
	service := &Service{cfg: &config.Config{GLMRateSource: func(at time.Time) (quotameter.Rates, error) {
		return quotameter.Rates{Version: "retained-source", DispatchAt: at}, nil
	}}}
	incoming := &config.Config{}
	commit := service.commitConfigUpdate(incoming)
	if commit.cfg == nil || commit.cfg.GLMRateSource == nil || service.cfg.GLMRateSource == nil {
		t.Fatal("file reload published configuration without the catalog source")
	}
	if incoming.GLMRateSource != nil || commit.cfg == incoming {
		t.Fatal("rate inheritance mutated the caller's configuration")
	}
	rates, err := service.cfg.GLMRateSource(time.Now())
	if err != nil || rates.Version != "retained-source" {
		t.Fatalf("reload installed the wrong catalog source: %s, %v", rates.Version, err)
	}
}

func TestConfigCommitKeepsExplicitGLMRateSource(t *testing.T) {
	service := &Service{cfg: &config.Config{}}
	incoming := &config.Config{GLMRateSource: func(at time.Time) (quotameter.Rates, error) {
		return quotameter.Rates{Version: "explicit-source", DispatchAt: at}, nil
	}}
	commit := service.commitConfigUpdate(incoming)
	if commit.cfg == nil || commit.cfg.GLMRateSource == nil {
		t.Fatal("explicit runtime source was discarded")
	}
	rates, err := commit.cfg.GLMRateSource(time.Now())
	if err != nil || rates.Version != "explicit-source" {
		t.Fatalf("explicit source changed: %s, %v", rates.Version, err)
	}
}

func TestServiceInitializesGLMRatesBeforePublishingStartupConfig(t *testing.T) {
	original := &config.Config{}
	service := &Service{cfg: original, configPath: filepath.Join(t.TempDir(), "config.yaml")}
	service.initializeGLMRates()
	if service.glmRateStore == nil || service.cfg.GLMRateSource == nil {
		t.Fatal("startup did not initialize the catalog before runtime configuration")
	}
	if original.GLMRateSource != nil || service.cfg == original {
		t.Fatal("startup mutated the caller's configuration")
	}
	store := service.glmRateStore
	service.initializeGLMRates()
	if service.glmRateStore != store {
		t.Fatal("startup replaced its per-service catalog")
	}
	rates, err := service.cfg.GLMRateSource(time.Now())
	if err != nil || rates.Version != store.Snapshot().Catalog.Version {
		t.Fatal("startup configuration was detached from the catalog", err)
	}
}
