package arkplan

import (
	"context"
	"net/http"
	"time"
)

const refreshBackoff = time.Minute

type quotaObservation struct {
	observation Observation
	checkedAt   time.Time
	inFlight    *quotaRefresh
}

type quotaRefresh struct {
	done      chan struct{}
	checkedAt time.Time
	err       error
}

type RefreshResult struct {
	State     string    `json:"state"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
	Error     string    `json:"error,omitempty"`
}

func (r *Runtime) RefreshResult(ctx context.Context, s Settings, client *http.Client) RefreshResult {
	checkedAt, err := r.refresh(ctx, s, client)
	if err != nil {
		return RefreshResult{State: "failed", CheckedAt: checkedAt, Error: err.Error()}
	}
	return RefreshResult{State: "succeeded", CheckedAt: checkedAt}
}

func (state *quotaObservation) nextRefresh(ttl time.Duration) time.Time {
	o := state.observation
	if state.checkedAt.IsZero() {
		return time.Time{}
	}
	if o.LastError != "" || !IsPersonalPlanTier(o.Tier) || o.PlanStatus != "Running" || !state.checkedAt.Before(o.PlanEndsAt) ||
		!o.Daily.valid(state.checkedAt) || !o.Monthly.valid(state.checkedAt) {
		return state.checkedAt.Add(refreshBackoff)
	}
	// Leave time for both management reads before the observed snapshot expires.
	renew := o.CollectedAt.Add(ttl - min(ttl/3, 30*time.Second))
	for _, cutoff := range []time.Time{o.PlanEndsAt, time.UnixMilli(o.Daily.ResetTime), time.UnixMilli(o.Monthly.ResetTime)} {
		if cutoff.Before(renew) {
			renew = cutoff
		}
	}
	// A slow successful read can take up the renewal margin. Avoid an immediate repeat.
	earliest := state.checkedAt.Add(min(ttl/8, time.Second))
	if earliest.After(renew) {
		return earliest
	}
	return renew
}

// RefreshWake reports completed reads and config changes that can move the next deadline.
func (r *Runtime) RefreshWake() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refreshWake == nil {
		r.refreshWake = make(chan struct{}, 1)
	}
	return r.refreshWake
}

func (r *Runtime) NotifyRefreshScheduler() {
	r.mu.RLock()
	defer r.mu.RUnlock()
	select {
	case r.refreshWake <- struct{}{}:
	default:
	}
}

// RefreshIfDue starts one account read in the background, or returns its next deadline.
// A zero deadline means the caller should wait for the completion notification.
func (r *Runtime) RefreshIfDue(ctx context.Context, s Settings, client *http.Client) time.Time {
	_, next := r.startRefresh(ctx, s, client, false)
	return next
}

func (r *Runtime) Refresh(ctx context.Context, s Settings, client *http.Client) error {
	_, err := r.refresh(ctx, s, client)
	return err
}

func (r *Runtime) refresh(ctx context.Context, s Settings, client *http.Client) (time.Time, error) {
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	flight, _ := r.startRefresh(ctx, s, client, true)
	select {
	case <-ctx.Done():
		return time.Time{}, ctx.Err()
	case <-flight.done:
		return flight.checkedAt, flight.err
	}
}

func (r *Runtime) startRefresh(ctx context.Context, s Settings, client *http.Client, manual bool) (*quotaRefresh, time.Time) {
	ak, sk, key := credentials(s)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.observations == nil {
		r.observations = make(map[[32]byte]*quotaObservation)
	}
	state := r.observations[key]
	if state == nil {
		state = &quotaObservation{}
		r.observations[key] = state
	}
	if state.inFlight != nil {
		return state.inFlight, time.Time{}
	}
	if !manual {
		if next := state.nextRefresh(s.ttl()); time.Now().Before(next) {
			return nil, next
		}
	}

	flight := &quotaRefresh{done: make(chan struct{})}
	state.inFlight = flight
	go func() {
		o, err := readObservation(ctx, client, ak, sk)
		r.mu.Lock()
		if err != nil {
			o = state.observation
			o.LastError = err.Error()
		}
		state.observation, state.checkedAt, state.inFlight = o, time.Now(), nil
		flight.checkedAt, flight.err = state.checkedAt, err
		close(flight.done)
		r.mu.Unlock()
		r.NotifyRefreshScheduler()
	}()
	return flight, time.Time{}
}
