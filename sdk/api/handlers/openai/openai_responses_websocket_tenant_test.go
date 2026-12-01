package openai

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	internalconfig "github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/api/handlers"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreusage "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v7/sdk/config"
)

type tenantWebsocketRecorder struct{ starts chan coreusage.HistoryStart }

func (r *tenantWebsocketRecorder) RecordRequestStart(start coreusage.HistoryStart) { r.starts <- start }
func (*tenantWebsocketRecorder) RecordRequest(coreusage.HistoryResult)             {}
func (*tenantWebsocketRecorder) RecordTokens(string, time.Time, coreusage.Record)  {}

type tenantWebsocketExecutor struct{ homeResponsesWebsocketExecutor }

func (*tenantWebsocketExecutor) ManagedQuotaContractVersion() int { return 2 }

func TestResponsesWebsocketTenantRefreshesForEachLogicalRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &sdkconfig.SDKConfig{Tenants: []sdkconfig.TenantConfig{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, Clients: []sdkconfig.ClientConfig{{ID: "tenant-user", TenantID: "a", DisplayName: "Alice"}}}
	manager := coreauth.NewManager(nil, nil, nil)
	manager.SetConfig(&internalconfig.Config{SDKConfig: *cfg})
	executor := &tenantWebsocketExecutor{}
	manager.RegisterExecutor(executor)
	credential := &coreauth.Auth{ID: "tenant-ws-credential", Provider: "codex", Status: coreauth.StatusActive, Attributes: map[string]string{"websockets": "true"}}
	if _, err := manager.Register(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(credential.ID, "codex", []*registry.ModelInfo{{ID: "tenant-ws-model"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
	base := handlers.NewBaseAPIHandlers(cfg, manager)
	recorder := &tenantWebsocketRecorder{starts: make(chan coreusage.HistoryStart, 2)}
	base.SetUsageHistoryRecorder(recorder)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("accessMetadata", map[string]string{"client_id": "tenant-user"}); c.Next() })
	router.GET("/v1/responses/ws", NewOpenAIResponsesAPIHandler(base).ResponsesWebsocket)
	server := httptest.NewServer(router)
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for i, tenant := range []string{"a", "b"} {
		if i == 1 {
			next := *cfg
			next.Clients = []sdkconfig.ClientConfig{{ID: "tenant-user", TenantID: "b", DisplayName: "Renamed"}}
			base.UpdateClients(&next)
		}
		if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"tenant-ws-model","tenant_id":"caller-spoof","input":[]}`)); err != nil {
			t.Fatal(err)
		}
		_, payload, err := conn.ReadMessage()
		if err != nil || !strings.Contains(string(payload), "response.completed") {
			t.Fatalf("logical request %d failed: %v", i+1, err)
		}
		select {
		case start := <-recorder.starts:
			if start.Identity == nil || start.Identity.TenantID != tenant || start.Result.ClientID != "tenant-user" {
				t.Fatalf("logical request %d did not capture current trusted tenant", i+1)
			}
		default:
			t.Fatal("websocket model execution skipped history start")
		}
	}
}
