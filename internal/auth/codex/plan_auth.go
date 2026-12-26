package codex

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
)

const (
	PlanConnectionType = "chatgpt-plan-v1"
	PlanResource       = "https://api.openai.com/v1"
	PlanAuthorizeURL   = "https://auth.openai.com/api/accounts/authorize"
	PlanTokenURL       = "https://auth.openai.com/api/accounts/oauth/token"
	PlanJWKSURL        = "https://auth.openai.com/.well-known/jwks.json"
	PlanIssuer         = "https://auth.openai.com"
	PlanDirectScope    = "chatgpt.tokens.use.direct"
)

type planCredentials struct {
	Type                string    `json:"type"`
	ClientID            string    `json:"client_id"`
	HostID              string    `json:"ext_agent_host_id"`
	Subject             string    `json:"subject"`
	Email               string    `json:"email,omitempty"`
	Issuer              string    `json:"issuer"`
	IDToken             string    `json:"id_token"`
	AccessToken         string    `json:"access_token"`
	RefreshToken        string    `json:"refresh_token"`
	Scopes              []string  `json:"scopes"`
	ExpiresAt           time.Time `json:"expires_at"`
	Nonce               string    `json:"nonce"`
	DeploymentConfirmed bool      `json:"deployment_confirmed"`
	DeploymentEvidence  string    `json:"deployment_evidence,omitempty"`
	IdentityExpiresAt   time.Time `json:"identity_expires_at"`
	Revoked             bool      `json:"revoked,omitempty"`
	PlanProfile
	PlanType string `json:"-"`
}

type PlanProfile struct {
	ModelAliases []config.OAuthModelAlias `json:"model_aliases,omitempty" yaml:"model_aliases,omitempty"`
	ProviderName string                   `json:"provider_name,omitempty"`
	ModelPrefix  string                   `json:"model_prefix,omitempty"`
	Disabled     bool                     `json:"disabled,omitempty"`
}

// PlanStatus exposes verification outcomes without exposing bearer credentials.
type PlanStatus struct {
	ConnectionType      string    `json:"connection_type"`
	RegistrationID      string    `json:"registration_id,omitempty"`
	ClientID            string    `json:"client_id,omitempty"`
	Subject             string    `json:"subject,omitempty"`
	Email               string    `json:"email,omitempty"`
	IdentityVerified    bool      `json:"identity_verified"`
	PlanAuthorized      bool      `json:"plan_authorized"`
	DeploymentConfirmed bool      `json:"deployment_confirmed"`
	DeploymentEvidence  string    `json:"deployment_evidence,omitempty"`
	ExpiresAt           time.Time `json:"expires_at,omitempty"`
	State               string    `json:"state"`
	Reason              string    `json:"reason,omitempty"`
	PlanProfile
	PlanType string `json:"plan_type,omitempty"`
}

type planPending struct {
	State, Nonce, Verifier, RedirectURI, ClientID, RegistrationID, Subject string
	ExpiresAt                                                              time.Time
	Profile                                                                PlanProfile
}

type planIncompleteRegistration struct {
	ClientID string `json:"client_id"`
	HostID   string `json:"ext_agent_host_id"`
	PlanProfile
}

func planIncompleteID(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return fmt.Sprintf("pending-%x", sum[:])
}

func (s *PlanService) incompleteRegistration(id string) (planIncompleteRegistration, error) {
	var r planIncompleteRegistration
	if !strings.HasPrefix(id, "pending-") || !validPlanRegistrationID(strings.TrimPrefix(id, "pending-")) {
		return r, errors.New("invalid incomplete Plan registration")
	}
	b, err := os.ReadFile(filepath.Join(s.dir, id+".json"))
	if err != nil {
		return r, err
	}
	if json.Unmarshal(b, &r) != nil || r.HostID != s.hostID || r.ClientID == "" || r.ClientID == "dynamic_agent_client" || planIncompleteID(r.ClientID) != id {
		return r, errors.New("invalid incomplete Plan registration")
	}
	return r, nil
}

// PlanService owns a protected credential store separate from legacy CLI imports.
// Its mutex serializes one-time callbacks and rotating refresh-token writes.
type PlanService struct {
	mu                                                sync.Mutex
	dir, hostID                                       string
	pending                                           map[string]planPending
	validated                                         map[string]*planCredentials
	flows                                             map[string]PlanFlowStatus
	httpClient                                        *http.Client
	authorizeURL, tokenURL, jwksURL, issuer, resource string
	now                                               func() time.Time
}

