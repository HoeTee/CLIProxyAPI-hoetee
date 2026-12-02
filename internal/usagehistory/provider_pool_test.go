package usagehistory

import (
	"context"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
	"path/filepath"
	"testing"
	"time"
)

func TestProviderPoolHistoryKeepsOtherPoolOutOfRowsAndBilling(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	at := time.Now().UTC()
	for _, pool := range []string{"pool-one", "pool-two"} {
		store.RecordRequest(usage.HistoryResult{ID: pool, At: at, ClientID: "member", Provider: "openai-compatible-renamed", Model: "public-model", Outcome: "succeeded", StatusCode: 200})
		a := usage.BillingSnapshot{ContractVersion: quotameter.ContractVersion, Sequence: 1, AttemptID: pool, ExecutionID: pool, Provider: "glm-coding-plan", PoolID: pool, AccountID: pool, ClientID: "member", Unit: "points", State: "settled", Charged: quotameter.Amount(quotameter.Scale), AdmittedAt: at, DispatchAt: at, BillingAt: at}
		if err := store.RecordBilling(a); err != nil {
			t.Fatal(err)
		}
	}
	filter := Filter{From: at.Add(-time.Second), To: at.Add(time.Second), PoolID: "pool-one", Provider: "openai-compatible-renamed", Bucket: "hour", Limit: 50}
	rows, err := store.Requests(context.Background(), filter)
	if err != nil || rows.Total != 1 || len(rows.Rows) != 1 || rows.Rows[0].RequestID != "pool-one" || len(rows.Rows[0].Billing) != 1 || rows.Rows[0].Billing[0].PoolID != "pool-one" {
		t.Fatalf("pool rows leaked: %+v error %v", rows, err)
	}
	summary, err := store.Summary(context.Background(), filter)
	if err != nil || len(summary.Billing) != 1 || summary.Billing[0].Charged != quotameter.Amount(quotameter.Scale) {
		t.Fatalf("pool billing mixed: %+v error %v", summary.Billing, err)
	}
}
