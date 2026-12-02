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
