package codex

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlanCancelConsumesOnlySelectedPendingFlow(t *testing.T) {
	service := NewPlanService(t.TempDir())
	service.hostID = "fixture-host"
	start := func() PlanSignIn {
		flow, err := service.StartManual(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		return flow
	}
	first, second := start(), start()
	if service.Cancel("unknown") || !service.Cancel(first.State) || service.Cancel(first.State) {
		t.Fatal("cancellation must consume a pending state exactly once")
	}
	if _, ok := service.Flow(first.State); ok {
		t.Fatal("cancelled flow is still visible")
	}
	if _, ok := service.pending[first.State]; ok {
		t.Fatal("cancelled flow retained its verifier")
	}
	if _, err := service.CompleteManual(t.Context(), first.State, first.RedirectURI+"?code=test&state="+first.State); err == nil {
		t.Fatal("cancelled callback accepted")
	}
	if flow, ok := service.Flow(second.State); !ok || flow.Status != "waiting" {
		t.Fatal("unrelated flow lost")
	}
}

func TestPlanHTTPClientInjectionKeepsOfficialEndpointsAndCopiesClient(t *testing.T) {
	redirectError := errors.New("original redirect policy")
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return redirectError }}
	service := NewPlanServiceWithHTTPClient(t.TempDir(), client)
	if service.httpClient == client || client.Timeout != time.Second || service.httpClient.Timeout != 30*time.Second {
		t.Fatal("credential client was not copied with its acquisition timeout")
	}
	if client.CheckRedirect(nil, nil) != redirectError || service.httpClient.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("credential redirect policy mutated the shared client or permits redirects")
	}
	if service.authorizeURL != PlanAuthorizeURL || service.tokenURL != PlanTokenURL || service.jwksURL != PlanJWKSURL || service.issuer != PlanIssuer || service.resource != PlanResource {
		t.Fatal("transport injection changed fixed official endpoints")
	}
}

type planAuthFixture struct {
	service       *PlanService
	server        *httptest.Server
	key           *rsa.PrivateKey
	now           time.Time
	nonce         string
	scope         string
	subject       string
	grantCount    atomic.Int32
	refreshStatus atomic.Int32
	lastForm      url.Values
	planType      string
}

func newPlanAuthFixture(t *testing.T) *planAuthFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &planAuthFixture{key: key, now: time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC), scope: "openid profile email offline_access resource.invoke " + PlanDirectScope, subject: "verified-user"}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/jwks" {
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "fixture", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
			return
		}
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		if errParse := r.ParseForm(); errParse != nil {
			t.Error(errParse)
			w.WriteHeader(400)
			return
		}
		f.lastForm = r.PostForm
		f.grantCount.Add(1)
		if status := f.refreshStatus.Load(); status != 0 && r.PostForm.Get("grant_type") == "refresh_token" {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(int(status))
			return
		}
		claims := map[string]any{"iss": PlanIssuer, "sub": f.subject, "aud": r.PostForm.Get("client_id"), "exp": f.now.Add(time.Hour).Unix(), "iat": f.now.Unix(), "email": "verified@example.test"}
		if f.planType != "" {
			claims["https://api.openai.com/auth"] = map[string]string{"chatgpt_plan_type": f.planType}
		}
		if r.PostForm.Get("grant_type") == "authorization_code" {
			claims["nonce"] = f.nonce
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id_token": f.sign(t, claims), "access_token": "fixture-access-" + r.PostForm.Get("grant_type"), "refresh_token": "fixture-rotated-refresh", "token_type": "Bearer", "scope": f.scope, "expires_in": 3600})
	}))
	t.Cleanup(f.server.Close)
	f.service = NewPlanService(t.TempDir())
	f.service.jwksURL = f.server.URL + "/jwks"
	f.service.tokenURL = f.server.URL + "/token"
	f.service.now = func() time.Time { return f.now }
	return f
}

