package usagehistory

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func TestBoardScopeKeepsOtherPoolsOutOfFactsAndBilling(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "usage.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	at := time.Now().UTC()
	for _, event := range []struct {
		id    string
		pools []string
	}{
		{"enabled", []string{"enabled-pool"}},
		{"disabled", []string{"disabled-pool"}},
		{"ambiguous", []string{"enabled-pool", "disabled-pool"}},
		{"unattributed", nil},
	} {
		res := usage.HistoryResult{ID: event.id, At: at, Provider: "codex", ClientID: "member", Outcome: "succeeded"}
		s.RecordRequestStart(usage.HistoryStart{Result: res, Identity: &usage.RequestIdentity{TenantID: event.id}})
		s.RecordRequest(res)
		s.RecordTokens(event.id, at, usage.Record{Provider: "codex", Detail: usage.Detail{InputTokens: 7}})
		for _, pool := range event.pools {
			snapshot := usage.BillingSnapshot{ContractVersion: quotameter.ContractVersion, Sequence: 1,
				AttemptID: event.id + pool, ExecutionID: event.id, Provider: "codex", PoolID: pool,
				AccountID: pool, ClientID: "member", Unit: "credits", State: "settled",
				Charged: quotameter.Amount(quotameter.Scale), AdmittedAt: at, DispatchAt: at, BillingAt: at}
			if err := s.RecordBilling(snapshot); err != nil {
				t.Fatal(err)
			}
		}
	}
	f := Filter{From: at.Add(-time.Second), To: at.Add(time.Second), Limit: 50, BoardProviders: []BoardProviderScope{
		{Provider: "codex-enabled", Protocol: "codex", PoolID: "enabled-pool"},
	}}
	rows, err := s.Requests(t.Context(), f)
	if err != nil || rows.Total != 1 || rows.Rows[0].RequestID != "enabled" || len(rows.Rows[0].Billing) != 1 || rows.Rows[0].Billing[0].PoolID != "enabled-pool" {
		t.Fatalf("board rows included disabled or ambiguous pools: %+v, %v", rows, err)
	}
	summary, err := s.Summary(t.Context(), f)
	if err != nil || summary.Totals.Calls != 1 || summary.Totals.InputTokens == nil ||
		*summary.Totals.InputTokens != 7 || len(summary.Billing) != 1 || summary.Billing[0].Charged != quotameter.Amount(quotameter.Scale) ||
		len(summary.TenantClients) != 1 || summary.TenantClients[0].ChargedByUnit["credits"] != quotameter.Amount(quotameter.Scale) ||
		len(summary.Timeline) != 1 || summary.Timeline[0].ChargedByUnit["credits"] != quotameter.Amount(quotameter.Scale) {
		t.Fatalf("board aggregate included excluded pool facts: %+v, %v", summary, err)
	}
	active, err := s.ActiveTenants(t.Context(), f, []string{"enabled", "disabled", "ambiguous", "unattributed"})
	if err != nil || !slices.Equal(active, []string{"enabled"}) {
		t.Fatalf("board activity included excluded pool facts: %v, %v", active, err)
	}
	f.BoardProviders = []BoardProviderScope{}
	summary, err = s.Summary(t.Context(), f)
	if err != nil || summary.Totals.Calls != 0 || len(summary.Billing) != 0 || len(summary.TenantClients) != 0 || len(summary.Timeline) != 0 {
		t.Fatalf("empty board scope was not empty: %+v, %v", summary, err)
	}
}

func TestTenantActivityMatchesCountedRequests(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "usage.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	at := time.Now().UTC()
	for _, event := range []struct {
		id, provider, outcome string
		when                  time.Time
	}{
		{"included", "glm-coding-plan", "rejected", at},
		{"imported", "glm-coding-plan", "imported", at},
		{"unattributed", "glm-coding-plan", "succeeded", at},
		{"other-provider", "codex", "succeeded", at},
		{"outside-window", "glm-coding-plan", "succeeded", at.Add(-time.Hour)},
	} {
		res := usage.HistoryResult{ID: event.id, At: event.when, Provider: event.provider, ClientID: event.id, Outcome: event.outcome}
		if event.id != "unattributed" {
			s.RecordRequestStart(usage.HistoryStart{Result: res, Identity: &usage.RequestIdentity{TenantID: event.id}})
		}
		s.RecordRequest(res)
		s.RecordTokens(event.id, event.when, usage.Record{Provider: "glm-coding-plan", Detail: usage.Detail{InputTokens: 1}})
	}
	f := Filter{From: at.Add(-time.Minute), To: at.Add(time.Minute), Provider: "glm-coding-plan"}
	allowed := []string{"included", "imported", "unattributed", "other-provider", "outside-window"}
	active, err := s.ActiveTenants(t.Context(), f, allowed)
	if err != nil || !slices.Equal(active, []string{"included"}) {
		t.Fatalf("active tenants = %v, want included: %v", active, err)
	}
	active, err = s.ActiveTenants(t.Context(), f, allowed[1:])
	if err != nil || len(active) != 0 {
		t.Fatalf("active tenants outside scope = %v, %v", active, err)
	}
}
