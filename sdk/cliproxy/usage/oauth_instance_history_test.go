package usage

import (
	"context"
	"testing"
	"time"
)

type oauthInstanceHistoryRecorder struct {
	result HistoryResult
	tokens Record
}

func (r *oauthInstanceHistoryRecorder) RecordRequest(result HistoryResult) { r.result = result }
func (r *oauthInstanceHistoryRecorder) RecordTokens(_ string, _ time.Time, record Record) {
	r.tokens = record
}

func TestOAuthInstanceHistoryKeepsExecutorAccountingProtocol(t *testing.T) {
	r := &oauthInstanceHistoryRecorder{}
	ctx, request := BeginHistoryRequest(context.Background(), r, HistoryResult{ID: "request", ClientID: "member", Provider: "claude", At: time.Now()})
	ctx = WithHistoryProviderInstance(ctx, "oauth-claude-fixture")
	ObserveHistoryProvider(ctx, "claude")
	record := Record{Provider: "claude", Detail: Detail{InputTokens: 3, OutputTokens: 2}}
	observeHistoryTokens(ctx, record)
	request.Complete("success", 200)
	if r.result.Provider != "oauth-claude-fixture" || r.tokens.Provider != "oauth-claude-fixture" || record.Provider != "claude" {
		t.Fatal("history instance scope leaked into executor accounting or failed to isolate history")
	}
}
