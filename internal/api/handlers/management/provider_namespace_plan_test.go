package management

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

func registerPlanNamespaceFixture(t *testing.T, h *Handler, id, account string) {
	t.Helper()
	auth := &coreauth.Auth{ID: id, Provider: "codex", Status: coreauth.StatusActive,
		Attributes: map[string]string{"connection_type": codex.PlanConnectionType, "quota_account_id": account},
		Metadata:   map[string]any{"type": codex.PlanConnectionType}}
	if _, err := h.authManager.Register(coreauth.WithSkipPersist(context.Background()), auth); err != nil {
		t.Fatal(err)
	}
	registry.GetGlobalRegistry().RegisterClient(id, "codex", []*registry.ModelInfo{{ID: "gpt-6.2-sol"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
}

func TestBusinessPrefixAndProviderCreationIgnoreUnboundProtectedPlans(t *testing.T) {
	h, router := namedCodexFixture(t)
	namedBudget(t, router, "codex", "personal-oauth", "10")
	namedChange(t, router, http.MethodPatch, "/policies/codex", map[string]any{"clients": []any{map[string]any{"id": "owner", "policy": map[string]string{"weekly-credits": "7"}}}}, http.StatusOK)
	before, _ := h.cfg.QuotaPolicy("codex")
	clients := h.cfg.CloneForRuntime().Clients
	registry.GetGlobalRegistry().RegisterClient("personal-oauth", "codex", []*registry.ModelInfo{{ID: "gpt-6.2-sol"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient("personal-oauth") })
	registerPlanNamespaceFixture(t, h, "plan:stale-personal", "stale-personal-subject")
	registerPlanNamespaceFixture(t, h, "plan:stale-business", "stale-business-subject")
	router.PATCH("/auth-files/fields", h.PatchAuthFileFields)
	policyCall(t, router, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","prefix":"insider"}`, http.StatusOK)
	provider := namedCreate(t, router, "business-oauth", "Insider Codex")
	namedBudget(t, router, provider.ID, "business-oauth", "20")
	after, _ := h.cfg.QuotaPolicy("codex")
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(clients, h.cfg.Clients) {
		t.Fatal("creating Business provider changed the existing Personal quota policy or allocations")
	}
	pools, errPools := h.cfg.CodexPools()
	if errPools != nil || len(pools) != 1 || pools[provider.ID].WeeklyCredits.String() != "20" {
		t.Fatal("Business provider did not receive its independent budget")
	}
	business, _ := h.authManager.GetByID("business-oauth")
	personal, _ := h.authManager.GetByID("personal-oauth")
	if business.Prefix != "insider" || personal.Prefix != "" || provider.ConnectionID != business.ID {
		t.Fatal("Business provider prefix or source was not preserved independently")
	}
	for _, row := range h.providerNamespaceRows(h.cfg, nil) {
		if strings.HasPrefix(row.ID, "oauth:plan:") {
			t.Fatal("unbound protected Plan occupied a managed OAuth provider namespace")
		}
	}
}

func TestProtectedPlanNamespaceRemainsReservedWhenBoundOrUnmanaged(t *testing.T) {
	for _, managed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unmanaged", true: "bound"}[managed], func(t *testing.T) {
			h, router := namedCodexFixture(t)
			if managed {
				namedBudget(t, router, "codex", "personal-oauth", "10")
				policy, _ := h.cfg.QuotaPolicy("codex")
				policy.AccountID = "selected-plan-subject"
				if err := quotaSetupSetPolicy(h.cfg, "codex-key-quota", policy); err != nil {
					t.Fatal(err)
				}
			}
			registerPlanNamespaceFixture(t, h, "plan:selected", "selected-plan-subject")
			rows := h.providerNamespaceRows(h.cfg, nil)
			found := false
			for _, row := range rows {
				for _, model := range row.Models {
					found = found || model == "gpt-6.2-sol"
				}
			}
			if !found {
				t.Fatal("routable protected Plan lost its public model namespace")
			}
			business, _ := h.authManager.GetByID("business-oauth")
			business.Prefix = "other"
			if _, err := h.authManager.Update(context.Background(), business); err != nil {
				t.Fatal(err)
			}
			registry.GetGlobalRegistry().RegisterClient(business.ID, "codex", []*registry.ModelInfo{{ID: "other-gpt-6.2-sol"}})
			t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(business.ID) })
			router.PATCH("/auth-files/fields", h.PatchAuthFileFields)
			policyCall(t, router, http.MethodPatch, "/auth-files/fields", `{"name":"business-oauth","prefix":""}`, http.StatusConflict)
			saved, _ := h.authManager.GetByID(business.ID)
			if saved.Prefix != "other" {
				t.Fatal("rejected collision changed the saved Business prefix")
			}
		})
	}
}
