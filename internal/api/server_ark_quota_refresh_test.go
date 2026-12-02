package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type exhaustedArkAllocation struct{}

func (exhaustedArkAllocation) ReserveArk(context.Context, arkplan.Reservation) error {
	return &clienterror.GatewayError{Status: http.StatusTooManyRequests, Code: "ark_allocation_exhausted"}
}

func (exhaustedArkAllocation) FinishArk(context.Context, quotameter.AttemptSnapshot) error {
	return nil
}

type arkQuotaTransport struct {
	requests []string
	fail     bool
	waitPlan <-chan struct{}
}

func (f *arkQuotaTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	action := req.URL.Query().Get("Action")
	f.requests = append(f.requests, action)
	if req.Method != http.MethodPost || req.URL.Host != "ark.cn-beijing.volcengineapi.com" ||
		!strings.HasPrefix(req.Header.Get("Authorization"), "HMAC-SHA256 Credential=fixture-ak/") ||
		req.Header.Get("X-Content-Sha256") == "" {
		return nil, errors.New("unsigned or misrouted Ark management request")
	}
	status := http.StatusOK
	var body string
	now := time.Now().UTC()
	switch action {
	case "GetPersonalPlan":
		if f.waitPlan != nil {
			select {
			case <-f.waitPlan:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		if f.fail {
			status = http.StatusServiceUnavailable
		}
		body = fmt.Sprintf(`{"Result":{"PlanType":"Large","Status":"Running","EndTime":%q}}`, now.Add(time.Hour).Format(time.RFC3339))
	case "GetAFPUsage":
		window := fmt.Sprintf(`{"Quota":"10000","Used":"0","SubscribeTime":%d,"ResetTime":%d}`,
			now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli())
		body = fmt.Sprintf(`{"Result":{"PlanType":"Large","AFPDaily":%s,"AFPMonthly":%s}}`, window, window)
	default:
		return nil, fmt.Errorf("unexpected Ark management action %s", action)
	}
	return &http.Response{Request: req, StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func arkQuotaSchedulerFixture(t *testing.T, ttl int) (*Server, *config.Config, *arkQuotaTransport, context.Context) {
	t.Helper()
	t.Setenv("ARK_REFRESH_FIXTURE_AK", "fixture-ak")
	t.Setenv("ARK_REFRESH_FIXTURE_SK", "fixture-sk")
	cfg := &config.Config{OpenAICompatibility: []config.OpenAICompatibility{{
		Name: "ark-refresh",
		ArkPlan: &arkplan.Settings{
			AccountID: "fixture-large", AccessKeyEnv: "ARK_REFRESH_FIXTURE_AK", SecretKeyEnv: "ARK_REFRESH_FIXTURE_SK",
			SnapshotTTLSeconds: ttl, Allocations: map[string]quotameter.Amount{"designer": 0},
		},
	}}}
	s := &Server{arkRuntime: &arkplan.Runtime{
		Ledger: exhaustedArkAllocation{},
		RateAt: func(time.Time) (arkplan.Rate, bool) {
			return arkplan.Rate{Version: "fixture-rate", PerOutput: quotameter.Amount(60 * quotameter.Scale)}, true
		},
	}}
	transport := &arkQuotaTransport{}
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", transport)
	return s, cfg, transport, ctx
}

func arkQuotaAdmissionCode(t *testing.T, runtime *arkplan.Runtime, settings arkplan.Settings) string {
	t.Helper()
	_, err := runtime.Admit(context.Background(), settings, quotameter.AttemptSnapshot{ExecutionID: "fixture", ClientID: "designer", DispatchAt: time.Now()})
	var gateway *clienterror.GatewayError
	if !errors.As(err, &gateway) {
		t.Fatalf("expected admission error, got %v", err)
	}
	return gateway.Code
}

func TestArkQuotaRenewalCrossesOriginalExpiry(t *testing.T) {
	for _, tc := range []struct {
		ttl     int
		expires time.Duration
	}{{0, 300 * time.Second}, {4, 4 * time.Second}, {1, time.Second}} {
		t.Run(fmt.Sprint(tc.ttl), func(t *testing.T) {
			s, cfg, transport, parent := arkQuotaSchedulerFixture(t, tc.ttl)
			settings := *cfg.OpenAICompatibility[0].ArkPlan
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(parent)
				defer cancel()
				go s.refreshArkPlan(ctx, func() *config.Config { return cfg })
				synctest.Wait()
				initial, state := s.arkRuntime.Status(settings, time.Now())
				if state != "fresh" || arkQuotaAdmissionCode(t, s.arkRuntime, settings) != "ark_allocation_exhausted" {
					t.Fatalf("initial signed observation state = %q", state)
				}
				// The clock inside the synctest bubble advances without a wall-clock sleep.
				time.Sleep(tc.expires - time.Millisecond)
				synctest.Wait()
				if before, _ := s.arkRuntime.Status(settings, time.Now()); !before.CollectedAt.After(initial.CollectedAt) {
					t.Fatalf("no signed renewal scheduled before original TTL %s", tc.expires)
				}
				time.Sleep(2 * time.Millisecond)
				synctest.Wait()
				after, state := s.arkRuntime.Status(settings, time.Now())
				if got := arkQuotaAdmissionCode(t, s.arkRuntime, settings); got != "ark_allocation_exhausted" {
					t.Fatalf("admission at original TTL %s returned %s (state %s)", tc.expires, got, state)
				}
				if state != "fresh" || !after.CollectedAt.After(initial.CollectedAt) || len(transport.requests) != 4 {
					t.Fatalf("expected exactly one renewal across %s, got %s at %v and requests %v", tc.expires, state, after.CollectedAt, transport.requests)
				}
				t.Logf("TTL %s renewed after %s. Admission at the original expiry is allocation-exhausted and management reads are %v.",
					tc.expires, after.CollectedAt.Sub(initial.CollectedAt), transport.requests)
			})
		})
	}
}

func TestArkQuotaRenewalFailurePreservesExpiryAndBacksOff(t *testing.T) {
	s, cfg, transport, parent := arkQuotaSchedulerFixture(t, 4)
	settings := *cfg.OpenAICompatibility[0].ArkPlan
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		go s.refreshArkPlan(ctx, func() *config.Config { return cfg })
		synctest.Wait()
		initial := s.arkRuntime.Observation(settings)
		transport.fail = true

		time.Sleep(3 * time.Second)
		synctest.Wait()
		o, state := s.arkRuntime.Status(settings, time.Now())
		if len(transport.requests) != 3 || state != "fresh" || !o.CollectedAt.Equal(initial.CollectedAt) || o.LastError == "" {
			t.Fatalf("failed renewal changed a valid snapshot or failed to report its error: %+v, %s, %v", o, state, transport.requests)
		}
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, settings); got != "ark_allocation_exhausted" {
			t.Fatalf("admission before expiry returned %s", got)
		}

		time.Sleep(time.Second)
		synctest.Wait()
		_, state, latest := s.arkRuntime.QuotaStatus(settings, time.Now())
		if state != "stale" || latest.State != "failed" || !latest.CheckedAt.After(initial.CollectedAt) {
			t.Fatalf("expired snapshot or separate refresh result lost: %s, %+v", state, latest)
		}
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, settings); got != "ark_quota_unknown" {
			t.Fatalf("expired observation admitted under deny policy: %s", got)
		}
		allow := settings
		allow.UnknownQuota = "allow"
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, allow); got != "ark_allocation_exhausted" {
			t.Fatalf("allow policy skipped the local allocation gate: %s", got)
		}

		transport.fail = false
		for range 10 {
			s.arkRuntime.NotifyRefreshScheduler()
			synctest.Wait()
		}
		time.Sleep(58 * time.Second)
		synctest.Wait()
		if len(transport.requests) != 3 {
			t.Fatalf("refresh retried during failure backoff: %v", transport.requests)
		}

		time.Sleep(time.Second)
		synctest.Wait()
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, settings); got != "ark_allocation_exhausted" || len(transport.requests) != 5 {
			t.Fatalf("scheduled retry did not restore admission: %s, %v", got, transport.requests)
		}
		t.Log("Failed renewal preserved the original cutoff. Admission failed closed after expiry and recovered with one retry.")
	})
}

