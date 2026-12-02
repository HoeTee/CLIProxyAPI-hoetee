package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInternalAuthStatePathNamespace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "auths")
	for _, test := range []struct {
		name, path string
		want       bool
	}{
		{"directory", "managed-quota", true},
		{"logical-id", "managed-quota/state.json", true},
		{"backslash-id", `managed-quota\nested\state.json`, true},
		{"absolute", filepath.Join(root, "managed-quota", "state.json"), true},
		{"ordinary", "codex.json", false},
		{"nested-real-credential", "tenant/managed-quota/codex.json", false},
		{"lookalike", "managed-quota-copy/state.json", false},
		{"parent", "../managed-quota/state.json", false},
		{"outside", filepath.Join(filepath.Dir(root), "managed-quota", "state.json"), false},
		{"empty", "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := IsInternalAuthStatePath(root, test.path); got != test.want {
				t.Errorf("classification = %v, want %v", got, test.want)
			}
		})
	}
	if IsInternalAuthStatePath("", "managed-quota/state.json") {
		t.Error("empty auth directory classified a path")
	}
	if runtime.GOOS == "windows" && !IsInternalAuthStatePath(root, strings.ToUpper(filepath.Join(root, "managed-quota", "state.json"))) {
		t.Error("Windows path casing bypassed classification")
	}
}

func TestInternalAuthStatePathFollowsReservedDirectoryAliases(t *testing.T) {
	root := t.TempDir()
	external := t.TempDir()
	if err := os.Symlink(external, filepath.Join(root, "managed-quota")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	state := filepath.Join(external, "state.json")
	if err := os.WriteFile(state, []byte(`{"sequence":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias.json")
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{alias, state, filepath.Join(external, "new-directory", "new.json"), filepath.Join(root, "managed-quota", "state.json")} {
		if !IsInternalAuthStatePath(root, path) {
			t.Errorf("reserved state alias escaped classification: %s", path)
		}
	}
}

func TestInternalAuthStatePathWithSymlinkedAuthRoot(t *testing.T) {
	parent := t.TempDir()
	actual := t.TempDir()
	root := filepath.Join(parent, "auth-link")
	if err := os.Symlink(actual, root); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if !IsInternalAuthStatePath(root, filepath.Join(actual, "managed-quota", "new.json")) {
		t.Error("canonical source escaped symlinked auth root")
	}
	if IsInternalAuthStatePath(root, filepath.Join(actual, "tenant", "managed-quota", "real.json")) {
		t.Error("nested real credential classified as reserved")
	}
}
