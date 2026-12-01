package auth

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestProtectedPlanStoreIsExcludedFromLegacyFileOperations(t *testing.T) {
	dir := t.TempDir()
	protected := filepath.Join(dir, "codex-plan-v1")
	if err := os.MkdirAll(protected, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{filepath.Join(protected, "host.json"): `{"ext_agent_host_id":"fixture-host"}`, filepath.Join(protected, "registration.json"): `{"type":"chatgpt-plan-v1","access_token":"plan-secret","refresh_token":"plan-refresh"}`, filepath.Join(dir, "copied-plan.json"): `{"type":"chatgpt-plan-v1","access_token":"copied-plan-secret"}`, filepath.Join(dir, "ordinary.json"): `{"type":"claude","email":"legacy@example.test"}`}
	for path, data := range files {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store := NewFileTokenStore()
	store.SetBaseDir(dir)
	entries, err := store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Provider != "claude" {
		t.Fatalf("protected registrations entered legacy auth list: %+v", entries)
	}
	if _, err = store.readAuthFiles(filepath.Join(protected, "registration.json"), dir); err == nil {
		t.Fatal("direct protected file read was allowed")
	}
	if err = store.Delete(context.Background(), filepath.Join(protected, "registration.json")); err == nil {
		t.Fatal("legacy store deleted protected credentials")
	}
	if _, err = store.Save(context.Background(), &coreauth.Auth{ID: "copied-plan.json", Provider: "codex", Metadata: map[string]any{"type": "chatgpt-plan-v1", "access_token": "secret"}}); err == nil {
		t.Fatal("legacy store persisted official Plan credentials")
	}
	if _, err = os.Stat(filepath.Join(protected, "registration.json")); err != nil {
		t.Fatal("protected credential disappeared")
	}
}
