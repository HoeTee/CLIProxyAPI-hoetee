package api

import (
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestGLMQuotaViewCarriesOldReservationsWithoutOldCharges(t *testing.T) {
	server, path := nativeAPIFixture(t, "glm-coding-plan", "glm-5.3", "http://127.0.0.1:1")
	configured, err := server.cfg.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-8 * 24 * time.Hour)
	policy := quotameter.Policy{Provider: "glm-coding-plan", Unit: "points", AccountID: configured.AccountID, PoolID: configured.PoolID,
		CycleStart: at.Add(-time.Hour), Weekly: configured.WeeklyPoints, FiveHour: configured.FiveHourPoints,
		ClientWeekly: configured.WeeklyPoints, ClientFiveHour: configured.FiveHourPoints, Reserve: configured.Reservation,
		Rates: quotameter.Rates{Provider: "glm-coding-plan", Version: quotameter.CurrentRateVersion, DispatchAt: at}}
	if errFreeze := policy.Rates.Freeze(); errFreeze != nil {
		t.Fatal(errFreeze)
	}
	journal, errOpen := quotameter.Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	defer func() { _ = journal.Close() }()
	zero, one := int64(0), int64(1)
	for _, id := range []string{"old-settled", "old-pending"} {
		if errAdmit := journal.Admit(quotameter.AttemptSnapshot{AttemptID: id, ExecutionID: id, ClientID: "native-api-user", Policy: policy}, at); errAdmit != nil {
			t.Fatal(errAdmit)
		}
		if errDispatch := journal.Dispatch(id, at); errDispatch != nil {
			t.Fatal(errDispatch)
		}
		if id == "old-settled" {
			if errSettle := journal.Settle(id, quotameter.Usage{Model: "glm-5.3", Input: &zero, Cached: &zero, Output: &one,
				Complete: true, ToolsComplete: true, EventID: id + ":usage", Mode: "cumulative", Revision: 1}, at); errSettle != nil {
				t.Fatal(errSettle)
			}
		} else if errPending := journal.Pending(id, "upstream attempt ended without complete billable usage", at); errPending != nil {
			t.Fatal(errPending)
		}
	}
	if errClose := journal.Close(); errClose != nil {
		t.Fatal(errClose)
	}
	view, errView := helps.ReadManagedQuotaState("glm-coding-plan", server.cfg)
	if errView != nil {
		t.Fatal(errView)
	}
	if !view.Applied {
		t.Fatalf("fixture quota state was unavailable: %s", view.Reason)
	}
	shared := view.Summary.(map[string]helps.QuotaWindowView)
	individual := view.Clients["native-api-user"].(map[string]helps.QuotaWindowView)
	for _, rows := range []map[string]helps.QuotaWindowView{shared, individual} {
		for _, key := range []string{"weekly-points", "five-hour-points"} {
			row := rows[key]
			if row.Used != 0 || row.Reserved.String() != "0.01" || row.Pending.String() != "0.01" || row.PendingAttempts != 1 || row.Remaining.String() != "0.09" {
				t.Fatalf("%s did not reflect surviving reserve without expired charge: %+v", key, row)
			}
		}
	}
}
