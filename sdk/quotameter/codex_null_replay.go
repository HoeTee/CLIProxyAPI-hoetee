package quotameter

import (
	"bytes"
	"reflect"
	"time"
)

type codexNullReplayState struct {
	unsafe      bool
	dispatched  bool
	sawNull     bool
	needsAppend bool
}

type codexNullReplay map[string]codexNullReplayState

func (r codexNullReplay) normalize(a AttemptSnapshot, previous AttemptSnapshot, exists bool) AttemptSnapshot {
	state := r[a.AttemptID]
	state.needsAppend = false
	defer func() { r[a.AttemptID] = state }()
	if !exists && a.State != "reserved" {
		state.unsafe = true
	}
	if exists && !sameCodexReplayIdentity(previous, a) {
		state.unsafe = true
	}
	if !safeCodexNullLiability(a) {
		state.unsafe = true
	}
	if state.unsafe {
		return a
	}
	switch a.State {
	case "reserved":
		if a.Observation != nil || a.Reason != "" || a.PendingKind != "" || !a.DispatchAt.IsZero() {
			state.unsafe = true
		}
	case "dispatched":
		if a.Observation != nil || a.Reason != "" || a.PendingKind != "" || a.DispatchAt.IsZero() {
			state.unsafe = true
		} else {
			state.dispatched = true
		}
	case "pending":
		if !state.dispatched || a.DispatchAt.IsZero() {
			state.unsafe = true
			return a
		}
		if a.Reason == "invalid usage observation" && (a.PendingKind == "integrity" || a.PendingKind == "") && pureCodexNullObservation(a, true) {
			state.sawNull = true
			state.needsAppend = true
			observation := *a.Observation
			observation.Raw = nil
			a.Observation = &observation
			a.Reason = "upstream attempt ended without complete billable usage"
			a.PendingKind = "usage"
		} else if !state.sawNull || a.Reason != "upstream attempt ended without complete billable usage" || a.PendingKind != "usage" || !pureCodexNullObservation(a, false) {
			state.unsafe = true
		}
	default:
		state.unsafe = true
	}
	return a
}

func safeCodexNullLiability(a AttemptSnapshot) bool {
	return a.ContractVersion == ContractVersion && a.Provider == "codex" && a.Policy.Provider == "codex" && a.Policy.Rates.Provider == "codex" &&
		a.ExecutionID != "" && a.ClientID != "" && a.AccountID != "" && a.AccountID == a.Policy.AccountID && a.PoolID != "" && a.PoolID == a.Policy.PoolID && a.Unit != "" && a.Unit == a.Policy.Unit &&
		a.Reserved > 0 && a.Reserved == a.Policy.Reserve && a.Charged == 0 && a.Usage == nil && len(a.Components) == 0 && len(a.Covered) == 0 && a.CodexCycle == nil
}

func sameCodexReplayIdentity(a, b AttemptSnapshot) bool {
	return a.Provider == b.Provider && a.ExecutionID == b.ExecutionID && a.ClientID == b.ClientID && a.AccountID == b.AccountID && a.PoolID == b.PoolID && a.Unit == b.Unit && a.CycleID == b.CycleID &&
		a.TraceID == b.TraceID && a.AdmittedAt.Equal(b.AdmittedAt) && (a.DispatchAt.IsZero() || a.DispatchAt.Equal(b.DispatchAt)) && (a.DispatchAt.IsZero() || a.BillingAt.Equal(b.BillingAt)) && reflect.DeepEqual(a.Policy, b.Policy)
}

func pureCodexNullObservation(a AttemptSnapshot, rawNull bool) bool {
	u := a.Observation
	if u == nil || u.Input != nil || u.Cached != nil || u.Output != nil || len(u.Tools) != 0 || u.ToolsComplete || u.Complete || len(u.Covers) != 0 || u.Speed != "" ||
		u.Mode != "cumulative" || u.Revision == 0 || u.EventID != a.AttemptID+":usage" || u.Model == "" || len(a.Policy.Rates.Catalog) == 0 {
		return false
	}
	if rawNull {
		if !bytes.Equal(bytes.TrimSpace(u.Raw), []byte("null")) {
			return false
		}
	} else if len(u.Raw) != 0 {
		return false
	}
	zero := int64(0)
	_, err := a.Policy.Rates.Charge(Usage{Model: u.Model, Speed: "standard", Input: &zero, Cached: &zero, Output: &zero, Complete: true, ToolsComplete: true})
	return err == nil
}

func (r codexNullReplay) recover(j *Journal, at time.Time) error {
	for id, state := range r {
		if state.unsafe || !state.needsAppend {
			continue
		}
		a := j.attempts[id]
		a.UpdatedAt = at
		if err := j.append(a); err != nil {
			return err
		}
	}
	return nil
}
