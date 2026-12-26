package helps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
	"golang.org/x/sync/singleflight"
)

const codexOAuthUsageURL = "https://chatgpt.com/backend-api/wham/usage"

var errCodexWeeklyWindowMissing = errors.New("Codex weekly window is missing")

// ReadCodexOAuthWeeklyQuota reads the account usage snapshot without changing admission state.
func ReadCodexOAuthWeeklyQuota(ctx context.Context, cfg *config.Config, auth *coreauth.Auth) (ManagedUpstreamState, error) {
	client := WithoutRedirects(NewProxyAwareHTTPClient(ctx, cfg, auth, 0))
	return readCodexOAuthWeeklyQuota(ctx, auth, client, time.Now)
}

func readCodexOAuthWeeklyQuota(ctx context.Context, auth *coreauth.Auth, client *http.Client, now func() time.Time) (ManagedUpstreamState, error) {
	var state ManagedUpstreamState
	if auth == nil {
		return state, errors.New("official Codex OAuth usage is unavailable for this connection")
	}
	kind, _ := auth.AccountInfo()
	token, _ := auth.Metadata["access_token"].(string)
	base := strings.TrimRight(strings.TrimSpace(auth.Attributes["base_url"]), "/")
	if auth.Provider != "codex" || kind != "oauth" || strings.TrimSpace(token) == "" ||
		(base != "" && base != "https://chatgpt.com/backend-api/codex") {
		return state, errors.New("official Codex OAuth usage is unavailable for this connection")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, codexOAuthUsageURL, nil)
	if err != nil {
		return state, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("Accept", "application/json")
	if account, ok := auth.Metadata["account_id"].(string); ok && strings.TrimSpace(account) != "" {
		req.Header.Set("ChatGPT-Account-ID", strings.TrimSpace(account))
		state.QuotaScope = strings.TrimSpace(account)
	}
	res, err := client.Do(req)
	if err != nil {
		return state, errors.New("Codex OAuth usage query failed")
	}
	defer func() {
		if errClose := res.Body.Close(); errClose != nil {
			log.WithError(errClose).Debug("close Codex usage response")
		}
	}()
	if res.StatusCode != http.StatusOK {
		failure := &codexQuotaReadError{status: res.StatusCode, retryAt: quotaRetryAt(res.Header.Get("Retry-After"), now())}
		if res.StatusCode == http.StatusUnauthorized {
			body, _ := io.ReadAll(io.LimitReader(res.Body, 16*1024))
			failure.permanent = codexauth.RequiresRelogin(errors.New(string(body)))
		}
		return state, failure
	}
	payload, err := io.ReadAll(io.LimitReader(res.Body, 256*1024+1))
	if err != nil || len(payload) > 256*1024 || !gjson.ValidBytes(payload) {
		return state, errors.New("invalid Codex OAuth usage response")
	}
	root := gjson.ParseBytes(payload)
	rate := firstCodexQuotaResult(root, "rate_limit", "rateLimit")
	headers := make(http.Header)
	for _, name := range []string{"primary", "secondary"} {
		window := firstCodexQuotaResult(rate, name+"_window", name+"Window")
		duration := firstCodexQuotaResult(window, "limit_window_seconds", "limitWindowSeconds")
		if duration.Int() <= 0 || duration.Int()%60 != 0 {
			continue
		}
		prefix := "X-Codex-" + name + "-"
		headers.Set(prefix+"Window-Minutes", strconv.FormatInt(duration.Int()/60, 10))
		headers.Set(prefix+"Used-Percent", firstCodexQuotaResult(window, "used_percent", "usedPercent").String())
		headers.Set(prefix+"Reset-At", firstCodexQuotaResult(window, "reset_at", "resetAt").String())
		headers.Set(prefix+"Reset-After-Seconds", firstCodexQuotaResult(window, "reset_after_seconds", "resetAfterSeconds").String())
	}
	if allowed := rate.Get("allowed"); allowed.Exists() {
		headers.Set("X-Codex-Allowed", allowed.String())
	}
	if reached := firstCodexQuotaResult(rate, "limit_reached", "limitReached"); reached.Exists() {
		headers.Set("X-Codex-Limit-Reached", reached.String())
	}
	state.ObservedAt = now().UTC()
	state.Source = codexOAuthUsageURL
	state.WeeklyWindowSeconds = 7 * 24 * 60 * 60
	weekly, err := parseManagedCodexHeaders(headers, state)
	if !errors.Is(err, errCodexWeeklyWindowMissing) || !freeCodexOAuth(auth) {
		return weekly, err
	}
	if plan := firstCodexQuotaResult(root, "plan_type", "planType"); plan.Exists() && !strings.EqualFold(strings.TrimSpace(plan.String()), "free") {
		return state, errors.New("Codex usage plan does not match the Free credential")
	}
	return parseFreeCodexUsage(rate, state)
}

func freeCodexOAuth(auth *coreauth.Auth) bool {
	return auth != nil && auth.Provider == "codex" && auth.AuthKind() == coreauth.AuthKindOAuth &&
		strings.EqualFold(strings.TrimSpace(auth.Attributes["plan_type"]), "free")
}

func verifiedFreeCodexUsage(auth *coreauth.Auth, state ManagedUpstreamState) bool {
	if !freeCodexOAuth(auth) || !state.verifiedCodexWithoutWeeklyWindow() {
		return false
	}
	account, _ := auth.Metadata["account_id"].(string)
	return state.QuotaScope == strings.TrimSpace(account)
}

func (state ManagedUpstreamState) verifiedCodexWithoutWeeklyWindow() bool {
	return state.Provider == "codex" && state.Source == codexOAuthUsageURL && state.CodexNoWeeklyWindow &&
		state.WeeklyWindowSeconds == 0 && state.WeeklyReset.IsZero() && state.QuotaScope != ""
}

func parseFreeCodexUsage(rate gjson.Result, state ManagedUpstreamState) (ManagedUpstreamState, error) {
	allowed := firstCodexQuotaResult(rate, "allowed")
	reached := firstCodexQuotaResult(rate, "limit_reached", "limitReached")
	if (allowed.Exists() && allowed.Type != gjson.True && allowed.Type != gjson.False) ||
		(reached.Exists() && reached.Type != gjson.True && reached.Type != gjson.False) ||
		(!allowed.Exists() && reached.Type != gjson.True) {
		return state, errors.New("Codex Free upstream permission is unverified")
	}
	state.Allowed = allowed.Type == gjson.True && reached.Type != gjson.True
	for _, name := range []string{"primary", "secondary"} {
		window := firstCodexQuotaResult(rate, name+"_window", name+"Window")
		if !window.Exists() {
			continue
		}
		if !window.IsObject() {
			return state, errors.New("Codex Free quota window is invalid")
		}
		duration := firstCodexQuotaResult(window, "limit_window_seconds", "limitWindowSeconds")
		var seconds int64
		if duration.Exists() {
			var err error
			seconds, err = strconv.ParseInt(duration.String(), 10, 64)
			if err != nil || seconds < 0 || seconds == 7*24*60*60 {
				return state, errors.New("Codex Free quota window is invalid")
			}
		}
		percent := firstCodexQuotaResult(window, "used_percent", "usedPercent")
		if !percent.Exists() && seconds == 0 {
			continue
		}
		used, ok := new(big.Rat).SetString(percent.String())
		if !ok || used.Sign() < 0 || used.Cmp(big.NewRat(100, 1)) > 0 {
			return state, errors.New("Codex quota percentage is invalid")
		}
		n, rem := new(big.Int), new(big.Int)
		n.QuoRem(used.Num(), used.Denom(), rem)
		if rem.Sign() > 0 {
			n.Add(n, big.NewInt(1))
		}
		state.UsedPercent = max(state.UsedPercent, int(n.Int64()))
		state.Allowed = state.Allowed && used.Cmp(big.NewRat(100, 1)) < 0
	}
	state.WeeklyWindowSeconds = 0
	state.CodexNoWeeklyWindow = true
	return state, nil
}

type ManagedUpstreamRefresher func(context.Context, *config.Config, *coreauth.Auth, config.ProviderQuotaPolicy) (ManagedUpstreamState, error)

var managedRefreshers = struct {
	sync.RWMutex
	items map[string]ManagedUpstreamRefresher
}{items: map[string]ManagedUpstreamRefresher{}}

var managedRefreshGroup singleflight.Group

// RegisterManagedUpstreamRefresher installs a trusted server-side adapter. It
// cannot be configured by a downstream request or used as a generation probe.
func RegisterManagedUpstreamRefresher(provider string, f ManagedUpstreamRefresher) {
	managedRefreshers.Lock()
	defer managedRefreshers.Unlock()
	if f == nil {
		delete(managedRefreshers.items, provider)
	} else {
		managedRefreshers.items[provider] = f
	}
}

func managedBoundPolicy(cfg *config.Config, provider string, auth *coreauth.Auth) (config.ProviderQuotaPolicy, error) {
	provider = cfg.ProtocolProvider(provider)
	if auth != nil && cfg.IsCompatibilityPool(auth.Attributes["provider_key"]) {
		projected, err := cfg.ProjectCompatibilityPool(auth.Attributes["provider_key"])
		if err != nil {
			return config.ProviderQuotaPolicy{}, err
		}
		cfg = projected
	}
	p, err := cfg.QuotaPolicy(provider)
	if provider == "codex" && auth != nil {
		bound := auth.ID
		if auth.Attributes["quota_account_id"] != "" {
			bound = auth.Attributes["quota_account_id"]
		}
		_, p, err = cfg.CodexPolicyForAccount(bound)
	}
	if err != nil || auth == nil {
		return p, errors.New("upstream account binding is unavailable")
	}
	bound := auth.ID
	if auth.Attributes["quota_account_id"] != "" {
		bound = auth.Attributes["quota_account_id"]
	}
	if p.AccountID == "" || p.PoolID == "" || p.AccountID != bound {
		return p, errors.New("selected credential does not match quota account")
	}
	return p, nil
}

// RefreshManagedUpstreamState uses a read-only query for the selected account.
// Official Plan has no assumed balance URL: a verified adapter or actual quota
// event is required. A valid ID token or model list is not quota evidence.
func RefreshManagedUpstreamState(ctx context.Context, cfg *config.Config, provider string, auth *coreauth.Auth) error {
	provider = cfg.ProtocolProvider(provider)
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return err
	}
	_, err, _ = managedRefreshGroup.Do(provider+":"+p.AccountID+":"+p.PoolID, func() (any, error) {
		if provider == "codex" {
			if entry, errEntry := codexMonitorFor(cfg, p); errEntry == nil {
				entry.mu.Lock()
				nextPoll, lastError := entry.state.NextPoll, strings.TrimSpace(entry.state.LastError)
				backingOff := entry.state.Failures > 0 && time.Now().Before(nextPoll)
				refreshable := entry.state.Refreshable
				entry.mu.Unlock()
				if backingOff {
					if refreshable {
						return nil, &codexQuotaReadError{status: http.StatusUnauthorized, retryAt: nextPoll}
					}
					if lastError == "" {
						lastError = "previous Codex quota query failed"
					}
					classified := &clienterror.GatewayError{
						Code: "upstream_quota_verification_pending", Status: http.StatusServiceUnavailable,
						Message: "Codex quota verification is waiting for its next upstream retry window", Retryable: true, RetryAt: nextPoll,
					}
					return nil, fmt.Errorf("%s; next Codex quota query retry at %s: %w", lastError, nextPoll.UTC().Format(time.RFC3339Nano), classified)
				}
			}
		}
		return nil, refreshManagedUpstreamState(ctx, cfg, provider, auth, p)
	})
	return err
}

