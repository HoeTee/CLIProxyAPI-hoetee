package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/providerrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	"github.com/tidwall/gjson"
	"gopkg.in/yaml.v3"
)

func TestMonitoredCodexPendingCycleDoesNotCooldownCredential(t *testing.T) {
	statusCode := func(err error) int {
		var status interface{ StatusCode() int }
		if errors.As(err, &status) {
			return status.StatusCode()
		}
		return 0
	}
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			dir := t.TempDir()
			var cfg config.Config
			body := fmt.Sprintf("clients:\n  - id: fixture-user\n    api-key: fixture-only\n    quotas:\n      codex: {weekly-credits: '20'}\nplugins:\n  enabled: true\n  configs:\n    codex-key-quota:\n      enabled: true\n      account-id: pending-cycle-oauth\n      pool-id: pending-cycle-pool\n      weekly-credits: '20'\n      ledger-path: '%s'\n      reservation: '0.001'\n      account-protection: {stop-used-percent: 90, state-ttl-seconds: 3600}\n", filepath.ToSlash(filepath.Join(dir, "credits.ndjson")))
			if err := yaml.Unmarshal([]byte(body), &cfg); err != nil {
				t.Fatal(err)
			}
			cfg.AuthDir = dir
			helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return nativeQuotaFixture{} })
			t.Cleanup(func() {
				helps.SetManagedQuotaPluginLookup(nil)
				if err := helps.CloseManagedQuotaLedgers(); err != nil {
					t.Error(err)
				}
			})
			a := &coreauth.Auth{ID: "pending-cycle-oauth", Provider: "codex", Status: coreauth.StatusActive, Metadata: map[string]any{"access_token": "fixture-token", "account_id": "workspace"}}
			manager := coreauth.NewManager(nil, nil, nil)
			manager.SetConfig(&cfg)
			manager.SetRetryConfig(0, 0, 0)
			exec := NewCodexExecutor(&cfg)
			manager.RegisterExecutor(exec)
			if _, err := manager.Register(coreauth.WithSkipPersist(context.Background()), a); err != nil {
				t.Fatal(err)
			}
			registry.GetGlobalRegistry().RegisterClient(a.ID, "codex", []*registry.ModelInfo{{ID: "gpt-6.1-sol"}})
			t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(a.ID) })
			calls := 0
			transport := officialPlanFixtureTransport(func(*http.Request) (*http.Response, error) {
				calls++
				sse := `data: {"type":"response.completed","response":{"id":"fixture-response","model":"gpt-6.1-sol","status":"completed","output":[],"usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":1,"total_tokens":11}}}` + "\n\n"
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(sse))}, nil
			})
			ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(transport))
			raw := []byte(`{"model":"gpt-6.1-sol","messages":[{"role":"user","content":"fixture"}]}`)
			req := coreexecutor.Request{Model: "gpt-6.1-sol", Payload: raw}
			opts := coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw, Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "fixture-user"}}
			run := func() error {
				if !stream {
					_, err := manager.Execute(ctx, []string{"codex"}, req, opts)
					return err
				}
				out, err := manager.ExecuteStream(ctx, []string{"codex"}, req, opts)
				if err != nil {
					return err
				}
				for chunk := range out.Chunks {
					if chunk.Err != nil {
						return chunk.Err
					}
				}
				return nil
			}
			if err := run(); statusCode(err) != http.StatusServiceUnavailable || calls != 0 {
				t.Fatalf("pending cycle status=%d upstream calls=%d error=%v", statusCode(err), calls, err)
			}
			current, _ := manager.GetByID(a.ID)
			if !current.NextRetryAfter.IsZero() || current.Unavailable || current.Quota.Exceeded {
				t.Fatalf("pending cycle cooled credential: %+v", current)
			}
			for model, state := range current.ModelStates {
				if !state.NextRetryAfter.IsZero() || state.Unavailable || state.Quota.Exceeded {
					t.Fatalf("pending cycle cooled model %s: %+v", model, state)
				}
			}
			now := time.Now().UTC()
			state := helps.ManagedUpstreamState{Provider: "codex", AccountID: a.ID, PoolID: "pending-cycle-pool", QuotaScope: "workspace", WeeklyWindowSeconds: 604800, WeeklyReset: now.Add(72 * time.Hour), Source: "fixture-confirmed-window", ObservedAt: now, Allowed: true}
			if err := helps.CommitManagedUpstreamState(&cfg, "codex", a, state); err != nil {
				t.Fatal(err)
			}
			if err := run(); err != nil || calls != 1 {
				t.Fatalf("same credential did not recover immediately: calls=%d error=%v", calls, err)
			}
			wrongScope := a.Clone()
			wrongScope.Metadata["account_id"] = "another-workspace"
			if _, err := exec.Execute(ctx, wrongScope, req, opts); statusCode(err) != http.StatusForbidden {
				t.Fatalf("scope mismatch lost binding protection: %v", err)
			}
			unbound := a.Clone()
			unbound.ID = "unbound-import"
			if _, err := exec.Execute(ctx, unbound, req, opts); statusCode(err) != http.StatusForbidden {
				t.Fatalf("unbound import lost authorization protection: %v", err)
			}
		})
	}
}

