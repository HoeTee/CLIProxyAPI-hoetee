package quotameter

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

// BindLedger persists one enforcing journal identity per managed provider. A
// configuration edit or restart cannot silently select an empty replacement.
func (j *Journal) BindLedger(provider, account, pool, path string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	canonical, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	key := "binding:" + provider
	old, exists := j.attempts[key]
	if exists && old.AccountID == account && old.PoolID == pool && old.Reason == canonical {
		if old.LedgerSequence > 0 {
			info, errStat := os.Stat(canonical)
			if errStat != nil || info.Size() == 0 {
				return errors.New("an enforcing quota journal is missing or empty; liability reconciliation is required")
			}
		}
		return nil
	}
	if exists {
		info, errStat := os.Stat(old.Reason)
		if errStat != nil || info.Size() > 0 {
			return errors.New("quota ledger binding cannot change while previous responsibility exists; an explicit migration is required")
		}
	}
	now := time.Now().UTC()
	return j.append(AttemptSnapshot{AttemptID: key, Provider: provider, AccountID: account, PoolID: pool, Reason: canonical, State: "binding", AdmittedAt: now, UpdatedAt: now})
}

// ResolveCycleAnchor keeps one verified phase across restarts and rounded
// relative reset headers. A changed phase needs both an explicit configuration
// change and independent upstream corroboration; it never follows display jitter.
func (j *Journal) ResolveCycleAnchor(provider, account, pool string, configured, reported time.Time) (time.Time, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	key := "cycle:" + provider + ":" + account + ":" + pool
	old, exists := j.attempts[key]
	var previous time.Time
	var err error
	if exists {
		previous, err = time.Parse(time.RFC3339Nano, old.Reason)
		if err != nil {
			return time.Time{}, errors.New("invalid persisted quota cycle")
		}
		if reported.IsZero() {
			return previous, nil
		}
	}
	if reported.IsZero() {
		return time.Time{}, errors.New("upstream weekly boundary is unverified")
	}
	congruent := func(anchor, at time.Time) bool {
		start := cycleStart(anchor, at)
		delta := at.Sub(start)
		other := start.Add(7 * 24 * time.Hour).Sub(at)
		if other < delta {
			delta = other
		}
		return delta <= 5*time.Second
	}
	if !configured.IsZero() && !congruent(configured, reported) {
		return time.Time{}, errors.New("configured weekly boundary conflicts with the verified upstream cycle")
	}
	if exists && congruent(previous, reported) {
		return previous, nil
	}
	candidate := reported.Add(-7 * 24 * time.Hour)
	if !configured.IsZero() {
		candidate = configured
	}
	if exists && (configured.IsZero() || congruent(previous, configured)) {
		return time.Time{}, errors.New("upstream cycle phase changed and requires explicit verified configuration")
	}
	now := time.Now().UTC()
	err = j.append(AttemptSnapshot{AttemptID: key, Provider: provider, AccountID: account, PoolID: pool, State: "binding", Reason: candidate.UTC().Format(time.RFC3339Nano), AdmittedAt: now, UpdatedAt: now})
	return candidate, err
}

// upstreamCycleJitterTolerance absorbs minor server rounding, NTP drift, and
// small clock-skew clamping without splitting an active weekly cycle, while
// requiring a genuine manual upstream reset to advance strictly past it.
const upstreamCycleJitterTolerance = time.Minute

// ResolveUpstreamCycleAnchor keeps one verified weekly phase across restarts
// and minor jitter while automatically advancing when an authoritative upstream
// reset moves strictly forward (for example, after a manual GLM Coding Plan reset).
func (j *Journal) ResolveUpstreamCycleAnchor(provider, account, pool string, bootstrap, reported, observed time.Time) (time.Time, error) {
	return j.resolveUpstreamCycleAnchor(provider, account, pool, bootstrap, reported, observed, true)
}

// ValidateUpstreamCycleAnchor validates an authoritative upstream weekly reset
// against any persisted cycle without mutating the binding journal.
func (j *Journal) ValidateUpstreamCycleAnchor(provider, account, pool string, bootstrap, reported, observed time.Time) (time.Time, error) {
	return j.resolveUpstreamCycleAnchor(provider, account, pool, bootstrap, reported, observed, false)
}

