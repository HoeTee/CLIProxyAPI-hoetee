package auth

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func TestAuthDirectoryLoadsCredentialsWithoutInternalState(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"codex.json":                           `{"type":"codex","access_token":"fixture"}`,
		"managed-quota/codex-monitor-one.json": `{"account_id":"fixture","next_poll":"2099-01-01T00:00:00Z"}`,
		"managed-quota/typed-state.json":       `{"type":"codex","access_token":"not-a-credential"}`,
		"ordinary.json":                        `{"theme":"light"}`,
		"empty-type.json":                      `{"type":"  "}`,
		"wrong-type.json":                      `{"type":42}`,
		"tenant/managed-quota/plugin.json":     `{"type":"custom-provider","token":"fixture"}`,
		"plugin-envelope.json":                 `{"plugin_credentials":{"token":"fixture"}}`,
	}
	for name, raw := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	RegisterPluginAuthParser(fileStoreMultiAuthParserFunc(func(_ context.Context, req pluginapi.AuthParseRequest) ([]*coreauth.Auth, bool, error) {
		if req.FileName != "plugin-envelope.json" {
			return nil, false, nil
		}
		return []*coreauth.Auth{{ID: req.FileName, Provider: "plugin-envelope", Metadata: map[string]any{"token": "fixture"}}}, true, nil
	}))
	t.Cleanup(func() { RegisterPluginAuthParser(nil) })
	store := NewFileTokenStore()
	store.SetBaseDir(dir)
	auths, err := store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	providers := make([]string, 0, len(auths))
	for _, auth := range auths {
		providers = append(providers, auth.Provider)
	}
	sort.Strings(providers)
	if !reflect.DeepEqual(providers, []string{"codex", "custom-provider", "plugin-envelope"}) {
		t.Fatalf("credential providers = %v; internal and unrelated JSON must not register", providers)
	}
	for name, raw := range files {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || string(data) != raw {
			t.Fatalf("source changed: %s: %v", name, err)
		}
	}
}

func TestInternalAuthStateCannotBeReadSavedOrDeleted(t *testing.T) {
	for _, operation := range []string{"read", "save", "delete-absolute", "delete-relative"} {
		t.Run(operation, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "managed-quota", "codex-monitor-one.json")
			raw := `{"account_id":"fixture","poll_sequence":7}`
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			store := NewFileTokenStore()
			store.SetBaseDir(dir)
			var err error
			switch operation {
			case "read":
				_, err = store.readAuthFiles(path, dir)
			case "save":
				_, err = store.Save(context.Background(), &coreauth.Auth{ID: "state.json", Provider: "codex", Attributes: map[string]string{coreauth.AttributePath: path}, Metadata: map[string]any{"type": "codex", "access_token": "overwrite"}})
			case "delete-absolute":
				err = store.Delete(context.Background(), path)
			case "delete-relative":
				err = store.Delete(context.Background(), "managed-quota/codex-monitor-one.json")
			}
			if err == nil {
				t.Errorf("%s accepted internal runtime state as a credential", operation)
			}
			data, errRead := os.ReadFile(path)
			if errRead != nil || string(data) != raw {
				t.Errorf("%s changed runtime state: %v", operation, errRead)
			}
		})
	}
}

func TestInternalAuthStateAliasCannotBeLoadedOrChanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "managed-quota", "state.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `{"type":"codex","access_token":"internal-fixture"}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias.json")
	if err := os.Symlink(path, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	store := NewFileTokenStore()
	store.SetBaseDir(dir)
	auths, err := store.List(context.Background())
	if err != nil || len(auths) != 0 {
		t.Fatalf("state alias loaded: %v, %v", auths, err)
	}
	if _, err = store.Save(context.Background(), &coreauth.Auth{ID: "alias.json", Provider: "codex", Metadata: map[string]any{"type": "codex"}}); err == nil {
		t.Error("state alias save allowed")
	}
	if err = store.Delete(context.Background(), alias); err == nil {
		t.Error("state alias delete allowed")
	}
	data, errRead := os.ReadFile(path)
	if errRead != nil || string(data) != raw {
		t.Fatalf("state changed: %v", errRead)
	}
	if _, err = os.Lstat(alias); err != nil {
		t.Fatalf("state alias disappeared: %v", err)
	}
}
