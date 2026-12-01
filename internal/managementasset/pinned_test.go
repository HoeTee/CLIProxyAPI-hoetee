package managementasset

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsurePinnedManagementHTML(t *testing.T) {
	staticDir := t.TempDir()
	localPath := filepath.Join(staticDir, managementAssetName)

	if err := os.WriteFile(localPath, []byte("<html>incompatible panel</html>"), 0o600); err != nil {
		t.Fatalf("failed to write incompatible panel: %v", err)
	}

	if !EnsurePinnedManagementHTML(staticDir) {
		t.Fatal("EnsurePinnedManagementHTML() = false, want true")
	}
	if !IsPinnedManagementHTML(localPath) {
		t.Fatal("restored management asset is not the pinned panel")
	}
}

func TestShouldUsePinnedManagementHTML(t *testing.T) {
	t.Setenv("MANAGEMENT_STATIC_PATH", "")

	tests := []struct {
		name            string
		panelRepository string
		want            bool
	}{
		{name: "empty repository", want: true},
		{name: "official github repository", panelRepository: "https://github.com/router-for-me/Cli-Proxy-API-Management-Center", want: true},
		{name: "official releases API", panelRepository: "https://api.github.com/repos/router-for-me/Cli-Proxy-API-Management-Center/releases/latest", want: true},
		{name: "custom repository", panelRepository: "https://github.com/example/custom-panel", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShouldUsePinnedManagementHTML(tt.panelRepository); got != tt.want {
				t.Fatalf("ShouldUsePinnedManagementHTML(%q) = %t, want %t", tt.panelRepository, got, tt.want)
			}
		})
	}
}