func refreshManagedUpstreamState(ctx context.Context, cfg *config.Config, provider string, auth *coreauth.Auth, p config.ProviderQuotaPolicy) error {
	state, err := inspectManagedUpstreamState(ctx, cfg, provider, auth, p)
	if err != nil {
		if provider == "codex" {
			now := time.Now()
			recordCodexMonitorFailure(cfg, p, err, now)
			var rejected *codexQuotaReadError
			if freeCodexOAuth(auth) && errors.As(err, &rejected) {
				observeManagedRejection(cfg, provider, auth, rejected.status, now, rejected.status == http.StatusUnauthorized && !rejected.permanent)
			}
		}
		return err
	}
	return CommitManagedUpstreamState(cfg, provider, auth, state)
}

// CommitManagedUpstreamState publishes an already verified server observation and
// its durable accounting cycle without querying the upstream a second time.
func CommitManagedUpstreamState(cfg *config.Config, provider string, auth *coreauth.Auth, state ManagedUpstreamState) error {
	provider = cfg.ProtocolProvider(provider)
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return err
	}
	if state.Provider != provider || state.AccountID != p.AccountID || state.PoolID != p.PoolID {
		return errors.New("upstream state account or pool mismatch")
	}
	if provider == "codex" && (state.WeeklyWindowSeconds > 0 || state.CodexNoWeeklyWindow) {
		if state.CodexNoWeeklyWindow && !verifiedFreeCodexUsage(auth, state) {
			return errors.New("Codex Free usage observation is not bound to the selected workspace")
		}
		if scope, _ := auth.Metadata["account_id"].(string); scope != "" && strings.TrimSpace(scope) != state.QuotaScope {
			return errors.New("upstream observation does not match the credential workspace")
		}
		if err := observeCodexMonitor(cfg, p, state); err != nil {
			recordCodexMonitorFailure(cfg, p, err, time.Now())
			if state.CodexNoWeeklyWindow && errors.Is(err, errCodexWeeklyWindowMissing) {
				state.Allowed = false
				state.Reason = err.Error()
				_ = ObserveManagedUpstreamState(state)
			}
			return err
		}
	}
	return ObserveManagedUpstreamState(state)
}

