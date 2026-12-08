package arkplan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

const (
	Protocol = "ark-agent-plan"
	Model    = "doubao-seedream-5.0-flash"
	Unit     = "AFP"
)

// Settings binds one Agent Plan connection. Direct IAM credentials are optional and write-only:
// YAML persists them while management JSON never echoes them.
type Settings struct {
	AccountID          string                       `yaml:"account-id" json:"account-id"`
	AccessKey          string                       `yaml:"access-key,omitempty" json:"-"`
	SecretKey          string                       `yaml:"secret-key,omitempty" json:"-"`
	AccessKeyEnv       string                       `yaml:"access-key-env,omitempty" json:"access-key-env,omitempty"`
	SecretKeyEnv       string                       `yaml:"secret-key-env,omitempty" json:"secret-key-env,omitempty"`
	UnknownQuota       string                       `yaml:"unknown-quota,omitempty" json:"unknown-quota,omitempty"`
	SnapshotTTLSeconds int                          `yaml:"snapshot-ttl-seconds,omitempty" json:"snapshot-ttl-seconds,omitempty"`
	Allocations        map[string]quotameter.Amount `yaml:"monthly-allocations,omitempty" json:"monthly-allocations,omitempty"`
}

var bindingName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var envName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func (s Settings) Validate() error {
	if !bindingName.MatchString(s.AccountID) {
		return errors.New("Ark requires a stable account-id")
	}
	if s.AccessKey != "" || s.SecretKey != "" {
		if strings.TrimSpace(s.AccessKey) == "" || strings.TrimSpace(s.SecretKey) == "" {
			return errors.New("Ark direct management credentials require both access-key and secret-key")
		}
	}
	if s.AccessKeyEnv != "" || s.SecretKeyEnv != "" {
		if !envName.MatchString(s.AccessKeyEnv) || !envName.MatchString(s.SecretKeyEnv) || s.AccessKeyEnv == s.SecretKeyEnv {
			return errors.New("Ark management credential references must name two environment variables")
		}
	}
	if s.UnknownQuota != "" && s.UnknownQuota != "deny" && s.UnknownQuota != "allow" {
		return errors.New("Ark unknown-quota must be deny or allow")
	}
	if s.SnapshotTTLSeconds < 0 || s.SnapshotTTLSeconds > 3600 {
		return errors.New("Ark snapshot-ttl-seconds must be between 0 and 3600")
	}
	for id, amount := range s.Allocations {
		if strings.TrimSpace(id) == "" || amount < 0 {
			return errors.New("Ark monthly allocations require a client ID and a non-negative AFP limit")
		}
	}
	return nil
}

// HasManagementCredentials reports whether IAM credentials are configured by value or by environment reference.
func (s Settings) HasManagementCredentials() bool {
	return strings.TrimSpace(s.AccessKey) != "" && strings.TrimSpace(s.SecretKey) != "" ||
		strings.TrimSpace(s.AccessKeyEnv) != "" && strings.TrimSpace(s.SecretKeyEnv) != ""
}

// EffectiveUnknownQuota keeps upstream quota protection opt-in while no management credential can observe it.
func (s Settings) EffectiveUnknownQuota() string {
	if s.UnknownQuota != "" {
		return s.UnknownQuota
	}
	if !s.HasManagementCredentials() {
		return "allow"
	}
	return "deny"
}

func (s Settings) ttl() time.Duration {
	if s.SnapshotTTLSeconds == 0 {
		return 5 * time.Minute
	}
	return time.Duration(s.SnapshotTTLSeconds) * time.Second
}

type Rate struct {
	Version    string            `json:"version"`
	Source     string            `json:"source"`
	PerOutput  quotameter.Amount `json:"afp_per_output"`
	ValidFrom  time.Time         `json:"valid_from"`
	ValidUntil time.Time         `json:"valid_until"`
}