func NewPlanService(dir string) *PlanService {
	return NewPlanServiceWithHTTPClient(dir, nil)
}

// NewPlanServiceWithHTTPClient reuses an operator-selected transport without
// changing the fixed official OAuth endpoints or mutating a shared HTTP client.
// The timeout applies only to credential acquisition and verification requests.
func NewPlanServiceWithHTTPClient(dir string, client *http.Client) *PlanService {
	if client == nil {
		client = &http.Client{}
	}
	credentialClient := *client
	credentialClient.Timeout = 30 * time.Second
	credentialClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &PlanService{dir: dir, pending: make(map[string]planPending), validated: make(map[string]*planCredentials), flows: make(map[string]PlanFlowStatus), httpClient: &credentialClient, authorizeURL: PlanAuthorizeURL, tokenURL: PlanTokenURL, jwksURL: PlanJWKSURL, issuer: PlanIssuer, resource: PlanResource, now: time.Now}
}

func planRandom(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *PlanService) ensureHost() error {
	if s.hostID != "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	if err := protectPlanPath(s.dir, true); err != nil {
		return fmt.Errorf("protect Plan credential directory: %w", err)
	}
	path := filepath.Join(s.dir, "host.json")
	if b, err := os.ReadFile(path); err == nil {
		var host struct {
			ID string `json:"ext_agent_host_id"`
		}
		if json.Unmarshal(b, &host) != nil || strings.TrimSpace(host.ID) == "" {
			return errors.New("invalid Plan host registration")
		}
		if !strings.HasPrefix(host.ID, "urn:cliproxyapi:") {
			s.hostID = host.ID
			return nil
		}
		entries, errRead := os.ReadDir(s.dir)
		if errRead != nil {
			return errRead
		}
		for _, entry := range entries {
			if !entry.IsDir() && entry.Name() != "host.json" && strings.HasSuffix(entry.Name(), ".json") {
				// Keep the host identifier bound to existing registrations.
				s.hostID = host.ID
				return nil
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	hostID := id.URN()
	if errWrite := planWriteAtomic(path, map[string]string{"ext_agent_host_id": hostID}); errWrite != nil {
		return errWrite
	}
	s.hostID = hostID
	return nil
}

func planWriteAtomic(path string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".plan-*")
	if err != nil {
		return err
	}
	temp := f.Name()
	defer func() { _ = os.Remove(temp) }()
	if err = protectPlanPath(temp, false); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	errClose := f.Close()
	if err == nil {
		err = errClose
	}
	if err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func planRegistrationID(clientID, sub string) string {
	sum := sha256.Sum256([]byte(clientID + "\x00" + sub))
	return fmt.Sprintf("%x", sum[:])
}

// Begin requires an already listening IPv4 loopback callback. Reauthorization
// retains the selected account's issued client ID and identity independently.
func (s *PlanService) Begin(ctx context.Context, redirectURI, registrationID string, profile ...PlanProfile) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := url.Parse(redirectURI)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Path != "/auth/callback" || u.RawQuery != "" || u.Fragment != "" || u.Port() == "" || u.User != nil {
		return "", "", errors.New("Plan callback must be http://127.0.0.1:<port>/auth/callback")
	}
	if err = s.ensureHost(); err != nil {
		return "", "", err
	}
	state, err := planRandom(32)
	if err != nil {
		return "", "", err
	}
	nonce, err := planRandom(32)
	if err != nil {
		return "", "", err
	}
	verifier, err := planRandom(64)
	if err != nil {
		return "", "", err
	}
	p := planPending{State: state, Nonce: nonce, Verifier: verifier, RedirectURI: redirectURI, ClientID: "dynamic_agent_client", ExpiresAt: s.now().Add(10 * time.Minute), RegistrationID: registrationID}
	if len(profile) > 0 {
		p.Profile = profile[0]
	}
	params := url.Values{"response_type": {"code"}, "redirect_uri": {redirectURI}, "scope": {"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"}, "resource": {s.resource}, "ext_agent_host_id": {s.hostID}, "state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"}}
	if strings.HasPrefix(registrationID, "pending-") {
		registration, errRegistration := s.incompleteRegistration(registrationID)
		if errRegistration != nil {
			return "", "", errRegistration
		}
		p.ClientID = registration.ClientID
		p.Profile = registration.PlanProfile
	} else if registrationID != "" {
		c, errLoad := s.loadVerified(ctx, registrationID)
		if errLoad != nil {
			return "", "", errLoad
		}
		p.ClientID = c.ClientID
		p.Subject = c.Subject
		// The management API returns this URL to the browser. Use the optional
		// account selector instead of embedding a retained ID token in that URL.
		if c.Email != "" {
			params.Set("login_hint", c.Email)
		}
	} else {
		params.Set("agent_name_hint", "CLIProxyAPI")
	}
	params.Set("client_id", p.ClientID)
	hash := sha256.Sum256([]byte(verifier))
	params.Set("code_challenge", base64.RawURLEncoding.EncodeToString(hash[:]))
	for key, old := range s.pending {
		if !old.ExpiresAt.After(s.now()) {
			delete(s.pending, key)
		}
	}
	s.pending[state] = p
	return s.authorizeURL + "?" + params.Encode(), state, nil
}

