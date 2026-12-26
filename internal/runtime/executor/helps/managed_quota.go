package helps

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmquota"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/logging"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

type managedRuntime struct {
	journal *quotameter.Journal
	err     error
}

var managedMeters = struct {
	sync.Mutex
	journals map[string]*managedRuntime
	lookup   func(string) pluginapi.ClientQuotaPlugin
	states   map[string]ManagedUpstreamState
	recorder interface {
		RecordBilling(quotameter.AttemptSnapshot) error
	}
}{journals: map[string]*managedRuntime{}, states: map[string]ManagedUpstreamState{}}

// ManagedUpstreamState is populated by a verified read-only provider adapter, not client input.
type ManagedUpstreamState struct {
	refreshable         bool
	rejectionStatus     int
	Remaining           *quotameter.Amount `json:"remaining,omitempty"`
	WeeklyCapacity      *quotameter.Amount `json:"weekly_capacity,omitempty"`
	FiveHourCapacity    *quotameter.Amount `json:"five_hour_capacity,omitempty"`
	AccountID           string             `json:"account_id"`
	PoolID              string             `json:"pool_id"`
	Provider            string             `json:"provider"`
	Source              string             `json:"source"`
	ObservedAt          time.Time          `json:"observed_at"`
	WeeklyReset         time.Time          `json:"weekly_reset"`
	Allowed             bool               `json:"allowed"`
	UsedPercent         int                `json:"used_percent"`
	WeeklyUsedPercent   string             `json:"weekly_used_percent,omitempty"`
	WeeklyWindowSeconds int64              `json:"-"`
	CodexNoWeeklyWindow bool               `json:"codex_no_weekly_window,omitempty"`
	QuotaScope          string             `json:"-"`
	Reason              string             `json:"reason,omitempty"`
}

func SetManagedQuotaPluginLookup(f func(string) pluginapi.ClientQuotaPlugin) {
	managedMeters.Lock()
	defer managedMeters.Unlock()
	managedMeters.lookup = f
}

// CloseManagedQuotaLedgers is called after request draining at service shutdown.
func CloseManagedQuotaLedgers() error {
	managedMeters.Lock()
	journals := managedMeters.journals
	managedMeters.journals = map[string]*managedRuntime{}
	managedMeters.Unlock()
	var all error
	for _, m := range journals {
		if m.journal != nil {
			all = errors.Join(all, m.journal.Close())
		}
	}
	return all
}

type billingSequenceReader interface {
	BillingSequence() uint64
	BillingIncomplete() bool
}

func replayManagedBilling(j *quotameter.Journal, r interface {
	RecordBilling(quotameter.AttemptSnapshot) error
}) {
	if j == nil || r == nil {
		return
	}
	var minSeq uint64
	if sr, ok := r.(billingSequenceReader); ok && !sr.BillingIncomplete() && sr.BillingSequence() > 0 {
		minSeq = sr.BillingSequence()
	}
	if err := j.ReplaySnapshotsAfter(minSeq, func(a quotameter.AttemptSnapshot) error {
		if a.State == "binding" {
			return nil
		}
		if errReplay := r.RecordBilling(a); errReplay != nil {
			log.WithError(errReplay).Error("quota billing projection replay failed")
		}
		return nil
	}); err != nil {
		log.WithError(err).Error("quota billing projection replay failed")
	}
}

