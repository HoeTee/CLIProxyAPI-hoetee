package helps

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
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
	Remaining        *quotameter.Amount `json:"remaining,omitempty"`
	WeeklyCapacity   *quotameter.Amount `json:"weekly_capacity,omitempty"`
	FiveHourCapacity *quotameter.Amount `json:"five_hour_capacity,omitempty"`
	AccountID        string             `json:"account_id"`
	PoolID           string             `json:"pool_id"`
	Provider         string             `json:"provider"`
	Source           string             `json:"source"`
	ObservedAt       time.Time          `json:"observed_at"`
	WeeklyReset      time.Time          `json:"weekly_reset"`
	Allowed          bool               `json:"allowed"`
	UsedPercent      int                `json:"used_percent"`
	Reason           string             `json:"reason,omitempty"`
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
		if r != nil {
			for _, a := range j.Snapshots() {
				if err := r.RecordBilling(a); err != nil {
					log.WithError(err).Error("quota billing projection replay failed")
				}
			}
		}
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
	if j != nil && recorder != nil {
		for _, a := range j.Snapshots() {
			if a.State == "binding" {
				continue
			}
			if errReplay := recorder.RecordBilling(a); errReplay != nil {
				log.WithError(errReplay).Error("quota billing projection replay failed")
			}
		}
	}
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

