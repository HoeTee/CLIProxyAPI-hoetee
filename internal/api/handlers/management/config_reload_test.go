package management

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestEarlierRuntimePublicationPreservesSavedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("debug: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(old.CloneForRuntime(), path, nil)
	persist := func() {
		t.Helper()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, saved := h.saveConfigAndSnapshotLocked(c); !saved {
			t.Fatal("fixture config save failed")
		}
	}
	h.cfg.Debug = false
	persist()
	h.SetConfig(old)
	if h.cfg.Debug || !h.runtimeConfig.Debug {
		t.Fatal("earlier runtime publication replaced the saved editor state")
	}

	external := old.CloneForRuntime()
	external.Port = 8319
	if err := config.SaveConfigPreserveComments(path, external); err != nil {
		t.Fatal(err)
	}
	h.SetConfig(external)
	if !h.cfg.Debug || h.cfg.Port != external.Port {
		t.Fatal("the edited file did not replace the editor state")
	}
}