func TestArkQuotaRenewalCoalescesManualAndRechecksConfig(t *testing.T) {
	s, cfg, transport, parent := arkQuotaSchedulerFixture(t, 0)
	t.Setenv("ARK_REFRESH_FIXTURE_ROTATED_SK", "fixture-rotated-sk")
	settings := *cfg.OpenAICompatibility[0].ArkPlan
	var current atomic.Pointer[config.Config]
	current.Store(cfg)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		unblock := make(chan struct{})
		transport.waitPlan = unblock
		go s.refreshArkPlan(ctx, current.Load)
		synctest.Wait()
		manual := make(chan error, 1)
		go func() { manual <- s.arkRuntime.Refresh(ctx, settings, &http.Client{Transport: transport}) }()
		for range 3 {
			s.arkRuntime.NotifyRefreshScheduler()
			synctest.Wait()
		}
		if len(transport.requests) != 1 {
			t.Fatalf("concurrent automatic and manual reads were duplicated: %v", transport.requests)
		}
		close(unblock)
		if err := <-manual; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		time.Sleep(2 * time.Second)
		shorter := cfg.CloneForRuntime()
		shorter.OpenAICompatibility[0].ArkPlan.SnapshotTTLSeconds = 1
		newSettings := *shorter.OpenAICompatibility[0].ArkPlan
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, newSettings); got != "ark_quota_unknown" {
			t.Fatalf("shorter configured TTL did not take effect before the refresh: %s", got)
		}
		current.Store(shorter)
		s.arkRuntime.NotifyRefreshScheduler()
		synctest.Wait()
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, newSettings); got != "ark_allocation_exhausted" || len(transport.requests) != 4 {
			t.Fatalf("TTL change did not reschedule an immediate read: %s, %v", got, transport.requests)
		}

		rotated := shorter.CloneForRuntime()
		rotated.OpenAICompatibility[0].ArkPlan.SecretKeyEnv = "ARK_REFRESH_FIXTURE_ROTATED_SK"
		rotatedSettings := *rotated.OpenAICompatibility[0].ArkPlan
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, rotatedSettings); got != "ark_quota_unknown" {
			t.Fatalf("rotated credentials inherited the old observation: %s", got)
		}
		current.Store(rotated)
		s.arkRuntime.NotifyRefreshScheduler()
		synctest.Wait()
		if got := arkQuotaAdmissionCode(t, s.arkRuntime, rotatedSettings); got != "ark_allocation_exhausted" || len(transport.requests) != 6 {
			t.Fatalf("credential change did not start a new read: %s, %v", got, transport.requests)
		}

		disabled := rotated.CloneForRuntime()
		disabled.OpenAICompatibility[0].Disabled = true
		current.Store(disabled)
		s.arkRuntime.NotifyRefreshScheduler()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if len(transport.requests) != 6 {
			t.Fatalf("disabled Ark account kept refreshing: %v", transport.requests)
		}
	})
}
