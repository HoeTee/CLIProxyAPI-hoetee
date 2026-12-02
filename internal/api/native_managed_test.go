package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	configaccess "github.com/router-for-me/CLIProxyAPI/v7/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"github.com/tidwall/gjson"
	"gopkg.in/yaml.v3"
)

type apiNativeQuotaContract struct{}

func (apiNativeQuotaContract) QuotaContractVersion() int { return quotameter.ContractVersion }
func (apiNativeQuotaContract) AdmitClientQuota(context.Context, pluginapi.ClientQuotaRequest) (pluginapi.ClientQuotaDecision, error) {
	return pluginapi.ClientQuotaDecision{}, nil
}
func (apiNativeQuotaContract) RecordClientQuota(context.Context, pluginapi.ClientQuotaRecord) error {
	return nil
}
func (apiNativeQuotaContract) SnapshotClientQuota(context.Context, []string) (map[string]json.RawMessage, error) {
	return nil, nil
}

func nativeAPIFixture(t *testing.T, provider, model, upstream string) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "financial.ndjson")
	account := "native-api-" + provider
	pluginID, clientQuota, shared := "deepseek-key-quota", "deepseek: {limit-cny: '0.1'}", ""
	if provider == "glm-coding-plan" {
		pluginID, clientQuota = "glm-key-quota", "glm: {five-hour-points: '0.1', weekly-points: '0.1'}"
		shared = "      five-hour-points: '0.1'\n      weekly-points: '0.1'\n"
	}
	anchor := time.Now().UTC().Add(-time.Hour)
	raw := fmt.Sprintf("clients:\n  - id: native-api-user\n    api-key: native-api-downstream-secret\n    allowed-providers: [%s]\n    quotas:\n      %s\nplugins:\n  enabled: true\n  configs:\n    %s:\n      enabled: true\n%s      account-id: '%s'\n      pool-id: native-api-pool\n      weekly-anchor: '%s'\n      ledger-path: '%s'\n      reservation: '0.01'\n      allowed-models: [%s]\n      calendar-version: fixture-calendar\n      calendar-source: fixture-controlled-calendar\n      calendar-valid-from: '2020-01-01T00:00:00Z'\n      calendar-valid-until: '2100-01-01T00:00:00Z'\n      account-protection: {state-ttl-seconds: 3600}\n", provider, clientQuota, pluginID, shared, account, anchor.Format(time.RFC3339), filepath.ToSlash(path), model)
	var cfg config.Config
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = filepath.Join(dir, "auths")
	cfg.Streaming.KeepAliveSeconds = 1
	cfg.Streaming.BootstrapRetries = 3
	cfg.NonStreamKeepAliveInterval = 1
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	configaccess.Register(&cfg.SDKConfig)
	manager := coreauth.NewManager(nil, nil, nil)
	providerID := "openai-compatible-" + provider
	manager.RegisterExecutor(executor.NewOpenAICompatExecutor(providerID, &cfg))
	credential := &coreauth.Auth{ID: account, Provider: providerID, Status: coreauth.StatusActive,
		Attributes: map[string]string{"api_key": "native-api-upstream-secret", "base_url": upstream}}
	if _, err := manager.Register(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(account, providerID, []*registry.ModelInfo{{ID: model, Object: "model"}})
	server := NewServer(&cfg, manager, sdkaccess.NewManager(), filepath.Join(dir, "config.yaml"))
	helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return apiNativeQuotaContract{} })
	if err := helps.ObserveManagedUpstreamState(helps.ManagedUpstreamState{Provider: provider, AccountID: account, PoolID: "native-api-pool", Source: "fixture-trusted-account-query", ObservedAt: time.Now(), Allowed: true, WeeklyReset: anchor.Add(7 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		registry.GetGlobalRegistry().UnregisterClient(account)
		configaccess.Register(nil)
		helps.SetManagedQuotaPluginLookup(nil)
		if err := server.Stop(context.Background()); err != nil {
			t.Error(err)
		}
		if err := helps.CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	return server, path
}

func nativeAPIRequest(server *Server, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer native-api-downstream-secret")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Caller-Option", "preserve")
	req.Header.Set("Cookie", "not-for-upstream")
	req.Header.Set("Connection", "X-Connection-Only")
	req.Header.Set("X-Connection-Only", "not-for-upstream")
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	return rec
}

func nativeAPILastAttempt(t *testing.T, path string) quotameter.AttemptSnapshot {
	t.Helper()
	// Release the OS writer lock before inspecting the durable bytes on Windows.
	// The next HTTP admission must reopen and enforce the persisted charge.
	if err := helps.CloseManagedQuotaLedgers(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	var attempt quotameter.AttemptSnapshot
	if len(lines) == 0 || json.Unmarshal(lines[len(lines)-1], &attempt) != nil {
		t.Fatal("durable financial attempt missing")
	}
	return attempt
}

func TestManagedNativeHTTPRoutesPreserveFieldsAndEnforceSettledQuota(t *testing.T) {
	for _, provider := range []string{"glm-coding-plan", "deepseek"} {
		t.Run(provider, func(t *testing.T) {
			model, output := "deepseek-flash", 100000
			if provider == "glm-coding-plan" {
				model, output = "glm-5.3", 1000
			}
			request := []byte(fmt.Sprintf("{\n \"model\":%q,\"messages\":[{\"role\":\"user\",\"content\":\"你好\"}],\"thinking\":{\"type\":\"enabled\"},\"max_tokens\":17,\"max_completion_tokens\":19,\"prompt_cache_key\":\"caller-cache\",\"vendor_extension\":{\"a\":[1,2]} }", model))
			wire := []byte(fmt.Sprintf("{ \"model\":%q,\"choices\":[{\"message\":{\"reasoning_content\":\"思考\",\"content\":\"回答\",\"server_tool_calls\":[{\"signature\":\"opaque-signature\"}]}}],\"usage\":{\"prompt_tokens\":10,\"prompt_tokens_details\":{\"cached_tokens\":4},\"completion_tokens\":%d},\"vendor_result\":[true,7] }", model, output))
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil || !bytes.Equal(body, request) {
					t.Errorf("HTTP request fields changed: %s (%v)", body, err)
				}
				if r.Header.Get("Authorization") != "Bearer native-api-upstream-secret" || r.Header.Get("X-Caller-Option") != "preserve" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Connection-Only") != "" {
					t.Error("downstream/upstream header boundary changed")
				}
				w.Header().Set("Content-Type", "application/vnd.native-fixture+json")
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write(wire)
			}))
			defer upstream.Close()
			server, path := nativeAPIFixture(t, provider, model, upstream.URL)
			unauthorizedRequest := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(request))
			unauthorizedRequest.Header.Set("Authorization", "Bearer wrong-client-key")
			unauthorized := httptest.NewRecorder()
			server.Handler().ServeHTTP(unauthorized, unauthorizedRequest)
			if unauthorized.Code != http.StatusUnauthorized || calls.Load() != 0 {
				t.Fatal("unverified client reached managed upstream")
			}
			response := nativeAPIRequest(server, request)
			if response.Code != http.StatusCreated || !bytes.Equal(response.Body.Bytes(), wire) || response.Header().Get("Content-Type") != "application/vnd.native-fixture+json" {
				t.Fatalf("native HTTP response rebuilt: %d %q headers=%v", response.Code, response.Body.Bytes(), response.Header())
			}
			attempt := nativeAPILastAttempt(t, path)
			if attempt.State != "settled" || attempt.Charged <= 0 || attempt.Reserved != 0 || attempt.ClientID != "native-api-user" || attempt.ExecutionID == "" || attempt.TraceID == "" {
				t.Fatalf("request did not settle under stable identity: %+v", attempt)
			}
			blocked := nativeAPIRequest(server, request)
			wantCode := "quota_exhausted"
			if provider == "glm-coding-plan" {
				wantCode = "quota_pool_exhausted"
			}
			if blocked.Code != http.StatusServiceUnavailable || gjson.GetBytes(blocked.Body.Bytes(), "error.code").String() != wantCode || calls.Load() != 1 {
				t.Fatalf("settled quota did not explain the stopped upstream request: HTTP %d, calls %d, body %s", blocked.Code, calls.Load(), blocked.Body.String())
			}
		})
	}
}

