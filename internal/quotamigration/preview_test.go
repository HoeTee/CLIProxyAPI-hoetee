package quotamigration

import (
	"strings"
	"testing"
	"time"
)

func TestPreviewRetainsExactLegacyMoneyAndNeverAutoActivates(t *testing.T) {
	opts := Options{Provider: "deepseek", AccountID: "a", PoolID: "p", AsOf: time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)}
	r, err := Preview(strings.NewReader("{\"client_id\":\"user\",\"time\":\"2026-11-16T00:00:00Z\",\"cost_cny\":0.000000001}\n"), opts)
	if err != nil || len(r.Clients) != 1 || r.Clients[0].LegacyCNY != 1 || r.CanAutoApply || !r.RequiresOperatorReview || len(r.SourceSHA256) != 64 {
		t.Fatalf("incorrect preview: %+v err %v", r, err)
	}
}

func TestGLMWeeklyCutoverDoesNotEraseFiveHourLiability(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	opts := Options{Provider: "glm-coding-plan", AccountID: "a", PoolID: "p", AsOf: at, LastPossibleBill: at.Add(-time.Hour), CutoverAt: at, Drained: true}
	r, err := Preview(strings.NewReader(`{"client":"user","at":"2026-11-16T11:00:00Z","estimated_points":1.5}`), opts)
	if err != nil || len(r.Clients) != 1 || r.Clients[0].RecentGLMEvents != 1 || r.EarliestSafeGLMCutover == nil || !r.EarliestSafeGLMCutover.Equal(at.Add(4*time.Hour)) || len(r.Unverifiable) < 2 {
		t.Fatalf("unsafe cutover: %+v err %v", r, err)
	}
}
