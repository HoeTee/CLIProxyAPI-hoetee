package synthesizer

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func TestInternalAuthStateCannotEnterWatcher(t *testing.T) {
	dir := t.TempDir()
	ctx := &SynthesisContext{AuthDir: dir, Config: &config.Config{}, Now: time.Now(), IDGenerator: NewStableIDGenerator()}
	for _, name := range []string{"managed-quota/codex-monitor-one.json", "managed-quota/nested/state.json"} {
		auths, err := SynthesizeAuthFile(ctx, filepath.Join(dir, filepath.FromSlash(name)), []byte(`{"type":"codex","access_token":"fixture"}`))
		if err != nil || len(auths) != 0 {
			t.Errorf("watcher registered internal state %s: %v, %v", name, auths, err)
		}
	}
	for _, name := range []string{"codex.json", "tenant/managed-quota/codex.json"} {
		auths, err := SynthesizeAuthFile(ctx, filepath.Join(dir, filepath.FromSlash(name)), []byte(`{"type":"codex","access_token":"fixture"}`))
		if err != nil || len(auths) != 1 {
			t.Errorf("valid credential lost %s: %v, %v", name, auths, err)
		}
	}
}

func TestInternalAuthStateIsExcludedBeforePluginParsing(t *testing.T) {
	dir := t.TempDir()
	called := false
	ctx := &SynthesisContext{AuthDir: dir, Config: &config.Config{}, Now: time.Now(), IDGenerator: NewStableIDGenerator(), PluginAuthParser: multiAuthParserFunc(func(_ context.Context, req pluginapi.AuthParseRequest) ([]*coreauth.Auth, bool, error) {
		called = true
		return []*coreauth.Auth{{ID: req.FileName, Provider: "plugin-provider"}}, true, nil
	})}
	auths, err := SynthesizeAuthFile(ctx, filepath.Join(dir, "managed-quota", "state.json"), []byte(`{"opaque":"fixture"}`))
	if err != nil || len(auths) != 0 || called {
		t.Fatalf("state reached plugin parser: %v, %v, called=%v", auths, err, called)
	}
	auths, err = SynthesizeAuthFile(ctx, filepath.Join(dir, "plugin.json"), []byte(`{"opaque":"fixture"}`))
	if err != nil || len(auths) != 1 || !called {
		t.Fatalf("custom plugin credentials rejected: %v, %v", auths, err)
	}
}