func TestManagedNativeHTTPRoutesPreserveSSEAndErrorSemantics(t *testing.T) {
	for _, provider := range []string{"glm-coding-plan", "deepseek"} {
		for _, scenario := range []string{"sse-complete", "sse-failed", "http-error", "http-error-stream"} {
			t.Run(provider+"/"+scenario, func(t *testing.T) {
				model := "deepseek-flash"
				if provider == "glm-coding-plan" {
					model = "glm-5.3"
				}
				stream := scenario != "http-error"
				request := []byte(fmt.Sprintf(`{"model":%q,"messages":[],"stream":%t,"stream_options":{"include_usage":false},"vendor_field":"unchanged"}`, model, stream))
				status, contentType := http.StatusOK, "text/event-stream"
				wire := []byte(": provider-comment\r\nevent: vendor.custom\r\nid: evt-1\r\nretry: 1234\r\ndata: {\"unknown\":\"字段\"}\r\n\r\n")
				if scenario == "sse-complete" {
					wire = append(wire, []byte(fmt.Sprintf("data: {\"model\":%q,\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"prompt_tokens_details\":{\"cached_tokens\":4},\"prompt_cache_hit_tokens\":4,\"prompt_cache_miss_tokens\":6,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n", model))...)
				} else if scenario == "sse-failed" {
					wire = append(wire, []byte("event: error\ndata: {\"error\":{\"code\":\"vendor_failure\",\"message\":\"original\"}}\n\n")...)
				} else {
					status, contentType = http.StatusTooManyRequests, "text/vnd.native-error"
					wire = []byte("provider-specific\nraw error body")
				}
				var calls atomic.Int32
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					body, err := io.ReadAll(r.Body)
					if err != nil || !bytes.Equal(body, request) {
						t.Errorf("SSE/error request changed: %s", body)
					}
					w.Header().Set("Content-Type", contentType)
					w.Header().Set("Retry-After", "37")
					w.WriteHeader(status)
					_, _ = w.Write(wire)
				}))
				defer upstream.Close()
				server, path := nativeAPIFixture(t, provider, model, upstream.URL)
				response := nativeAPIRequest(server, request)
				if response.Code != status || !bytes.Equal(response.Body.Bytes(), wire) || response.Header().Get("Content-Type") != contentType || calls.Load() != 1 {
					t.Fatalf("native stream/error changed or retried: status %d headers=%v calls=%d body=%q", response.Code, response.Header(), calls.Load(), response.Body.Bytes())
				}
				if strings.Contains(scenario, "http-error") && response.Header().Get("Retry-After") != "37" {
					t.Fatal("upstream retry semantics lost")
				}
				attempt := nativeAPILastAttempt(t, path)
				if scenario == "sse-complete" {
					if attempt.State != "settled" || attempt.Charged <= 0 || attempt.Reserved != 0 {
						t.Fatalf("complete SSE did not settle: %+v", attempt)
					}
				} else if attempt.State != "pending" || attempt.Reserved <= 0 {
					t.Fatalf("unknown usage lost liability: %+v", attempt)
				}
			})
		}
	}
}