func SetManagedBillingRecorder(r interface {
	RecordBilling(quotameter.AttemptSnapshot) error
}) {
	managedMeters.Lock()
	managedMeters.recorder = r
	var journals []*quotameter.Journal
	for _, m := range managedMeters.journals {
		if m.journal != nil {
			journals = append(journals, m.journal)
		}
	}
	managedMeters.Unlock()
	for _, j := range journals {
		replayManagedBilling(j, r)
	}
}
func ObserveManagedUpstreamState(s ManagedUpstreamState) error {
	s.Provider = quotameter.CanonicalProvider(s.Provider)
	if s.AccountID == "" || s.PoolID == "" || s.Source == "" || s.ObservedAt.IsZero() || s.ObservedAt.After(time.Now().Add(time.Minute)) || s.UsedPercent < 0 || s.UsedPercent > 100 {
		return errors.New("unverified upstream state")
	}
	managedMeters.Lock()
	defer managedMeters.Unlock()
	key := s.Provider + ":" + s.AccountID + ":" + s.PoolID
	if old, ok := managedMeters.states[key]; ok && !s.ObservedAt.After(old.ObservedAt) {
		return nil
	}
	managedMeters.states[key] = s
	return nil
}
func managedJournal(path string) (*quotameter.Journal, error) {
	canonical, errAbs := filepath.Abs(path)
	if errAbs != nil {
		return nil, errAbs
	}
	path = filepath.Clean(canonical)
	managedMeters.Lock()
	if old := managedMeters.journals[path]; old != nil {
		managedMeters.Unlock()
		return old.journal, old.err
	}
	j, err := quotameter.Open(path)
	if j != nil {
		j.Subscribe(func(a quotameter.AttemptSnapshot) {
			if a.State == "binding" {
				return
			}
			managedMeters.Lock()
			r := managedMeters.recorder
			managedMeters.Unlock()
			if r != nil {
				if errProjection := r.RecordBilling(a); errProjection != nil {
					log.WithError(errProjection).Error("quota billing projection is behind durable ledger")
				}
			}
		})
	}
	managedMeters.journals[path] = &managedRuntime{j, err}
	recorder := managedMeters.recorder
	managedMeters.Unlock()
	replayManagedBilling(j, recorder)
	return j, err
}

// ManagedAttempt owns one durable reservation for one actual upstream send.
type ManagedAttempt struct {
	journal       *quotameter.Journal
	snapshot      quotameter.AttemptSnapshot
	revision      uint64
	terminal      bool
	mu            sync.Mutex
	sse           []byte
	responseModel string
	pendingJSON   []byte
}

type managedQuotaDenial struct{ *clienterror.GatewayError }

func (e managedQuotaDenial) IsRequestStop() bool { return true }
func (e managedQuotaDenial) Unwrap() error       { return e.GatewayError }

// RefreshableOAuthRejection retains the gateway response while identifying
// a rejected access token to the serialized OAuth refresh path.
type RefreshableOAuthRejection struct{ *clienterror.GatewayError }

func (e RefreshableOAuthRejection) Unwrap() error                 { return e.GatewayError }
func (e RefreshableOAuthRejection) IsRequestStop() bool           { return true }
func (e RefreshableOAuthRejection) RefreshableUnauthorized() bool { return true }

func managedUpstreamVerificationError(provider string, cause error) error {
	var gatewayErr *clienterror.GatewayError
	if errors.As(cause, &gatewayErr) {
		return managedQuotaDenial{gatewayErr}
	}
	response := &clienterror.GatewayError{
		Status: http.StatusServiceUnavailable, Code: "upstream_quota_verification_pending",
		Message: "Upstream quota verification is pending", Retryable: true,
	}
	var usageErr *codexQuotaReadError
	if provider == "codex" && errors.As(cause, &usageErr) {
		switch usageErr.status {
		case http.StatusUnauthorized:
			if usageErr.permanent {
				response.Code, response.Retryable = "upstream_authentication_required", false
				response.Message = "Upstream revoked the Codex OAuth credential. Reauthorize it in Authentication Files."
				return managedQuotaDenial{response}
			}
			response.Code = "upstream_oauth_refresh_unavailable"
			response.Message = "Upstream rejected the Codex OAuth access token during quota verification. Refresh the credential in Authentication Files."
			return RefreshableOAuthRejection{response}
		case http.StatusForbidden:
			response.Code, response.Retryable = "upstream_account_restricted", false
			response.Message = "The upstream account denied Codex OAuth quota access for this workspace"
		case http.StatusTooManyRequests:
			response.Code, response.Status, response.RetryAt = "upstream_rate_limit_exceeded", http.StatusTooManyRequests, usageErr.retryAt
			response.Message = "The upstream Codex quota endpoint rate limited the verification request"
		}
	}
	return managedQuotaDenial{response}
}

