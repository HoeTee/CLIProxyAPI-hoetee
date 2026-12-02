package executor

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
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	"gopkg.in/yaml.v3"
)

type nativeQuotaFixture struct{}

func (nativeQuotaFixture) QuotaContractVersion() int { return quotameter.ContractVersion }
func (nativeQuotaFixture) AdmitClientQuota(context.Context, pluginapi.ClientQuotaRequest) (pluginapi.ClientQuotaDecision, error) {
	return pluginapi.ClientQuotaDecision{}, nil
}
func (nativeQuotaFixture) RecordClientQuota(context.Context, pluginapi.ClientQuotaRecord) error {
	return nil
}
func (nativeQuotaFixture) SnapshotClientQuota(context.Context, []string) (map[string]json.RawMessage, error) {
	return nil, nil
}

func nativeExecutorFixture(t *testing.T, provider, model string) (*OpenAICompatExecutor, *coreauth.Auth, coreexecutor.Options) {
	t.Helper()
	path := filepath.ToSlash(filepath.Join(t.TempDir(), "ledger.ndjson"))
	pluginID := provider + "-key-quota"
	userQuota := "deepseek: {limit-cny: '100'}"
	shared := ""
	if provider == "glm-coding-plan" {
		pluginID = "glm-key-quota"
		userQuota = "glm: {five-hour-points: '100', weekly-points: '100'}"
		shared = "      five-hour-points: '100'\n      weekly-points: '100'\n"
	}
	anchor := time.Now().UTC().Add(-time.Hour)
	var cfg config.Config
	document := fmt.Sprintf("clients:\n  - id: native-user\n    api-key: fixture-downstream\n    allowed-providers: [%s]\n    quotas:\n      %s\nplugins:\n  enabled: true\n  configs:\n    %s:\n      enabled: true\n%s      account-id: native-account-%s\n      pool-id: native-pool\n      weekly-anchor: '%s'\n      ledger-path: '%s'\n      reservation: '0.01'\n      calendar-version: fixture-calendar\n      calendar-source: fixture-holiday-calendar\n      calendar-valid-from: '2026-01-01T00:00:00Z'\n      calendar-valid-until: '2027-01-01T00:00:00Z'\n      allowed-models: [%s]\n      account-protection: {state-ttl-seconds: 3600}\n", provider, userQuota, pluginID, shared, provider, anchor.Format(time.RFC3339), path, model)
	if err := yaml.Unmarshal([]byte(document), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.AuthDir = t.TempDir()
	if err := cfg.ValidateClients(); err != nil {
		t.Fatal(err)
	}
	helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return nativeQuotaFixture{} })
	t.Cleanup(func() {
		helps.SetManagedQuotaPluginLookup(nil)
		if err := helps.CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	if err := helps.ObserveManagedUpstreamState(helps.ManagedUpstreamState{Provider: provider, AccountID: "native-account-" + provider, PoolID: "native-pool", Source: "fixture-readonly-state", ObservedAt: time.Now(), Allowed: true, WeeklyReset: anchor.Add(7 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	auth := &coreauth.Auth{ID: "native-account-" + provider, Provider: provider, Attributes: map[string]string{"api_key": "fixture-upstream"}}
	opts := coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "native-user"}}
	auth.Provider = "openai-compatible-" + provider
	return NewOpenAICompatExecutor("openai-compatible-"+provider, &cfg), auth, opts
}

func TestNativeChatPreservesRequestResponseAndSemanticHeaders(t *testing.T) {
	for _, provider := range []string{"glm-coding-plan", "deepseek"} {
		t.Run(provider, func(t *testing.T) {
			model := "deepseek-flash"
			if provider == "glm-coding-plan" {
				model = "glm-5.3"
			}
			executor, auth, opts := nativeExecutorFixture(t, provider, model)
			request := []byte(fmt.Sprintf("{\n \"model\":%q, \"messages\":[{\"role\":\"user\",\"content\":\"你好\"}], \"thinking\":{\"type\":\"enabled\"}, \"max_tokens\":17, \"max_completion_tokens\":19, \"prompt_cache_key\":\"caller-cache\", \"vendor_extension\":{\"a\":[1,2]} }", model))
			response := []byte(fmt.Sprintf("{ \"model\":%q, \"choices\":[{\"message\":{\"reasoning_content\":\"思考\",\"content\":\"回答\",\"server_tool_calls\":[{\"signature\":\"opaque\"}]}}], \"usage\":{\"prompt_tokens\":10,\"prompt_tokens_details\":{\"cached_tokens\":4},\"completion_tokens\":2},\"future_usage\":{\"x\":1} }", model))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if !bytes.Equal(b, request) {
					t.Errorf("native request changed:\n%s", b)
				}
				if r.Header.Get("Authorization") != "Bearer fixture-upstream" || r.Header.Get("X-Caller-Option") != "preserve" || r.Header.Get("X-Connection-Only") != "" || r.Header.Get("Cookie") != "" {
					t.Errorf("incorrect request header boundary: %+v", r.Header)
				}
				w.Header().Set("Content-Type", "application/vnd.fixture+json")
				w.WriteHeader(201)
				_, _ = w.Write(response)
			}))
			defer server.Close()
			auth.Attributes["base_url"] = server.URL
			opts.OriginalRequest = request
			opts.Headers = http.Header{"Authorization": {"Bearer downstream-secret"}, "X-Caller-Option": {"preserve"}, "Connection": {"X-Connection-Only"}, "X-Connection-Only": {"secret"}, "Cookie": {"secret"}}
			got, err := executor.Execute(context.Background(), auth, coreexecutor.Request{Model: model, Payload: request}, opts)
			if err != nil {
				t.Fatal(err)
			}
			if !got.NativeChat || got.StatusCode != 201 || !bytes.Equal(got.Payload, response) {
				t.Fatalf("native response changed: %+v", got)
			}
			snapshot := nativeLastSnapshot(t, executor, provider)
			if snapshot.State != "settled" || snapshot.Charged <= 0 || snapshot.Reserved != 0 || snapshot.ClientID != "native-user" {
				t.Fatalf("raw native request bypassed settlement: %+v", snapshot)
			}
		})
	}
}

