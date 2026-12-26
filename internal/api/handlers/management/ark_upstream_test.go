package management

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/usagehistory"
)

type arkMonthlyReaderStub struct {
	err error
}

func (r arkMonthlyReaderStub) ArkMonthlyUsage(context.Context, string, time.Time) (usagehistory.ArkAccountMonthlyUsage, error) {
	return usagehistory.ArkAccountMonthlyUsage{}, r.err
}

func TestArkMonthlyUsageAvailability(t *testing.T) {
	cfg := &config.Config{ArkRuntime: func() *arkplan.Runtime { return &arkplan.Runtime{} }}
	for _, entry := range []config.OpenAICompatibility{
		{Protocol: arkplan.Protocol, ArkPlan: &arkplan.Settings{AccountID: "plan"}},
		{Protocol: arkplan.EmbeddingProtocol, ArkPAYG: &arkplan.EmbeddingPAYGSettings{AccountID: "payg"}},
	} {
		for _, tc := range []struct {
			name        string
			reader      arkUsageReader
			unavailable bool
		}{
			{"empty", arkMonthlyReaderStub{}, false},
			{"failed", arkMonthlyReaderStub{errors.New("ledger unavailable")}, true},
			{"missing", nil, true},
		} {
			t.Run(entry.Protocol+"/"+tc.name, func(t *testing.T) {
				h := &Handler{}
				h.SetArkUsageReader(tc.reader)
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
				h.arkStatus(c, cfg, &entry, nil)
				var status struct {
					Unavailable bool                                 `json:"monthly_usage_unavailable"`
					Usage       *usagehistory.ArkAccountMonthlyUsage `json:"monthly_usage"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
					t.Fatal(err)
				}
				if w.Code != http.StatusOK || status.Unavailable != tc.unavailable || (status.Usage == nil) != tc.unavailable {
					t.Fatalf("unexpected usage availability: %d %s", w.Code, w.Body)
				}
				if status.Usage != nil && status.Usage.Total != (usagehistory.ArkUsageSummary{}) {
					t.Fatalf("expected zero usage, got %+v", status.Usage.Total)
				}
			})
		}
	}
}