func managedQuotaAdmissionError(err error) error {
	var admission *quotameter.AdmissionError
	if !errors.As(err, &admission) {
		log.WithError(err).Warn("durable quota ledger rejected request admission")
		return glmquota.QuotaError{Status: http.StatusServiceUnavailable, Message: "durable quota ledger could not admit this request"}
	}
	response := &clienterror.GatewayError{Status: http.StatusServiceUnavailable, Message: admission.Message}
	switch admission.Failure {
	case quotameter.AdmissionCycleUnverified:
		response.Code, response.Retryable = "upstream_quota_verification_pending", true
	case quotameter.AdmissionUsageUnreconciled:
		response.Code = "quota_reconciliation_pending"
	case quotameter.AdmissionUpstreamExhausted:
		response.Code = "upstream_rate_limit_exceeded"
	case quotameter.AdmissionPoolExhausted:
		response.Code = "quota_pool_exhausted"
	case quotameter.AdmissionClientExhausted:
		response.Code = "quota_exhausted"
	}
	return managedQuotaDenial{response}
}

func BeginManagedAttempt(ctx context.Context, cfg *config.Config, provider string, auth *cliproxyauth.Auth, opts cliproxyexecutor.Options, model string) (*ManagedAttempt, error) {
	if cfg != nil {
		scope := provider
		if auth != nil && auth.Attributes["provider_key"] != "" {
			scope = auth.Attributes["provider_key"]
		}
		if cfg.IsCompatibilityPool(scope) {
			projected, err := cfg.ProjectCompatibilityPool(scope)
			if err != nil {
				return nil, glmquota.QuotaError{Status: http.StatusServiceUnavailable, Message: err.Error()}
			}
			cfg = projected
		}
		provider = cfg.ProtocolProvider(provider)
	}
	provider = quotameter.CanonicalProvider(provider)
	if provider != "codex" && provider != "deepseek" && provider != glmquota.ProviderName {
		return nil, nil
	}
	deny := func(s string) (*ManagedAttempt, error) {
		return nil, glmquota.QuotaError{Status: http.StatusServiceUnavailable, Message: s}
	}
	denyWithCode := func(status int, code, message string) (*ManagedAttempt, error) {
		return nil, managedQuotaDenial{&clienterror.GatewayError{Status: status, Code: code, Message: message}}
	}
	if cfg == nil || !cfg.Plugins.Enabled {
		return deny("managed quota plugins are disabled")
	}
	if err := cfg.CloneForRuntime().ValidateClients(); err != nil {
		return deny("invalid managed quota configuration: " + err.Error())
	}
	p, err := managedBoundPolicy(cfg, provider, auth)
	if err != nil || !p.Enabled {
		return deny("managed quota policy is unavailable")
	}
	managedMeters.Lock()
	lookup := managedMeters.lookup
	s := managedMeters.states[provider+":"+p.AccountID+":"+p.PoolID]
	managedMeters.Unlock()
	id := quotameter.QuotaPluginID(provider)
	if lookup == nil {
		return nil, managedQuotaDenial{clienterror.QuotaPluginUnavailable(id)}
	}
	plugin := lookup(id)
	if plugin == nil {
		return nil, managedQuotaDenial{clienterror.QuotaPluginUnavailable(id)}
	}
	v, ok := plugin.(interface{ QuotaContractVersion() int })
	if !ok || v.QuotaContractVersion() != quotameter.ContractVersion {
		return nil, managedQuotaDenial{clienterror.QuotaPluginIncompatible(id)}
	}
	clientID, _ := opts.Metadata[cliproxyexecutor.ClientIDMetadataKey].(string)
	var client *config.ClientConfig
	for i := range cfg.Clients {
		if cfg.Clients[i].ID == clientID {
			client = &cfg.Clients[i]
			break
		}
	}
	if client == nil || client.Disabled {
		return deny("a managed client identity is required")
	}
	accessProvider := provider
	if cfg.CompatibilityPoolProjectionID != "" {
		accessProvider = cfg.CompatibilityPoolProjectionID
	}
	if provider == "codex" {
		if id, _, errPool := cfg.CodexPolicyForAccount(p.AccountID); errPool == nil {
			accessProvider = id
		}
	}
	allowed := len(client.AllowedProviders) == 0
	for _, v := range client.AllowedProviders {
		if v == accessProvider {
			allowed = true
		}
	}
	if !allowed {
		return denyWithCode(http.StatusForbidden, "provider_not_allowed", "This client is not allowed to use the requested provider")
	}
	policy := quotameter.Policy{Provider: provider, AccountID: p.AccountID, PoolID: p.PoolID, Unit: quotameter.BillingUnit(provider), Reserve: p.Reservation, CycleStart: p.WeeklyAnchor, AllowedModels: append([]string(nil), p.AllowedModels...)}
	switch provider {
	case glmquota.ProviderName:
		policy.Weekly, policy.FiveHour = p.WeeklyPoints, p.FiveHourPoints
		q := client.Quotas.GLM
		if q == nil || q.FiveHourPoints == nil || q.WeeklyPoints == nil || *q.FiveHourPoints <= 0 || *q.WeeklyPoints <= 0 {
			return denyWithCode(http.StatusForbidden, "quota_allocation_required", "No GLM quota is allocated to this client for both quota windows")
		}
		policy.ClientWeekly, policy.ClientFiveHour = *q.WeeklyPoints, *q.FiveHourPoints
		if !slices.Contains(p.AllowedModels, model) {
			return deny("model is not allowed by GLM policy")
		}
	case "codex":
		policy.Weekly = p.WeeklyCredits
		q := cfg.CodexClientQuota(*client, p.AccountID)
		if q == nil || q.WeeklyCredits <= 0 {
			return denyWithCode(http.StatusForbidden, "quota_allocation_required", "No Codex quota is allocated to this client for the requested provider")
		}
		policy.ClientWeekly = q.WeeklyCredits
	case "deepseek":
		policy.Lifetime = p.LimitCNY
		if client.Quotas.DeepSeek != nil {
			policy.ClientLifetime, err = client.Quotas.DeepSeek.Amount()
			if err != nil {
				return deny("invalid DeepSeek amount")
			}
		}
		if policy.ClientLifetime <= 0 {
			return denyWithCode(http.StatusForbidden, "quota_allocation_required", "No DeepSeek quota is allocated to this client for the requested provider")
		}
	}
	now := time.Now()
	ttl := p.AccountProtection.StateTTLSeconds
	if ttl <= 0 {
		ttl = 60
	}
	if _, errBound := managedBoundPolicy(cfg, provider, auth); errBound != nil {
		return deny(errBound.Error())
	}
	localWindow := provider == "codex" && p.LocalWeeklyWindow
	freeWithoutCycle := false
	var currentCycle quotameter.CodexCycle
	var hasCodexCycle bool
	if provider == "codex" {
		currentCycle, hasCodexCycle = currentCodexCycle(p)
		freeWithoutCycle = !hasCodexCycle && freeCodexOAuth(auth)
		localWindow = localWindow && !hasCodexCycle && !freeWithoutCycle
	}
	if localWindow {
		if _, ok := auth.Runtime.(*codexauth.PlanSession); !ok {
			return deny("a verified Codex Plan session is required for the local weekly window")
		}
	}
	cycleExpiredRefresh := provider == "codex" && hasCodexCycle && !now.Before(currentCycle.End) &&
		(s.ObservedAt.Before(currentCycle.End) || now.Sub(s.ObservedAt) >= CodexQuotaPollInterval)
	if !localWindow && (s.ObservedAt.IsZero() || now.Sub(s.ObservedAt) > time.Duration(ttl)*time.Second || (provider != "deepseek" && !s.WeeklyReset.IsZero() && !now.Before(s.WeeklyReset)) || cycleExpiredRefresh) {
		if errRefresh := RefreshManagedUpstreamState(ctx, cfg, provider, auth); errRefresh != nil {
			if errCtx := ctx.Err(); errCtx != nil {
				return nil, errCtx
			}
			return nil, managedUpstreamVerificationError(provider, errRefresh)
		}
		managedMeters.Lock()
		s = managedMeters.states[provider+":"+p.AccountID+":"+p.PoolID]
		managedMeters.Unlock()
		now = time.Now()
	}
	fresh := !s.ObservedAt.IsZero() && now.Sub(s.ObservedAt) <= time.Duration(ttl)*time.Second
	if !localWindow && !fresh {
		return nil, managedUpstreamVerificationError(provider, nil)
	}
	if fresh && !s.Allowed {
		if provider == "codex" && s.refreshable {
			return nil, managedUpstreamVerificationError(provider, &codexQuotaReadError{status: http.StatusUnauthorized})
		}
		if s.Remaining != nil && *s.Remaining <= 0 {
			return denyWithCode(http.StatusServiceUnavailable, "upstream_rate_limit_exceeded", "The upstream account has no available quota")
		}
		return denyWithCode(http.StatusServiceUnavailable, "upstream_account_restricted", "The upstream account rejected requests for the verified quota window")
	}
	if freeWithoutCycle && s.WeeklyReset.IsZero() && !verifiedFreeCodexUsage(auth, s) {
		return deny("Codex Free upstream permission is unverified for this workspace")
	}
	freeLocalWindow := freeWithoutCycle && verifiedFreeCodexUsage(auth, s)
	if !localWindow && !freeLocalWindow && provider != "deepseek" && (s.WeeklyReset.IsZero() || !now.Before(s.WeeklyReset)) {
		return nil, managedUpstreamVerificationError(provider, nil)
	}
	if p.AccountID == "" || p.PoolID == "" || p.LedgerPath == "" {
		return deny("account, pool and durable ledger must be configured")
	}
	if auth == nil {
		return deny("selected upstream identity is missing")
	}
	bound := auth.ID
	if auth.Attributes != nil && auth.Attributes["quota_account_id"] != "" {
		bound = auth.Attributes["quota_account_id"]
	}
	if bound != p.AccountID {
		return deny("selected credential does not match quota account")
	}
	policy.UpstreamRemaining, policy.UpstreamObservedAt = s.Remaining, s.ObservedAt
	policy.Rates = quotameter.Rates{Version: quotameter.CurrentRateVersion, CalendarVersion: p.CalendarVersion, DispatchAt: now, Provider: provider, Holidays: append([]string(nil), p.Holidays...)}
	policy.Rates.CalendarValidFrom, policy.Rates.CalendarValidUntil, policy.Rates.CalendarSource = p.CalendarValidFrom, p.CalendarValidUntil, p.CalendarSource
	switch provider {
	case "glm-coding-plan":
		policy.Rates.Source = "https://docs.bigmodel.cn/cn/coding-plan/overview"
		if cfg.GLMRateSource != nil {
			policy.Rates, err = cfg.GLMRateSource(now)
			if err != nil {
				return deny("verified GLM rates are unavailable: " + err.Error())
			}
		}
	case "codex", "deepseek":
		policy.Rates = OfficialProviderRates(cfg, auth, policy.Rates)
	}
	if policy.Reserve <= 0 {
		return deny("positive reservation is required")
	}
	if s.Remaining != nil && policy.Reserve > *s.Remaining {
		return denyWithCode(http.StatusServiceUnavailable, "upstream_rate_limit_exceeded", "Upstream remaining capacity is below the reservation")
	}
	if s.WeeklyCapacity != nil && policy.Weekly > *s.WeeklyCapacity {
		policy.Weekly = *s.WeeklyCapacity
	}
	if s.FiveHourCapacity != nil && policy.FiveHour > *s.FiveHourCapacity {
		policy.FiveHour = *s.FiveHourCapacity
	}
	if _, err = policy.Rates.Price(model, "standard"); err != nil {
		return deny(err.Error())
	}
	if err = policy.Rates.Freeze(); err != nil {
		return deny(err.Error())
	}
	if errBinding := ensureManagedLedgerBinding(cfg, provider, p); errBinding != nil {
		return deny(errBinding.Error())
	}
	policy.CycleStart, err = resolveManagedCycle(cfg, provider, p, s)
	if err != nil {
		return deny(err.Error())
	}
	if provider == "codex" {
		journal, errJournal := managedJournal(p.LedgerPath)
		if errJournal != nil {
			return deny("durable quota ledger is unavailable")
		}
		if _, ok := journal.CodexCycle(p.AccountID, p.PoolID); ok {
			policy.CycleMode = "upstream"
		}
	}
	raw, _ := json.Marshal(policy)
	policy.Revision = fmt.Sprintf("%x", sha256.Sum256(raw))
	j, err := managedJournal(p.LedgerPath)
	if err != nil {
		return deny("durable quota ledger is unavailable")
	}
	executionID, _ := opts.Metadata["execution_id"].(string)
	if executionID == "" {
		executionID = logging.GetRequestID(ctx)
	}
	if executionID == "" {
		executionID = uuid.NewString()
	}
	a := quotameter.AttemptSnapshot{TraceID: logging.GetRequestID(ctx), ExecutionID: executionID, AttemptID: uuid.NewString(), ClientID: clientID, Policy: policy}
	if err = j.Admit(a, now); err != nil {
		return nil, managedQuotaAdmissionError(err)
	}
	a.Provider, a.AccountID, a.PoolID, a.Unit = provider, p.AccountID, p.PoolID, policy.Unit
	return &ManagedAttempt{journal: j, snapshot: a}, nil
}

