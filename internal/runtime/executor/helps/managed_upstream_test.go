package helps

import (
	"net/http"
	"testing"
	"time"
)

func TestManagedCodexWeeklyWindowUsesDurationAndPreservesRestriction(t *testing.T) {
	at := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	h := make(http.Header)
	h.Set("X-Codex-Primary-Window-Minutes", "10080")
	h.Set("X-Codex-Primary-Used-Percent", "12.25")
	h.Set("X-Codex-Primary-Reset-After-Seconds", "604800")
	h.Set("X-Codex-Secondary-Window-Minutes", "300")
	h.Set("X-Codex-Secondary-Used-Percent", "100")
	state, err := parseManagedCodexHeaders(h, ManagedUpstreamState{ObservedAt: at})
	if err != nil || state.UsedPercent != 13 || state.WeeklyUsedPercent != "12.25" || !state.WeeklyReset.Equal(at.Add(7*24*time.Hour)) || state.Allowed {
		t.Fatalf("wrong window or restriction: %+v error %v", state, err)
	}
	h.Del("X-Codex-Primary-Window-Minutes")
	if _, err := parseManagedCodexHeaders(h, ManagedUpstreamState{ObservedAt: at}); err == nil {
		t.Fatal("short window was mistaken for weekly")
	}
}

func TestManagedGLMStatusNeedsBothVerifiedWindowsAndReset(t *testing.T) {
	at := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	raw := []byte(`{"code":200,"success":true,"data":{"limits":[{"type":"CREDIT_LIMIT","unit":3,"number":5,"usage":28000,"remaining":27000},{"type":"CREDIT_LIMIT","unit":6,"number":1,"usage":140000,"remaining":139000,"nextResetTime":1795410000000}]}}`)
	state, err := parseManagedGLMPlan(raw, ManagedUpstreamState{ObservedAt: at})
	if err != nil || !state.Allowed || state.WeeklyCapacity == nil || state.WeeklyCapacity.String() != "140000" || state.Remaining == nil || state.Remaining.String() != "27000" {
		t.Fatalf("wrong GLM state: %+v error %v", state, err)
	}
	if _, err := parseManagedGLMPlan([]byte(`{"code":200,"success":true,"data":{"limits":[]}}`), ManagedUpstreamState{ObservedAt: at}); err == nil {
		t.Fatal("missing windows passed")
	}
}

func TestManagedDeepSeekBalanceRetainsExactSubCentAmount(t *testing.T) {
	state, err := parseManagedDeepSeekBalance([]byte(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"0.000000001"}]}`), ManagedUpstreamState{})
	if err != nil || !state.Allowed || state.Remaining == nil || state.Remaining.String() != "0.000000001" {
		t.Fatalf("lost exact balance: %+v error %v", state, err)
	}
	for _, raw := range []string{`{}`, `{"is_available":true,"balance_infos":[]}`, `{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"NaN"}]}`} {
		if _, err := parseManagedDeepSeekBalance([]byte(raw), ManagedUpstreamState{}); err == nil {
			t.Fatal("unverified balance accepted")
		}
	}
}