// Cancel consumes only a pending sign-in. A callback already being verified owns its state.
func (s *PlanService) Cancel(state string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.pending[state]; !ok {
		return false
	}
	if flow, ok := s.flows[state]; ok && flow.Status != "waiting" {
		return false
	}
	delete(s.pending, state)
	delete(s.flows, state)
	return true
}

// Complete consumes the attempt once, including denied and invalid callbacks.
func (s *PlanService) Complete(ctx context.Context, q url.Values) (PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := q.Get("state")
	p, ok := s.pending[state]
	delete(s.pending, state)
	if !ok || !p.ExpiresAt.After(s.now()) || !hmac.Equal([]byte(state), []byte(p.State)) {
		return PlanStatus{}, errors.New("Plan callback state is missing, expired or invalid")
	}
	for _, values := range q {
		if len(values) != 1 {
			return PlanStatus{}, errors.New("duplicate Plan callback parameter")
		}
	}
	if q.Get("error") != "" {
		return PlanStatus{}, errors.New("Plan authorization was denied; start a new sign-in")
	}
	issued := q.Get("client_id")
	if p.ClientID == "dynamic_agent_client" {
		if issued == "" || issued == "dynamic_agent_client" {
			return PlanStatus{}, errors.New("Plan registration did not return an issued client ID")
		}
		p.ClientID = issued
	} else if issued != "" && issued != p.ClientID {
		return PlanStatus{}, errors.New("Plan callback registration mismatch")
	}
	if q.Get("code") == "" {
		return PlanStatus{}, errors.New("Plan callback has no authorization code")
	}
	incompleteID := planIncompleteID(p.ClientID)
	if p.Subject == "" {
		if previous, errRead := s.incompleteRegistration(incompleteID); errRead == nil {
			p.Profile = previous.PlanProfile
		}
		if errSave := planWriteAtomic(filepath.Join(s.dir, incompleteID+".json"), planIncompleteRegistration{ClientID: p.ClientID, HostID: s.hostID, PlanProfile: p.Profile}); errSave != nil {
			return PlanStatus{}, fmt.Errorf("save issued Plan registration: %w", errSave)
		}
	}
	c, err := s.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "client_id": {p.ClientID}, "code": {q.Get("code")}, "code_verifier": {p.Verifier}, "redirect_uri": {p.RedirectURI}, "resource": {s.resource}}, p.ClientID, p.Nonce, p.Subject)
	if err != nil {
		if p.Subject != "" {
			return PlanStatus{ConnectionType: PlanConnectionType, RegistrationID: p.RegistrationID, ClientID: p.ClientID, State: "reauthorization_required", Reason: "Previous verified registration was preserved"}, err
		}
		return incompletePlanStatus(incompleteID, planIncompleteRegistration{ClientID: p.ClientID, PlanProfile: p.Profile}), err
	}
	id := planRegistrationID(c.ClientID, c.Subject)
	c.PlanProfile = p.Profile
	if old, errRead := s.readPlanCredentials(id); errRead == nil {
		c.DeploymentConfirmed = old.DeploymentConfirmed
		c.DeploymentEvidence = old.DeploymentEvidence
		c.PlanProfile = old.PlanProfile
	}
	if err = planWriteAtomic(filepath.Join(s.dir, id+".json"), c); err != nil {
		return PlanStatus{}, fmt.Errorf("save verified Plan credentials: %w", err)
	}
	s.validated[id] = c
	_ = os.Remove(filepath.Join(s.dir, incompleteID+".json"))
	return s.status(id, c), nil
}

