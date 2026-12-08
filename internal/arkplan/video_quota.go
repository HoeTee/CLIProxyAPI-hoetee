package arkplan

import (
	"crypto/rand"
	"net/http"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func (r *Runtime) VideoReservation(s Settings, b quotameter.AttemptSnapshot, rates quotameter.Rates, amount quotameter.Amount) (Reservation, error) {
	if r == nil || r.Ledger == nil || b.ExecutionID == "" || b.ClientID == "" {
		return Reservation{}, unavailable("ark_history_unavailable", "Ark requires an identified client and available SQLite usage history")
	}
	if rates.Version == "" || rates.Source == "" || amount <= 0 {
		return Reservation{}, unavailable("ark_rate_unavailable", "No verified Ark video AFP rate is available for this model and resolution")
	}
	reservation, verified, err := r.visualQuotaReservation(s, b.ClientID, b.DispatchAt)
	if err != nil {
		return Reservation{}, err
	}
	b.ContractVersion, b.Unit, b.AccountID = quotameter.ContractVersion, Unit, s.AccountID
	b.AttemptID = rand.Text()
	b.State, b.Reason, b.Reserved = "pending", "ark_video_unobserved", amount
	if !verified && s.HasManagementCredentials() {
		b.Reason = "ark_plan_unverified"
	}
	rates.DispatchAt = b.DispatchAt
	b.Policy.Rates = rates
	reservation.Billing = b
	return reservation, nil
}

func (r *Runtime) visualQuotaReservation(s Settings, client string, at time.Time) (Reservation, bool, error) {
	allocation, allocated := s.Allocations[client]
	if !allocated {
		return Reservation{}, false, &clienterror.GatewayError{Status: http.StatusForbidden, Code: "ark_allocation_missing", Message: "No monthly AFP allocation is configured for this client"}
	}
	o := r.Observation(s)
	verified := o.identityVerified(at, s.ttl())
	if o.PlanStatus != "" && !verified && at.Before(o.CollectedAt.Add(s.ttl())) {
		return Reservation{}, false, unavailable("ark_plan_inactive", "Ark management did not verify an active personal Agent Plan")
	}
	reservation := Reservation{ObservedAt: o.CollectedAt, MonthlyAllocation: &allocation}
	shanghai := time.FixedZone("Asia/Shanghai", 8*60*60)
	local := at.In(shanghai)
	reservation.MonthStart = time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, shanghai)
	reservation.MonthReset = reservation.MonthStart.AddDate(0, 1, 0)
	for _, item := range []struct {
		name   string
		window *Window
	}{{"daily", o.Daily}, {"monthly", o.Monthly}} {
		w := item.window
		if !verified || !w.valid(at) {
			if s.EffectiveUnknownQuota() != "allow" {
				return Reservation{}, false, unavailable("ark_quota_unknown", "Ark daily or monthly AFP quota is missing or stale")
			}
			continue
		}
		reservation.Limits = append(reservation.Limits, Limit{
			Window: item.name, Since: time.UnixMilli(w.SubscribeTime), Reset: time.UnixMilli(w.ResetTime),
			Remaining: max(0, *w.Quota-*w.Used),
		})
	}
	return reservation, verified, nil
}