func (a *ManagedAttempt) Dispatch() error {
	if a == nil {
		return nil
	}
	// BeginManagedAttempt runs at upstream-send preparation, after queueing and
	// read-only account refresh. The same instant freezes tariff and cycle; the
	// fsync completion time must not silently select a different tariff.
	return a.journal.Dispatch(a.snapshot.AttemptID, a.snapshot.Policy.Rates.DispatchAt)
}
func (a *ManagedAttempt) Finish() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.journal.Finish(a.snapshot.AttemptID, time.Now()); err != nil {
		log.WithError(err).WithFields(log.Fields{"provider": a.snapshot.Provider, "attempt_id": a.snapshot.AttemptID}).Error("managed quota: finish attempt failed")
	}
}
func (a *ManagedAttempt) ObserveJSON(raw []byte, terminal bool) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	err := a.observeJSON(raw, terminal)
	if err != nil {
		log.WithError(err).WithFields(log.Fields{"provider": a.snapshot.Provider, "attempt_id": a.snapshot.AttemptID}).Error("managed quota: usage observation failed")
	}
	return err
}
func (a *ManagedAttempt) observeJSON(raw []byte, terminal bool) error {
	if !gjson.ValidBytes(raw) {
		return a.journal.Pending(a.snapshot.AttemptID, "invalid or partial usage response", time.Now())
	}
	root := gjson.ParseBytes(raw)
	if a.snapshot.Provider != "codex" {
		for _, choice := range root.Get("choices").Array() {
			delta := choice.Get("delta")
			if delta.Get("content").String() != "" || delta.Get("reasoning_content").String() != "" || delta.Get("tool_calls").Exists() {
				if a.terminal {
					return a.journal.Dispute(a.snapshot.AttemptID, "billable output followed terminal usage", time.Now())
				}
				a.pendingJSON = nil
			}
		}
	}
	model := root.Get("model").String()
	if model == "" {
		model = root.Get("response.model").String()
	}
	if model != "" {
		a.responseModel = model
	}
	u := root.Get("usage")
	if !u.Exists() || u.Type == gjson.Null {
		u = root.Get("response.usage")
	}
	if !u.Exists() || u.Type == gjson.Null {
		return nil
	}
	rawUsage := quotameter.SanitizeRawUsage(json.RawMessage(u.Raw))
	a.revision++
	if err := a.journal.Observe(a.snapshot.AttemptID, quotameter.Usage{Model: a.responseModel, Mode: "cumulative", Revision: a.revision, EventID: a.snapshot.AttemptID + ":usage", Raw: rawUsage}, time.Now()); err != nil {
		return err
	}
	if !terminal {
		a.pendingJSON = append(a.pendingJSON[:0], raw...)
		return nil
	}
	if a.snapshot.Provider == "glm-coding-plan" {
		allowed := false
		for _, m := range a.snapshot.Policy.AllowedModels {
			if m == a.responseModel {
				allowed = true
			}
		}
		if !allowed {
			return a.journal.Pending(a.snapshot.AttemptID, "served GLM model is not allowed by the frozen policy", time.Now())
		}
	}
	usage := quotameter.Usage{Model: a.responseModel, Speed: "standard", Mode: "cumulative", Complete: terminal, Tools: map[string]int64{}, Raw: rawUsage}
	if a.snapshot.Provider == "codex" {
		tier := root.Get("response.service_tier")
		if !tier.Exists() || tier.Type == gjson.Null {
			tier = root.Get("service_tier")
		}
		if tier.Exists() && tier.Type != gjson.Null {
			switch tier.String() {
			case "default":
			case "priority", "fast":
				usage.Speed = "fast"
			default:
				usage.Speed = "unverified:" + tier.String()
			}
		}
	}
	ptr := func(x gjson.Result) *int64 {
		if !x.Exists() || x.Type != gjson.Number || strings.ContainsAny(x.Raw, ".eE") {
			return nil
		}
		v, err := strconv.ParseInt(x.Raw, 10, 64)
		if err != nil {
			return nil
		}
		return &v
	}
	if a.snapshot.Provider == "codex" {
		usage.Input = ptr(u.Get("input_tokens"))
		usage.Output = ptr(u.Get("output_tokens"))
		usage.Cached = ptr(u.Get("input_tokens_details.cached_tokens"))
		usage.ToolsComplete = true
	} else {
		usage.Input = ptr(u.Get("prompt_tokens"))
		usage.Output = ptr(u.Get("completion_tokens"))
		usage.Cached = ptr(u.Get("prompt_tokens_details.cached_tokens"))
		if a.snapshot.Provider == "deepseek" {
			for _, path := range []string{"prompt_tokens", "completion_tokens", "prompt_tokens_details.cached_tokens", "prompt_cache_hit_tokens", "prompt_cache_miss_tokens"} {
				field := u.Get(path)
				if field.Exists() && ptr(field) == nil {
					return a.journal.Pending(a.snapshot.AttemptID, "invalid explicit token bucket", time.Now())
				}
			}
			hit, miss := ptr(u.Get("prompt_cache_hit_tokens")), ptr(u.Get("prompt_cache_miss_tokens"))
			if hit != nil {
				if usage.Cached != nil && *usage.Cached != *hit {
					return a.journal.Pending(a.snapshot.AttemptID, "contradictory cache hit buckets", time.Now())
				}
				usage.Cached = hit
			}
			if hit != nil && miss != nil {
				if *hit < 0 || *miss < 0 || *miss > int64(^uint64(0)>>1)-*hit {
					return a.journal.Pending(a.snapshot.AttemptID, "invalid cache bucket totals", time.Now())
				}
				total := *hit + *miss
				if usage.Input != nil && *usage.Input != total {
					return a.journal.Pending(a.snapshot.AttemptID, "contradictory cache buckets", time.Now())
				}
				usage.Input = &total
			}
			if miss != nil && usage.Input != nil {
				if *miss < 0 || *miss > *usage.Input {
					return a.journal.Pending(a.snapshot.AttemptID, "invalid cache miss bucket", time.Now())
				}
				if usage.Cached == nil {
					cached := *usage.Input - *miss
					usage.Cached = &cached
				} else if *usage.Input-*usage.Cached != *miss {
					return a.journal.Pending(a.snapshot.AttemptID, "contradictory cache miss bucket", time.Now())
				}
			}
			usage.ToolsComplete = terminal
			if tools := u.Get("server_tool_use"); tools.Exists() {
				if !tools.IsObject() {
					return a.journal.Pending(a.snapshot.AttemptID, "invalid official tool usage", time.Now())
				}
				for name := range tools.Map() {
					if name != "tool_search" && name != "tool_fetch" && name != "tool_image_search" {
						return a.journal.Pending(a.snapshot.AttemptID, "unknown official tool billing component", time.Now())
					}
				}
			}
			for _, name := range []string{"tool_search", "tool_fetch", "tool_image_search"} {
				n := u.Get("server_tool_use." + name)
				if n.Exists() {
					v := ptr(n)
					if v == nil {
						return a.journal.Pending(a.snapshot.AttemptID, "invalid tool billing count", time.Now())
					}
					usage.Tools[name] = *v
				}
			}
		} else {
			usage.ToolsComplete = terminal
		}
	}
	usage.Revision = a.revision
	usage.EventID = a.snapshot.AttemptID + ":usage"
	if !terminal {
		return nil
	}
	err := a.journal.Settle(a.snapshot.AttemptID, usage, time.Now())
	if err == nil {
		a.terminal = true
	}
	return err
}

