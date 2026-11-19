package helps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

type overcommitQuotaContract struct{ pluginapi.ClientQuotaPlugin }

func (overcommitQuotaContract) QuotaContractVersion() int { return quotameter.ContractVersion }

func TestQuotaBindingStillRejectsInterruptedCommit(t *testing.T) {
	cfg := &config.Config{AuthDir: t.TempDir()}
	const provider = "glm-coding-plan"
	policy := config.ProviderQuotaPolicy{AccountID: "fixture-account", PoolID: "fixture-pool",
		LedgerPath: filepath.Join(cfg.AuthDir, "financial.ndjson")}
	t.Cleanup(func() {
		if err := CloseManagedQuotaLedgers(); err != nil {
			t.Error(err)
		}
	})
	if err := ensureManagedLedgerBinding(cfg, provider, policy); err != nil {
		t.Fatal(err)
	}
	bindings, err := managedJournal(filepath.Join(cfg.AuthDir, "managed-quota", "bindings.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	journal, err := managedJournal(policy.LedgerPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	one := quotameter.Amount(quotameter.Scale)
	attempt := quotameter.AttemptSnapshot{AttemptID: "first-attempt", ExecutionID: "first-execution", ClientID: "fixture-client",
		Policy: quotameter.Policy{Provider: provider, AccountID: policy.AccountID, PoolID: policy.PoolID,
			CycleStart: now, Reserve: one, Weekly: one, FiveHour: one, ClientWeekly: one, ClientFiveHour: one}}
	if err := journal.Admit(attempt, now); err != nil {
		t.Fatal(err)
	}
	// Simulate a process that recorded the next required sequence but never
	// appended the matching financial record.
	if err := bindings.RecordLedgerSequence(provider, journal.Sequence()+1); err != nil {
		t.Fatal(err)
	}
	err = ensureManagedLedgerBinding(cfg, provider, policy)
	if err == nil || !strings.Contains(err.Error(), "behind its durable binding") {
		t.Fatalf("interrupted commit must continue to fail closed, got %v", err)
	}
}

func TestOvercommittedPolicyStillEnforcesRuntimeQuota(t *testing.T) {
	for _, test := range []struct {
		name, localFive, localWeek, clientFive, clientWeek, rejection string
		upstreamFive, upstreamWeek                                    int64
	}{
		{"upstream five", "10", "10", "10", "10", "shared five-hour quota exhausted", 2, 10},
		{"upstream week", "10", "10", "10", "10", "shared weekly quota exhausted", 10, 2},
		{"local five", "2", "10", "10", "10", "shared five-hour quota exhausted", 10, 10},
		{"local week", "10", "2", "10", "10", "shared weekly quota exhausted", 10, 10},
		{"client five", "10", "10", "2", "10", "individual five-hour quota exhausted", 10, 10},
		{"client week", "10", "10", "10", "2", "individual weekly quota exhausted", 10, 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			const provider, pool, model = "glm-coding-plan", "test-overcommit-pool", "glm-5.3"
			account := "overcommit-" + strings.ReplaceAll(test.name, " ", "-")
			now := time.Now().UTC().Truncate(time.Second)
			anchor := now.Add(-time.Hour)
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			raw := fmt.Sprintf(`auth-dir: %q
clients:
  - id: fixture-client
    api-key: test-client-only
    quotas:
      glm: {five-hour-points: %q, weekly-points: %q}
  - id: fixture-disabled
    api-key: test-disabled-only
    disabled: true
    quotas:
      glm: {five-hour-points: "11", weekly-points: "11"}
plugins:
  enabled: true
  configs:
    glm-key-quota:
      enabled: true
      five-hour-points: %q
      weekly-points: %q
      allowed-models: [glm-5.3]
      account-id: %q
      pool-id: %q
      ledger-path: %q
      reservation: "1"
      weekly-anchor: %q
      account-protection: {state-ttl-seconds: 3600}
`, filepath.ToSlash(filepath.Join(dir, "auth")), test.clientFive, test.clientWeek, test.localFive, test.localWeek,
				account, pool, filepath.ToSlash(filepath.Join(dir, "journal.ndjson")), anchor.Format(time.RFC3339))
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, errLoad := config.LoadConfig(path)
			if errLoad != nil {
				t.Fatal(errLoad)
			}
			SetManagedQuotaPluginLookup(func(string) pluginapi.ClientQuotaPlugin { return overcommitQuotaContract{} })
			t.Cleanup(func() {
				SetManagedQuotaPluginLookup(nil)
				InvalidateManagedUpstreamState(provider, account, pool)
				if errClose := CloseManagedQuotaLedgers(); errClose != nil {
					t.Error(errClose)
				}
			})
			five := quotameter.Amount(test.upstreamFive * quotameter.Scale)
			weekly := quotameter.Amount(test.upstreamWeek * quotameter.Scale)
			if err := ObserveManagedUpstreamState(ManagedUpstreamState{Provider: provider, AccountID: account, PoolID: pool,
				Source: "test-only", ObservedAt: now, WeeklyReset: anchor.Add(7 * 24 * time.Hour), Allowed: true,
				FiveHourCapacity: &five, WeeklyCapacity: &weekly}); err != nil {
				t.Fatal(err)
			}
			auth := &cliproxyauth.Auth{ID: account}
			options := cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.ClientIDMetadataKey: "fixture-client"}}
			// Hold all reservations until all contenders have reached admission.
			const contenders = 6
			type result struct {
				attempt *ManagedAttempt
				err     error
			}
			results := make(chan result, contenders)
			var jobs sync.WaitGroup
			for range contenders {
				jobs.Go(func() {
					attempt, err := BeginManagedAttempt(context.Background(), cfg, provider, auth, options, model)
					results <- result{attempt, err}
				})
			}
			jobs.Wait()
			close(results)
			accepted := 0
			for result := range results {
				if result.err == nil {
					accepted++
					result.attempt.Finish()
				} else if !strings.Contains(result.err.Error(), test.rejection) {
					t.Errorf("request denied for the wrong reason: %v", result.err)
				}
			}
			if accepted != 2 {
				t.Errorf("admitted %d concurrent reservations, want 2", accepted)
			}
		})
	}
}
