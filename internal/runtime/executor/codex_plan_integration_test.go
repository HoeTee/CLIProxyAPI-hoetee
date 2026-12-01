package executor

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v7/sdk/translator"
	"github.com/tidwall/gjson"
	"gopkg.in/yaml.v3"
)

type officialPlanFixtureTransport func(*http.Request) (*http.Response, error)

func (f officialPlanFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOfficialPlanVerifiedFlowSettlesCreditsAndDeniesNextAttempt(t *testing.T) {
	for _, test := range []struct{ stream, localWindow bool }{{false, false}, {true, false}, {true, true}} {
		stream := test.stream
		t.Run(fmt.Sprintf("stream=%t/local-window=%t", stream, test.localWindow), func(t *testing.T) {
			const model = "gpt-6.1-sol"
			const subject = "official-plan-verified-fixture"
			const clientID = "oaiapp_official_plan_fixture"
			const accessToken = "local-fixture-access-no-real-credential"
			key, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			var nonce, challenge string
			var grants, signingKeys, catalogs, generations atomic.Int32
			reset := time.Now().UTC().Truncate(time.Second).Add(6 * 24 * time.Hour)
			quotaHeaders := http.Header{"X-Codex-Primary-Window-Minutes": {"10080"}, "X-Codex-Primary-Used-Percent": {"10"}, "X-Codex-Primary-Reset-At": {fmt.Sprint(reset.Unix())}}
			if test.localWindow {
				quotaHeaders = nil
			}
			sign := func(claims map[string]any) string {
				header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "fixture-rsa"})
				payload, _ := json.Marshal(claims)
				unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
				hash := sha256.Sum256([]byte(unsigned))
				signature, errSign := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
				if errSign != nil {
					t.Fatal(errSign)
				}
				return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature)
			}
			response := func(r *http.Request, contentType string, body []byte) *http.Response {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(bytes.NewReader(body)), Request: r}
			}
			transport := officialPlanFixtureTransport(func(r *http.Request) (*http.Response, error) {
				// There is no default transport fallback: an unexpected destination
				// fails the test rather than reaching a real account or paid endpoint.
				switch r.URL.String() {
				case codexauth.PlanTokenURL:
					grants.Add(1)
					if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
						return nil, fmt.Errorf("incorrect token exchange method or content type")
					}
					if errParse := r.ParseForm(); errParse != nil {
						return nil, errParse
					}
					form := r.PostForm
					verifierHash := sha256.Sum256([]byte(form.Get("code_verifier")))
					if form.Get("grant_type") != "authorization_code" || form.Get("client_id") != clientID || form.Get("code") != "local-code" || form.Get("resource") != codexauth.PlanResource || form.Get("redirect_uri") != "http://127.0.0.1:1455/auth/callback" || base64.RawURLEncoding.EncodeToString(verifierHash[:]) != challenge {
						return nil, fmt.Errorf("token exchange changed the issued ID, resource, callback or PKCE verifier")
					}
					now := time.Now().UTC()
					token := sign(map[string]any{"iss": codexauth.PlanIssuer, "aud": clientID, "sub": subject, "nonce": nonce, "exp": now.Add(time.Hour).Unix(), "iat": now.Unix(), "email": "fixture@example.test"})
					body, _ := json.Marshal(map[string]any{"id_token": token, "access_token": accessToken, "refresh_token": "local-fixture-refresh", "token_type": "Bearer", "expires_in": 3600, "scope": "openid profile email offline_access resource.invoke " + codexauth.PlanDirectScope})
					return response(r, "application/json", body), nil
				case codexauth.PlanJWKSURL:
					signingKeys.Add(1)
					body, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "fixture-rsa", "alg": "RS256", "use": "sig", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
					return response(r, "application/json", body), nil
				case codexauth.PlanResource + "/models":
					catalogs.Add(1)
					if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+accessToken {
						return nil, fmt.Errorf("model catalog did not use the verified account access token")
					}
					resp := response(r, "application/json", []byte(`{"models":[{"slug":"gpt-6.1-sol","display_name":"Verified fixture model","visibility":"list"}]}`))
					for name, values := range quotaHeaders {
						resp.Header[name] = append([]string(nil), values...)
					}
					return resp, nil
				case codexauth.PlanResource + "/responses":
					generations.Add(1)
					body, errRead := io.ReadAll(r.Body)
					if errRead != nil {
						return nil, errRead
					}
					if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+accessToken || gjson.GetBytes(body, "model").String() != model || !gjson.GetBytes(body, "stream").Bool() || gjson.GetBytes(body, "store").Bool() || !gjson.GetBytes(body, "input").IsArray() {
						return nil, fmt.Errorf("official inference contract or verified bearer credential changed")
					}
					if r.Header.Get("Chatgpt-Account-Id") != "" {
						return nil, fmt.Errorf("legacy backend-api account headers entered the official Plan flow")
					}
					if gjson.GetBytes(body, "max_output_tokens").Int() != 120 ||
						gjson.GetBytes(body, "max_tokens").Exists() || gjson.GetBytes(body, "future_client_flag").Exists() {
						return nil, fmt.Errorf("official inference did not translate the limit and drop the unknown field")
					}
					event := `{"type":"response.completed","response":{"id":"resp-local-fixture","model":"gpt-6.1-sol","service_tier":"default","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"verified Plan fixture"}]}],"usage":{"input_tokens":1000,"input_tokens_details":{"cached_tokens":400},"output_tokens":100}}}`
					resp := response(r, "text/event-stream", []byte("event: response.completed\ndata: "+event+"\n\n"))
					for name, values := range quotaHeaders {
						resp.Header[name] = append([]string(nil), values...)
					}
					return resp, nil
				default:
					return nil, fmt.Errorf("unexpected network destination blocked by fixture: %s", r.URL.String())
				}
			})
			client := &http.Client{Transport: transport}
			dir := t.TempDir()
			service := codexauth.NewPlanServiceWithHTTPClient(filepath.Join(dir, "codex-plan-v1"), client)
			authorize, state, err := service.Begin(context.Background(), "http://127.0.0.1:1455/auth/callback", "")
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := url.Parse(authorize)
			if err != nil {
				t.Fatal(err)
			}
			query := parsed.Query()
			nonce = query.Get("nonce")
			challenge = query.Get("code_challenge")
			if parsed.Scheme+"://"+parsed.Host+parsed.Path != codexauth.PlanAuthorizeURL || query.Get("client_id") != "dynamic_agent_client" || nonce == "" || state == "" || challenge == "" || query.Get("code_challenge_method") != "S256" || query.Get("resource") != codexauth.PlanResource || !strings.Contains(query.Get("scope"), codexauth.PlanDirectScope) {
				t.Fatal("official authorization contract was not generated")
			}
			status, err := service.Complete(context.Background(), url.Values{"state": {state}, "code": {"local-code"}, "client_id": {clientID}})
			if err != nil {
				t.Fatal(err)
			}
			if !status.IdentityVerified || !status.PlanAuthorized || status.Subject != subject || status.ClientID != clientID || status.State != "deployment_pending" {
				t.Fatalf("identity/scope verification failed: %+v", status)
			}
			if _, err = service.Session(context.Background(), status.RegistrationID); err == nil {
				t.Fatal("deployment confirmation was bypassed")
			}
			status, err = service.ConfirmDeploymentEvidence(context.Background(), status.RegistrationID, true, "local fixture: explicit confirmed deployment eligibility")
			if err != nil || status.State != "ready" {
				t.Fatalf("deployment confirmation: %+v %v", status, err)
			}
			session, err := service.Session(context.Background(), status.RegistrationID)
			if err != nil {
				t.Fatal(err)
			}
			models, err := session.Models(context.Background(), client)
			if err != nil || len(models) != 1 || models[0].Slug != model {
				t.Fatalf("account catalog: %+v %v", models, err)
			}

			ledger := filepath.ToSlash(filepath.Join(dir, "credits.ndjson"))
			var cfg config.Config
			document := fmt.Sprintf("clients:\n  - id: plan-fixture-user\n    api-key: local-downstream-fixture\n    allowed-providers: [codex]\n    quotas:\n      codex: {weekly-credits: '0.056'}\nplugins:\n  enabled: true\n  configs:\n    codex-key-quota:\n      enabled: true\n      account-id: %s\n      pool-id: official-plan-fixture-%t\n      weekly-credits: '0.056'\n      ledger-path: '%s'\n      reservation: '0.001'\n      account-protection: {stop-used-percent: 90, state-ttl-seconds: 3600}\n", subject, stream, ledger)
			if test.localWindow {
				document += fmt.Sprintf("      local-weekly-window: true\n      weekly-anchor: %s\n", reset.Add(-7*24*time.Hour).Format(time.RFC3339))
			}
			if err = yaml.Unmarshal([]byte(document), &cfg); err != nil {
				t.Fatal(err)
			}
			cfg.AuthDir = dir
			if err = cfg.ValidateClients(); err != nil {
				t.Fatal(err)
			}
			helps.SetManagedQuotaPluginLookup(func(id string) pluginapi.ClientQuotaPlugin {
				if id == "codex-key-quota" {
					return nativeQuotaFixture{}
				}
				return nil
			})
			t.Cleanup(func() {
				helps.SetManagedQuotaPluginLookup(nil)
				if errClose := helps.CloseManagedQuotaLedgers(); errClose != nil {
					t.Error(errClose)
				}
			})
			auth := &coreauth.Auth{ID: "plan:" + status.RegistrationID, Provider: "codex", Status: coreauth.StatusActive, Runtime: session, Attributes: map[string]string{"connection_type": codexauth.PlanConnectionType, "quota_account_id": subject}}
			// Read actual mock response headers through the normal trusted quota
			// adapter. No model generation is used to bootstrap account allowance.
			token, err := session.AccessToken(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			catalogRequest, _ := http.NewRequest(http.MethodGet, codexauth.PlanResource+"/models", nil)
			catalogRequest.Header.Set("Authorization", "Bearer "+token)
			catalogResponse, err := client.Do(catalogRequest)
			if err != nil {
				t.Fatal(err)
			}
			_ = catalogResponse.Body.Close()
			if !test.localWindow {
				if err = helps.ObserveManagedUpstreamHeaders(&cfg, "codex", auth, catalogResponse.Header, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(transport))
			executor := NewCodexExecutor(&cfg)
			payload := []byte(`{"model":"gpt-6.1-sol","messages":[{"role":"user","content":"fixture only"}],"max_tokens":120,"future_client_flag":true,"stream":false}`)
			opts := coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, OriginalRequest: payload, Metadata: map[string]any{coreexecutor.ClientIDMetadataKey: "plan-fixture-user", "execution_id": "verified-plan-flow"}}
			if stream {
				payload = []byte(`{"model":"gpt-6.1-sol","input":[{"role":"user","content":"fixture only"}],"max_output_tokens":120,"future_client_flag":true,"store":false,"stream":true}`)
				opts.SourceFormat = sdktranslator.FormatOpenAIResponse
				opts.OriginalRequest = payload
				opts.Stream = true
				result, errStream := executor.ExecuteStream(ctx, auth, coreexecutor.Request{Model: model, Payload: payload}, opts)
				if errStream != nil {
					t.Fatal(errStream)
				}
				var received []byte
				for chunk := range result.Chunks {
					if chunk.Err != nil {
						t.Fatal(chunk.Err)
					}
					received = append(received, chunk.Payload...)
				}
				if !bytes.Contains(received, []byte("response.completed")) {
					t.Fatalf("official completed event was not returned: %s", received)
				}
			} else {
				result, errExecute := executor.Execute(ctx, auth, coreexecutor.Request{Model: model, Payload: payload}, opts)
				if errExecute != nil {
					t.Fatal(errExecute)
				}
				if gjson.GetBytes(result.Payload, "choices.0.message.content").String() != "verified Plan fixture" {
					t.Fatalf("Chat adaptation did not return the completed response: %s", result.Payload)
				}
				if usage := gjson.GetBytes(result.Payload, "usage"); usage.Get("prompt_tokens").Int() != 1000 ||
					usage.Get("completion_tokens").Int() != 100 || usage.Get("total_tokens").Int() != 1100 ||
					usage.Get("prompt_tokens_details.cached_tokens").Int() != 400 {
					t.Fatalf("Chat adaptation did not preserve token usage: %s", usage.Raw)
				}
			}
			if grants.Load() != 1 || signingKeys.Load() == 0 || catalogs.Load() < 3 || generations.Load() != 1 {
				t.Fatalf("flow did not use the complete verified route: grants=%d keys=%d catalogs=%d generations=%d", grants.Load(), signingKeys.Load(), catalogs.Load(), generations.Load())
			}
			if err = helps.CloseManagedQuotaLedgers(); err != nil {
				t.Fatal(err)
			}
			journal, err := quotameter.Open(ledger)
			if err != nil {
				t.Fatal(err)
			}
			snapshots := journal.Snapshots()
			if err = journal.Close(); err != nil {
				t.Fatal(err)
			}
			var bill *quotameter.AttemptSnapshot
			for i := range snapshots {
				if snapshots[i].State != "binding" {
					bill = &snapshots[i]
				}
			}
			expected, _ := quotameter.ParseAmount("0.056")
			if bill == nil || bill.State != "settled" || bill.Unit != "credits" || bill.Charged != expected || bill.Reserved != 0 || bill.ClientID != "plan-fixture-user" || bill.AccountID != subject || bill.Usage == nil {
				t.Fatalf("verified request did not durably settle exact Credits: %+v", bill)
			}
			// A second real public executor call reopens the durable ledger. Its
			// exhausted budget must stop admission before another inference send.
			if stream {
				_, err = executor.ExecuteStream(ctx, auth, coreexecutor.Request{Model: model, Payload: payload}, opts)
			} else {
				_, err = executor.Execute(ctx, auth, coreexecutor.Request{Model: model, Payload: payload}, opts)
			}
			if err == nil || !strings.Contains(err.Error(), "weekly quota exhausted") || generations.Load() != 1 {
				t.Fatalf("settled budget was bypassed after ledger reopen: err=%v generations=%d", err, generations.Load())
			}
		})
	}
}
