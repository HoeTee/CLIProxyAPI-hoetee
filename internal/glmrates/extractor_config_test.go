package glmrates

import (
	"strings"
	"testing"
)

func TestDeepSeekExtractionEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name, key, model, wantModel string
		wantEnabled                 bool
		wantError                   bool
	}{
		{name: "empty key disables extraction", model: "unused-model"},
		{name: "blank key disables extraction", key: " \t "},
		{name: "default model", key: " fixture-secret ", wantModel: "deepseek-flash", wantEnabled: true},
		{name: "custom model", key: "fixture-secret", model: " fixture-model ", wantModel: "fixture-model", wantEnabled: true},
		{name: "invalid model", key: "fixture-secret", model: "invalid\nmodel", wantError: true},
		{name: "invalid key characters", key: "fixture-secret\nheader", wantError: true},
		{name: "oversized key", key: strings.Repeat("x", 513), wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(extractorAPIKeyEnv, tc.key)
			t.Setenv(extractorModelEnv, tc.model)
			key, model, enabled, err := LoadDeepSeekExtractionConfig()
			if tc.wantError {
				if err == nil || strings.Contains(err.Error(), "fixture-secret") || key != "" || enabled {
					t.Fatal("invalid settings were accepted or exposed")
				}
				return
			}
			if err != nil || key != strings.TrimSpace(tc.key) || model != tc.wantModel || enabled != tc.wantEnabled {
				t.Fatalf("unexpected extraction settings: enabled=%t model=%q err=%v", enabled, model, err)
			}
		})
	}
}