func TestNativeChatProviderPrefixUsesCanonicalUpstreamModel(t *testing.T) {
	executor, auth, opts := nativeExecutorFixture(t, "deepseek", "deepseek-flash")
	auth.Prefix = "rewardee"
	request := []byte(`{"model":"rewardee-deepseek-flash","messages":[],"vendor_extension":{"model":"preserve"}}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		want := `{"model":"deepseek-flash","messages":[],"vendor_extension":{"model":"preserve"}}`
		if string(body) != want {
			t.Errorf("upstream payload = %s, want %s", body, want)
		}
		_, _ = w.Write([]byte(`{"model":"deepseek-flash","usage":{"prompt_tokens":10,"completion_tokens":2}}`))
	}))
	defer server.Close()
	auth.Attributes["base_url"] = server.URL
	opts.OriginalRequest = request
	if _, err := executor.Execute(context.Background(), auth, coreexecutor.Request{Model: "deepseek-flash", Payload: request}, opts); err != nil {
		t.Fatalf("provider prefix rejected: %v", err)
	}
}

func TestNativeChatPreservesAllSSEBytesWithoutFabricatingTermination(t *testing.T) {
	executor, auth, opts := nativeExecutorFixture(t, "deepseek", "deepseek-flash")
	request := []byte(`{"model":"deepseek-flash","messages":[],"stream":true,"stream_options":{"include_usage":false}}`)
	wire := []byte(": comment\r\nevent: vendor.custom\r\nid: event-1\r\nretry: 1234\r\ndata: {\"unknown\":\"字段\"}\r\n\r\nevent: error\ndata: {\"error\":{\"code\":\"vendor_failure\",\"message\":\"original\"}}\n\n")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !bytes.Equal(b, request) {
			t.Errorf("stream_options/body changed: %s", b)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(wire)
	}))
	defer server.Close()
	auth.Attributes["base_url"] = server.URL
	opts.OriginalRequest = request
	opts.Stream = true
	result, err := executor.ExecuteStream(context.Background(), auth, coreexecutor.Request{Model: "deepseek-flash", Payload: request}, opts)
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		got = append(got, chunk.Payload...)
	}
	if !result.NativeChat || !bytes.Equal(got, wire) {
		t.Fatalf("SSE changed:\n%q\nwant:\n%q", got, wire)
	}
	if snapshot := nativeLastSnapshot(t, executor, "deepseek"); snapshot.State != "pending" || snapshot.Reserved <= 0 {
		t.Fatalf("unknown failed stream released its liability: %+v", snapshot)
	}
}

func nativeLastSnapshot(t *testing.T, e *OpenAICompatExecutor, provider string) quotameter.AttemptSnapshot {
	t.Helper()
	if err := helps.CloseManagedQuotaLedgers(); err != nil {
		t.Fatal(err)
	}
	policy, err := e.cfg.QuotaPolicy(provider)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(policy.LedgerPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	var snapshot quotameter.AttemptSnapshot
	if len(lines) == 0 || json.Unmarshal(lines[len(lines)-1], &snapshot) != nil {
		t.Fatal("no valid durable attempt snapshot")
	}
	return snapshot
}

func TestNativeChatUpstreamErrorRemainsDirectResponse(t *testing.T) {
	executor, auth, opts := nativeExecutorFixture(t, "deepseek", "deepseek-flash")
	request := []byte(`{"model":"deepseek-flash","messages":[]}`)
	wire := []byte("provider-specific\nraw error body")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/vnd.fixture")
		w.Header().Set("Retry-After", "37")
		w.WriteHeader(429)
		_, _ = w.Write(wire)
	}))
	defer server.Close()
	auth.Attributes["base_url"] = server.URL
	opts.OriginalRequest = request
	_, err := executor.Execute(context.Background(), auth, coreexecutor.Request{Model: "deepseek-flash", Payload: request}, opts)
	direct, ok := err.(nativeChatStatusError)
	if !ok || !direct.DirectResponse() || direct.StatusCode() != 429 || !bytes.Equal(direct.ResponseBody(), wire) || direct.ResponseHeaders().Get("Content-Type") != "text/vnd.fixture" {
		t.Fatalf("upstream error was reconstructed: %#v", err)
	}
}

func TestNativeChatRejectsAliasAndNonChatBeforeSend(t *testing.T) {
	raw := []byte(`{"model":"alias","messages":[]}`)
	if _, err := nativeChatPayload(coreexecutor.Request{Model: "deepseek-flash", Payload: raw}, coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw}); err == nil {
		t.Fatal("alias rewrite was accepted as raw native forwarding")
	}
	if _, err := nativeChatPayload(coreexecutor.Request{Model: "alias", Payload: raw}, coreexecutor.Options{SourceFormat: sdktranslator.FormatClaude, OriginalRequest: raw}); err == nil {
		t.Fatal("non-Chat protocol entered native Chat path")
	}
}
