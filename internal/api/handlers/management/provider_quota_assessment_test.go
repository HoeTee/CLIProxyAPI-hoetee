package management

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

func decodeQuotaAssessment(t *testing.T, response map[string]json.RawMessage) config.QuotaAssessment {
	t.Helper()
	var assessment config.QuotaAssessment
	if err := json.Unmarshal(response["assessment"], &assessment); err != nil {
		t.Fatalf("response did not include an assessment: %v", err)
	}
	return assessment
}

func TestQuotaSetupSavesOvercommitAndReportsEffectiveLimits(t *testing.T) {
	h, router, path, reset := quotaSetupFixture(t)
	body := setupBody(t, router)
	body["limits"] = map[string]string{"five-hour-points": "29000", "weekly-points": "91000"}
	h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
		return QuotaRuntimeState{}, errors.New("runtime inspection failed after persistence")
	})
	response := setupRequest(t, router, "setup", body, http.StatusOK)
	assessment := decodeQuotaAssessment(t, response)
	if string(response["saved"]) != "true" || string(response["saved_revision"]) == `""` ||
		string(response["applied_revision"]) != `""` || string(response["active"]) != "false" {
		t.Fatalf("runtime inspection failure obscured durable save: %s", response)
	}
	if !assessment.UpstreamVerified || len(assessment.Warnings) != 2 ||
		assessment.Warnings[0].Code != "quota.local_exceeds_upstream" || assessment.Warnings[0].Excess.String() != "1000" ||
		assessment.Dimensions[0].EffectiveLimit == nil || assessment.Dimensions[0].EffectiveLimit.String() != "28000" {
		t.Fatalf("missing verified-capacity warning: %+v", assessment)
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	policy, errPolicy := loaded.QuotaPolicy("glm-coding-plan")
	if errPolicy != nil || policy.FiveHourPoints.String() != "29000" || policy.WeeklyPoints.String() != "91000" {
		t.Fatalf("restart lost the configured local ceilings: %+v, %v", policy, errPolicy)
	}
	five, weekly := quotameter.Amount(28000*quotameter.Scale), quotameter.Amount(90000*quotameter.Scale)
	h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
		return QuotaRuntimeState{Upstream: helps.ManagedUpstreamState{
			Provider: "glm-coding-plan", AccountID: policy.AccountID, PoolID: policy.PoolID,
			Source: "isolated-test-adapter", ObservedAt: time.Now(), WeeklyReset: reset,
			FiveHourCapacity: &five, WeeklyCapacity: &weekly,
		}}, nil
	})
	out := policyCall(t, router, http.MethodGet, "/policies/glm-coding-plan", "", http.StatusOK)
	if got := decodeQuotaAssessment(t, out); !reflect.DeepEqual(got, assessment) {
		t.Fatalf("read did not retain warnings: %+v, want %+v", got, assessment)
	}
	revision := policyRevision(t, router, "glm-coding-plan")
	out = policyCall(t, router, http.MethodPatch, "/policies/glm-coding-plan", `{"expected_revision":"`+revision+`","clients":[{"id":"owner","policy":{"five-hour-points":"30000","weekly-points":"91000"}}]}`, http.StatusOK)
	got := decodeQuotaAssessment(t, out)
	seen := make(map[string]string)
	for _, warning := range got.Warnings {
		if warning.Dimension == "five-hour-points" {
			seen[warning.Code] = warning.Excess.String()
		}
	}
	want := map[string]string{"quota.allocations_exceed_local": "1000", "quota.local_exceeds_upstream": "1000", "quota.allocations_exceed_upstream": "2000"}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("missing simultaneous advisory comparisons: %+v", got)
	}
}