type rotatingCodexExecutor struct {
	*CodexExecutor
	refreshes int
}

func (e *rotatingCodexExecutor) Refresh(_ context.Context, a *coreauth.Auth) (*coreauth.Auth, error) {
	e.refreshes++
	a.Metadata["access_token"] = fmt.Sprintf("rotated-%d", e.refreshes)
	return a, nil
}

func TestMonitoredCodexFreeOAuthUsesLocalWeek(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			dir := t.TempDir()
			var cfg config.Config
			body := fmt.Sprintf(`clients:
  - id: fixture-user
    api-key: fixture-only
    quotas:
      codex: {weekly-credits: '20'}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: fixture-free-oauth
      pool-id: fixture-free-pool
      weekly-credits: '20'
      ledger-path: '%s'
      reservation: '0.001'
      account-protection: {stop-used-percent: 90, state-ttl-seconds: 60}
`, filepath.ToSlash(filepath.Join(dir, "credits.ndjson")))
			if err := yaml.Unmarshal([]byte(body), &cfg); err != nil {
				t.Fatal(err)
			}
			cfg.AuthDir = dir
			helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return nativeQuotaFixture{} })
			t.Cleanup(func() {
				helps.SetManagedQuotaPluginLookup(nil)
				if err := helps.CloseManagedQuotaLedgers(); err != nil {
					t.Error(err)
				}
			})
			credential := &coreauth.Auth{ID: "fixture-free-oauth", Provider: "codex", Status: coreauth.StatusActive,
				Attributes: map[string]string{"plan_type": "free"}, Metadata: map[string]any{"access_token": "fixture-token", "account_id": "workspace"}}
			clearObservation := func() { helps.InvalidateManagedUpstreamState("codex", credential.ID, "fixture-free-pool") }
			clearObservation()
			t.Cleanup(clearObservation)
			manager := coreauth.NewManager(nil, nil, nil)
			manager.SetConfig(&cfg)
			manager.SetRetryConfig(0, 0, 0)
			rotating := &rotatingCodexExecutor{CodexExecutor: NewCodexExecutor(&cfg)}
			manager.RegisterExecutor(rotating)
			manager.SetCredentialRotationHook(helps.NotifyManagedCredentialRotated)
			if _, err := manager.Register(coreauth.WithSkipPersist(context.Background()), credential); err != nil {
				t.Fatal(err)
			}
			registry.GetGlobalRegistry().RegisterClient(credential.ID, "codex", []*registry.ModelInfo{{ID: "gpt-6-luna"}})
			t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(credential.ID) })
			quotaCalls, inferenceCalls := 0, 0
			rejectPath := ""
			usage := `{"plan_type":"free","rate_limit":{"allowed":false,"limit_reached":true}}`
			transport := officialPlanFixtureTransport(func(r *http.Request) (*http.Response, error) {
				var body, contentType string
				switch r.URL.Path {
				case "/backend-api/wham/usage":
					quotaCalls++
					if r.Method != http.MethodGet || r.Header.Get("ChatGPT-Account-ID") != "workspace" {
						t.Fatalf("unexpected account usage request: %s", r.Method)
					}
					body, contentType = usage, "application/json"
				case "/backend-api/codex/responses":
					inferenceCalls++
					body = `data: {"type":"response.completed","response":{"id":"fixture-response","model":"gpt-6-luna","status":"completed","output":[],"usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":1,"total_tokens":11}}}` + "\n\n"
					contentType = "text/event-stream"
				default:
					t.Fatalf("unexpected upstream path: %s", r.URL.Path)
				}
				if r.URL.Path == rejectPath {
					rejectPath = ""
					return &http.Response{StatusCode: 401, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"access_token_expired"}}`))}, nil
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(transport))
			raw := []byte(`{"model":"gpt-6-luna","messages":[{"role":"user","content":"fixture"}]}`)
			run := func() error {
				req := coreexecutor.Request{Model: "gpt-6-luna", Payload: raw}
				opts := coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw, Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "fixture-user"}}
				if !stream {
					_, err := manager.Execute(ctx, []string{"codex"}, req, opts)
					return err
				}
				out, err := manager.ExecuteStream(ctx, []string{"codex"}, req, opts)
				if err != nil {
					return err
				}
				for chunk := range out.Chunks {
					if chunk.Err != nil {
						return chunk.Err
					}
				}
				return nil
			}
			if err := run(); err == nil || inferenceCalls != 0 || quotaCalls != 1 {
				t.Fatalf("restricted account: quota=%d inference=%d err=%v", quotaCalls, inferenceCalls, err)
			}
			clearObservation()
			usage = `{"plan_type":"free","rate_limit":{"allowed":true,"limit_reached":false,"primary_window":{"used_percent":91,"limit_window_seconds":18000}}}`
			if err := run(); err != nil || inferenceCalls != 1 || quotaCalls != 2 {
				t.Fatalf("allowed account above legacy 90%% percent: quota=%d inference=%d err=%v", quotaCalls, inferenceCalls, err)
			}
			view, err := helps.ReadManagedQuotaState("codex", &cfg)
			if err != nil || !view.Active {
				t.Fatalf("allowed account at 91%% status must stay active: %+v, %v", view, err)
			}
			clearObservation()
			usage = `{"plan_type":"free","rate_limit":{"allowed":true,"limit_reached":false}}`
			if err := run(); err != nil || inferenceCalls != 2 || quotaCalls != 3 {
				t.Fatalf("verified Free account: quota=%d inference=%d err=%v", quotaCalls, inferenceCalls, err)
			}
			view, err = helps.ReadManagedQuotaState("codex", &cfg)
			if err != nil || !view.Active {
				t.Fatalf("Free account status: %+v, %v", view, err)
			}
			weekly := view.Summary.(map[string]helps.QuotaWindowView)["weekly-credits"]
			if weekly.Used <= 0 || weekly.ResetAt == nil || weekly.ResetAt.Add(8*time.Hour).Weekday() != time.Monday || weekly.ResetAt.Add(8*time.Hour).Hour() != 0 {
				t.Fatalf("Free usage did not settle in a local week: %+v", weekly)
			}
			// A failed quota poll must not block an immediately rotated credential.
			clearObservation()
			rejectPath = "/backend-api/wham/usage"
			if err := helps.RefreshManagedUpstreamState(ctx, &cfg, "codex", credential); err == nil {
				t.Fatal("expected 401")
			}
			credential.Metadata["access_token"] = "interactive"
			credential.Metadata["refresh_token"] = "refresh"
			if _, err := manager.Update(ctx, credential); err != nil {
				t.Fatal(err)
			}
			if err := run(); err != nil || quotaCalls != 5 || inferenceCalls != 3 {
				t.Fatalf("interactive recovery: quota=%d inference=%d err=%v", quotaCalls, inferenceCalls, err)
			}
			rejectPath = "/backend-api/codex/responses"
			if err := run(); err != nil || quotaCalls != 6 || inferenceCalls != 5 || rotating.refreshes != 1 {
				t.Fatalf("inference recovery: quota=%d inference=%d refresh=%d err=%v", quotaCalls, inferenceCalls, rotating.refreshes, err)
			}
			clearObservation()
			rejectPath = "/backend-api/wham/usage"
			if err := run(); err != nil || quotaCalls != 8 || inferenceCalls != 6 || rotating.refreshes != 2 {
				t.Fatalf("quota recovery: quota=%d inference=%d refresh=%d err=%v", quotaCalls, inferenceCalls, rotating.refreshes, err)
			}
			// Background quota checks can observe the 401 before the first request.
			rejectPath = "/backend-api/wham/usage"
			current, _ := manager.GetByID(credential.ID)
			if err := helps.RefreshManagedUpstreamState(ctx, &cfg, "codex", current); err == nil {
				t.Fatal("expected background rejection")
			}
			if err := run(); err != nil || quotaCalls != 10 || inferenceCalls != 7 || rotating.refreshes != 3 {
				t.Fatalf("background recovery: quota=%d inference=%d refresh=%d err=%v", quotaCalls, inferenceCalls, rotating.refreshes, err)
			}
			view, err = helps.ReadManagedQuotaState("codex", &cfg)
			if err != nil {
				t.Fatal(err)
			}
			weekly = view.Summary.(map[string]helps.QuotaWindowView)["weekly-credits"]
			now := time.Now().UTC()
			upstreamWeek := helps.ManagedUpstreamState{Provider: "codex", AccountID: credential.ID,
				PoolID: "fixture-free-pool", QuotaScope: "workspace", Source: "https://chatgpt.com/backend-api/wham/usage",
				WeeklyWindowSeconds: 604800, WeeklyReset: now.Add(6 * 24 * time.Hour), ObservedAt: now, Allowed: true}
			if err := helps.CommitManagedUpstreamState(&cfg, "codex", credential, upstreamWeek); err != nil {
				t.Fatal(err)
			}
			view, err = helps.ReadManagedQuotaState("codex", &cfg)
			if err != nil || !view.Active {
				t.Fatalf("confirmed upstream week is unavailable: %+v, %v", view, err)
			}
			confirmed := view.Summary.(map[string]helps.QuotaWindowView)["weekly-credits"]
			if confirmed.Used != weekly.Used || confirmed.ResetAt == nil || !confirmed.ResetAt.Equal(upstreamWeek.WeeklyReset.Truncate(time.Second)) {
				t.Fatalf("switching to an upstream week changed settled use: %+v -> %+v", weekly, confirmed)
			}
			missingWeek := upstreamWeek
			missingWeek.ObservedAt = now.Add(time.Second)
			missingWeek.WeeklyWindowSeconds, missingWeek.WeeklyReset, missingWeek.CodexNoWeeklyWindow = 0, time.Time{}, true
			if err := helps.CommitManagedUpstreamState(&cfg, "codex", credential, missingWeek); err == nil {
				t.Fatal("a missing window replaced an established upstream cycle")
			}
			if err := run(); err == nil || inferenceCalls != 7 {
				t.Fatalf("missing upstream window did not block dispatch: calls=%d err=%v", inferenceCalls, err)
			}
		})
	}
}

func TestMonitoredCodexOAuthUsesManagedSettlementAcrossReset(t *testing.T) {
	for _, renamed := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("stream=%t/renamed=%t", stream, renamed), func(t *testing.T) {
				dir := t.TempDir()
				var cfg config.Config
				document := fmt.Sprintf(`clients:
  - id: fixture-user
    api-key: fixture-only
    quotas:
      codex: {weekly-credits: '0.056'}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: fixture-oauth
      pool-id: fixture-pool
      weekly-credits: '0.056'
      ledger-path: '%s'
      reservation: '0.001'
      account-protection: {stop-used-percent: 90, state-ttl-seconds: 3600}
`, filepath.ToSlash(filepath.Join(dir, "credits.ndjson")))
				if err := yaml.Unmarshal([]byte(document), &cfg); err != nil {
					t.Fatal(err)
				}
				cfg.AuthDir = dir
				updatedRates := false
				cfg.OfficialRateSource = func(profile string, base quotameter.Rates) (quotameter.Rates, bool) {
					if profile != providerrates.CodexBusiness {
						t.Fatalf("Team credential selected %q", profile)
					}
					if !updatedRates {
						return base, false
					}
					base.Version = "fixture-verified-rate-update"
					base.Catalog = map[string]quotameter.Price{
						"gpt-6.1-sol:standard": {Input: "100", Cached: "2.5", Output: "250", Divisor: 1_000_000, Multiplier: "1"},
					}
					return base, true
				}
				helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return nativeQuotaFixture{} })
				t.Cleanup(func() {
					helps.SetManagedQuotaPluginLookup(nil)
					helps.RegisterManagedUpstreamRefresher("codex", nil)
					if err := helps.CloseManagedQuotaLedgers(); err != nil {
						t.Error(err)
					}
				})
				at := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
				start := at.Add(-2 * time.Hour)
				helps.RegisterManagedUpstreamRefresher("codex", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
					return helps.ManagedUpstreamState{Provider: "codex", AccountID: "fixture-oauth", PoolID: "fixture-pool", QuotaScope: "workspace", Source: "fixture-usage", WeeklyWindowSeconds: 604800, ObservedAt: at, WeeklyReset: start.Add(7 * 24 * time.Hour), Allowed: true}, nil
				})
				a := &coreauth.Auth{ID: "fixture-oauth", Provider: "codex", Metadata: map[string]any{"access_token": "fixture-token", "account_id": "workspace"},
					Attributes: map[string]string{"plan_type": "self_serve_business_prolite", "header:Authorization": "$X-Override-Authorization", "header:Chatgpt-Account-Id": "$X-Override-Workspace", "header:X-Fixture-Custom": "kept"}}
				if helps.MonitoredCodexOAuth(&cfg, a) {
					t.Fatal("import alone authorized managed OAuth")
				}
				if err := helps.RefreshManagedUpstreamState(context.Background(), &cfg, "codex", a); err != nil {
					t.Fatal(err)
				}
				requested, resolved := "gpt-6.1-sol", "gpt-6.1-sol"
				if renamed {
					a.Prefix = "team"
					coreauth.SetOAuthModelAliasesAttribute(a, []config.OAuthModelAlias{{Name: resolved, Alias: "writer"}})
					m := coreauth.NewManager(nil, nil, nil)
					requested = "team-writer(high)"
					resolved = m.ResolveExecutionModel(a, requested)
					if resolved != "gpt-6.1-sol(high)" {
						t.Fatal(resolved)
					}
				}
				calls := 0
				transport := officialPlanFixtureTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.URL.String() != "https://chatgpt.com/backend-api/codex/responses" || r.Header.Get("ChatGPT-Account-ID") != "workspace" || r.Header.Get("Authorization") != "Bearer fixture-token" {
						t.Fatal("changed OAuth resource or account")
					}
					if r.Header.Get("X-Fixture-Custom") != "kept" {
						t.Fatal("unrelated custom header was removed")
					}
					raw, _ := io.ReadAll(r.Body)
					if gjson.GetBytes(raw, "model").String() != "gpt-6.1-sol" || renamed && gjson.GetBytes(raw, "reasoning.effort").String() != "high" {
						t.Errorf("incorrect upstream request %s", raw)
					}
					if gjson.GetBytes(raw, "stream").Bool() != true || gjson.GetBytes(raw, "store").Bool() != false || gjson.GetBytes(raw, "input.0.content").String() != "fixture only" {
						t.Fatalf("invalid Responses translation: %s", raw)
					}
					sse := `data: {"type":"response.completed","response":{"id":"fixture-response","model":"gpt-6.1-sol","status":"completed","output":[{"id":"message-fixture","type":"message","role":"assistant","content":[{"type":"output_text","text":"2"}]}],"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":400},"output_tokens":100,"total_tokens":1100}}}` + "\n\n"
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(sse))}, nil
				})
				ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(transport))
				e := NewCodexExecutor(&cfg)
				raw := []byte(`{"model":"gpt-6.1-sol","messages":[{"role":"user","content":"fixture only"}]}`)
				raw = []byte(strings.Replace(string(raw), "gpt-6.1-sol", requested, 1))
				opts := coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw, Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "fixture-user", coreexecutor.RequestedModelMetadataKey: requested},
					Headers: http.Header{"X-Override-Authorization": {"Bearer unrelated-token"}, "X-Override-Workspace": {"unrelated-workspace"}}}
				run := func() error {
					if stream {
						out, err := e.ExecuteStream(ctx, a, coreexecutor.Request{Model: resolved, Payload: raw}, opts)
						if err != nil {
							return err
						}
						for c := range out.Chunks {
							if c.Err != nil {
								return c.Err
							}
						}
						return nil
					}
					out, err := e.Execute(ctx, a, coreexecutor.Request{Model: resolved, Payload: raw}, opts)
					if err == nil && gjson.GetBytes(out.Payload, "usage.total_tokens").Int() != 1100 {
						t.Fatalf("token usage omitted: %s", out.Payload)
					}
					return err
				}
				if err := run(); err != nil {
					t.Fatal(err)
				}
				updatedRates = true
				beforeReset, err := helps.ReadManagedQuotaState("codex", &cfg)
				if err != nil || beforeReset.Summary.(map[string]helps.QuotaWindowView)["weekly-credits"].Used.String() != "0.056" {
					t.Fatalf("publishing a rate changed the settled charge: %+v, %v", beforeReset.Summary, err)
				}
				if err := run(); err == nil || calls != 1 {
					t.Fatal("exhausted period reached upstream")
				}
				start = start.Add(time.Hour)
				for range 2 {
					at = at.Add(10 * time.Second)
					if err := helps.RefreshManagedUpstreamState(ctx, &cfg, "codex", a); err != nil {
						t.Fatal(err)
					}
				}
				if err := run(); err != nil {
					t.Fatalf("confirmed reset did not restore allocated capacity: %v", err)
				}
				if calls != 2 {
					t.Fatal("reset did not admit exactly one new generation")
				}
				view, err := helps.ReadManagedQuotaState("codex", &cfg)
				if err != nil {
					t.Fatal(err)
				}
				windows := view.Summary.(map[string]helps.QuotaWindowView)
				if windows["weekly-credits"].Used.String() != "0.086" || windows["weekly-credits"].Limit.String() != "0.056" {
					t.Fatalf("new period included old charges or changed budget: %+v", view.Summary)
				}
				a.Metadata["account_id"] = "other-workspace"
				if helps.MonitoredCodexOAuth(&cfg, a) {
					t.Fatal("workspace switch inherited another account cycle")
				}
			})
		}
	}
}

func TestMonitoredCodexOAuthPendingResponseCompatibility(t *testing.T) {
	completed := func(tier string) string {
		return `data: {"type":"response.completed","response":{"id":"fixture-response","model":"gpt-6.1-sol","status":"completed",` + tier + `"output":[{"id":"message-fixture","type":"message","role":"assistant","content":[{"type":"output_text","text":"2"}]}],"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":400},"output_tokens":100,"total_tokens":1100}}}` + "\n\n"
	}
	absent := "data: {\"type\":\"response.created\",\"response\":{\"model\":\"gpt-6.1-sol\"}}\n\n"
	nullUsage := "data: {\"type\":\"response.created\",\"response\":{\"model\":\"gpt-6.1-sol\",\"usage\":null}}\n\n"
	cases := []struct {
		name, first, wantUsed  string
		firstFails, legacyNull bool
	}{
		{"absent_usage_interrupted", absent, "0.056", true, false},
		{"null_usage_interrupted", nullUsage, "0.056", true, false},
		{"null_usage_failed", "data: {\"type\":\"response.failed\",\"response\":{\"model\":\"gpt-6.1-sol\",\"usage\":null}}\n\n", "0.056", true, false},
		{"null_then_completed", nullUsage + completed(`"service_tier":"default",`), "0.112", false, false},
		{"default_tier", completed(`"service_tier":"default",`), "0.112", false, false},
		{"priority_tier", completed(`"service_tier":"priority",`), "0.168", false, false},
		{"fast_tier", completed(`"service_tier":"fast",`), "0.168", false, false},
		{"null_tier", completed(`"service_tier":null,`), "0.112", false, false},
		{"legacy_null_replayed", completed(`"service_tier":"default",`), "0.112", false, true},
	}
	for _, stream := range []bool{false, true} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("stream_%v/%s", stream, tc.name), func(t *testing.T) {
				dir := t.TempDir()
				var cfg config.Config
				document := fmt.Sprintf(`clients:
  - id: fixture-user
    api-key: fixture-only
    quotas:
      codex: {weekly-credits: '1'}
