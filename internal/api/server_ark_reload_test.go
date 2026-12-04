package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func TestArkModelSaveDuringRequests(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	const provider = "openai-compatible-reload-fixture"
	if err := os.WriteFile(path, []byte(`
remote-management: {secret-key: fixture-admin}
openai-compatibility:
  - name: reload-fixture
    provider-id: openai-compatible-reload-fixture
    protocol: ark-agent-plan
    base-url: http://127.0.0.1:1/api/plan/v3
    api-key-entries: [{api-key: fixture-upstream}]
    ark-plan:
      account-id: reload-fixture
      access-key-env: RELOAD_FIXTURE_AK
      secret-key-env: RELOAD_FIXTURE_SK
`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = dir
	publishing := make(chan struct{})
	proceed := make(chan struct{})
	published := make(chan bool, 1)
	var server *Server
	server = NewServer(cfg, coreauth.NewManager(nil, nil, nil), sdkaccess.NewManager(), path,
		WithLocalManagementPassword("fixture-admin"), WithConfigReloadHook(func(ctx context.Context, cfg *config.Config) {
			close(publishing)
			<-proceed
			published <- server.UpdateClientsContext(ctx, cfg)
		}))
	t.Cleanup(func() { _ = server.Stop(context.Background()) })

	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer fixture-admin")
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		server.Handler().ServeHTTP(out, req)
		return out
	}
	saved := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		saved <- request(http.MethodPatch, "/v0/management/openai-compatibility", `{"provider_id":"`+provider+`","expected_models":[],"value":{"models":[{"name":"doubao-seedream-5.0-flash","alias":"reload-image","operations":["image-generation"]}]}}`)
	}()
	select {
	case <-publishing:
	case out := <-saved:
		t.Fatalf("model save returned without publication: %d %s", out.Code, out.Body.String())
	}
	select {
	case out := <-saved:
		close(proceed)
		t.Fatalf("model save returned before publication: %d %s", out.Code, out.Body.String())
	default:
	}
	var requests sync.WaitGroup
	for range 8 {
		requests.Go(func() {
			for range 16 {
				if out := request(http.MethodGet, "/v1/models", ""); out.Code != http.StatusOK {
					t.Errorf("model catalog returned %d", out.Code)
					return
				}
				if out := request(http.MethodGet, "/v0/management/openai-compatibility", ""); out.Code != http.StatusOK {
					t.Errorf("management read returned %d", out.Code)
					return
				}
			}
		})
	}
	requests.Wait()
	close(proceed)
	if !<-published {
		t.Fatal("saved configuration did not publish")
	}
	if out := <-saved; out.Code != http.StatusOK {
		t.Fatalf("model save failed: %d %s", out.Code, out.Body.String())
	}
	out := request(http.MethodGet, "/v0/management/openai-compatibility", "")
	if out.Code != http.StatusOK || !strings.Contains(out.Body.String(), "reload-image") {
		t.Fatalf("saved model did not read back: %d %s", out.Code, out.Body.String())
	}
}