func (j *Journal) resolveUpstreamCycleAnchor(provider, account, pool string, bootstrap, reported, observed time.Time, persist bool) (time.Time, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if provider == "" || account == "" || pool == "" {
		return time.Time{}, errors.New("incomplete quota cycle binding identity")
	}
	key := "cycle:" + provider + ":" + account + ":" + pool
	old, exists := j.attempts[key]
	var previous time.Time
	var err error
	if exists {
		previous, err = time.Parse(time.RFC3339Nano, old.Reason)
		if err != nil {
			return time.Time{}, errors.New("invalid persisted quota cycle")
		}
		if reported.IsZero() {
			return previous, nil
		}
	}
	if reported.IsZero() {
		return time.Time{}, errors.New("upstream weekly boundary is unverified")
	}
	if observed.IsZero() {
		observed = time.Now().UTC()
	}
	rawObserved, rawReported := observed.UTC(), reported.UTC()
	if !rawReported.After(rawObserved) {
		return time.Time{}, errors.New("upstream weekly reset is expired or invalid")
	}
	if rawReported.Add(-7 * 24 * time.Hour).After(rawObserved.Add(5 * time.Second)) {
		return time.Time{}, errors.New("upstream weekly reset is outside a valid seven-day window")
	}
	observed = rawObserved.Truncate(time.Second)
	reported = rawReported.Truncate(time.Second)
	candidate := reported.Add(-7 * 24 * time.Hour)
	if candidate.After(observed) {
		// Clamp small positive clock skew (<= 5s) so cycleStart(candidate, now) does not step back 7 days.
		candidate = observed
	}
	congruent := func(anchor, at time.Time) bool {
		start := cycleStart(anchor, at)
		delta := at.Sub(start)
		other := start.Add(7 * 24 * time.Hour).Sub(at)
		if other < delta {
			delta = other
		}
		return delta <= upstreamCycleJitterTolerance
	}
	if exists {
		if congruent(previous, reported) {
			// Advance the persisted active boundary once a natural 7-day rollover is actually observed,
			// so un-observed rollovers do not block an earlier manual reset while observed cycles cannot move backwards.
			activeStart := cycleStart(previous, observed)
			if activeStart.After(previous) {
				if !persist {
					return activeStart, nil
				}
				now := time.Now().UTC()
				if err := j.append(AttemptSnapshot{AttemptID: key, Provider: provider, AccountID: account, PoolID: pool, State: "binding", Reason: activeStart.UTC().Format(time.RFC3339Nano), AdmittedAt: now, UpdatedAt: now}); err != nil {
					return time.Time{}, err
				}
				return activeStart, nil
			}
			return previous, nil
		}
		if !candidate.After(previous.Add(upstreamCycleJitterTolerance)) {
			return time.Time{}, errors.New("upstream weekly cycle cannot move backwards")
		}
	} else if !bootstrap.IsZero() {
		boot := bootstrap.UTC().Truncate(time.Second)
		if !boot.After(observed) && congruent(boot, reported) {
			candidate = cycleStart(boot, observed)
		}
	}
	if !persist {
		return candidate, nil
	}
	now := time.Now().UTC()
	err = j.append(AttemptSnapshot{AttemptID: key, Provider: provider, AccountID: account, PoolID: pool, State: "binding", Reason: candidate.UTC().Format(time.RFC3339Nano), AdmittedAt: now, UpdatedAt: now})
	return candidate, err
}

// BindLocalCycleAnchor chooses a local accounting phase once, preserving any
// prior phase for the same account and pool.
func (j *Journal) BindLocalCycleAnchor(provider, account, pool string, anchor time.Time) (time.Time, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	key := "cycle:" + provider + ":" + account + ":" + pool
	if old, ok := j.attempts[key]; ok {
		return time.Parse(time.RFC3339Nano, old.Reason)
	}
	if anchor.IsZero() || provider != "codex" || account == "" || pool == "" {
		return time.Time{}, errors.New("invalid local Codex accounting phase")
	}
	now := time.Now().UTC()
	if err := j.append(AttemptSnapshot{AttemptID: key, Provider: provider, AccountID: account, PoolID: pool, Reason: anchor.UTC().Format(time.RFC3339Nano), State: "binding", AdmittedAt: now, UpdatedAt: now}); err != nil {
		return time.Time{}, err
	}
	return anchor, nil
}

func (j *Journal) RequiredLedgerSequence(provider string) uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.attempts["binding:"+provider].LedgerSequence
}

// RecordLedgerSequence commits before the financial journal. If a crash occurs
// between the two files, admission pauses for review instead of forgetting debt.
func (j *Journal) RecordLedgerSequence(provider string, sequence uint64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts["binding:"+provider]
	if !ok {
		return errors.New("quota ledger binding is missing")
	}
	if sequence <= a.LedgerSequence {
		return nil
	}
	a.LedgerSequence = sequence
	a.UpdatedAt = time.Now().UTC()
	return j.append(a)
}