// InspectManagedUpstreamState queries the selected connection without changing
// cached admission state, configuration, cycle bindings or financial journals.
func InspectManagedUpstreamState(ctx context.Context, cfg *config.Config, provider string, auth *coreauth.Auth) (ManagedUpstreamState, error) {
	provider = cfg.ProtocolProvider(provider)
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return ManagedUpstreamState{}, err
	}
	return inspectManagedUpstreamState(ctx, cfg, provider, auth, p)
}

// NotifyManagedCredentialRotated drops stale authentication failures only.
// Admission must still obtain verified evidence for this exact account and pool.
func NotifyManagedCredentialRotated(cfg *config.Config, auth *coreauth.Auth) {
	if cfg == nil || auth == nil || auth.Provider != "codex" || auth.AuthKind() != coreauth.AuthKindOAuth || coreauth.IsProtectedPlanAuth(auth) {
		return
	}
	p, err := managedBoundPolicy(cfg, "codex", auth)
	if err != nil {
		return
	}
	reset := false
	if entry, errEntry := codexMonitorFor(cfg, p); errEntry == nil {
		reset, err = entry.resetAuthFailureState()
		if err != nil {
			log.WithError(err).Warn("persist Codex authentication recovery")
		}
	}
	key := "codex:" + p.AccountID + ":" + p.PoolID
	managedMeters.Lock()
	defer managedMeters.Unlock()
	state := managedMeters.states[key]
	if reset && state.Allowed || state.rejectionStatus == http.StatusUnauthorized || state.rejectionStatus == http.StatusForbidden {
		delete(managedMeters.states, key)
	}
}

