package watcher

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"gopkg.in/yaml.v3"
)

func TestReloadDoesNotMarkLaterSaveAsApplied(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	write := func(port int) {
		t.Helper()
		cfg := &config.Config{Port: port, AuthDir: dir, CredentialInFlight: config.DefaultCredentialInFlightConfig()}
		body, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if errWrite := os.WriteFile(path, body, 0600); errWrite != nil {
			t.Fatal(errWrite)
		}
	}
	write(8317)
	var applied []int
	w := &Watcher{configPath: path, authDir: dir}
	w.reloadCallback = func(cfg *config.Config) {
		applied = append(applied, cfg.Port)
		if len(applied) == 1 {
			write(8318)
		}
	}
	w.ReloadConfigIfChanged()
	w.ReloadConfigIfChanged()
	if len(applied) != 2 || applied[0] != 8317 || applied[1] != 8318 {
		t.Fatalf("later save was acknowledged without applying it: %v", applied)
	}
}
