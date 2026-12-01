package quotameter

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func legacyCodexNullFixture(t *testing.T, dispatch bool) (*Journal, Policy, time.Time, string) {
	t.Helper()
	at := time.Date(2026, 11, 23, 9, 58, 25, 0, time.UTC)
	rates := Rates{Provider: "codex", Version: CurrentRateVersion, DispatchAt: at}
	if err := rates.Freeze(); err != nil {
		t.Fatal(err)
	}
	p := Policy{Provider: "codex", AccountID: "fixture-account", PoolID: "fixture-pool", Unit: "credits", Weekly: amount(t, "100"), ClientWeekly: amount(t, "100"), Reserve: amount(t, "1"), CycleStart: at, Rates: rates}
	path := filepath.Join(t.TempDir(), "legacy.ndjson")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	if err = j.Admit(AttemptSnapshot{AttemptID: "legacy", ExecutionID: "execution", ClientID: "client", Policy: p}, at); err != nil {
		t.Fatal(err)
	}
	if dispatch {
		if err = j.Dispatch("legacy", at); err != nil {
			t.Fatal(err)
		}
	}
	return j, p, at, path
}

func recordLegacyCodexNull(t *testing.T, j *Journal, at time.Time, model, speed string) {
	t.Helper()
	u := Usage{Model: model, Speed: speed, Mode: "cumulative", EventID: "legacy:usage", Revision: 2, Raw: json.RawMessage(`null`)}
	if err := j.Observe("legacy", u, at.Add(time.Second)); err == nil {
		t.Fatal("fixture did not reproduce old null observation failure")
	}
	j.Finish("legacy", at.Add(2*time.Second))
}

func TestCodexLegacyNullReplayRecoversWithoutWritingOffLiability(t *testing.T) {
	j, p, at, path := legacyCodexNullFixture(t, true)
	recordLegacyCodexNull(t, j, at, "gpt-6.2-sol", "")
	old := j.Snapshots()[0]
	if err := j.Admit(AttemptSnapshot{AttemptID: "blocked", ExecutionID: "blocked", ClientID: "client", Policy: p}, at); err == nil || !strings.Contains(err.Error(), "client usage awaits reconciliation") {
		t.Fatalf("fixture not blocked before replay: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	prefix, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	row := j.Snapshots()[0]
	if row.State != "pending" || row.PendingKind != "usage" || row.Reason != missingUsageReason {
		t.Fatalf("legacy null remains misclassified: state=%s kind=%s reason=%s", row.State, row.PendingKind, row.Reason)
	}
	if row.Reserved != old.Reserved || row.Charged != old.Charged || !reflect.DeepEqual(row.Policy, old.Policy) || row.ClientID != old.ClientID || row.AccountID != old.AccountID || row.PoolID != old.PoolID || row.CycleID != old.CycleID {
		t.Fatal("recovery changed financial identity or liability")
	}
	if row.Observation == nil || len(row.Observation.Raw) != 0 || row.Observation.Model != old.Observation.Model || row.Observation.EventID != old.Observation.EventID || row.Observation.Revision != old.Observation.Revision {
		t.Fatal("recovery did not preserve observation identity")
	}
	if row.Sequence != old.Sequence+1 {
		t.Fatalf("correction was not appended once: old=%d new=%d", old.Sequence, row.Sequence)
	}
	sequence := j.Sequence()
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	corrected, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(corrected, prefix) {
		t.Fatal("recovery rewrote original audit records")
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if j.Sequence() != sequence {
		t.Fatal("second replay appended another correction")
	}
	if err = j.Close(); err != nil {
		t.Fatal(err)
	}
	repeated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(repeated, corrected) {
		t.Fatal("second replay appended or rewrote another correction")
	}
	j, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	limited := p
	limited.Weekly, limited.ClientWeekly = amount(t, "1"), amount(t, "1")
	if err = j.Admit(AttemptSnapshot{AttemptID: "no-capacity", ExecutionID: "new", ClientID: "client", Policy: limited}, at); err == nil {
		t.Fatal("recovered reservation no longer consumes quota")
	}
	if err = j.Admit(AttemptSnapshot{AttemptID: "next", ExecutionID: "new", ClientID: "client", Policy: p}, at); err != nil {
		t.Fatalf("recovered client cannot use remaining capacity: %v", err)
	}
}

func TestCodexLegacyNullReplayPreservesUnsafeHistory(t *testing.T) {
	for _, fault := range []string{"negative earlier", "valid nonnull earlier", "malformed earlier", "unknown model", "unknown speed", "unknown reason", "components", "charged", "changed client", "changed policy", "other provider", "no dispatch"} {
		t.Run(fault, func(t *testing.T) {
			j, _, at, path := legacyCodexNullFixture(t, fault != "no dispatch")
			switch fault {
			case "negative earlier", "valid nonnull earlier", "malformed earlier":
				raw := `{"input_tokens":1,"output_tokens":-1}`
				if fault == "valid nonnull earlier" {
					raw = `{"input_tokens":1,"output_tokens":1}`
				}
				if fault == "malformed earlier" {
					raw = `"bad"`
				}
				_ = j.Observe("legacy", Usage{Model: "gpt-6.2-sol", Mode: "cumulative", EventID: "legacy:usage", Revision: 1, Raw: json.RawMessage(raw)}, at)
			case "unknown reason":
				if err := j.Dispute("legacy", "fixture contradictory data", at); err != nil {
					t.Fatal(err)
				}
			}
			model, speed := "gpt-6.2-sol", ""
			if fault == "unknown model" {
				model = "unknown-model"
			}
			if fault == "unknown speed" {
				speed = "unverified:unknown"
			}
			recordLegacyCodexNull(t, j, at, model, speed)
			row := j.Snapshots()[0]
			switch fault {
			case "components":
				row.Components = map[string]Usage{"component": {Model: "gpt-6.2-sol", EventID: "component", Mode: "cumulative", Revision: 1}}
			case "charged":
				row.Charged = amount(t, "0.1")
			case "changed client":
				row.ClientID = "other-client"
			case "changed policy":
				row.Policy.Weekly = amount(t, "101")
			case "other provider":
				row.Provider = "deepseek"
				row.Policy.Provider = "deepseek"
			}
			if fault == "components" || fault == "charged" || fault == "changed client" || fault == "changed policy" || fault == "other provider" {
				if err := j.append(row); err != nil {
					t.Fatal(err)
				}
			}
			before := j.Sequence()
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			j, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer j.Close()
			row = j.Snapshots()[0]
			if row.State != "pending" || row.PendingKind != "integrity" {
				t.Fatalf("unsafe history was downgraded: %+v", row)
			}
			if j.Sequence() != before {
				t.Fatal("unsafe history was migrated")
			}
		})
	}
}