// InvalidateManagedUpstreamState discards stale permission without fabricating
// quota evidence or changing the account's financial journal and cycle binding.
func InvalidateManagedUpstreamState(provider, account, pool string) {
	managedMeters.Lock()
	defer managedMeters.Unlock()
	delete(managedMeters.states, quotameter.CanonicalProvider(provider)+":"+account+":"+pool)
}

func inspectManagedUpstreamState(ctx context.Context, cfg *config.Config, provider string, auth *coreauth.Auth, p config.ProviderQuotaPolicy) (ManagedUpstreamState, error) {
	var err error
	managedRefreshers.RLock()
	f := managedRefreshers.items[provider]
	managedRefreshers.RUnlock()
	var state ManagedUpstreamState
	if f != nil {
		state, err = f(ctx, cfg, auth, p)
	} else {
		state, err = fetchManagedUpstreamState(ctx, cfg, provider, auth, p)
	}
	if err != nil {
		return state, err
	}
	if state.Provider != provider || state.AccountID != p.AccountID || state.PoolID != p.PoolID {
		return state, errors.New("upstream state account or pool mismatch")
	}
	return state, nil
}

// ObserveManagedUpstreamFailure invalidates the selected account's cached
// permission immediately. A fresh verified query is required before admission.
func ObserveManagedUpstreamFailure(cfg *config.Config, provider string, auth *coreauth.Auth, status int, at time.Time) {
	observeManagedRejection(cfg, provider, auth, status, at, false)
}

