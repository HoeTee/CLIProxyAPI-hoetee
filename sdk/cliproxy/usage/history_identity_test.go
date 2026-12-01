package usage

import (
	"context"
	"testing"
	"time"
)

type identityTestRecorder struct {
	starts  []HistoryStart
	results []HistoryResult
}

func (r *identityTestRecorder) RecordRequestStart(v HistoryStart)    { r.starts = append(r.starts, v) }
func (r *identityTestRecorder) RecordRequest(v HistoryResult)        { r.results = append(r.results, v) }
func (*identityTestRecorder) RecordTokens(string, time.Time, Record) {}

func TestHistoryIdentityIsCopiedOnceBeforeCompletion(t *testing.T) {
	recorder := &identityTestRecorder{}
	identity := &RequestIdentity{TenantID: "a", TenantName: "A", UserName: "Alice"}
	ctx, request := BeginHistoryRequestWithIdentity(context.Background(), recorder, HistoryResult{ID: "one", ClientID: "u"}, identity)
	identity.TenantID = "b"
	_, nested := BeginHistoryRequestWithIdentity(ctx, recorder, HistoryResult{ID: "two", ClientID: "u"}, identity)
	if nested != nil || len(recorder.starts) != 1 || len(recorder.results) != 0 || recorder.starts[0].Identity.TenantID != "a" {
		t.Fatal("start was duplicated, completed early, or shared mutable identity")
	}
	request.Complete("succeeded", 200)
	request.Complete("failed", 500)
	if len(recorder.results) != 1 || recorder.results[0].Outcome != "succeeded" {
		t.Fatal("identity capture changed completion deduplication")
	}
	BeginHistoryRequest(context.Background(), recorder, HistoryResult{ID: "legacy", ClientID: "u"})
	if len(recorder.starts) != 2 || recorder.starts[1].Identity != nil {
		t.Fatal("legacy start must be explicitly unknown")
	}
}
