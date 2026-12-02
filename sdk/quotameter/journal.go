package quotameter

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Policy is immutable for an admitted attempt. All capacities are in one Unit.
type Policy struct {
	UpstreamRemaining  *Amount   `json:"upstream_remaining,omitempty"`
	UpstreamObservedAt time.Time `json:"upstream_observed_at"`
	Provider           string    `json:"provider"`
	Unit               string    `json:"unit"`
	PoolID             string    `json:"pool_id"`
	AccountID          string    `json:"account_id"`
	Revision           string    `json:"revision"`
	Weekly             Amount    `json:"weekly"`
	FiveHour           Amount    `json:"five_hour"`
	ClientWeekly       Amount    `json:"client_weekly"`
	ClientFiveHour     Amount    `json:"client_five_hour"`
	ClientLifetime     Amount    `json:"client_lifetime"`
	Reserve            Amount    `json:"reserve"`
	CycleStart         time.Time `json:"cycle_start"`
	CycleMode          string    `json:"cycle_mode,omitempty"`
	Rates              Rates     `json:"rates"`
	AllowedModels      []string  `json:"allowed_models"`
}

type AttemptSnapshot struct {
	LedgerSequence  uint64           `json:"ledger_sequence,omitempty"`
	Components      map[string]Usage `json:"components,omitempty"`
	Covered         map[string]bool  `json:"covered,omitempty"`
	Sequence        uint64           `json:"sequence"`
	ContractVersion int              `json:"contract_version"`
	TraceID         string           `json:"trace_id"`
	ExecutionID     string           `json:"execution_id"`
	AttemptID       string           `json:"attempt_id"`
	ClientID        string           `json:"client_id"`
	Provider        string           `json:"provider"`
	AccountID       string           `json:"account_id"`
	PoolID          string           `json:"pool_id"`
	CycleID         string           `json:"cycle_id"`
	Unit            string           `json:"unit"`
	State           string           `json:"state"`
	Reason          string           `json:"reason,omitempty"`
	PendingKind     string           `json:"pending_kind,omitempty"`
	Reserved        Amount           `json:"reserved"`
	Charged         Amount           `json:"charged"`
	AdmittedAt      time.Time        `json:"admitted_at"`
	DispatchAt      time.Time        `json:"dispatch_at"`
	BillingAt       time.Time        `json:"billing_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
	Policy          Policy           `json:"policy"`
	Usage           *Usage           `json:"usage,omitempty"`
	Observation     *Usage           `json:"observation,omitempty"`
	CodexCycle      *CodexCycle      `json:"codex_cycle,omitempty"`
}

type Journal struct {
	mu           sync.Mutex
	file         *os.File
	attempts     map[string]AttemptSnapshot
	sequence     uint64
	broken       error
	observers    []func(AttemptSnapshot)
	beforeCommit func(AttemptSnapshot) error
}

// Open obtains an OS-owned exclusive writer lock. A crash releases the lock.
// Every transition is fsynced before it can affect admission or network dispatch.
func Open(path string) (*Journal, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*Journal, error) { _ = f.Close(); return nil, e }
	if err = lockJournal(f); err != nil {
		return fail(fmt.Errorf("quota journal already has a writer: %w", err))
	}
	j := &Journal{file: f, attempts: map[string]AttemptSnapshot{}}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	nullReplay := codexNullReplay{}
	for scanner.Scan() {
		var a AttemptSnapshot
		if err = json.Unmarshal(scanner.Bytes(), &a); err != nil {
			return fail(fmt.Errorf("invalid quota journal: %w", err))
		}
		if !validJournalVersion(a) || a.Sequence != j.sequence+1 || a.AttemptID == "" {
			return fail(errors.New("quota journal contract or sequence mismatch"))
		}
		previous, exists := j.attempts[a.AttemptID]
		a = nullReplay.normalize(a, previous, exists)
		// Older Finish calls could overwrite an integrity reason with missing usage.
		// Preserve the earlier durable evidence when replaying that history.
		if exists && previous.State == "pending" && !ordinaryPending(previous) && a.State == "pending" && usagePendingReason(a.Reason) {
			a.PendingKind, a.Reason = "integrity", previous.Reason
		}
		j.sequence = a.Sequence
		j.attempts[a.AttemptID] = a
	}
	if err = scanner.Err(); err != nil {
		return fail(err)
	}
	if errRecovery := nullReplay.recover(j, time.Now().UTC()); errRecovery != nil {
		return fail(errRecovery)
	}
	// Unknown dispatch completion remains a liability after restart.
	for id, a := range j.attempts {
		if a.State == "dispatched" || a.State == "reserved" {
			a.State = "pending"
			a.Reason = "process restarted with unresolved attempt"
			a.PendingKind = "usage"
			_ = id
			if errCommit := j.append(a); errCommit != nil {
				return fail(errCommit)
			}
		}
	}
	return j, nil
}

func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file == nil {
		return nil
	}
	err := j.file.Close()
	j.file = nil
	return err
}
func (j *Journal) Subscribe(f func(AttemptSnapshot)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if f != nil {
		j.observers = append(j.observers, f)
	}
}

func (j *Journal) SetBeforeCommit(f func(AttemptSnapshot) error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.beforeCommit = f
}
func (j *Journal) Sequence() uint64 { j.mu.Lock(); defer j.mu.Unlock(); return j.sequence }
func (j *Journal) Snapshots() []AttemptSnapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]AttemptSnapshot, 0, len(j.attempts))
	for _, a := range j.attempts {
		out = append(out, cloneAttempt(a))
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Sequence < out[k].Sequence })
	return out
}
func cloneAttempt(a AttemptSnapshot) AttemptSnapshot {
	b, _ := json.Marshal(a)
	var v AttemptSnapshot
	_ = json.Unmarshal(b, &v)
	return v
}
func (j *Journal) append(a AttemptSnapshot) error {
	if j.broken != nil {
		return j.broken
	}
	if j.file == nil {
		return errors.New("quota journal closed")
	}
	a.Sequence = j.sequence + 1
	a.ContractVersion = ContractVersion
	if a.CodexCycle != nil {
		a.ContractVersion = codexCycleRecordVersion
	}
	if j.beforeCommit != nil {
		if err := j.beforeCommit(a); err != nil {
			j.broken = fmt.Errorf("quota binding commit failed: %w", err)
			return j.broken
		}
	}
	b, err := json.Marshal(a)
	if err == nil {
		_, err = j.file.Write(append(b, '\n'))
	}
	if err == nil {
		err = j.file.Sync()
	}
	if err != nil {
		j.broken = fmt.Errorf("quota journal commit failed: %w", err)
		return j.broken
	}
	j.sequence = a.Sequence
	j.attempts[a.AttemptID] = cloneAttempt(a)
	for _, f := range j.observers {
		f(cloneAttempt(a))
	}
	return nil
}

func cycleStart(anchor, at time.Time) time.Time {
	const week = time.Hour * 24 * 7
	if at.Before(anchor) {
		d := anchor.Sub(at)
		n := d / week
		if d%week != 0 {
			n++
		}
		return anchor.Add(-n * week)
	}
	return anchor.Add((at.Sub(anchor) / week) * week)
}

func CycleStart(anchor, at time.Time) time.Time { return cycleStart(anchor, at) }

// Only known missing-usage reasons from older journals can use a reservation
// without freezing the client. Unknown reasons remain reconciliation blockers.
func usagePendingReason(reason string) bool {
	switch reason {
	case "process restarted with unresolved attempt", "upstream attempt ended without complete billable usage", "usage is incomplete", "invalid or partial usage response":
		return true
	default:
		return false
	}
}

func ordinaryPending(a AttemptSnapshot) bool {
	if (a.PendingKind != "" && a.PendingKind != "usage") || !usagePendingReason(a.Reason) || a.Reserved <= 0 || a.Reserved != a.Policy.Reserve || a.Charged != 0 {
		return false
	}
	if a.Observation != nil && invalidUsageEvidence(a.Policy.Rates, *a.Observation) {
		return false
	}
	for id, u := range a.Components {
		if id != u.EventID || u.EventID == "" || u.Revision == 0 || (u.Mode != "cumulative" && u.Mode != "incremental") || invalidUsageEvidence(a.Policy.Rates, u) {
			return false
		}
		if _, err := a.Policy.Rates.chargeExact(u); err != nil && err.Error() != "usage is incomplete" {
			return false
		}
	}
	return true
}

func invalidUsageBuckets(u Usage) bool {
	for _, n := range []*int64{u.Input, u.Cached, u.Output} {
		if n != nil && *n < 0 {
			return true
		}
	}
	if u.Input != nil && u.Cached != nil && *u.Cached > *u.Input {
		return true
	}
	for _, n := range u.Tools {
		if n < 0 {
			return true
		}
	}
	return false
}

// Missing fields remain unknown. Present malformed billing fields are integrity
// failures, including provisional evidence left by older journal writers.
func invalidUsageEvidence(r Rates, u Usage) bool {
	if invalidUsageBuckets(u) {
		return true
	}
	if u.Model != "" {
		if _, err := r.Price(u.Model, u.Speed); err != nil {
			return true
		}
	}
	validTools := func(tools map[string]int64) bool {
		if len(tools) == 0 {
			return true
		}
		zero := int64(0)
		_, err := r.chargeExact(Usage{Model: u.Model, Speed: u.Speed, Input: &zero, Cached: &zero, Output: &zero, Tools: tools, Complete: true, ToolsComplete: true})
		return err == nil
	}
	if !validTools(u.Tools) {
		return true
	}
	if len(u.Raw) == 0 {
		return false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(u.Raw, &raw); err != nil || raw == nil {
		return true
	}
	invalid := false
	read := func(object map[string]json.RawMessage, key string) *int64 {
		value, exists := object[key]
		if !exists {
			return nil
		}
		var n *int64
		if err := json.Unmarshal(value, &n); err != nil || n == nil || *n < 0 {
			invalid = true
			return nil
		}
		return n
	}
	input := read(raw, "prompt_tokens")
	read(raw, "completion_tokens")
	codexInput := read(raw, "input_tokens")
	read(raw, "output_tokens")
	var cached *int64
	for _, detail := range []struct {
		key   string
		input *int64
	}{{"prompt_tokens_details", input}, {"input_tokens_details", codexInput}} {
		if value, exists := raw[detail.key]; exists {
			var object map[string]json.RawMessage
			if err := json.Unmarshal(value, &object); err != nil || object == nil {
				return true
			}
			n := read(object, "cached_tokens")
			if invalidUsageBuckets(Usage{Input: detail.input, Cached: n}) {
				return true
			}
			if detail.key == "prompt_tokens_details" {
				cached = n
			}
		}
	}
	hit, miss := read(raw, "prompt_cache_hit_tokens"), read(raw, "prompt_cache_miss_tokens")
	if hit != nil && cached != nil && *hit != *cached {
		return true
	}
	if hit != nil {
		cached = hit
	}
	if invalidUsageBuckets(Usage{Input: input, Cached: cached}) {
		return true
	}
	if hit != nil && miss != nil && (*miss > int64(^uint64(0)>>1)-*hit || (input != nil && *input != *hit+*miss)) {
		return true
	}
	if miss != nil && input != nil && (*miss > *input || (cached != nil && *input-*cached != *miss)) {
		return true
	}
	if value, exists := raw["server_tool_use"]; exists {
		var counts map[string]json.RawMessage
		if err := json.Unmarshal(value, &counts); err != nil || counts == nil {
			return true
		}
		tools := make(map[string]int64, len(counts))
		for name := range counts {
			if n := read(counts, name); n != nil {
				tools[name] = *n
			}
		}
		if !validTools(tools) {
			return true
		}
	}
	return invalid
}

type AdmissionFailure uint8

const (
	AdmissionCycleUnverified AdmissionFailure = iota + 1
	AdmissionUsageUnreconciled
	AdmissionUpstreamExhausted
	AdmissionPoolExhausted
	AdmissionClientExhausted
)

// AdmissionError identifies the reservation requirement that prevented dispatch.
type AdmissionError struct {
	Failure AdmissionFailure
	Message string
}

func (e *AdmissionError) Error() string { return e.Message }

// Admit commits a reservation after checking both the individual and aggregate liability.
func (j *Journal) Admit(a AttemptSnapshot, now time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.broken != nil {
		return j.broken
	}
	if j.file == nil {
		return errors.New("quota journal closed")
	}
	p := a.Policy
	if a.AttemptID == "" || a.ExecutionID == "" || a.ClientID == "" || p.AccountID == "" || p.PoolID == "" || p.Reserve <= 0 {
		return errors.New("incomplete quota admission identity or reservation")
	}
	if _, ok := j.attempts[a.AttemptID]; ok {
		return errors.New("attempt already exists")
	}
	current, automatic := j.codexCycleLocked(p.AccountID, p.PoolID)
	if p.Provider == "codex" && automatic {
		if !now.Before(current.End) {
			return &AdmissionError{AdmissionCycleUnverified, "upstream accounting cycle awaits a fresh confirmed window"}
		}
		p.CycleStart, p.CycleMode = current.Start, "upstream"
		a.Policy = p
		a.CycleID = current.ID
	} else if p.CycleMode == "upstream" {
		return &AdmissionError{AdmissionCycleUnverified, "upstream accounting cycle is unavailable"}
	} else if p.Provider != "deepseek" && (p.CycleStart.IsZero() || now.Before(p.CycleStart.Add(-7*24*time.Hour))) {
		return &AdmissionError{AdmissionCycleUnverified, "weekly boundary is unverified"}
	}
	if a.CycleID == "" {
		start := cycleStart(p.CycleStart, now)
		a.CycleID = start.UTC().Format(time.RFC3339)
	}
	a.Provider, a.AccountID, a.PoolID, a.Unit = p.Provider, p.AccountID, p.PoolID, p.Unit
	var globalWeek, clientWeek, globalFive, clientFive, lifetime, upstreamLiability Amount
	for _, old := range j.attempts {
		if old.Provider != p.Provider || old.AccountID != p.AccountID || old.PoolID != p.PoolID {
			continue
		}
		if old.State == "binding" {
			continue
		}
		if old.Reserved < 0 || old.Charged < 0 || old.Unit != p.Unit || old.Provider != old.Policy.Provider || old.AccountID != old.Policy.AccountID || old.PoolID != old.Policy.PoolID || old.Unit != old.Policy.Unit {
			return errors.New("inconsistent quota journal liability")
		}
		switch old.State {
		case "reserved", "dispatched":
			if old.Reserved != old.Policy.Reserve || old.Reserved <= 0 {
				return errors.New("inconsistent active quota reservation")
			}
		case "pending":
		case "settled", "released":
			if old.Reserved != 0 {
				return errors.New("inconsistent terminal quota reservation")
			}
		default:
			return errors.New("invalid quota journal lifecycle state")
		}
		if old.State == "pending" && usagePendingReason(old.Reason) && (old.Reserved <= 0 || old.Reserved != old.Policy.Reserve) {
			return errors.New("inconsistent pending quota reservation")
		}
		if old.ClientID == a.ClientID && old.State == "pending" && !ordinaryPending(old) {
			return &AdmissionError{AdmissionUsageUnreconciled, "client usage awaits reconciliation"}
		}
		liability, err := Add(old.Charged, old.Reserved)
		if err != nil {
			return err
		}
		if p.UpstreamRemaining != nil {
			known := old.Reserved
			if old.UpdatedAt.After(p.UpstreamObservedAt) {
				var err error
				known, err = Add(known, old.Charged)
				if err != nil {
					return err
				}
			}
			var err error
			upstreamLiability, err = Add(upstreamLiability, known)
			if err != nil {
				return err
			}
		}
		add := func(dst *Amount, value Amount) error { v, err := Add(*dst, value); *dst = v; return err }
		// Unresolved reservations remain liabilities across every weekly boundary.
		weekLiability := old.Reserved
		if old.CycleID == a.CycleID {
			weekLiability = liability
		}
		if weekLiability > 0 {
			if err := add(&globalWeek, weekLiability); err != nil {
				return err
			}
			if old.ClientID == a.ClientID {
				if err := add(&clientWeek, weekLiability); err != nil {
					return err
				}
			}
		}
		fiveLiability := old.Reserved
		if old.BillingAt.After(now.Add(-5 * time.Hour)) {
			fiveLiability = liability
		}
		if fiveLiability > 0 {
			if err := add(&globalFive, fiveLiability); err != nil {
				return err
			}
			if old.ClientID == a.ClientID {
				if err := add(&clientFive, fiveLiability); err != nil {
					return err
				}
			}
		}
		if old.ClientID == a.ClientID {
			if err := add(&lifetime, liability); err != nil {
				return err
			}
		}
	}
	fits := func(used, cap Amount) bool { return cap > 0 && used <= cap && p.Reserve <= cap-used }
	if p.UpstreamRemaining != nil && !fits(upstreamLiability, *p.UpstreamRemaining) {
		return &AdmissionError{AdmissionUpstreamExhausted, "upstream remaining capacity is already reserved or consumed since its last observation"}
	}
	if p.Provider == "deepseek" {
		if !fits(lifetime, p.ClientLifetime) {
			return &AdmissionError{AdmissionClientExhausted, "individual cumulative quota exhausted"}
		}
	} else {
		if !fits(globalWeek, p.Weekly) {
			return &AdmissionError{AdmissionPoolExhausted, "shared weekly quota exhausted"}
		}
		if !fits(clientWeek, p.ClientWeekly) {
			return &AdmissionError{AdmissionClientExhausted, "individual weekly quota exhausted"}
		}
		if p.Provider == "glm-coding-plan" {
			if !fits(globalFive, p.FiveHour) {
				return &AdmissionError{AdmissionPoolExhausted, "shared five-hour quota exhausted"}
			}
			if !fits(clientFive, p.ClientFiveHour) {
				return &AdmissionError{AdmissionClientExhausted, "individual five-hour quota exhausted"}
			}
		}
	}
	a.AdmittedAt, a.UpdatedAt, a.BillingAt = now, now, now
	a.Reserved = p.Reserve
	a.State = "reserved"
	return j.append(a)
}

func (j *Journal) Dispatch(id string, at time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts[id]
	if !ok || a.State != "reserved" {
		return errors.New("attempt has no durable reservation")
	}
	a.State = "dispatched"
	a.DispatchAt, a.BillingAt, a.UpdatedAt = at, at, at
	return j.append(a)
}
func (j *Journal) Pending(id, reason string, at time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts[id]
	if !ok {
		return errors.New("attempt not found")
	}
	if a.State == "settled" || a.State == "released" {
		return nil
	}
	if a.State == "pending" && !ordinaryPending(a) {
		return nil
	}
	a.State, a.Reason, a.UpdatedAt = "pending", reason, at
	a.PendingKind = ""
	if ordinaryPending(a) {
		a.PendingKind = "usage"
	} else {
		a.PendingKind = "integrity"
	}
	return j.append(a)
}

// Finish decides from durable state whether an attempt was dispatched. Once a
// dispatch is committed, transport failure cannot prove the request was unsent.
func (j *Journal) Finish(id string, at time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts[id]
	if !ok {
		return errors.New("attempt not found")
	}
	switch a.State {
	case "settled", "released", "pending":
		return nil
	case "reserved":
		a.State, a.Reserved = "released", 0
	case "dispatched":
		a.State, a.Reason, a.PendingKind = "pending", "upstream attempt ended without complete billable usage", "usage"
	default:
		return errors.New("invalid attempt lifecycle state")
	}
	a.UpdatedAt = at
	return j.append(a)
}

// Dispute retains a posted charge while blocking admission for an inconsistent
// subsequent event. A terminal HTTP lifecycle cannot undo that responsibility.
func (j *Journal) Dispute(id, reason string, at time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts[id]
	if !ok || a.State == "released" {
		return errors.New("attempt not found or released")
	}
	a.State, a.Reason, a.UpdatedAt = "pending", reason, at
	a.PendingKind = "integrity"
	return j.append(a)
}
func (j *Journal) ReleaseUndispatched(id string, at time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts[id]
	if !ok || a.State != "reserved" {
		return errors.New("only an undispatched attempt may be released")
	}
	a.State, a.Reserved, a.UpdatedAt = "released", 0, at
	return j.append(a)
}

// Observe persists provisional usage without posting it or releasing liability.
func (j *Journal) Observe(id string, u Usage, at time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts[id]
	if !ok || a.State == "released" {
		return errors.New("attempt not found or released")
	}
	u.Complete = false
	a.Observation = &u
	a.UpdatedAt = at
	if invalidUsageEvidence(a.Policy.Rates, u) {
		err := errors.New("invalid usage observation")
		if a.State != "pending" || ordinaryPending(j.attempts[id]) {
			a.Reason = err.Error()
		}
		a.State, a.PendingKind = "pending", "integrity"
		return errors.Join(err, j.append(a))
	}
	return j.append(a)
}

// Settle atomically posts the latest cumulative target and releases its reservation.
// Conflicting or decreasing observations keep a liability and block new admission.
func (j *Journal) Settle(id string, u Usage, at time.Time) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	a, ok := j.attempts[id]
	if !ok || a.State == "released" {
		return errors.New("attempt not found or released")
	}
	if (u.Mode != "cumulative" && u.Mode != "incremental") || u.EventID == "" || u.Revision == 0 {
		err := errors.New("unsupported usage event contract")
		a.State, a.Reason, a.PendingKind, a.UpdatedAt = "pending", err.Error(), "integrity", at
		return errors.Join(err, j.append(a))
	}
	if a.Components == nil {
		a.Components = map[string]Usage{}
	}
	if a.Covered == nil {
		a.Covered = map[string]bool{}
	}
	if a.Covered[u.EventID] {
		previous, exists := a.Components[u.EventID]
		if exists && u.Revision < previous.Revision {
			return nil
		}
		if exists && u.Revision == previous.Revision {
			old, _ := json.Marshal(previous)
			next, _ := json.Marshal(u)
			if string(old) == string(next) {
				return nil
			}
		}
		a.Components[u.EventID] = u
		a.State, a.Reason, a.UpdatedAt = "pending", "covered usage component changed; a new verified aggregate is required", at
		a.PendingKind = "integrity"
		return j.append(a)
	}
	previous, exists := a.Components[u.EventID]
	if exists && (u.Mode == "incremental" || u.Revision <= previous.Revision) {
		if u.Revision == previous.Revision || u.Mode == "incremental" {
			old, _ := json.Marshal(previous)
			next, _ := json.Marshal(u)
			if string(old) != string(next) {
				a.State, a.Reason = "pending", "conflicting usage revision"
				a.PendingKind = "integrity"
				return j.append(a)
			}
		}
		return nil
	}
	if exists && previous.Mode != u.Mode {
		a.State, a.Reason = "pending", "usage component mode changed"
		a.PendingKind = "integrity"
		return j.append(a)
	}
	for _, covered := range u.Covers {
		if covered == u.EventID || covered == "" {
			a.State, a.Reason = "pending", "invalid aggregate coverage"
			a.PendingKind = "integrity"
			return j.append(a)
		}
		a.Covered[covered] = true
	}
	a.Components[u.EventID] = u
	sum := new(big.Rat)
	var err error
	for eventID, component := range a.Components {
		if a.Covered[eventID] {
			continue
		}
		var exact *big.Rat
		if invalidUsageEvidence(a.Policy.Rates, component) {
			err = errors.New("invalid usage buckets")
			break
		}
		exact, err = a.Policy.Rates.chargeExact(component)
		if err != nil {
			break
		}
		sum.Add(sum, exact)
	}
	var target Amount
	if err == nil {
		target, err = Round(sum)
	}
	if err != nil {
		previous := j.attempts[id]
		a.State, a.Reason, a.UpdatedAt = "pending", err.Error(), at
		a.PendingKind = ""
		if previous.State == "pending" && !ordinaryPending(previous) {
			a.Reason, a.PendingKind = previous.Reason, "integrity"
		} else if ordinaryPending(a) {
			a.PendingKind = "usage"
		} else {
			a.PendingKind = "integrity"
		}
		return errors.Join(err, j.append(a))
	}
	if target < a.Charged {
		a.State, a.Reason = "pending", "cumulative usage decreased"
		a.PendingKind = "integrity"
		return j.append(a)
	}
	a.Charged, a.Reserved, a.State, a.Reason, a.UpdatedAt = target, 0, "settled", "", at
	a.PendingKind = ""
	a.Usage = &u
	return j.append(a)
}