func BeginManagedAttempt(ctx context.Context, cfg *config.Config, provider string, auth *cliproxyauth.Auth, opts cliproxyexecutor.Options, model string) (*ManagedAttempt, error) {
	provider = quotameter.CanonicalProvider(provider)
	if provider != "codex" && provider != "deepseek" && provider != glmquota.ProviderName {
		return nil, nil
	}
	deny := func(s string) (*ManagedAttempt, error) {
		return nil, glmquota.QuotaError{Status: http.StatusServiceUnavailable, Message: s}
	}
	if cfg == nil || !cfg.Plugins.Enabled {
		return deny("managed quota plugins are disabled")
	}
	if err := cfg.CloneForRuntime().ValidateClients(); err != nil {
		return deny("invalid managed quota configuration: " + err.Error())
	}
	p, err := cfg.QuotaPolicy(provider)
	if err != nil || !p.Enabled {
		return deny("managed quota policy is unavailable")
	}
	managedMeters.Lock()
	lookup := managedMeters.lookup
	s := managedMeters.states[provider+":"+p.AccountID+":"+p.PoolID]
	managedMeters.Unlock()
	id := provider + "-key-quota"
	if provider == glmquota.ProviderName {
		id = "glm-key-quota"
	}
	if lookup == nil {
		return deny("quota plugin is unavailable")
	}
	plugin := lookup(id)
	v, ok := plugin.(interface{ QuotaContractVersion() int })
	if !ok || v.QuotaContractVersion() != quotameter.ContractVersion {
		return deny("quota plugin accounting contract mismatch")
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
	allowed := len(client.AllowedProviders) == 0
	for _, v := range client.AllowedProviders {
		if v == provider {
			allowed = true
		}
	}
	if !allowed {
		return deny("provider is not allowed for this client")
	}
	now := time.Now()
	ttl := p.AccountProtection.StateTTLSeconds
	if ttl <= 0 {
		ttl = 60
	}
	if _, errBound := managedBoundPolicy(cfg, provider, auth); errBound != nil {
		return deny(errBound.Error())
	}
	if s.ObservedAt.IsZero() || now.Sub(s.ObservedAt) > time.Duration(ttl)*time.Second || (provider != "deepseek" && !s.WeeklyReset.IsZero() && !now.Before(s.WeeklyReset)) {
		if errRefresh := RefreshManagedUpstreamState(ctx, cfg, provider, auth); errRefresh != nil {
			return deny("upstream account status could not be verified: " + errRefresh.Error())
		}
		managedMeters.Lock()
		s = managedMeters.states[provider+":"+p.AccountID+":"+p.PoolID]
		managedMeters.Unlock()
		now = time.Now()
	}
	if !s.Allowed || s.ObservedAt.IsZero() || now.Sub(s.ObservedAt) > time.Duration(ttl)*time.Second {
		return deny("upstream account status is unavailable, expired, or restricted")
	}
	if provider == "codex" && s.UsedPercent >= p.AccountProtection.StopUsedPercent {
		return deny("upstream package protection threshold reached")
	}
	if provider != "deepseek" && (s.WeeklyReset.IsZero() || !now.Before(s.WeeklyReset)) {
		return deny("upstream weekly boundary is unverified")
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
	policy := quotameter.Policy{Provider: provider, AccountID: p.AccountID, PoolID: p.PoolID, Reserve: p.Reservation, CycleStart: p.WeeklyAnchor, AllowedModels: append([]string(nil), p.AllowedModels...)}
	policy.UpstreamRemaining, policy.UpstreamObservedAt = s.Remaining, s.ObservedAt
	policy.Rates = quotameter.Rates{Version: quotameter.CurrentRateVersion, CalendarVersion: p.CalendarVersion, DispatchAt: now, Provider: provider, Holidays: append([]string(nil), p.Holidays...)}
	policy.Rates.CalendarValidFrom, policy.Rates.CalendarValidUntil, policy.Rates.CalendarSource = p.CalendarValidFrom, p.CalendarValidUntil, p.CalendarSource
	switch provider {
	case "glm-coding-plan":
		policy.Rates.Source = "https://docs.bigmodel.cn/cn/coding-plan/overview"
	case "codex":
		policy.Rates.Source = "https://learn.chatgpt.com/docs/pricing"
	case "deepseek":
		policy.Rates.Source = "https://api-docs.deepseek.com/zh-cn/quick_start/pricing/"
	}
	switch provider {
	case glmquota.ProviderName:
		policy.Unit = "points"
		policy.Weekly = p.WeeklyPoints
		policy.FiveHour = p.FiveHourPoints
		q := client.Quotas.GLM
		if q == nil || q.FiveHourPoints == nil || q.WeeklyPoints == nil {
			return deny("GLM point allocation is missing")
		}
		policy.ClientWeekly = *q.WeeklyPoints
		policy.ClientFiveHour = *q.FiveHourPoints
		found := false
		for _, v := range p.AllowedModels {
			if v == model {
				found = true
			}
		}
		if !found {
			return deny("model is not allowed by GLM policy")
		}
	case "codex":
		policy.Unit = "credits"
		policy.Weekly = p.WeeklyCredits
		if client.Quotas.Codex == nil {
			return deny("Codex credit allocation is missing")
		}
		policy.ClientWeekly = client.Quotas.Codex.WeeklyCredits
	case "deepseek":
		policy.Unit = "CNY"
		if client.Quotas.DeepSeek == nil {
			return deny("DeepSeek allocation is missing")
		}
		policy.ClientLifetime, err = client.Quotas.DeepSeek.Amount()
		if err != nil {
			return deny("invalid DeepSeek amount")
		}
	}
	if policy.Reserve <= 0 {
		return deny("positive reservation is required")
	}
	if s.Remaining != nil && policy.Reserve > *s.Remaining {
		return deny("upstream remaining capacity is below the reservation")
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
		return deny(err.Error())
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
	return a.observeJSON(raw, terminal)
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
	if !u.Exists() {
		u = root.Get("response.usage")
	}
	if !u.Exists() {
		return nil
	}
	a.revision++
	if err := a.journal.Observe(a.snapshot.AttemptID, quotameter.Usage{Model: a.responseModel, Mode: "cumulative", Revision: a.revision, EventID: a.snapshot.AttemptID + ":usage", Raw: json.RawMessage(u.Raw)}, time.Now()); err != nil {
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
	usage := quotameter.Usage{Model: a.responseModel, Speed: "standard", Mode: "cumulative", Complete: terminal, Tools: map[string]int64{}, Raw: json.RawMessage(u.Raw)}
	if a.snapshot.Provider == "codex" {
		tier := root.Get("response.service_tier")
		if !tier.Exists() {
			tier = root.Get("service_tier")
		}
		if tier.Exists() && tier.String() != "default" {
			usage.Speed = "unverified:" + tier.String()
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
