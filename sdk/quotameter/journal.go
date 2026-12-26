package quotameter

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	terminalActiveWindow = 24 * time.Hour
	foldCheckBatchSize   = 256
)

type foldedPoolKey struct {
	Provider  string
	AccountID string
	PoolID    string
}

type foldedCycleGlobalKey struct {
	Provider  string
	AccountID string
	PoolID    string
	CycleID   string
}

type foldedCycleClientKey struct {
	Provider  string
	AccountID string
	PoolID    string
	CycleID   string
	ClientID  string
}

type foldedClientKey struct {
	Provider  string
	AccountID string
	PoolID    string
	ClientID  string
}

// QuotaViewEntry is a lightweight scalar projection of an active attempt or
// folded terminal aggregate used by quota management views without deep cloning.
type QuotaViewEntry struct {
	Sequence  uint64
	Provider  string
	AccountID string
	PoolID    string
	ClientID  string
	CycleID   string
	State     string
	Reason    string
	Reserved  Amount
	Charged   Amount
	BillingAt time.Time
}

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
	Lifetime           Amount    `json:"lifetime,omitempty"`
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
	mu                     sync.Mutex
	path                   string
	file                   *os.File
	attempts               map[string]AttemptSnapshot
	sequence               uint64
	latestTime             time.Time
	lastFoldTime           time.Time
	foldedCycleGlobal      map[foldedCycleGlobalKey]Amount
	foldedCycleClient      map[foldedCycleClientKey]Amount
	foldedLifetime         map[foldedClientKey]Amount
	foldedPoolUnit         map[foldedPoolKey]string
	foldedMaxUpdatedAt     map[foldedPoolKey]time.Time
	foldedMaxBillingAt     map[foldedPoolKey]time.Time
	foldedLatestCodexCycle map[string]time.Time
	foldedMaxSeq           uint64
	foldedCount            int
	terminalSinceFold      int
	broken                 error
	observers              []func(AttemptSnapshot)
	beforeCommit           func(AttemptSnapshot) error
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
	j := &Journal{
		path:                   path,
		file:                   f,
		attempts:               map[string]AttemptSnapshot{},
		foldedCycleGlobal:      map[foldedCycleGlobalKey]Amount{},
		foldedCycleClient:      map[foldedCycleClientKey]Amount{},
		foldedLifetime:         map[foldedClientKey]Amount{},
		foldedPoolUnit:         map[foldedPoolKey]string{},
		foldedMaxUpdatedAt:     map[foldedPoolKey]time.Time{},
		foldedMaxBillingAt:     map[foldedPoolKey]time.Time{},
		foldedLatestCodexCycle: map[string]time.Time{},
	}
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
		sanitizeAttemptSnapshot(&a)
		j.observeTimeLocked(a)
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
	j.foldOldTerminalLocked()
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
	return j.SnapshotsAfter(0)
}

// SnapshotsAfter returns cloned active in-memory snapshots with Sequence > minSequence
// ordered by ascending Sequence.
func (j *Journal) SnapshotsAfter(minSequence uint64) []AttemptSnapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.snapshotsAfterLocked(minSequence)
}

func (j *Journal) snapshotsAfterLocked(minSequence uint64) []AttemptSnapshot {
	out := make([]AttemptSnapshot, 0, len(j.attempts))
	for _, a := range j.attempts {
		if a.Sequence <= minSequence {
			continue
		}
		out = append(out, cloneAttempt(a))
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Sequence < out[k].Sequence })
	return out
}

type lockedFileReader struct {
	j      *Journal
	offset int64
	limit  int64
}

func (r *lockedFileReader) Read(p []byte) (int, error) {
	if r.offset >= r.limit {
		return 0, io.EOF
	}
	if int64(len(p)) > r.limit-r.offset {
		p = p[:r.limit-r.offset]
	}
	r.j.mu.Lock()
	if r.j.file == nil {
		r.j.mu.Unlock()
		return 0, errors.New("quota journal closed")
	}
	n, err := r.j.file.ReadAt(p, r.offset)
	r.j.mu.Unlock()
	r.offset += int64(n)
	if err == io.EOF && n > 0 {
		err = nil
	}
	return n, err
}

