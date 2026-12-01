package helps

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	log "github.com/sirupsen/logrus"
)

const CodexQuotaPollInterval = 10 * time.Second

// MonitoredCodexOAuth checks whether a bound credential can enter managed
// admission. Free accounts can verify usage on demand before reserving Credits.
func MonitoredCodexOAuth(cfg *config.Config, auth *coreauth.Auth) bool {
	ready, reason := ManagedCodexOAuthReadiness(cfg, auth)
	if !ready {
		log.WithField("reason", reason).Debug("managed Codex OAuth eligibility rejected")
	}
	return ready
}

func ManagedCodexOAuthReadiness(cfg *config.Config, auth *coreauth.Auth) (bool, string) {
	if cfg == nil {
		return false, "config_missing"
	}
	if !cfg.Plugins.Enabled {
		return false, "plugins_disabled"
	}
	if auth == nil {
		return false, "credential_missing"
	}
	if auth.Disabled || auth.Status == coreauth.StatusDisabled {
		return false, "credential_disabled"
	}
	if auth.Provider != "codex" {
		return false, "provider_mismatch"
	}
	p, err := managedBoundPolicy(cfg, "codex", auth)
	if err != nil {
		return false, "policy_binding_unavailable"
	}
	if !p.Enabled {
		return false, "policy_disabled"
	}
	if auth.AuthKind() != coreauth.AuthKindOAuth {
		return false, "credential_kind"
	}
	base := strings.TrimRight(strings.TrimSpace(auth.Attributes["base_url"]), "/")
	if base != "" && base != "https://chatgpt.com/backend-api/codex" {
		return false, "untrusted_origin"
	}
	token, _ := auth.Metadata["access_token"].(string)
	scope, _ := auth.Metadata["account_id"].(string)
	if token == "" {
		return false, "access_token_missing"
	}
	if scope == "" {
		return false, "account_scope_missing"
	}
	journal, err := managedJournal(p.LedgerPath)
	if err != nil {
		return false, "cycle_missing"
	}
	cycle, exists := journal.CodexCycle(p.AccountID, p.PoolID)
	if !exists {
		if freeCodexOAuth(auth) {
			return true, "" // Admission still requires a fresh, workspace-bound usage response.
		}
		return false, "cycle_missing"
	}
	if cycle.Scope != strings.TrimSpace(scope) {
		return false, "cycle_scope_mismatch"
	}
	return true, ""
}

func CodexOAuthReadinessError(reason string) error {
	response := &clienterror.GatewayError{Status: http.StatusServiceUnavailable}
	switch reason {
	case "cycle_missing":
		response.Code, response.Retryable = "upstream_quota_verification_pending", true
		response.Message = "managed Codex OAuth quota cycle is not ready. Retry after upstream quota verification."
	case "cycle_scope_mismatch":
		response.Code, response.Status = "upstream_account_restricted", http.StatusForbidden
		response.Message = "The Codex credential workspace does not match the verified quota cycle"
	case "access_token_missing", "account_scope_missing":
		response.Code = "upstream_authentication_required"
		response.Message = "The Codex OAuth credential is missing its access token or workspace binding. Reauthorize it in Authentication Files."
	case "config_missing", "plugins_disabled", "policy_binding_unavailable", "policy_disabled":
		response.Code, response.Status = "quota_policy_unavailable", http.StatusForbidden
		response.Message = "This Codex OAuth credential requires an enabled quota plugin and a quota policy bound to the connection"
	default:
		response.Code, response.Status = "upstream_oauth_setup_required", http.StatusForbidden
		response.Message = "managed Codex Plan requires the separately verified official Plan connection; legacy CLI token imports do not grant Plan authorization"
	}
	return coreauth.WithCause(coreauth.NewRequestScopedError(response.Message, response.Status), response)
}

type codexMonitorSnapshot struct {
	Scope          string                `json:"scope"`
	AccountID      string                `json:"account_id"`
	PoolID         string                `json:"pool_id"`
	Last           *ManagedUpstreamState `json:"last,omitempty"`
	Candidate      *ManagedUpstreamState `json:"candidate,omitempty"`
	CandidateSince time.Time             `json:"candidate_since,omitempty"`
	LastError      string                `json:"last_error,omitempty"`
	Failures       int                   `json:"failures,omitempty"`
	NextPoll       time.Time             `json:"next_poll"`
}

type codexMonitorEntry struct {
	mu    sync.Mutex
	state codexMonitorSnapshot
	path  string
}

var codexMonitors = struct {
	sync.Mutex
	entries map[string]*codexMonitorEntry
}{entries: map[string]*codexMonitorEntry{}}

type codexQuotaReadError struct {
	status  int
	retryAt time.Time
}

func (e *codexQuotaReadError) Error() string {
	return fmt.Sprintf("Codex OAuth usage returned HTTP %d", e.status)
}

