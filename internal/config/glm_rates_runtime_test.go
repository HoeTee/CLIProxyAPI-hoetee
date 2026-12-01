package config

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"gopkg.in/yaml.v3"
)

func TestGLMRateSourceIsRuntimeOnlyAndSurvivesClone(t *testing.T) {
	calls := 0
	cfg := &Config{GLMRateSource: func(at time.Time) (quotameter.Rates, error) {
		calls++
		return quotameter.Rates{Version: "catalog-fixture", DispatchAt: at}, nil
	}}
	clone := cfg.CloneForRuntime()
	if clone.GLMRateSource == nil {
		t.Fatal("runtime clone lost the rate source")
	}
	at := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	rates, err := clone.GLMRateSource(at)
	if err != nil || rates.Version != "catalog-fixture" || !rates.DispatchAt.Equal(at) || calls != 1 {
		t.Fatalf("clone changed the runtime source: rates=%+v err=%v calls=%d", rates, err, calls)
	}
	for _, marshal := range []func(any) ([]byte, error){json.Marshal, yaml.Marshal} {
		raw, errMarshal := marshal(cfg)
		if errMarshal != nil {
			t.Fatal(errMarshal)
		}
		if strings.Contains(strings.ToLower(string(raw)), "glmrate") || strings.Contains(string(raw), "catalog-fixture") {
			t.Fatalf("runtime rate state leaked into configuration: %s", raw)
		}
	}
}