// ReplaySnapshotsAfter streams committed snapshots with Sequence > minSequence
// in ascending sequence order. When minSequence is at or past all folded
// attempts, it serves directly from active memory without touching disk.
// Otherwise it streams folded terminal snapshots from the journal file in O(1)
// memory before delivering active in-memory snapshots.
func (j *Journal) ReplaySnapshotsAfter(minSequence uint64, fn func(AttemptSnapshot) error) error {
	if fn == nil {
		return nil
	}
	j.mu.Lock()
	foldedMaxSeq := j.foldedMaxSeq
	active := j.snapshotsAfterLocked(minSequence)
	var activeIDs map[string]struct{}
	var fileSize int64
	if minSequence < foldedMaxSeq && j.file != nil {
		info, err := j.file.Stat()
		if err != nil {
			j.mu.Unlock()
			return fmt.Errorf("stat quota journal for replay: %w", err)
		}
		fileSize = info.Size()
		activeIDs = make(map[string]struct{}, len(j.attempts))
		for id := range j.attempts {
			activeIDs[id] = struct{}{}
		}
	}
	j.mu.Unlock()

	if minSequence < foldedMaxSeq && fileSize > 0 {
		scanner := bufio.NewScanner(&lockedFileReader{j: j, limit: fileSize})
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			var a AttemptSnapshot
			if err := json.Unmarshal(scanner.Bytes(), &a); err != nil {
				return fmt.Errorf("replay quota journal: %w", err)
			}
			if a.Sequence > foldedMaxSeq {
				break
			}
			if a.Sequence <= minSequence {
				continue
			}
			if a.State != "settled" && a.State != "released" {
				continue
			}
			if _, isActive := activeIDs[a.AttemptID]; isActive {
				continue
			}
			sanitizeAttemptSnapshot(&a)
			if err := fn(a); err != nil {
				return err
			}
		}
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("scan quota journal for replay: %w", err)
		}
	}
	for _, a := range active {
		if err := fn(a); err != nil {
			return err
		}
	}
	return nil
}

// QuotaViewEntries returns lightweight scalar accounting rows covering both
// folded terminal aggregates and active attempts without deep cloning snapshots.
func (j *Journal) QuotaViewEntries() []QuotaViewEntry {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]QuotaViewEntry, 0, len(j.foldedCycleClient)+len(j.attempts))
	for k, charged := range j.foldedCycleClient {
		if charged <= 0 {
			continue
		}
		out = append(out, QuotaViewEntry{
			Provider:  k.Provider,
			AccountID: k.AccountID,
			PoolID:    k.PoolID,
			ClientID:  k.ClientID,
			CycleID:   k.CycleID,
			State:     "settled",
			Charged:   charged,
		})
	}
	activeStart := len(out)
	for _, a := range j.attempts {
		if a.State == "binding" {
			continue
		}
		out = append(out, QuotaViewEntry{
			Sequence:  a.Sequence,
			Provider:  a.Provider,
			AccountID: a.AccountID,
			PoolID:    a.PoolID,
			ClientID:  a.ClientID,
			CycleID:   a.CycleID,
			State:     a.State,
			Reason:    a.Reason,
			Reserved:  a.Reserved,
			Charged:   a.Charged,
			BillingAt: a.BillingAt,
		})
	}
	active := out[activeStart:]
	sort.Slice(active, func(i, k int) bool { return active[i].Sequence < active[k].Sequence })
	return out
}