func (s *PlanService) status(id string, c *planCredentials) PlanStatus {
	status := PlanStatus{ConnectionType: PlanConnectionType, RegistrationID: id, ClientID: c.ClientID, Subject: c.Subject, Email: c.Email, IdentityVerified: true, PlanAuthorized: planHasScope(c.Scopes, PlanDirectScope), DeploymentConfirmed: c.DeploymentConfirmed, DeploymentEvidence: c.DeploymentEvidence, ExpiresAt: c.ExpiresAt, State: "ready"}
	status.PlanProfile = c.PlanProfile
	status.PlanType = c.PlanType
	if c.Disabled {
		status.State = "disabled"
		status.Reason = "Plan connection disabled by the administrator"
	} else if c.Revoked {
		status.State = "revoked"
		status.Reason = "Plan grant was revoked; sign in again"
		status.PlanAuthorized = false
	} else if !status.PlanAuthorized {
		status.State = "permission_required"
		status.Reason = "chatgpt.tokens.use.direct was not granted"
	} else if !c.DeploymentConfirmed {
		status.State = "deployment_pending"
		status.Reason = "confirm official eligibility for this deployment before inference"
	} else if !c.ExpiresAt.After(s.now()) || !c.IdentityExpiresAt.After(s.now()) {
		status.State = "expired"
		status.Reason = "refresh or sign in again"
	}
	return status
}

func planHasScope(scopes []string, want string) bool {
	for _, scope := range scopes {
		if scope == want {
			return true
		}
	}
	return false
}

