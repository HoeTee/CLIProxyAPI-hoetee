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

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/singleflight"
)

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
	provider = quotameter.CanonicalProvider(provider)
	p, err := cfg.QuotaPolicy(provider)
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
	provider = quotameter.CanonicalProvider(provider)
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return err
	}
	_, err, _ = managedRefreshGroup.Do(provider+":"+p.AccountID+":"+p.PoolID, func() (any, error) { return nil, refreshManagedUpstreamState(ctx, cfg, provider, auth, p) })
	return err
}

func refreshManagedUpstreamState(ctx context.Context, cfg *config.Config, provider string, auth *coreauth.Auth, p config.ProviderQuotaPolicy) error {
	state, err := inspectManagedUpstreamState(ctx, cfg, provider, auth, p)
	if err != nil {
		return err
	}
	return ObserveManagedUpstreamState(state)
}

// InspectManagedUpstreamState queries the selected connection without changing
// cached admission state, configuration, cycle bindings or financial journals.
func InspectManagedUpstreamState(ctx context.Context, cfg *config.Config, provider string, auth *coreauth.Auth) (ManagedUpstreamState, error) {
	provider = quotameter.CanonicalProvider(provider)
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return ManagedUpstreamState{}, err
	}
	return inspectManagedUpstreamState(ctx, cfg, provider, auth, p)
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
	provider = quotameter.CanonicalProvider(provider)
	if status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusTooManyRequests {
		return
	}
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return
	}
	_ = ObserveManagedUpstreamState(ManagedUpstreamState{Provider: provider, AccountID: p.AccountID, PoolID: p.PoolID, Source: "upstream-http-rejection", ObservedAt: at, Allowed: false, Reason: fmt.Sprintf("upstream account returned HTTP %d", status)})
}

// ObserveManagedUpstreamEvent handles the documented account-wide Plan failures
// that can arrive after HTTP headers have already been committed downstream.
func ObserveManagedUpstreamEvent(cfg *config.Config, provider string, auth *coreauth.Auth, payload []byte, at time.Time) {
	provider = quotameter.CanonicalProvider(provider)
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
	provider = quotameter.CanonicalProvider(provider)
	if provider != "codex" {
		return nil
	}
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil {
		return err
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
		return state, errors.New("Codex weekly window is missing")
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
