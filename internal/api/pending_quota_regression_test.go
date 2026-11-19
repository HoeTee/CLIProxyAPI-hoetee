package api

import (
	"bufio"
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

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	runtimeexecutor "github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v7/sdk/access"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type pendingQuotaRecorder struct {
	updates chan quotameter.AttemptSnapshot
}

func (r *pendingQuotaRecorder) RecordBilling(snapshot quotameter.AttemptSnapshot) error {
	r.updates <- snapshot
	return nil
}

func TestGLMDisconnectedClientRetainsReservationWithoutFreezingHealthyQuota(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limit  string
		status int
	}{{"room remains", "2", http.StatusOK}, {"reservation exhausts quota", "1", http.StatusServiceUnavailable}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture-upstream" {
					t.Error("downstream key was not replaced by the upstream credential")
				}
				if calls.Add(1) == 1 {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "data: {\"model\":\"glm-5.3\",\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"model":"glm-5.3","choices":[{"message":{"content":"OK"}}],"usage":{"prompt_tokens":0,"completion_tokens":0,"prompt_tokens_details":{"cached_tokens":0}}}`)
			}))
			defer upstream.Close()

			dir := t.TempDir()
			configPath := filepath.Join(dir, "config.yaml")
			ledgerPath := filepath.Join(dir, "glm.ndjson")
			anchor := time.Now().UTC().Add(-time.Hour)
			account := "pending-http-" + strings.ReplaceAll(tc.name, " ", "-")
			raw := fmt.Sprintf("auth-dir: %q\nclients:\n  - id: pending-http-user\n    api-key: fixture-user\n    allowed-providers: [glm-coding-plan]\n    quotas:\n      glm: {five-hour-points: '%s', weekly-points: '100'}\nplugins:\n  enabled: true\n  configs:\n    glm-key-quota:\n      enabled: true\n      account-id: %s\n      pool-id: pending-http-pool\n      weekly-anchor: '%s'\n      ledger-path: %q\n      reservation: '1'\n      five-hour-points: '100'\n      weekly-points: '100'\n      allowed-models: [glm-5.3]\n      account-protection: {state-ttl-seconds: 3600}\n", filepath.ToSlash(filepath.Join(dir, "auths")), tc.limit, account, anchor.Format(time.RFC3339), filepath.ToSlash(ledgerPath))
			if err := os.WriteFile(configPath, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadConfig(configPath)
			if err != nil {
				t.Fatal(err)
			}
			manager := coreauth.NewManager(nil, nil, nil)
			provider := "openai-compatible-glm-coding-plan"
			manager.RegisterExecutor(runtimeexecutor.NewOpenAICompatExecutor(provider, cfg))
			credential := &coreauth.Auth{ID: account, Provider: provider, Status: coreauth.StatusActive,
				Attributes: map[string]string{"api_key": "fixture-upstream", "base_url": upstream.URL}}
			if _, errRegister := manager.Register(context.Background(), credential); errRegister != nil {
				t.Fatal(errRegister)
			}
			registry.GetGlobalRegistry().RegisterClient(account, provider, []*registry.ModelInfo{{ID: "glm-5.3", Object: "model"}})
			t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(account) })
			helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return apiNativeQuotaContract{} })
			t.Cleanup(func() {
				helps.SetManagedQuotaPluginLookup(nil)
				helps.SetManagedBillingRecorder(nil)
				if errClose := helps.CloseManagedQuotaLedgers(); errClose != nil {
					t.Error(errClose)
				}
			})
			if errState := helps.ObserveManagedUpstreamState(helps.ManagedUpstreamState{Provider: "glm-coding-plan", AccountID: account,
				PoolID: "pending-http-pool", Source: "fixture-only", ObservedAt: time.Now(), Allowed: true, WeeklyReset: anchor.Add(7 * 24 * time.Hour)}); errState != nil {
				t.Fatal(errState)
			}
			server := NewServer(cfg, manager, sdkaccess.NewManager(), configPath)
			t.Cleanup(func() { _ = server.Stop(context.Background()) })
			recorder := &pendingQuotaRecorder{updates: make(chan quotameter.AttemptSnapshot, 32)}
			helps.SetManagedBillingRecorder(recorder)
			proxy := httptest.NewServer(server.Handler())
			defer proxy.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request, errRequest := http.NewRequestWithContext(ctx, http.MethodPost, proxy.URL+"/v1/chat/completions", strings.NewReader(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}],"stream":true}`))
			if errRequest != nil {
				t.Fatal(errRequest)
			}
			request.Header.Set("Authorization", "Bearer fixture-user")
			request.Header.Set("Content-Type", "application/json")
			response, errCall := proxy.Client().Do(request)
			if errCall != nil {
				t.Fatal(errCall)
			}
			if response.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(response.Body)
				_ = response.Body.Close()
				t.Fatalf("first stream: HTTP %d: %s", response.StatusCode, body)
			}
			if _, errRead := bufio.NewReader(response.Body).ReadString('\n'); errRead != nil {
				_ = response.Body.Close()
				t.Fatal(errRead)
			}
			cancel()
			_ = response.Body.Close()
			var pending quotameter.AttemptSnapshot
			timer := time.NewTimer(5 * time.Second)
			defer timer.Stop()
		waitPending:
			for {
				select {
				case snapshot := <-recorder.updates:
					if snapshot.State == "pending" {
						pending = snapshot
						break waitPending
					}
				case <-timer.C:
					t.Fatal("client disconnect did not retain a durable pending reservation")
				}
			}
			if pending.Reserved.String() != "1" || pending.Charged != 0 {
				t.Fatalf("disconnect changed liability: reserve=%s charged=%s", pending.Reserved, pending.Charged)
			}
			if errClose := helps.CloseManagedQuotaLedgers(); errClose != nil {
				t.Fatal(errClose)
			}

			next, errNext := http.NewRequest(http.MethodPost, proxy.URL+"/v1/chat/completions", strings.NewReader(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`))
			if errNext != nil {
				t.Fatal(errNext)
			}
			next.Header.Set("Authorization", "Bearer fixture-user")
			next.Header.Set("Content-Type", "application/json")
			result, errResult := proxy.Client().Do(next)
			if errResult != nil {
				t.Fatal(errResult)
			}
			body, errBody := io.ReadAll(result.Body)
			_ = result.Body.Close()
			if errBody != nil {
				t.Fatal(errBody)
			}
			if result.StatusCode != tc.status {
				t.Fatalf("next request after pending+reopen: HTTP %d, want %d: %s", result.StatusCode, tc.status, body)
			}
			if tc.status == http.StatusOK && (!strings.Contains(string(body), "OK") || calls.Load() != 2) {
				t.Fatalf("healthy quota did not reach upstream: calls=%d response=%s", calls.Load(), body)
			}
			if tc.status != http.StatusOK && (calls.Load() != 1 || !strings.Contains(string(body), "quota exhausted")) {
				t.Fatalf("quota refusal was not based on reserved capacity: calls=%d response=%s", calls.Load(), body)
			}
			if errClose := helps.CloseManagedQuotaLedgers(); errClose != nil {
				t.Fatal(errClose)
			}
			data, errLedger := os.ReadFile(ledgerPath)
			if errLedger != nil {
				t.Fatal(errLedger)
			}
			var retained quotameter.AttemptSnapshot
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				var snapshot quotameter.AttemptSnapshot
				if errDecode := json.Unmarshal([]byte(line), &snapshot); errDecode != nil {
					t.Fatal(errDecode)
				}
				if snapshot.AttemptID == pending.AttemptID {
					retained = snapshot
				}
			}
			if retained.State != "pending" || retained.Reserved.String() != "1" {
				t.Fatal("next request or restart cleared the original liability")
			}
			t.Logf("disconnected reserve=1 retained; follow-up HTTP %d; upstream calls=%d", result.StatusCode, calls.Load())
		})
	}
}
