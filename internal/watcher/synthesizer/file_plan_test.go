package synthesizer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

func TestProtectedPlanRegistrationsCannotEnterLegacyWatcher(t *testing.T) {
	dir := t.TempDir()
	ctx := &SynthesisContext{Config: &config.Config{}, AuthDir: dir, Now: time.Now(), IDGenerator: NewStableIDGenerator()}
	for _, test := range []struct{ path, data string }{{filepath.Join(dir, "codex-plan-v1", "registration.json"), `{"type":"codex","access_token":"secret"}`}, {filepath.Join(dir, "copied.json"), `{"type":"chatgpt-plan-v1","access_token":"secret"}`}, {filepath.Join(dir, "host-copy.json"), `{"ext_agent_host_id":"fixture-host"}`}} {
		records, err := SynthesizeAuthFile(ctx, test.path, []byte(test.data))
		if err != nil || len(records) != 0 {
			t.Fatalf("protected registration imported through legacy watcher: %s %+v %v", test.path, records, err)
		}
	}
}