plugins:
  enabled: true
  configs:
    codex-key-quota:
      enabled: true
      account-id: fixture-oauth
      pool-id: fixture-pool
      weekly-credits: '1'
      ledger-path: '%s'
      reservation: '0.001'
      account-protection: {stop-used-percent: 90, state-ttl-seconds: 3600}
`, filepath.ToSlash(filepath.Join(dir, "credits.ndjson")))
				if err := yaml.Unmarshal([]byte(document), &cfg); err != nil {
					t.Fatal(err)
				}
				cfg.AuthDir = dir
				helps.SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return nativeQuotaFixture{} })
				t.Cleanup(func() {
					helps.SetManagedQuotaPluginLookup(nil)
					helps.RegisterManagedUpstreamRefresher("codex", nil)
					if err := helps.CloseManagedQuotaLedgers(); err != nil {
						t.Error(err)
					}
				})
				at := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
				helps.RegisterManagedUpstreamRefresher("codex", func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (helps.ManagedUpstreamState, error) {
					return helps.ManagedUpstreamState{Provider: "codex", AccountID: "fixture-oauth", PoolID: "fixture-pool", QuotaScope: "workspace", Source: "fixture-usage", WeeklyWindowSeconds: 604800, ObservedAt: at, WeeklyReset: at.Add(7*24*time.Hour - 2*time.Hour), Allowed: true}, nil
				})
				auth := &coreauth.Auth{ID: "fixture-oauth", Provider: "codex", Metadata: map[string]any{"access_token": "fixture-token", "account_id": "workspace"}}
				if err := helps.RefreshManagedUpstreamState(context.Background(), &cfg, "codex", auth); err != nil {
					t.Fatal(err)
				}

				if tc.legacyNull {
					if err := helps.CloseManagedQuotaLedgers(); err != nil {
						t.Fatal(err)
					}
					journal, err := quotameter.Open(filepath.Join(dir, "credits.ndjson"))
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := journal.Close(); err != nil {
							t.Error(err)
						}
					})
					rates := quotameter.Rates{Provider: "codex", Version: quotameter.CurrentRateVersion, DispatchAt: at}
					if err := rates.Freeze(); err != nil {
						t.Fatal(err)
					}
					limit, _ := quotameter.ParseAmount("1")
					reserve, _ := quotameter.ParseAmount("0.001")
					policy := quotameter.Policy{Provider: "codex", AccountID: "fixture-oauth", PoolID: "fixture-pool", Unit: "credits", Weekly: limit, ClientWeekly: limit, Reserve: reserve, CycleStart: at.Add(-2 * time.Hour), Rates: rates}
					snapshot := quotameter.AttemptSnapshot{AttemptID: "legacy-null", ExecutionID: "legacy-execution", ClientID: "fixture-user", Policy: policy}
					if err := journal.Admit(snapshot, at); err != nil {
						t.Fatal(err)
					}
					if err := journal.Dispatch(snapshot.AttemptID, at); err != nil {
						t.Fatal(err)
					}
					err = journal.Observe(snapshot.AttemptID, quotameter.Usage{Model: "gpt-6.2-sol", Mode: "cumulative", EventID: snapshot.AttemptID + ":usage", Revision: 2, Raw: json.RawMessage(`null`)}, at)
					if err == nil || err.Error() != "invalid usage observation" {
						t.Fatalf("legacy fixture did not preserve null misuse: %v", err)
					}
					if err := journal.Finish(snapshot.AttemptID, at); err != nil {
						t.Fatal(err)
					}
					if err := journal.Close(); err != nil {
						t.Fatal(err)
					}
				}

				calls := 0
				transport := officialPlanFixtureTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.URL.String() != "https://chatgpt.com/backend-api/codex/responses" {
						t.Fatal("changed OAuth endpoint")
					}
					data := completed(`"service_tier":"default",`)
					if calls == 1 {
						data = tc.first
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
				})
				ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(transport))
				e := NewCodexExecutor(&cfg)
				raw := []byte(`{"model":"gpt-6.1-sol","messages":[{"role":"user","content":"fixture only"}]}`)
				opts := coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: raw, Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "fixture-user"}}
				run := func() error {
					if stream {
						out, err := e.ExecuteStream(ctx, auth, coreexecutor.Request{Model: "gpt-6.1-sol", Payload: raw}, opts)
						if err != nil {
							return err
						}
						var runErr error
						for chunk := range out.Chunks {
							if chunk.Err != nil {
								runErr = chunk.Err
							}
						}
						return runErr
					}
					out, err := e.Execute(ctx, auth, coreexecutor.Request{Model: "gpt-6.1-sol", Payload: raw}, opts)
					if err == nil && gjson.GetBytes(out.Payload, "usage.total_tokens").Int() != 1100 {
						t.Fatalf("token usage omitted: %s", out.Payload)
					}
					return err
				}
				if err := run(); (err != nil) != tc.firstFails {
					t.Fatalf("unexpected first response: %v", err)
				}
				if err := run(); err != nil {
					t.Fatalf("follow-up request rejected after %s: %v", tc.name, err)
				}
				if calls != 2 {
					t.Fatalf("follow-up request did not reach upstream: calls=%d", calls)
				}
				state, err := helps.ReadManagedQuotaState("codex", &cfg)
				if err != nil {
					t.Fatal(err)
				}
				window := state.Summary.(map[string]helps.QuotaWindowView)["weekly-credits"]
				if window.Used.String() != tc.wantUsed {
					t.Fatalf("unexpected settled credits: got=%s want=%s", window.Used.String(), tc.wantUsed)
				}
				wantReserved := "0"
				if tc.firstFails || tc.legacyNull {
					wantReserved = "0.001"
				}
				if window.Reserved.String() != wantReserved {
					t.Fatalf("pending reservation changed: got=%s want=%s", window.Reserved.String(), wantReserved)
				}
			})
		}
	}
}

func TestManagedCodexPermanentRejectionIsNotRefreshable(t *testing.T) {
	var marker helps.RefreshableOAuthRejection
	if errors.As(codexOAuthAccessError([]byte(`{"error":{"code":"refresh_token_invalidated"}}`)), &marker) {
		t.Fatal("invalidated grant retried")
	}
	if !errors.As(codexOAuthAccessError([]byte(`{"error":{"code":"access_token_expired"}}`)), &marker) {
		t.Fatal("expired access token cannot refresh")
	}
}