func TestQuotaBulkSaveRejectsEntireInvalidBatchAndStaleRevision(t *testing.T) {
	h, router, path := quotaPolicyFixture(t)
	revision := policyRevision(t, router, "codex")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	batch := func(second string, status int) map[string]json.RawMessage {
		return policyCall(t, router, http.MethodPatch, "/policies/codex",
			`{"expected_revision":"`+revision+`","clients":[{"id":"alice","policy":{"weekly-credits":"8"}},`+second+`]}`, status)
	}
	for _, test := range []struct {
		second, code string
		status       int
	}{
		{`{"id":"alice","policy":{"weekly-credits":"9"}}`, "quota.duplicate_client", http.StatusBadRequest},
		{`{"id":"missing","policy":{"weekly-credits":"9"}}`, "quota.unknown_client", http.StatusNotFound},
		{`{"id":"zero","policy":{"weekly-credits":"0.1000000001"}}`, "quota.invalid_allocation", http.StatusBadRequest},
		{`{"id":"zero","policy":{"weekly-credits":"9223372036.854775807"}}`, "quota.invalid_allocation", http.StatusBadRequest},
	} {
		out := batch(test.second, test.status)
		if string(out["code"]) != `"`+test.code+`"` {
			t.Fatalf("wrong error code for %s: %s", test.second, out["code"])
		}
		after, errRead := os.ReadFile(path)
		if errRead != nil || string(after) != string(before) || policyRevision(t, router, "codex") != revision {
			t.Fatalf("part of an invalid batch was persisted: %v", errRead)
		}
	}
	reloads := 0
	h.SetConfigReloadHook(func(context.Context, *config.Config) { reloads++ })
	h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
		return QuotaRuntimeState{}, errors.New("runtime inspection failed")
	})
	second := `{"id":"zero","policy":{"weekly-credits":"3.000000001"}}`
	out := batch(second, http.StatusOK)
	if string(out["saved"]) != "true" || string(out["applied_revision"]) != `""` || reloads != 1 {
		t.Fatalf("wrong durable save status or reload count %d: %s", reloads, out)
	}
	out = batch(second, http.StatusConflict)
	if string(out["code"]) != `"quota.revision_conflict"` || reloads != 1 {
		t.Fatalf("stale batch did not stop before saving: %s", out)
	}
	loaded, err := config.LoadConfig(path)
	if err != nil || loaded.Clients[0].Quotas.Codex.WeeklyCredits.String() != "8" ||
		loaded.Clients[2].Quotas.Codex.WeeklyCredits.String() != "3.000000001" ||
		loaded.Clients[1].Quotas.Codex.WeeklyCredits.String() != "6" {
		t.Fatalf("saved batch did not survive reload: %v", err)
	}
}

func TestQuotaAssessmentSuppressesUntrustedUpstreamComparisons(t *testing.T) {
	h, router, _, reset := quotaSetupFixture(t)
	setupRequest(t, router, "setup", setupBody(t, router), http.StatusOK)
	policy, err := h.cfg.QuotaPolicy("glm-coding-plan")
	if err != nil {
		t.Fatal(err)
	}
	capacity := quotameter.Amount(10 * quotameter.Scale)
	now := time.Now()
	for _, test := range []struct {
		name string
		edit func(*helps.ManagedUpstreamState)
	}{
		{"wrong account", func(s *helps.ManagedUpstreamState) { s.AccountID = "other-account" }},
		{"wrong pool", func(s *helps.ManagedUpstreamState) { s.PoolID = "other-pool" }},
		{"wrong provider", func(s *helps.ManagedUpstreamState) { s.Provider = "codex" }},
		{"expired snapshot", func(s *helps.ManagedUpstreamState) { s.ObservedAt = now.Add(-2 * time.Minute) }},
		{"expired reset", func(s *helps.ManagedUpstreamState) { s.WeeklyReset = now.Add(-time.Minute) }},
		{"missing source", func(s *helps.ManagedUpstreamState) { s.Source = "" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := helps.ManagedUpstreamState{Provider: "glm-coding-plan", AccountID: policy.AccountID, PoolID: policy.PoolID,
				Source: "isolated-test-adapter", ObservedAt: now, WeeklyReset: reset,
				FiveHourCapacity: &capacity, WeeklyCapacity: &capacity}
			test.edit(&state)
			h.SetQuotaPolicyState(func(context.Context, string, *config.Config) (QuotaRuntimeState, error) {
				return QuotaRuntimeState{Upstream: state}, nil
			})
			out := policyCall(t, router, http.MethodGet, "/policies/glm-coding-plan", "", http.StatusOK)
			got := decodeQuotaAssessment(t, out)
			if got.UpstreamVerified || len(got.Warnings) != 0 || got.Dimensions[0].EffectiveLimit != nil || got.Dimensions[0].UpstreamCapacity != nil {
				t.Fatalf("untrusted snapshot enabled capacity comparison: %+v", got)
			}
		})
	}
}
