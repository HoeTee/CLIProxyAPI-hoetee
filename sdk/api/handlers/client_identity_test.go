package handlers

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
)

func TestClientIdentitySnapshotIsDetachedAndUpdatesBetweenRequests(t *testing.T) {
	cfg := &config.SDKConfig{Tenants: []config.TenantConfig{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, Clients: []config.ClientConfig{{ID: "u", DisplayName: "Alice", TenantID: "a"}}}
	h := NewBaseAPIHandlers(cfg, nil)
	first := h.historyIdentityForClient("u")
	cfg.Clients[0].TenantID = "b"
	cfg.Clients[0].DisplayName = "Renamed"
	if got := h.historyIdentityForClient("u"); got.TenantID != "a" || got.UserName != "Alice" {
		t.Fatal("configuration mutated a published snapshot")
	}
	h.UpdateClients(cfg)
	if got := h.historyIdentityForClient("u"); got.TenantID != "b" || got.UserName != "Renamed" || first.TenantID != "a" {
		t.Fatal("new request did not update independently from an existing snapshot")
	}
	directory := h.ClientIdentityDirectory()
	delete(directory, "u")
	if h.historyIdentityForClient("u") == nil || h.historyIdentityForClient("missing") != nil || (&BaseAPIHandler{}).historyIdentityForClient("u") != nil {
		t.Fatal("directory mutation or unknown identity changed attribution")
	}
}

type tenantSnapshotAPIHandler struct{}

func (tenantSnapshotAPIHandler) HandlerType() string      { return "openai" }
func (tenantSnapshotAPIHandler) Models() []map[string]any { return nil }

func TestClientIdentityConfigSnapshotConcurrentReload(t *testing.T) {
	h := &BaseAPIHandler{Cfg: &config.SDKConfig{RequestLog: true}}
	if cfg := h.ConfigSnapshot(); cfg == nil || !cfg.RequestLog {
		t.Fatal("legacy struct-literal configuration is unavailable")
	}
	h.UpdateClients(&config.SDKConfig{})
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		for i := 0; i < 1000; i++ {
			cfg := &config.SDKConfig{RequestLog: i%2 == 0}
			cfg.Streaming.BootstrapRetries = 2
			if cfg.RequestLog {
				cfg.Streaming.BootstrapRetries = 1
			}
			h.UpdateClients(cfg)
		}
	}()
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for j := 0; j < 1000; j++ {
				cfg := h.ConfigSnapshot()
				if cfg == nil || cfg.RequestLog != (cfg.Streaming.BootstrapRetries == 1) {
					t.Error("runtime config snapshot was partially published")
				}
			}
		}()
	}
	group.Wait()
	if h.Cfg != h.ConfigSnapshot() {
		t.Fatal("legacy public config mirror did not update")
	}
	h.UpdateClients(nil)
	if h.ConfigSnapshot() != nil || (*BaseAPIHandler)(nil).ConfigSnapshot() != nil {
		t.Fatal("nil configuration changed its compatibility behavior")
	}
}

func TestClientIdentityDelayedCancelUsesRequestStartConfig(t *testing.T) {
	h := NewBaseAPIHandlers(&config.SDKConfig{}, nil)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	_, cancel := h.GetContextWithCancel(tenantSnapshotAPIHandler{}, c, context.Background())
	h.UpdateClients(&config.SDKConfig{RequestLog: true})
	cancel("response from the previous request")
	if _, exists := c.Get("API_RESPONSE"); exists {
		t.Fatal("delayed cleanup used the reloaded configuration instead of its request snapshot")
	}
}

func TestClientIdentityIndexConcurrentPublication(t *testing.T) {
	var index clientIdentityIndex
	var group sync.WaitGroup
	for n := 0; n < 8; n++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for i := 0; i < 100; i++ {
				index.publish(&config.SDKConfig{Clients: []config.ClientConfig{{ID: "u"}}})
				if values := index.current.Load(); values == nil || values.Clients["u"].TenantID != "default" {
					t.Error("incomplete identity index publication")
				}
			}
		}()
	}
	group.Wait()
}
