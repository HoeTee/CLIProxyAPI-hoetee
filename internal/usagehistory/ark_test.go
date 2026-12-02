package usagehistory

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestArkSettlementRejectsStaleAndRepeatedObservations(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	at := time.Now()
	amount := quotameter.Amount(60 * quotameter.Scale)
	reservation := arkplan.Reservation{Billing: quotameter.AttemptSnapshot{
		ExecutionID: "one-execution", AttemptID: "first", Provider: "ark-fixture", AccountID: "account", ClientID: "alice",
		ContractVersion: quotameter.ContractVersion, State: "pending", Unit: "AFP", AdmittedAt: at, DispatchAt: at, UpdatedAt: at,
		Reserved: amount, Usage: &quotameter.Usage{Model: arkplan.Model},
	}}
	if err := store.ReserveArk(ctx, reservation); err != nil {
		t.Fatal(err)
	}
	first := reservation.Billing
	first.State = "released"
	if err := store.FinishArk(ctx, first); err != nil {
		t.Fatal(err)
	}
	reservation.Billing.AttemptID = "second"
	if err := store.ReserveArk(ctx, reservation); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishArk(ctx, first); err != nil {
		t.Fatal(err)
	}
	success := reservation.Billing
	success.State, success.Charged, success.Reserved = "settled", amount, 0
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if err := store.FinishArk(ctx, success); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	rows, err := store.Requests(ctx, Filter{From: at.Add(-time.Second), To: at.Add(time.Second), Provider: "ark-fixture", Limit: 10})
	if err != nil || len(rows.Rows) != 1 || len(rows.Rows[0].Billing) != 1 || rows.Rows[0].Billing[0].Charged != amount {
		t.Fatalf("unexpected duplicate settlement: %+v, %v", rows, err)
	}
}