func observeManagedRejection(cfg *config.Config, provider string, auth *coreauth.Auth, status int, at time.Time, refreshable bool) {
	provider = cfg.ProtocolProvider(provider)
	if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusTooManyRequests {
		return
	}
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return
	}
	_ = ObserveManagedUpstreamState(ManagedUpstreamState{Provider: provider, AccountID: p.AccountID, PoolID: p.PoolID, Source: "upstream-http-rejection", rejectionStatus: status, refreshable: refreshable, ObservedAt: at, Allowed: false, Reason: fmt.Sprintf("upstream account returned HTTP %d", status)})
}

// ObserveManagedUpstreamEvent handles the documented account-wide Plan failures
// that can arrive after HTTP headers have already been committed downstream.
func ObserveManagedUpstreamEvent(cfg *config.Config, provider string, auth *coreauth.Auth, payload []byte, at time.Time) {
	provider = cfg.ProtocolProvider(provider)
	if provider != "codex" {
		return
	}
	var event struct {
		Type     string `json:"type"`
		Response struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(payload, &event) != nil || event.Type != "response.failed" {
		return
	}
	code := event.Response.Error.Code
	if code != "subscription_sharing_usage_limit_exceeded" && code != "subscription_sharing_usage_unavailable" {
		return
	}
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return
	}
	_ = ObserveManagedUpstreamState(ManagedUpstreamState{Provider: provider, AccountID: p.AccountID, PoolID: p.PoolID, Source: "official-plan-response.failed", ObservedAt: at, Allowed: false, Reason: code})
}

func fetchManagedUpstreamState(ctx context.Context, cfg *config.Config, provider string, auth *coreauth.Auth, p config.ProviderQuotaPolicy) (state ManagedUpstreamState, err error) {
	state = ManagedUpstreamState{Provider: provider, AccountID: p.AccountID, PoolID: p.PoolID, ObservedAt: time.Now().UTC()}
	base := strings.TrimRight(auth.Attributes["base_url"], "/")
	token := strings.TrimSpace(auth.Attributes["api_key"])
	endpoint := ""
	switch provider {
	case "codex":
		observed, errRead := ReadCodexOAuthWeeklyQuota(ctx, cfg, auth)
		observed.Provider, observed.AccountID, observed.PoolID = provider, p.AccountID, p.PoolID
		return observed, errRead
	case "deepseek":
		if base != "https://api.deepseek.com" && base != "https://api.deepseek.com/v1" {
			return state, errors.New("DeepSeek balance requires the verified official origin")
		}
		endpoint = "https://api.deepseek.com/user/balance"
	case "glm-coding-plan":
		if !glmquota.IsOfficialEndpoint(base) {
			return state, errors.New("GLM quota requires the verified Coding Plan origin")
		}
		endpoint = "https://open.bigmodel.cn/api/monitor/usage/quota/limit"
	default:
		return state, errors.New("no verified read-only quota adapter is available for this connection")
	}
	if token == "" {
		return state, errors.New("upstream status credential is unavailable")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return state, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	client := WithoutRedirects(NewProxyAwareHTTPClient(ctx, cfg, auth, 0))
	resp, err := client.Do(req)
	if err != nil {
		return state, errors.New("upstream status query failed")
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			log.WithError(errClose).Debug("close upstream quota response")
		}
	}()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusTooManyRequests {
			return state, &clienterror.GatewayError{
				Code: "upstream_rate_limit_exceeded", Status: http.StatusTooManyRequests,
				Message: "The upstream quota endpoint rate limited the verification request", Retryable: true,
				RetryAt: quotaRetryAt(resp.Header.Get("Retry-After"), time.Now()),
			}
		}
		return state, fmt.Errorf("upstream status query returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 {
		return state, errors.New("upstream status response is invalid")
	}
	state.Source = endpoint
	if provider == "deepseek" {
		return parseManagedDeepSeekBalance(raw, state)
	}
	return parseManagedGLMPlan(raw, state)
}