type Window struct {
	Quota         *quotameter.Amount `json:"Quota"`
	Used          *quotameter.Amount `json:"Used"`
	SubscribeTime int64              `json:"SubscribeTime"`
	ResetTime     int64              `json:"ResetTime"`
}

func (w *Window) valid(at time.Time) bool {
	return w != nil && w.Quota != nil && w.Used != nil && *w.Quota >= 0 && *w.Used >= 0 &&
		w.SubscribeTime > 0 && w.SubscribeTime <= at.UnixMilli() && w.ResetTime > at.UnixMilli()
}

type Observation struct {
	Tier        string    `json:"tier,omitempty"`
	PlanStatus  string    `json:"plan_status,omitempty"`
	PlanEndsAt  time.Time `json:"plan_ends_at,omitzero"`
	CollectedAt time.Time `json:"collected_at,omitzero"`
	Daily       *Window   `json:"daily,omitempty"`
	Monthly     *Window   `json:"monthly,omitempty"`
	Weekly      *Window   `json:"weekly,omitempty"`
	FiveHour    *Window   `json:"five_hour,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
}

// IsPersonalPlanTier reports whether a tier belongs to the personal Agent Plan family.
func IsPersonalPlanTier(tier string) bool {
	switch tier {
	case "Small", "Medium", "Large", "Max":
		return true
	}
	return false
}

func (o Observation) identityVerified(at time.Time, ttl time.Duration) bool {
	return IsPersonalPlanTier(o.Tier) && o.PlanStatus == "Running" && at.Before(o.PlanEndsAt) &&
		!o.CollectedAt.IsZero() && at.Before(o.CollectedAt.Add(ttl))
}

type Limit struct {
	Window    string
	Since     time.Time
	Reset     time.Time
	Remaining quotameter.Amount
}

type Reservation struct {
	Billing           quotameter.AttemptSnapshot
	ObservedAt        time.Time
	MonthlyAllocation *quotameter.Amount
	MonthStart        time.Time
	MonthReset        time.Time
	Limits            []Limit
}

type Ledger interface {
	ReserveArk(context.Context, Reservation) error
	FinishArk(context.Context, quotameter.AttemptSnapshot) error
}

type Runtime struct {
	Ledger          Ledger
	RateAt          func(time.Time) (Rate, bool)
	ImageRateAt     func(string, time.Time) (Rate, bool)
	ChatRateAt      func(string, time.Time) (ChatRate, bool)
	EmbeddingRateAt func(time.Time) (EmbeddingRate, bool)
	VideoRateAt     func(time.Time) (VideoRates, bool)
	AudioRateAt     func(string, time.Time) (AudioRate, bool)

	mu           sync.RWMutex
	observations map[[32]byte]*quotaObservation
	refreshWake  chan struct{}
}

// credentials prefers direct IAM keys and falls back to the configured environment references.
func credentials(s Settings) (ak, sk string, key [32]byte) {
	ak, sk = strings.TrimSpace(s.AccessKey), strings.TrimSpace(s.SecretKey)
	if ak == "" || sk == "" {
		ak, sk = strings.TrimSpace(os.Getenv(s.AccessKeyEnv)), strings.TrimSpace(os.Getenv(s.SecretKeyEnv))
	}
	return ak, sk, sha256.Sum256([]byte(s.AccountID + "\x00" + ak + "\x00" + sk))
}

func (r *Runtime) Observation(s Settings) Observation {
	_, _, key := credentials(s)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if state := r.observations[key]; state != nil {
		return state.observation
	}
	return Observation{}
}

func (r *Runtime) Status(s Settings, at time.Time) (Observation, string) {
	o, state, _ := r.QuotaStatus(s, at)
	return o, state
}

func (r *Runtime) QuotaStatus(s Settings, at time.Time) (Observation, string, RefreshResult) {
	_, _, key := credentials(s)
	r.mu.RLock()
	defer r.mu.RUnlock()
	state := r.observations[key]
	if state == nil {
		return Observation{}, "unknown", RefreshResult{State: "unchecked"}
	}
	o := state.observation
	latest := RefreshResult{State: "unchecked", CheckedAt: state.checkedAt, Error: o.LastError}
	if o.LastError != "" {
		latest.State = "failed"
	} else if !state.checkedAt.IsZero() {
		latest.State = "succeeded"
	}
	switch {
	case o.CollectedAt.IsZero():
		return o, "unknown", latest
	case !at.Before(o.CollectedAt.Add(s.ttl())) || !at.Before(o.PlanEndsAt):
		return o, "stale", latest
	case !IsPersonalPlanTier(o.Tier) || o.PlanStatus != "Running":
		return o, "inactive", latest
	case o.Daily.valid(at) && o.Monthly.valid(at):
		return o, "fresh", latest
	case o.Daily.expired(at) || o.Monthly.expired(at):
		return o, "stale", latest
	default:
		return o, "unknown", latest
	}
}

func (w *Window) expired(at time.Time) bool {
	return w != nil && w.ResetTime > 0 && w.ResetTime <= at.UnixMilli()
}

func (r *Runtime) Admit(ctx context.Context, s Settings, b quotameter.AttemptSnapshot) (Reservation, error) {
	return r.AdmitImage(ctx, s, Model, b)
}

// AdmitImage reserves the verified per-image AFP rate of the requested Seedream model.
func (r *Runtime) AdmitImage(ctx context.Context, s Settings, model string, b quotameter.AttemptSnapshot) (Reservation, error) {
	return r.AdmitQuoted(ctx, s, b, func() (quotameter.Amount, quotameter.Rates, error) {
		var rate Rate
		var ok bool
		switch {
		case r.ImageRateAt != nil:
			rate, ok = r.ImageRateAt(model, b.DispatchAt)
		case model == Model && r.RateAt != nil:
			rate, ok = r.RateAt(b.DispatchAt)
		}
		if ok {
			return rate.PerOutput, quotameter.Rates{Provider: Protocol, Version: rate.Version, Source: rate.Source, DispatchAt: b.DispatchAt,
				ToolRates: map[string]string{"output_image": rate.PerOutput.String()}}, nil
		}
		return 0, quotameter.Rates{}, unavailable("ark_rate_unavailable", "No verified Seedream AFP rate is available")
	})
}

// AdmitQuoted applies daily and monthly account protections to a verified media quote.
func (r *Runtime) AdmitQuoted(ctx context.Context, s Settings, b quotameter.AttemptSnapshot,
	quote func() (quotameter.Amount, quotameter.Rates, error)) (Reservation, error) {
	if r == nil || r.Ledger == nil || b.ExecutionID == "" || b.ClientID == "" {
		return Reservation{}, unavailable("ark_history_unavailable", "Ark requires an identified client and available SQLite usage history")
	}
	_, allocated := s.Allocations[b.ClientID]
	if !allocated {
		return Reservation{}, &clienterror.GatewayError{Status: http.StatusForbidden, Code: "ark_allocation_missing", Message: "No monthly AFP allocation is configured for this client"}
	}
	at := b.DispatchAt
	amount, rates, err := quote()
	if err != nil {
		return Reservation{}, err
	}
	reservation, verified, err := r.visualQuotaReservation(s, b.ClientID, at)
	if err != nil {
		return Reservation{}, err
	}
	b.ContractVersion, b.Unit, b.AccountID = quotameter.ContractVersion, Unit, s.AccountID
	b.AttemptID = rand.Text()
	b.State, b.Reason, b.Reserved = "pending", "ark_output_unobserved", amount
	if !verified && s.HasManagementCredentials() {
		b.Reason = "ark_plan_unverified"
	}
	b.Policy.Rates = rates
	reservation.Billing = b
	return reservation, r.Ledger.ReserveArk(ctx, reservation)
}

func unavailable(code, message string) error {
	return &clienterror.GatewayError{Status: http.StatusServiceUnavailable, Code: code, Message: message}
}