func sanitizeAttemptSnapshot(a *AttemptSnapshot) {
	if a.Usage != nil {
		a.Usage.Raw = SanitizeRawUsage(a.Usage.Raw)
	}
	if a.Observation != nil {
		a.Observation.Raw = SanitizeRawUsage(a.Observation.Raw)
	}
	for k, c := range a.Components {
		c.Raw = SanitizeRawUsage(c.Raw)
		a.Components[k] = c
	}
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneTime(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.Round(0)
}

func cloneUsage(u Usage) Usage {
	out := u
	if len(u.Covers) > 0 {
		out.Covers = append([]string(nil), u.Covers...)
	} else {
		out.Covers = nil
	}
	out.Input = cloneInt64Ptr(u.Input)
	out.Cached = cloneInt64Ptr(u.Cached)
	out.Output = cloneInt64Ptr(u.Output)
	if len(u.Tools) > 0 {
		out.Tools = make(map[string]int64, len(u.Tools))
		for k, v := range u.Tools {
			out.Tools[k] = v
		}
	} else {
		out.Tools = nil
	}
	if len(u.Raw) > 0 {
		out.Raw = make(json.RawMessage, len(u.Raw))
		copy(out.Raw, u.Raw)
	} else {
		out.Raw = nil
	}
	return out
}

func cloneRates(r Rates) Rates {
	out := r
	out.CalendarValidFrom = cloneTime(r.CalendarValidFrom)
	out.CalendarValidUntil = cloneTime(r.CalendarValidUntil)
	out.DispatchAt = cloneTime(r.DispatchAt)
	if len(r.Catalog) > 0 {
		out.Catalog = make(map[string]Price, len(r.Catalog))
		for k, v := range r.Catalog {
			out.Catalog[k] = v
		}
	} else {
		out.Catalog = nil
	}
	if len(r.ToolRates) > 0 {
		out.ToolRates = make(map[string]string, len(r.ToolRates))
		for k, v := range r.ToolRates {
			out.ToolRates[k] = v
		}
	} else {
		out.ToolRates = nil
	}
	if len(r.Holidays) > 0 {
		out.Holidays = append([]string(nil), r.Holidays...)
	} else {
		out.Holidays = nil
	}
	return out
}

func clonePolicy(p Policy) Policy {
	out := p
	if p.UpstreamRemaining != nil {
		v := *p.UpstreamRemaining
		out.UpstreamRemaining = &v
	}
	out.UpstreamObservedAt = cloneTime(p.UpstreamObservedAt)
	out.CycleStart = cloneTime(p.CycleStart)
	out.Rates = cloneRates(p.Rates)
	if p.AllowedModels != nil {
		out.AllowedModels = make([]string, len(p.AllowedModels))
		copy(out.AllowedModels, p.AllowedModels)
	}
	return out
}

func cloneAttempt(a AttemptSnapshot) AttemptSnapshot {
	out := a
	out.AdmittedAt = cloneTime(a.AdmittedAt)
	out.DispatchAt = cloneTime(a.DispatchAt)
	out.BillingAt = cloneTime(a.BillingAt)
	out.UpdatedAt = cloneTime(a.UpdatedAt)
	out.Policy = clonePolicy(a.Policy)
	if len(a.Components) > 0 {
		out.Components = make(map[string]Usage, len(a.Components))
		for k, v := range a.Components {
			out.Components[k] = cloneUsage(v)
		}
	} else {
		out.Components = nil
	}
	if len(a.Covered) > 0 {
		out.Covered = make(map[string]bool, len(a.Covered))
		for k, v := range a.Covered {
			out.Covered[k] = v
		}
	} else {
		out.Covered = nil
	}
	if a.Usage != nil {
		u := cloneUsage(*a.Usage)
		out.Usage = &u
	}
	if a.Observation != nil {
		u := cloneUsage(*a.Observation)
		out.Observation = &u
	}
	if a.CodexCycle != nil {
		c := *a.CodexCycle
		c.Start = cloneTime(c.Start)
		c.End = cloneTime(c.End)
		c.ObservedAt = cloneTime(c.ObservedAt)
		out.CodexCycle = &c
	}
	return out
}

func (j *Journal) observeTimeLocked(a AttemptSnapshot) {
	for _, t := range []time.Time{a.UpdatedAt, a.BillingAt, a.AdmittedAt, a.DispatchAt} {
		if t.After(j.latestTime) {
			j.latestTime = t
		}
	}
}

func (j *Journal) foldOldTerminalLocked() {
	j.terminalSinceFold = 0
	if j.latestTime.IsZero() {
		return
	}
	j.lastFoldTime = j.latestTime
	cutoff := j.latestTime.Add(-terminalActiveWindow)
	prevLen := len(j.attempts)
	folded := 0
	for id, a := range j.attempts {
		if a.State != "settled" && a.State != "released" {
			continue
		}
		if a.UpdatedAt.IsZero() || !a.UpdatedAt.Before(cutoff) || !a.BillingAt.Before(cutoff) {
			continue
		}
		// Validate terminal invariants before folding; leave inconsistent records
		// in active memory so Admit still detects and rejects them.
		if a.Reserved != 0 || a.Charged < 0 || a.Provider == "" || a.AccountID == "" || a.PoolID == "" || a.Unit == "" ||
			a.Provider != a.Policy.Provider || a.AccountID != a.Policy.AccountID || a.PoolID != a.Policy.PoolID || a.Unit != a.Policy.Unit {
			continue
		}
		var codexCycleAt time.Time
		if a.Provider == "codex" {
			parsed, err := time.Parse(time.RFC3339, a.CycleID)
			if err != nil {
				continue
			}
			codexCycleAt = parsed
		}
		poolKey := foldedPoolKey{Provider: a.Provider, AccountID: a.AccountID, PoolID: a.PoolID}
		if existingUnit, ok := j.foldedPoolUnit[poolKey]; ok && existingUnit != a.Unit {
			continue
		}
		cycleID := a.CycleID
		if a.Provider == "deepseek" {
			cycleID = ""
		}
		cgKey := foldedCycleGlobalKey{Provider: a.Provider, AccountID: a.AccountID, PoolID: a.PoolID, CycleID: cycleID}
		ccKey := foldedCycleClientKey{Provider: a.Provider, AccountID: a.AccountID, PoolID: a.PoolID, CycleID: cycleID, ClientID: a.ClientID}
		clKey := foldedClientKey{Provider: a.Provider, AccountID: a.AccountID, PoolID: a.PoolID, ClientID: a.ClientID}
		nextGlobal, errGlobal := Add(j.foldedCycleGlobal[cgKey], a.Charged)
		nextClient, errClient := Add(j.foldedCycleClient[ccKey], a.Charged)
		nextLifetime, errLifetime := Add(j.foldedLifetime[clKey], a.Charged)
		if errGlobal != nil || errClient != nil || errLifetime != nil {
			continue
		}
		j.foldedPoolUnit[poolKey] = a.Unit
		if a.Charged > 0 {
			j.foldedCycleGlobal[cgKey] = nextGlobal
			j.foldedCycleClient[ccKey] = nextClient
			j.foldedLifetime[clKey] = nextLifetime
		}
		if a.Provider == "codex" {
			codexKey := a.AccountID + ":" + a.PoolID
			if codexCycleAt.After(j.foldedLatestCodexCycle[codexKey]) {
				j.foldedLatestCodexCycle[codexKey] = codexCycleAt
			}
		}
		if a.UpdatedAt.After(j.foldedMaxUpdatedAt[poolKey]) {
			j.foldedMaxUpdatedAt[poolKey] = a.UpdatedAt
		}
		if a.BillingAt.After(j.foldedMaxBillingAt[poolKey]) {
			j.foldedMaxBillingAt[poolKey] = a.BillingAt
		}
		if a.Sequence > j.foldedMaxSeq {
			j.foldedMaxSeq = a.Sequence
		}
		j.foldedCount++
		folded++
		delete(j.attempts, id)
	}
	// Go maps never shrink their bucket arrays after delete; rebuild when a
	// significant share of entries were folded so startup/long-run heap drops.
	if folded > 0 && len(j.attempts)*2 < prevLen {
		rebuilt := make(map[string]AttemptSnapshot, len(j.attempts))
		for id, a := range j.attempts {
			rebuilt[id] = a
		}
		j.attempts = rebuilt
	}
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
	j.observeTimeLocked(a)
	j.attempts[a.AttemptID] = cloneAttempt(a)
	if a.State == "settled" || a.State == "released" {
		j.terminalSinceFold++
	}
	if j.terminalSinceFold >= foldCheckBatchSize || (!j.latestTime.IsZero() && (j.lastFoldTime.IsZero() || j.latestTime.Sub(j.lastFoldTime) >= time.Hour)) {
		j.foldOldTerminalLocked()
	}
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
	var globalWeek, clientWeek, globalFive, clientFive, globalLifetime, lifetime, upstreamLiability Amount
	poolKey := foldedPoolKey{Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID}
	if unit, ok := j.foldedPoolUnit[poolKey]; ok && unit != p.Unit {
		return errors.New("inconsistent quota journal liability")
	}
	if p.Provider != "deepseek" {
		if amt := j.foldedCycleGlobal[foldedCycleGlobalKey{Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID, CycleID: a.CycleID}]; amt > 0 {
			var err error
			if globalWeek, err = Add(globalWeek, amt); err != nil {
				return err
			}
		}
		if amt := j.foldedCycleClient[foldedCycleClientKey{Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID, CycleID: a.CycleID, ClientID: a.ClientID}]; amt > 0 {
			var err error
			if clientWeek, err = Add(clientWeek, amt); err != nil {
				return err
			}
		}
	} else if amt := j.foldedCycleGlobal[foldedCycleGlobalKey{Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID, CycleID: ""}]; amt > 0 {
		var err error
		if globalLifetime, err = Add(globalLifetime, amt); err != nil {
			return err
		}
	}
	if amt := j.foldedLifetime[foldedClientKey{Provider: p.Provider, AccountID: p.AccountID, PoolID: p.PoolID, ClientID: a.ClientID}]; amt > 0 {
		var err error
		if lifetime, err = Add(lifetime, amt); err != nil {
			return err
		}
	}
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
		if old.BillingAt.After(now.Add(-5*time.Hour)) && (p.Provider == "deepseek" || old.CycleID == a.CycleID) {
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
		if err := add(&globalLifetime, liability); err != nil {
			return err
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
		if p.Lifetime > 0 && !fits(globalLifetime, p.Lifetime) {
			return &AdmissionError{AdmissionPoolExhausted, "shared cumulative quota exhausted"}
		}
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
	u.Raw = SanitizeRawUsage(u.Raw)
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
	u.Raw = SanitizeRawUsage(u.Raw)
	a = cloneAttempt(a)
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