func (a *ManagedAttempt) ObserveSSE(raw []byte) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sse = append(a.sse, raw...)
	if len(a.sse) > 16*1024*1024 {
		return a.journal.Pending(a.snapshot.AttemptID, "SSE billing event exceeds observation limit", time.Now())
	}
	for {
		normal := strings.ReplaceAll(string(a.sse), "\r\n", "\n")
		end := strings.Index(normal, "\n\n")
		if end < 0 {
			return nil
		}
		// Find the byte offset in the original stream without altering forwarded bytes.
		originalEnd := 0
		newlines := 0
		for i, c := range a.sse {
			if c == '\r' {
				continue
			}
			originalEnd = i + 1
			if c == '\n' {
				newlines++
			} else {
				newlines = 0
			}
			if newlines == 2 {
				break
			}
		}
		event := normal[:end]
		a.sse = a.sse[originalEnd:]
		var data []string
		for _, line := range strings.Split(event, "\n") {
			if strings.HasPrefix(line, "data:") {
				v := strings.TrimPrefix(line, "data:")
				v = strings.TrimPrefix(v, " ")
				data = append(data, v)
			}
		}
		payload := strings.Join(data, "\n")
		if payload == "[DONE]" {
			if a.snapshot.Provider != "codex" && len(a.pendingJSON) > 0 {
				if err := a.observeJSON(a.pendingJSON, true); err != nil {
					return err
				}
			}
			continue
		}
		if payload == "" {
			continue
		}
		if !gjson.Valid(payload) {
			continue
		}
		terminal := false
		if a.snapshot.Provider == "codex" {
			switch gjson.Get(payload, "type").String() {
			case "response.completed", "response.failed", "response.incomplete":
				terminal = true
			}
		}
		if err := a.observeJSON([]byte(payload), terminal); err != nil {
			return err
		}
	}
}