func quotaRetryAt(raw string, now time.Time) time.Time {
	if seconds, err := strconv.ParseInt(raw, 10, 32); err == nil && seconds > 0 {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	if at, err := http.ParseTime(raw); err == nil && at.After(now) {
		return at
	}
	return time.Time{}
}

func codexMonitorFor(cfg *config.Config, p config.ProviderQuotaPolicy) (*codexMonitorEntry, error) {
	if cfg == nil || cfg.AuthDir == "" || p.AccountID == "" || p.PoolID == "" {
		return nil, errors.New("Codex monitor account storage is unavailable")
	}
	digest := sha256.Sum256([]byte(p.AccountID + "\x00" + p.PoolID))
	path := filepath.Join(cfg.AuthDir, "managed-quota", "codex-monitor-"+fmt.Sprintf("%x", digest[:12])+".json")
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	codexMonitors.Lock()
	defer codexMonitors.Unlock()
	if entry := codexMonitors.entries[path]; entry != nil {
		return entry, nil
	}
	entry := &codexMonitorEntry{path: path, state: codexMonitorSnapshot{AccountID: p.AccountID, PoolID: p.PoolID}}
	if data, errRead := os.ReadFile(path); errRead == nil {
		if err = json.Unmarshal(data, &entry.state); err != nil {
			return nil, fmt.Errorf("read Codex monitor state: %w", err)
		}
		if entry.state.AccountID != p.AccountID || entry.state.PoolID != p.PoolID {
			return nil, errors.New("Codex monitor account binding mismatch")
		}
	} else if !os.IsNotExist(errRead) {
		return nil, errRead
	}
	codexMonitors.entries[path] = entry
	return entry, nil
}

func (e *codexMonitorEntry) save() error {
	if err := os.MkdirAll(filepath.Dir(e.path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(e.state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(e.path), ".codex-monitor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	errClose := f.Close()
	if err == nil {
		err = errClose
	}
	if err == nil {
		err = os.Rename(name, e.path)
	}
	return err
}

func recordCodexMonitorFailure(cfg *config.Config, p config.ProviderQuotaPolicy, failure error, now time.Time) {
	entry, err := codexMonitorFor(cfg, p)
	if err != nil {
		return
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	entry.state.Failures++
	backoff := CodexQuotaPollInterval * time.Duration(1<<min(entry.state.Failures-1, 5))
	entry.state.NextPoll = now.Add(backoff)
	var upstream *codexQuotaReadError
	if errors.As(failure, &upstream) && upstream.retryAt.After(entry.state.NextPoll) {
		entry.state.NextPoll = upstream.retryAt
	}
	entry.state.LastError = failure.Error()
	_ = entry.save()
}

func sameCodexStart(a, b time.Time) bool {
	d := a.Sub(b)
	return d >= -5*time.Second && d <= 5*time.Second
}

func observeCodexMonitor(cfg *config.Config, p config.ProviderQuotaPolicy, state ManagedUpstreamState) error {
	now := time.Now()
	if state.Provider != "codex" || state.AccountID != p.AccountID || state.PoolID != p.PoolID || state.Source == "" || state.QuotaScope == "" ||
		state.ObservedAt.IsZero() ||
		state.ObservedAt.After(now.Add(time.Minute)) || state.UsedPercent < 0 || state.UsedPercent > 100 {
		return errors.New("invalid Codex monitor observation")
	}
	var verifiedWeekStart time.Time
	if state.Source == codexOAuthUsageURL && !state.CodexNoWeeklyWindow && state.WeeklyWindowSeconds == int64(7*24*time.Hour/time.Second) {
		start := state.WeeklyReset.Add(-7 * 24 * time.Hour)
		if !start.After(state.ObservedAt) && state.WeeklyReset.After(state.ObservedAt) && state.WeeklyReset.After(now) {
			verifiedWeekStart = start.UTC().Truncate(time.Second)
		}
	}
	if err := ensureManagedLedgerBindingWithCutover(cfg, "codex", p, verifiedWeekStart); err != nil {
		return err
	}
	journal, err := managedJournal(p.LedgerPath)
	if err != nil {
		return err
	}
	entry, err := codexMonitorFor(cfg, p)
	if err != nil {
		return err
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.state.Scope != "" && entry.state.Scope != state.QuotaScope {
		return errors.New("Codex monitor account scope changed; explicit migration is required")
	}
	if entry.state.Last != nil && !state.ObservedAt.After(entry.state.Last.ObservedAt) {
		return nil
	}
	current, exists := journal.CodexCycle(p.AccountID, p.PoolID)
	if state.CodexNoWeeklyWindow {
		if exists {
			return errCodexWeeklyWindowMissing
		}
		if _, err = resolveManagedCycle(cfg, "codex", p, state); err != nil {
			return err
		}
	} else if err = observeCodexWeeklyCycle(cfg, p, journal, entry, state, current, exists); err != nil {
		return err
	}
	entry.state.Scope = state.QuotaScope
	entry.state.Last = &state
	entry.state.Failures = 0
	entry.state.LastError = ""
	entry.state.NextPoll = state.ObservedAt.Add(CodexQuotaPollInterval)
	return entry.save()
}

func observeCodexWeeklyCycle(cfg *config.Config, p config.ProviderQuotaPolicy, journal *quotameter.Journal, entry *codexMonitorEntry, state ManagedUpstreamState, current quotameter.CodexCycle, exists bool) error {
	if state.WeeklyWindowSeconds != int64(7*24*time.Hour/time.Second) {
		return errors.New("invalid Codex monitor observation")
	}
	start := state.WeeklyReset.Add(-time.Duration(state.WeeklyWindowSeconds) * time.Second)
	if start.After(state.ObservedAt.Add(5*time.Second)) || !state.WeeklyReset.After(state.ObservedAt) {
		return errors.New("Codex weekly window has not started")
	}
	if !exists {
		anchor := p.WeeklyAnchor
		if entry.state.Last != nil && entry.state.Last.CodexNoWeeklyWindow {
			bindings, err := managedJournal(managedBindingPath(cfg, p))
			if err != nil {
				return err
			}
			anchor, err = bindings.ResolveCycleAnchor("codex", p.AccountID, p.PoolID, time.Time{}, time.Time{})
			if err != nil {
				return err
			}
		}
		if _, err := journal.ConfirmCodexCycle(p.AccountID, p.PoolID, state.QuotaScope, start, state.WeeklyReset, state.ObservedAt, anchor); err != nil {
			return err
		}
		entry.state.Candidate = nil
	} else if sameCodexStart(start, current.Start) {
		entry.state.Candidate = nil
	} else if start.After(current.Start) {
		candidate := entry.state.Candidate
		if candidate != nil && sameCodexStart(start, candidate.WeeklyReset.Add(-7*24*time.Hour)) &&
			state.ObservedAt.Sub(entry.state.CandidateSince) >= CodexQuotaPollInterval {
			accepted := candidate.WeeklyReset.Add(-7 * 24 * time.Hour)
			if _, err := journal.ConfirmCodexCycle(p.AccountID, p.PoolID, state.QuotaScope, accepted, candidate.WeeklyReset, state.ObservedAt, time.Time{}); err != nil {
				return err
			}
			entry.state.Candidate = nil
		} else if candidate == nil || !sameCodexStart(start, candidate.WeeklyReset.Add(-7*24*time.Hour)) {
			copyState := state
			entry.state.Candidate = &copyState
			entry.state.CandidateSince = state.ObservedAt
		}
	} else {
		return errors.New("Codex upstream cycle moved backwards")
	}
	return nil
}

// RunCodexQuotaMonitor polls only the configured pool's bound credential. The
// snapshot callback must return immutable config and credential copies.
func RunCodexQuotaMonitor(ctx context.Context, snapshot func() (*config.Config, []*coreauth.Auth)) {
	runCodexQuotaMonitor(ctx, snapshot, time.Now, func(d time.Duration) <-chan time.Time { return time.After(d) })
}

func runCodexQuotaMonitor(ctx context.Context, snapshot func() (*config.Config, []*coreauth.Auth), now func() time.Time, after func(time.Duration) <-chan time.Time) {
	for {
		if ctx.Err() != nil {
			return
		}
		cfg, auths := snapshot()
		if cfg != nil && !cfg.Home.Enabled && cfg.Plugins.Enabled {
			policies := []config.ProviderQuotaPolicy{}
			if p, err := cfg.QuotaPolicy("codex"); err == nil && p.Enabled && p.AccountID != "" {
				policies = append(policies, p)
			}
			if pools, err := cfg.CodexPools(); err == nil {
				for id, pool := range pools {
					if pool.Enabled && pool.WeeklyCredits > 0 {
						p := pool.ProviderQuotaPolicy
						p.BindingNamespace = id
						policies = append(policies, p)
					}
				}
			}
			for _, p := range policies {
				for _, auth := range auths {
					if auth == nil || auth.Provider != "codex" || auth.Disabled || auth.Status == coreauth.StatusDisabled {
						continue
					}
					if bound, errBound := managedBoundPolicy(cfg, "codex", auth); errBound != nil || bound.AccountID != p.AccountID {
						continue
					}
					entry, errEntry := codexMonitorFor(cfg, p)
					if errEntry != nil {
						break
					}
					entry.mu.Lock()
					due := !now().Before(entry.state.NextPoll)
					entry.mu.Unlock()
					if due {
						_ = RefreshManagedUpstreamState(ctx, cfg, "codex", auth)
					}
					break
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-after(CodexQuotaPollInterval):
		}
	}
}

func currentCodexCycle(p config.ProviderQuotaPolicy) (quotameter.CodexCycle, bool) {
	j, err := managedJournal(p.LedgerPath)
	if err != nil {
		return quotameter.CodexCycle{}, false
	}
	return j.CodexCycle(p.AccountID, p.PoolID)
}