func parseManagedDeepSeekBalance(raw []byte, state ManagedUpstreamState) (ManagedUpstreamState, error) {
	var payload struct {
		Available *bool `json:"is_available"`
		Items     []struct {
			Currency string `json:"currency"`
			Total    string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Available == nil {
		return state, errors.New("DeepSeek balance is incomplete")
	}
	for _, item := range payload.Items {
		if item.Currency == "CNY" {
			amount, err := quotameter.ParseAmount(item.Total)
			if err != nil || amount < 0 {
				return state, errors.New("DeepSeek balance is invalid")
			}
			state.Remaining = &amount
			state.Allowed = *payload.Available && amount > 0
			return state, nil
		}
	}
	return state, errors.New("DeepSeek CNY balance is unavailable")
}

func parseManagedGLMPlan(raw []byte, state ManagedUpstreamState) (ManagedUpstreamState, error) {
	var payload struct {
		Code    int  `json:"code"`
		Success bool `json:"success"`
		Data    struct {
			Limits []struct {
				Type      string             `json:"type"`
				Unit      int                `json:"unit"`
				Number    int                `json:"number"`
				Limit     *quotameter.Amount `json:"usage"`
				Used      *quotameter.Amount `json:"currentValue"`
				Remaining *quotameter.Amount `json:"remaining"`
				Reset     int64              `json:"nextResetTime"`
			} `json:"limits"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Code != 200 || !payload.Success {
		return state, errors.New("GLM quota response is invalid")
	}
	var five, weekly bool
	state.Allowed = true
	for _, w := range payload.Data.Limits {
		if w.Type != "CREDIT_LIMIT" || !((w.Unit == 3 && w.Number == 5) || (w.Unit == 6 && w.Number == 1)) {
			continue
		}
		if w.Limit == nil || w.Remaining == nil || *w.Limit <= 0 || *w.Remaining < 0 || *w.Remaining > *w.Limit {
			return state, errors.New("GLM quota window is incomplete")
		}
		if w.Used != nil && (*w.Used < 0 || *w.Used > *w.Limit) {
			return state, errors.New("GLM quota use is invalid")
		}
		if state.Remaining == nil || *w.Remaining < *state.Remaining {
			n := *w.Remaining
			state.Remaining = &n
		}
		if *w.Remaining == 0 {
			state.Allowed = false
		}
		if w.Unit == 3 {
			if five {
				return state, errors.New("duplicate GLM five-hour window")
			}
			five = true
			n := *w.Limit
			state.FiveHourCapacity = &n
		} else {
			if weekly {
				return state, errors.New("duplicate GLM weekly window")
			}
			weekly = true
			n := *w.Limit
			state.WeeklyCapacity = &n
			if w.Reset > 0 {
				state.WeeklyReset = time.UnixMilli(w.Reset).UTC()
			}
		}
	}
	if !five || !weekly || !state.WeeklyReset.After(state.ObservedAt) {
		return state, errors.New("GLM quota windows or reset are unverified")
	}
	return state, nil
}

// ObserveManagedUpstreamHeaders identifies windows by their actual duration.
// Primary/Secondary labels alone do not identify the weekly allowance.
func ObserveManagedUpstreamHeaders(cfg *config.Config, provider string, auth *coreauth.Auth, headers http.Header, observedAt time.Time) error {
	provider = cfg.ProtocolProvider(provider)
	if provider != "codex" {
		return nil
	}
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return err
	}
	if freeCodexOAuth(auth) {
		if _, weekly := currentCodexCycle(p); !weekly {
			return nil // Only the account usage endpoint establishes Free quota mode.
		}
	}
	state, err := parseManagedCodexHeaders(headers, ManagedUpstreamState{Provider: provider, AccountID: p.AccountID, PoolID: p.PoolID, Source: "upstream-response-headers", ObservedAt: observedAt})
	if err != nil {
		return err
	}
	return ObserveManagedUpstreamState(state)
}

func parseManagedCodexHeaders(headers http.Header, state ManagedUpstreamState) (ManagedUpstreamState, error) {
	state.Allowed = true
	weekly := false
	var maxWeeklyPercent *big.Rat
	for key := range headers {
		key = strings.ToLower(key)
		if !strings.HasPrefix(key, "x-codex-") || !strings.HasSuffix(key, "window-minutes") || strings.Contains(key, "code-review") {
			continue
		}
		prefix := strings.TrimSuffix(key, "window-minutes")
		minutes, err := strconv.ParseInt(headers.Get(key), 10, 64)
		if err != nil || minutes <= 0 {
			return state, errors.New("Codex quota duration is invalid")
		}
		percent, ok := new(big.Rat).SetString(headers.Get(prefix + "used-percent"))
		if !ok || percent.Sign() < 0 || percent.Cmp(big.NewRat(100, 1)) > 0 {
			return state, errors.New("Codex quota percentage is invalid")
		}
		if percent.Cmp(big.NewRat(100, 1)) >= 0 {
			state.Allowed = false
		}
		if minutes != 7*24*60 {
			continue
		}
		weekly = true
		if maxWeeklyPercent == nil || percent.Cmp(maxWeeklyPercent) > 0 {
			maxWeeklyPercent = percent
			state.WeeklyUsedPercent = headers.Get(prefix + "used-percent")
		}
		n, rem := new(big.Int), new(big.Int)
		n.QuoRem(percent.Num(), percent.Denom(), rem)
		if rem.Sign() > 0 {
			n.Add(n, big.NewInt(1))
		}
		if int(n.Int64()) > state.UsedPercent {
			state.UsedPercent = int(n.Int64())
		}
		var reset time.Time
		if raw := headers.Get(prefix + "reset-at"); raw != "" {
			seconds, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return state, errors.New("Codex reset is invalid")
			}
			reset = time.Unix(seconds, 0).UTC()
		} else if raw := headers.Get(prefix + "reset-after-seconds"); raw != "" {
			seconds, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || seconds <= 0 || seconds > 7*24*60*60 {
				return state, errors.New("Codex reset interval is invalid")
			}
			reset = state.ObservedAt.Add(time.Duration(seconds) * time.Second)
		}
		if !reset.After(state.ObservedAt) || reset.After(state.ObservedAt.Add(7*24*time.Hour+time.Minute)) {
			return state, errors.New("Codex weekly reset is unverified")
		}
		if state.WeeklyReset.IsZero() || reset.Before(state.WeeklyReset) {
			state.WeeklyReset = reset
		}
	}
	if !weekly {
		return state, errCodexWeeklyWindowMissing
	}
	for _, key := range []string{"X-Codex-Allowed", "X-Codex-Limit-Reached"} {
		if raw := headers.Get(key); raw != "" {
			value, err := strconv.ParseBool(raw)
			if err != nil {
				return state, errors.New("Codex account protection header is invalid")
			}
			if key == "X-Codex-Allowed" && !value || key == "X-Codex-Limit-Reached" && value {
				state.Allowed = false
			}
		}
	}
	return state, nil
}