func (s *PlanService) exchange(ctx context.Context, form url.Values, clientID, nonce, subject string) (*planCredentials, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.httpClient.Do(r)
	if err != nil {
		return nil, fmt.Errorf("Plan token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		var failure struct {
			Code string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&failure)
		return nil, planTokenError{Status: resp.StatusCode, Code: failure.Code, RetryAt: planRetryAt(resp.Header.Get("Retry-After"), s.now())}
	}
	var tokens struct {
		IDToken      string `json:"id_token"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 1024*1024)).Decode(&tokens); err != nil {
		return nil, errors.New("invalid Plan token response")
	}
	if tokens.IDToken == "" || tokens.AccessToken == "" || tokens.ExpiresIn <= 0 || tokens.ExpiresIn > 365*24*3600 || !strings.EqualFold(tokens.TokenType, "Bearer") {
		return nil, errors.New("incomplete Plan token response")
	}
	claims, err := s.verifyIDToken(ctx, tokens.IDToken, clientID, nonce)
	if err != nil {
		return nil, err
	}
	if subject != "" && claims.Subject != subject {
		return nil, errors.New("Plan account identity changed; active credentials were preserved")
	}
	return &planCredentials{Type: PlanConnectionType, ClientID: clientID, HostID: s.hostID, Subject: claims.Subject, Email: claims.Email, Issuer: s.issuer, IDToken: tokens.IDToken, AccessToken: tokens.AccessToken, RefreshToken: tokens.RefreshToken, Scopes: strings.Fields(tokens.Scope), ExpiresAt: s.now().Add(time.Duration(tokens.ExpiresIn) * time.Second), IdentityExpiresAt: time.Unix(claims.Expires, 0).UTC(), Nonce: nonce, PlanType: claims.CodexAuthInfo.ChatgptPlanType}, nil
}

type planTokenError struct {
	Status  int
	Code    string
	RetryAt time.Time
}

func (e planTokenError) Error() string {
	return fmt.Sprintf("Plan token endpoint returned HTTP %d", e.Status)
}

func (e planTokenError) grantRejected() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden ||
		e.Status == http.StatusBadRequest && (e.Code == "invalid_grant" || e.Code == "invalid_client")
}

func planRetryAt(raw string, now time.Time) time.Time {
	raw = strings.TrimSpace(raw)
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil && seconds >= 0 && seconds <= math.MaxInt64/int64(time.Second) {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	retry, _ := http.ParseTime(raw)
	return retry
}

func planAuthorizationError(message string) *clienterror.GatewayError {
	return &clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: "upstream_authentication_required", Message: message}
}

type planClaims struct {
	Issuer          string          `json:"iss"`
	Subject         string          `json:"sub"`
	Audience        json.RawMessage `json:"aud"`
	Expires         int64           `json:"exp"`
	IssuedAt        int64           `json:"iat"`
	NotBefore       int64           `json:"nbf"`
	Nonce           string          `json:"nonce"`
	Email           string          `json:"email"`
	AuthorizedParty string          `json:"azp"`
	CodexAuthInfo   struct {
		ChatgptPlanType string `json:"chatgpt_plan_type"`
	} `json:"https://api.openai.com/auth"`
}

func (s *PlanService) verifyIDToken(ctx context.Context, token, clientID, nonce string) (planClaims, error) {
	return s.verifyIDTokenSignature(ctx, token, clientID, nonce, false)
}

func (s *PlanService) verifyIDTokenSignature(ctx context.Context, token, clientID, nonce string, allowExpired bool) (planClaims, error) {
	var claims planClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims, errors.New("invalid Plan ID token")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return claims, errors.New("invalid Plan token header")
	}
	var header struct {
		Algorithm string   `json:"alg"`
		KeyID     string   `json:"kid"`
		Critical  []string `json:"crit"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Algorithm != "RS256" || header.KeyID == "" || len(header.Critical) > 0 {
		return claims, errors.New("unsupported Plan ID token signature")
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.jwksURL, nil)
	if err != nil {
		return claims, err
	}
	resp, err := s.httpClient.Do(r)
	if err != nil {
		return claims, fmt.Errorf("read Plan signing keys: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return claims, fmt.Errorf("Plan signing keys returned HTTP %d", resp.StatusCode)
	}
	var jwks struct {
		Keys []struct {
			Type      string `json:"kty"`
			ID        string `json:"kid"`
			Use       string `json:"use"`
			Algorithm string `json:"alg"`
			N         string `json:"n"`
			E         string `json:"e"`
		} `json:"keys"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1024*1024)).Decode(&jwks) != nil {
		return claims, errors.New("invalid Plan signing keys")
	}
	var key *rsa.PublicKey
	for _, jwk := range jwks.Keys {
		if jwk.ID != header.KeyID || jwk.Type != "RSA" || (jwk.Use != "" && jwk.Use != "sig") || (jwk.Algorithm != "" && jwk.Algorithm != "RS256") {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(jwk.N)
		e, errE := base64.RawURLEncoding.DecodeString(jwk.E)
		if errN != nil || errE != nil || len(n) < 256 || len(n) > 1024 || len(e) > 4 || len(e) == 0 {
			return claims, errors.New("invalid Plan RSA key")
		}
		exponent := 0
		for _, b := range e {
			exponent = (exponent << 8) | int(b)
		}
		if exponent < 3 || exponent%2 == 0 {
			return claims, errors.New("invalid Plan RSA exponent")
		}
		if key != nil {
			return claims, errors.New("ambiguous Plan signing key")
		}
		key = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exponent}
	}
	if key == nil {
		return claims, errors.New("Plan signing key not found")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return claims, errors.New("invalid Plan signature")
	}
	hash := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, hash[:], sig) != nil {
		return claims, errors.New("Plan ID token signature verification failed")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(b, &claims) != nil {
		return claims, errors.New("invalid Plan ID token claims")
	}
	var audience []string
	var single string
	if json.Unmarshal(claims.Audience, &single) == nil {
		audience = []string{single}
	} else if json.Unmarshal(claims.Audience, &audience) != nil {
		return claims, errors.New("invalid Plan audience")
	}
	match := false
	for _, a := range audience {
		match = match || a == clientID
	}
	if claims.Issuer != s.issuer || claims.Subject == "" || !match || claims.Expires <= 0 || (!allowExpired && claims.Expires <= s.now().Unix()) || claims.NotBefore > s.now().Unix() || claims.IssuedAt > s.now().Add(time.Minute).Unix() || (len(audience) > 1 && claims.AuthorizedParty != clientID) || (claims.AuthorizedParty != "" && claims.AuthorizedParty != clientID) || (nonce != "" && !hmac.Equal([]byte(claims.Nonce), []byte(nonce))) {
		return claims, errors.New("Plan ID token identity, audience, time or nonce verification failed")
	}
	return claims, nil
}

func validPlanRegistrationID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 64 && err == nil
}

func (s *PlanService) readPlanCredentials(id string) (*planCredentials, error) {
	if !validPlanRegistrationID(id) {
		return nil, errors.New("invalid Plan registration ID")
	}
	b, err := os.ReadFile(filepath.Join(s.dir, id+".json"))
	if err != nil {
		return nil, err
	}
	var c planCredentials
	if json.Unmarshal(b, &c) != nil || c.Type != PlanConnectionType || c.HostID != s.hostID || c.ClientID == "dynamic_agent_client" || planRegistrationID(c.ClientID, c.Subject) != id {
		return nil, errors.New("invalid Plan credential registration")
	}
	return &c, nil
}

func (s *PlanService) loadVerified(ctx context.Context, id string) (*planCredentials, error) {
	if c := s.validated[id]; c != nil {
		return c, nil
	}
	c, err := s.readPlanCredentials(id)
	if err != nil {
		return nil, err
	}
	// Expired signed identity may identify the old registration for refresh only.
	// status and AccessToken still prohibit inference until a fresh grant validates.
	claims, err := s.verifyIDTokenSignature(ctx, c.IDToken, c.ClientID, c.Nonce, true)
	if err != nil || claims.Subject != c.Subject {
		return nil, errors.New("stored Plan identity requires sign-in verification")
	}
	c.IdentityExpiresAt = time.Unix(claims.Expires, 0).UTC()
	c.PlanType = claims.CodexAuthInfo.ChatgptPlanType
	s.validated[id] = c
	return c, nil
}

func (s *PlanService) Status(ctx context.Context, id string) (PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureHost(); err != nil {
		return PlanStatus{}, err
	}
	if disabled, ok := s.disabledStoredStatus(id); ok {
		return disabled, nil
	}
	c, err := s.loadVerified(ctx, id)
	if err != nil {
		return PlanStatus{}, err
	}
	if !c.Disabled && !c.Revoked && c.RefreshToken != "" && (!c.ExpiresAt.After(s.now().Add(time.Minute)) || !c.IdentityExpiresAt.After(s.now().Add(time.Minute))) {
		if _, errRefresh := s.refreshLocked(ctx, id); errRefresh != nil {
			return s.status(id, s.validated[id]), errRefresh
		}
		c = s.validated[id]
	}
	return s.status(id, c), nil
}

func (s *PlanService) Refresh(ctx context.Context, id string) (PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refreshLocked(ctx, id)
}

func (s *PlanService) refreshLocked(ctx context.Context, id string) (PlanStatus, error) {
	if err := s.ensureHost(); err != nil {
		return PlanStatus{}, err
	}
	if disabled, ok := s.disabledStoredStatus(id); ok {
		return disabled, nil
	}
	old, err := s.loadVerified(ctx, id)
	if err != nil {
		return PlanStatus{}, err
	}
	if old.RefreshToken == "" {
		return PlanStatus{}, planAuthorizationError("Codex Plan cannot refresh its credentials. Reauthorize this provider.")
	}
	c, err := s.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "client_id": {old.ClientID}, "refresh_token": {old.RefreshToken}, "resource": {s.resource}}, old.ClientID, "", old.Subject)
	if err != nil {
		if ctx.Err() != nil {
			return PlanStatus{}, ctx.Err()
		}
		var rejection planTokenError
		if errors.As(err, &rejection) && rejection.grantRejected() {
			updated := *old
			updated.Revoked = true
			s.validated[id] = &updated
			_ = planWriteAtomic(filepath.Join(s.dir, id+".json"), &updated)
			return s.status(id, &updated), planAuthorizationError("Codex Plan rejected the OAuth grant. Reauthorize this provider.")
		}
		return s.status(id, old), &clienterror.GatewayError{
			Status: http.StatusServiceUnavailable, Code: "upstream_oauth_refresh_unavailable",
			Message: "Codex Plan OAuth refresh is temporarily unavailable.", Retryable: true, RetryAt: rejection.RetryAt,
		}
	}
	if c.RefreshToken == "" {
		c.RefreshToken = old.RefreshToken
	}
	c.DeploymentConfirmed = old.DeploymentConfirmed
	c.DeploymentEvidence = old.DeploymentEvidence
	c.PlanProfile = old.PlanProfile
	if err = planWriteAtomic(filepath.Join(s.dir, id+".json"), c); err != nil {
		return PlanStatus{}, err
	}
	s.validated[id] = c
	return s.status(id, c), nil
}

// SetModelPrefix stores the namespace alongside the verified Plan registration.
func (s *PlanService) SetModelPrefix(ctx context.Context, id, prefix string) (PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.loadVerified(ctx, id)
	if err != nil {
		return PlanStatus{}, err
	}
	if c.ModelPrefix == prefix {
		return s.status(id, c), nil
	}
	updated := *c
	updated.ModelPrefix = prefix
	if err := planWriteAtomic(filepath.Join(s.dir, id+".json"), &updated); err != nil {
		return PlanStatus{}, err
	}
	s.validated[id] = &updated
	return s.status(id, &updated), nil
}

// ConfirmDeployment records an explicit operator acknowledgement. It never
// grants a missing Plan scope or turns imported legacy tokens into verified ones.
func (s *PlanService) ConfirmDeployment(ctx context.Context, id string, confirmed bool) (PlanStatus, error) {
	return s.ConfirmDeploymentEvidence(ctx, id, confirmed, "")
}

func (s *PlanService) ConfirmDeploymentEvidence(ctx context.Context, id string, confirmed bool, evidence string) (PlanStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if confirmed && strings.TrimSpace(evidence) == "" {
		return PlanStatus{}, errors.New("official deployment eligibility evidence is required")
	}
	c, err := s.loadVerified(ctx, id)
	if err != nil {
		return PlanStatus{}, err
	}
	updated := *c
	updated.DeploymentConfirmed = confirmed
	updated.DeploymentEvidence = strings.TrimSpace(evidence)
	if err = planWriteAtomic(filepath.Join(s.dir, id+".json"), &updated); err != nil {
		return PlanStatus{}, err
	}
	s.validated[id] = &updated
	return s.status(id, &updated), nil
}

// PlanSession is created only from a cryptographically verified registration.
// Executors use this runtime object instead of trusting editable metadata flags.
type PlanSession struct {
	service        *PlanService
	registrationID string
}

func (s *PlanService) Session(ctx context.Context, id string) (*PlanSession, error) {
	status, err := s.Status(ctx, id)
	if err != nil {
		return nil, err
	}
	if status.State != "ready" {
		return nil, fmt.Errorf("Plan connection unavailable: %s", status.Reason)
	}
	return &PlanSession{service: s, registrationID: id}, nil
}
func (p *PlanSession) AccessToken(ctx context.Context) (string, error) {
	if p == nil || p.service == nil || p.registrationID == "" {
		return "", errors.New("official Plan runtime session is unavailable")
	}
	p.service.mu.Lock()
	defer p.service.mu.Unlock()
	c, err := p.service.loadVerified(ctx, p.registrationID)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", planAuthorizationError("Codex Plan credentials could not be verified. Reauthorize this provider.")
	}
	if !c.Disabled && !c.Revoked && c.RefreshToken != "" && (!c.ExpiresAt.After(p.service.now().Add(time.Minute)) || !c.IdentityExpiresAt.After(p.service.now().Add(time.Minute))) {
		if _, errRefresh := p.service.refreshLocked(ctx, p.registrationID); errRefresh != nil {
			return "", errRefresh
		}
		c = p.service.validated[p.registrationID]
	}
	status := p.service.status(p.registrationID, c)
	if status.State != "ready" {
		switch status.State {
		case "permission_required", "deployment_pending", "disabled":
			return "", &clienterror.GatewayError{
				Status: http.StatusServiceUnavailable, Code: "upstream_connection_unavailable",
				Message: "Codex Plan is unavailable: " + status.Reason,
			}
		default:
			return "", planAuthorizationError("Codex Plan credentials expired or were revoked. Reauthorize this provider.")
		}
	}
	return c.AccessToken, nil
}

func (p *PlanSession) Refresh(ctx context.Context) (PlanStatus, error) {
	if p == nil || p.service == nil || p.registrationID == "" {
		return PlanStatus{}, errors.New("official Plan runtime session is unavailable")
	}
	return p.service.Refresh(ctx, p.registrationID)
}

type PlanModel struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

func (p *PlanSession) Models(ctx context.Context, client *http.Client) ([]PlanModel, error) {
	token, err := p.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{}
	}
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client = &copyClient
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, p.service.resource+"/models", nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Plan models returned HTTP %d", resp.StatusCode)
	}
	var catalog struct {
		Models []PlanModel `json:"models"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&catalog); err != nil {
		return nil, err
	}
	return catalog.Models, nil
}
