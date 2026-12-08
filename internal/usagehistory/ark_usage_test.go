package usagehistory

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestArkMonthlyUsageAggregatesSettledAndPendingPerClient(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "usage.sqlite"))
	if err != nil {
		t.Fatalf("open usage store: %v", err)
	}
	defer func() { _ = store.Close() }()

	loc := arkBeijingLocation()
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, loc)
	monthStart := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	prevMonth := monthStart.Add(-time.Hour)
	alloc := quotameter.Amount(500 * quotameter.Scale)

	reserve := func(execID, clientID string, at time.Time, reserved quotameter.Amount) {
		t.Helper()
		err := store.ReserveArk(context.Background(), arkplan.Reservation{
			Billing: quotameter.AttemptSnapshot{
				ExecutionID: execID,
				AttemptID:   "a1",
				Provider:    "ark-agent-plan",
				AccountID:   "acct-1",
				ClientID:    clientID,
				Unit:        "AFP",
				Reserved:    reserved,
				Usage:       &quotameter.Usage{Model: "doubao-seed-2.1-pro"},
				AdmittedAt:  at,
				DispatchAt:  at,
				UpdatedAt:   at,
				State:       "in_flight",
			},
			MonthlyAllocation: &alloc,
			MonthStart:        time.Date(at.In(loc).Year(), at.In(loc).Month(), 1, 0, 0, 0, 0, loc),
			MonthReset:        time.Date(at.In(loc).Year(), at.In(loc).Month(), 1, 0, 0, 0, 0, loc).AddDate(0, 1, 0),
		})
		if err != nil {
			t.Fatalf("reserve %s: %v", execID, err)
		}
	}

	// Previous month settled usage must be excluded from current month totals.
	reserve("prev-1", "alice", prevMonth, quotameter.Amount(99*quotameter.Scale))
	if err := store.FinishArk(context.Background(), quotameter.AttemptSnapshot{
		ExecutionID: "prev-1", AttemptID: "a1", Provider: "ark-agent-plan", AccountID: "acct-1", ClientID: "alice",
		Unit: "AFP", Charged: quotameter.Amount(99 * quotameter.Scale), Usage: &quotameter.Usage{Model: "doubao-seed-2.1-pro"}, AdmittedAt: prevMonth, UpdatedAt: prevMonth, State: "settled",
	}); err != nil {
		t.Fatalf("finish prev-1: %v", err)
	}

	// Current month: alice settled 12.5 + pending 3, bob in_flight 7.
	reserve("cur-alice-1", "alice", now.Add(-2*time.Hour), quotameter.Amount(20*quotameter.Scale))
	if err := store.FinishArk(context.Background(), quotameter.AttemptSnapshot{
		ExecutionID: "cur-alice-1", AttemptID: "a1", Provider: "ark-agent-plan", AccountID: "acct-1", ClientID: "alice",
		Unit: "AFP", Charged: quotameter.Amount(125 * quotameter.Scale / 10), Usage: &quotameter.Usage{Model: "doubao-seed-2.1-pro"}, AdmittedAt: now.Add(-2 * time.Hour), UpdatedAt: now.Add(-time.Hour), State: "settled",
	}); err != nil {
		t.Fatalf("finish cur-alice-1: %v", err)
	}
	reserve("cur-alice-2", "alice", now.Add(-30*time.Minute), quotameter.Amount(3*quotameter.Scale))
	if err := store.FinishArk(context.Background(), quotameter.AttemptSnapshot{
		ExecutionID: "cur-alice-2", AttemptID: "a1", Provider: "ark-agent-plan", AccountID: "acct-1", ClientID: "alice",
		Unit: "AFP", Reserved: quotameter.Amount(3 * quotameter.Scale), Usage: &quotameter.Usage{Model: "doubao-seed-2.1-pro"}, AdmittedAt: now.Add(-30 * time.Minute), UpdatedAt: now.Add(-15 * time.Minute), State: "pending",
	}); err != nil {
		t.Fatalf("finish cur-alice-2: %v", err)
	}
	reserve("cur-bob-1", "bob", now.Add(-10*time.Minute), quotameter.Amount(7*quotameter.Scale))

	summary, err := store.ArkMonthlyUsage(context.Background(), "acct-1", now)
	if err != nil {
		t.Fatalf("ArkMonthlyUsage: %v", err)
	}
	if !summary.MonthStart.Equal(monthStart) || !summary.MonthReset.Equal(monthStart.AddDate(0, 1, 0)) {
		t.Fatalf("unexpected month bounds: start=%v reset=%v", summary.MonthStart, summary.MonthReset)
	}
	if summary.Total.Used.String() != "12.5" || summary.Total.Pending.String() != "10" {
		t.Fatalf("unexpected total usage: %+v", summary.Total)
	}
	if summary.Clients["alice"].Used.String() != "12.5" || summary.Clients["alice"].Pending.String() != "3" {
		t.Fatalf("unexpected alice usage: %+v", summary.Clients["alice"])
	}
	if summary.Clients["bob"].Used != 0 || summary.Clients["bob"].Pending.String() != "7" {
		t.Fatalf("unexpected bob usage: %+v", summary.Clients["bob"])
	}
}