func (f *planAuthFixture) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "fixture"})
	body, _ := json.Marshal(claims)
	message := base64.RawURLEncoding.EncodeToString(head) + "." + base64.RawURLEncoding.EncodeToString(body)
	hash := sha256.Sum256([]byte(message))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (f *planAuthFixture) complete(t *testing.T) PlanStatus {
	t.Helper()
	authURL, state, err := f.service.Begin(context.Background(), "http://127.0.0.1:1455/auth/callback", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	f.nonce = u.Query().Get("nonce")
	if u.Query().Get("client_id") != "dynamic_agent_client" || u.Query().Get("agent_name_hint") != "CLIProxyAPI" || u.Query().Get("resource") != PlanResource || u.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("incorrect authorization contract: %s", authURL)
	}
	status, err := f.service.Complete(context.Background(), url.Values{"state": {state}, "code": {"fixture-code"}, "client_id": {"oaiapp_fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if f.lastForm.Get("client_id") != "oaiapp_fixture" || f.lastForm.Get("resource") != PlanResource || f.lastForm.Get("redirect_uri") != "http://127.0.0.1:1455/auth/callback" || len(f.lastForm.Get("code_verifier")) < 43 {
		t.Fatal("code exchange did not retain issued client ID, callback and PKCE")
	}
	return status
}

func TestPlanManualCallbackValidatesURLStateAndRetainsPKCE(t *testing.T) {
	f := newPlanAuthFixture(t)
	flow, err := f.service.StartManual(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(flow.AuthorizationURL)
	f.nonce = u.Query().Get("nonce")
	q := url.Values{"state": {flow.State}, "code": {"fixture-code"}, "client_id": {"oaiapp_fixture"}}
	for _, invalid := range []string{
		"https://example.test/auth/callback?" + q.Encode(),
		flow.RedirectURI + "?state=other&code=fixture-code",
	} {
		if _, err := f.service.CompleteManual(context.Background(), flow.State, invalid); err == nil {
			t.Fatal("invalid callback was accepted")
		}
	}
	if f.grantCount.Load() != 0 {
		t.Fatal("invalid callback reached the token endpoint")
	}
	status, err := f.service.CompleteManual(context.Background(), flow.State, flow.RedirectURI+"?"+q.Encode())
	if err != nil || !status.IdentityVerified || !status.PlanAuthorized {
		t.Fatalf("manual callback: %+v %v", status, err)
	}
	got, ok := f.service.Flow(flow.State)
	if !ok || got.Status != "complete" || got.Connection == nil {
		t.Fatalf("manual flow not completed: %+v", got)
	}
	if f.lastForm.Get("redirect_uri") != flow.RedirectURI || len(f.lastForm.Get("code_verifier")) < 43 {
		t.Fatal("manual callback lost the original redirect or PKCE verifier")
	}
	if _, err := f.service.CompleteManual(context.Background(), flow.State, flow.RedirectURI+"?"+q.Encode()); err == nil {
		t.Fatal("manual callback replay accepted")
	}
	got, _ = f.service.Flow(flow.State)
	if got.Status != "complete" || f.grantCount.Load() != 1 {
		t.Fatal("callback replay changed the completed flow")
	}
}

func TestPlanRegistrationIdentityScopeAndDeploymentAreIndependent(t *testing.T) {
	f := newPlanAuthFixture(t)
	status := f.complete(t)
	if !status.IdentityVerified || !status.PlanAuthorized || status.State != "deployment_pending" {
		t.Fatalf("incorrect verified status: %+v", status)
	}
	if _, err := f.service.Session(context.Background(), status.RegistrationID); err == nil {
		t.Fatal("unconfirmed deployment was usable")
	}
	if _, err := f.service.ConfirmDeployment(context.Background(), status.RegistrationID, true); err == nil {
		t.Fatal("missing eligibility evidence was accepted")
	}
	status, err := f.service.ConfirmDeploymentEvidence(context.Background(), status.RegistrationID, true, "fixture: operator's verified official deployment eligibility")
	if err != nil || status.State != "ready" {
		t.Fatalf("confirmed status: %+v %v", status, err)
	}
	session, err := f.service.Session(context.Background(), status.RegistrationID)
	if err != nil {
		t.Fatal(err)
	}
	if token, errToken := session.AccessToken(context.Background()); errToken != nil || token == "" {
		t.Fatal("verified session unavailable", errToken)
	}
	b, _ := json.Marshal(status)
	if strings.Contains(string(b), "fixture-access") || strings.Contains(string(b), "rotated-refresh") || strings.Contains(string(b), "id_token") {
		t.Fatal("status exposed secret material")
	}
	urlAuth, _, err := f.service.Begin(context.Background(), "http://127.0.0.1:54321/auth/callback", status.RegistrationID)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(urlAuth)
	if u.Query().Get("client_id") != "oaiapp_fixture" || u.Query().Has("agent_name_hint") || u.Query().Has("id_token_hint") || u.Query().Get("login_hint") != "verified@example.test" {
		t.Fatal("reauthorization did not retain account-bound registration")
	}
}

func TestPlanIdentityDoesNotGrantMissingDirectScope(t *testing.T) {
	f := newPlanAuthFixture(t)
	f.scope = "openid profile email"
	status := f.complete(t)
	if !status.IdentityVerified || status.PlanAuthorized || status.State != "permission_required" {
		t.Fatalf("identity-only grant incorrectly authorized Plan: %+v", status)
	}
	if _, err := f.service.ConfirmDeploymentEvidence(context.Background(), status.RegistrationID, true, "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Session(context.Background(), status.RegistrationID); err == nil {
		t.Fatal("deployment confirmation granted missing scope")
	}
}

func TestPlanCallbackIsOneTimeAndRejectsRegistrationMismatch(t *testing.T) {
	f := newPlanAuthFixture(t)
	authURL, state, err := f.service.Begin(context.Background(), "http://127.0.0.1:1455/auth/callback", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	f.nonce = u.Query().Get("nonce")
	query := url.Values{"state": {state}, "code": {"one"}}
	if _, err = f.service.Complete(context.Background(), query); err == nil {
		t.Fatal("dynamic literal was accepted without issued client ID")
	}
	query.Set("client_id", "oaiapp_fixture")
	if _, err = f.service.Complete(context.Background(), query); err == nil {
		t.Fatal("consumed callback was replayed")
	}
	if f.grantCount.Load() != 0 {
		t.Fatal("invalid callback reached token endpoint")
	}
	status := f.complete(t)
	_, state, err = f.service.Begin(context.Background(), "http://127.0.0.1:1455/auth/callback", status.RegistrationID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.service.Complete(context.Background(), url.Values{"state": {state}, "code": {"two"}, "client_id": {"other-client"}}); err == nil {
		t.Fatal("changed registration ID accepted")
	}
}

func TestPlanIDTokenRequiresSignatureAudienceIssuerTimeAndNonce(t *testing.T) {
	f := newPlanAuthFixture(t)
	base := map[string]any{"iss": PlanIssuer, "sub": "user", "aud": "issued", "exp": f.now.Add(time.Hour).Unix(), "nonce": "expected"}
	for _, test := range []struct {
		name, key string
		value     any
	}{{"issuer", "iss", "https://attacker.invalid"}, {"audience", "aud", "other-client"}, {"expiration", "exp", f.now.Unix()}, {"nonce", "nonce", "wrong"}, {"subject", "sub", ""}, {"not-before", "nbf", f.now.Add(time.Hour).Unix()}} {
		t.Run(test.name, func(t *testing.T) {
			claims := map[string]any{}
			for k, v := range base {
				claims[k] = v
			}
			claims[test.key] = test.value
			if _, err := f.service.verifyIDToken(context.Background(), f.sign(t, claims), "issued", "expected"); err == nil {
				t.Fatalf("invalid %s accepted", test.name)
			}
		})
	}
	token := f.sign(t, base)
	parts := strings.Split(token, ".")
	payload, _ := json.Marshal(map[string]any{"iss": PlanIssuer, "sub": "attacker", "aud": "issued", "exp": f.now.Add(time.Hour).Unix(), "nonce": "expected"})
	parts[1] = base64.RawURLEncoding.EncodeToString(payload)
	if _, err := f.service.verifyIDToken(context.Background(), strings.Join(parts, "."), "issued", "expected"); err == nil {
		t.Fatal("unsigned claim replacement accepted")
	}
}

func TestPlanRefreshIsSerializedRotatedAndRescoped(t *testing.T) {
	f := newPlanAuthFixture(t)
	status := f.complete(t)
	_, err := f.service.ConfirmDeploymentEvidence(context.Background(), status.RegistrationID, true, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	session, err := f.service.Session(context.Background(), status.RegistrationID)
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Hour)
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, errToken := session.AccessToken(context.Background()); errToken != nil {
				t.Error(errToken)
			}
		}()
	}
	group.Wait()
	if f.grantCount.Load() != 2 {
		t.Fatalf("concurrent access performed %d grants; expected initial+one refresh", f.grantCount.Load())
	}
	f.scope = "openid profile"
	status, err = session.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.PlanAuthorized || status.State != "permission_required" {
		t.Fatal("refresh scope withdrawal was ignored")
	}
	if _, err = session.AccessToken(context.Background()); err == nil {
		t.Fatal("withdrawn scope remained usable")
	}
}

func TestPlanRestartCanRefreshExpiredSignedRegistration(t *testing.T) {
	f := newPlanAuthFixture(t)
	status := f.complete(t)
	_, err := f.service.ConfirmDeploymentEvidence(context.Background(), status.RegistrationID, true, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Hour)
	restarted := NewPlanService(f.service.dir)
	restarted.now = f.service.now
	restarted.jwksURL = f.service.jwksURL
	restarted.tokenURL = f.service.tokenURL
	status, err = restarted.Refresh(context.Background(), status.RegistrationID)
	if err != nil || status.State != "ready" {
		t.Fatalf("expired registration could not refresh: %+v %v", status, err)
	}
}

func TestPlanModelPrefixSurvivesRefreshAndReopen(t *testing.T) {
	fixture := newPlanAuthFixture(t)
	fixture.planType = "self_serve_business_prolite"
	ctx := context.Background()
	status := fixture.complete(t)
	if status.PlanType != fixture.planType {
		t.Fatalf("verified plan type = %q", status.PlanType)
	}
	if _, err := fixture.service.ConfirmDeploymentEvidence(ctx, status.RegistrationID, true, "fixture"); err != nil {
		t.Fatal(err)
	}
	if saved, err := fixture.service.SetModelPrefix(ctx, status.RegistrationID, "team"); err != nil || saved.ModelPrefix != "team" {
		t.Fatalf("save prefix = %q, %v", saved.ModelPrefix, err)
	}
	reopened := NewPlanService(fixture.service.dir)
	reopened.now = fixture.service.now
	reopened.jwksURL = fixture.service.jwksURL
	reopened.tokenURL = fixture.service.tokenURL
	refreshed, err := reopened.Refresh(ctx, status.RegistrationID)
	if err != nil || refreshed.ModelPrefix != "team" || refreshed.PlanType != fixture.planType || refreshed.State != "ready" {
		t.Fatalf("refresh did not restore verified Plan configuration: %+v, %v", refreshed, err)
	}
	if saved, err := reopened.SetModelPrefix(ctx, status.RegistrationID, ""); err != nil || saved.ModelPrefix != "" {
		t.Fatalf("clear prefix = %q, %v", saved.ModelPrefix, err)
	}
}
