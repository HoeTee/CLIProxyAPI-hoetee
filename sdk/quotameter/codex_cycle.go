package quotameter

import (
	"errors"
	"fmt"
	"time"
)

// Version 3 control records are rejected by older readers instead of silently
// reverting their accounting to the former recurring anchor.
const codexCycleRecordVersion = 3

type CodexCycle struct {
	Scope      string    `json:"scope"`
	ID         string    `json:"id"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	ObservedAt time.Time `json:"observed_at"`
}

func validJournalVersion(a AttemptSnapshot) bool {
	if a.CodexCycle != nil {
		return a.ContractVersion == codexCycleRecordVersion && a.State == "binding" && a.Provider == "codex" &&
			a.CodexCycle.ID != "" && !a.CodexCycle.Start.IsZero() && a.CodexCycle.End.Sub(a.CodexCycle.Start) == 7*24*time.Hour
	}
	return a.ContractVersion == ContractVersion
}

func (j *Journal) codexCycleLocked(account, pool string) (CodexCycle, bool) {
	a, ok := j.attempts["upstream-cycle:codex:"+account+":"+pool]
	if !ok || a.CodexCycle == nil {
		return CodexCycle{}, false
	}
	return *a.CodexCycle, true
}

func (j *Journal) CodexCycle(account, pool string) (CodexCycle, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.codexCycleLocked(account, pool)
}

// ConfirmCodexCycle persists an already validated account window. First
// attachment retains an existing accounting ID so monitoring cannot forgive use.
func (j *Journal) ConfirmCodexCycle(account, pool, scope string, start, end, observed, bootstrap time.Time) (CodexCycle, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if account == "" || pool == "" || scope == "" || start.IsZero() || observed.IsZero() || end.Sub(start) != 7*24*time.Hour ||
		start.After(observed.Add(5*time.Second)) || !end.After(observed) {
		return CodexCycle{}, errors.New("invalid confirmed Codex cycle")
	}
	start, end = start.UTC().Truncate(time.Second), end.UTC().Truncate(time.Second)
	old, exists := j.codexCycleLocked(account, pool)
	if exists {
		if old.Scope != scope {
			return old, errors.New("Codex cycle account scope changed; explicit migration is required")
		}
		if !observed.After(old.ObservedAt) || absDuration(start.Sub(old.Start)) <= 5*time.Second {
			return old, nil
		}
		if start.Before(old.Start) {
			return old, errors.New("Codex cycle cannot move backwards")
		}
	}
	c := CodexCycle{ID: start.Format(time.RFC3339), Scope: scope, Start: start, End: end, ObservedAt: observed.UTC()}
	if !exists {
		latest := j.foldedLatestCodexCycle[account+":"+pool]
		for _, a := range j.attempts {
			if a.Provider != "codex" || a.AccountID != account || a.PoolID != pool || a.State == "binding" {
				continue
			}
			at, err := time.Parse(time.RFC3339, a.CycleID)
			if err != nil {
				return CodexCycle{}, fmt.Errorf("invalid existing accounting cycle: %w", err)
			}
			if at.After(latest) {
				latest = at
			}
		}
		if !latest.IsZero() {
			anchor := latest
			if !bootstrap.IsZero() {
				anchor = bootstrap
			}
			c.ID = CycleStart(anchor, observed).UTC().Format(time.RFC3339)
		}
	}
	a := AttemptSnapshot{AttemptID: "upstream-cycle:codex:" + account + ":" + pool, Provider: "codex", AccountID: account,
		PoolID: pool, State: "binding", CodexCycle: &c, AdmittedAt: observed, UpdatedAt: observed}
	if err := j.append(a); err != nil {
		return CodexCycle{}, err
	}
	return c, nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
