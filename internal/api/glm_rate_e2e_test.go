package api

import (
	"bytes"
	"context"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/glmrates"
	"github.com/router-for-me/CLIProxyAPI/v7/internal/runtime/executor/helps"
)

type glmDocumentFixture struct {
	body string
}

func (f glmDocumentFixture) Do(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/markdown"}},
		Body: io.NopCloser(strings.NewReader(f.body)), Request: r}, nil
}

func TestGLMDocumentRatesGateHTTPAndPreserveCommittedCharges(t *testing.T) {
	document, err := os.ReadFile(filepath.Join("..", "glmrates", "testdata", "official-overview.md"))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"glm-5.4","choices":[{"message":{"role":"assistant","content":"fixture response"}}],"usage":{"prompt_tokens":10,"prompt_tokens_details":{"cached_tokens":4},"completion_tokens":2}}`)
	}))
	defer upstream.Close()
	server, ledger := nativeAPIFixture(t, "glm-coding-plan", "glm-5.4", upstream.URL)
	request := []byte(`{"model":"glm-5.4","messages":[{"role":"user","content":"hi"}]}`)
	before := nativeAPIRequest(server, request)
	if before.Code < http.StatusBadRequest || calls.Load() != 0 {
		t.Fatalf("model without a verified rate reached upstream: status=%d calls=%d", before.Code, calls.Load())
	}
	if _, err = server.glmRateStore.Sync(context.Background(), glmDocumentFixture{body: string(document)}); err != nil {
		t.Fatal(err)
	}
	first := nativeAPIRequest(server, request)
	if first.Code != http.StatusOK || calls.Load() != 1 {
		t.Fatalf("synced model failed: status=%d calls=%d body=%s", first.Code, calls.Load(), first.Body.String())
	}
	committed := nativeAPILastAttempt(t, ledger)
	price := committed.Policy.Rates.Catalog["glm-5.4:standard"]
	if committed.State != "settled" || price.Input != "4.6" || price.Cached != "1.1" || price.Output != "16" || price.Divisor != 10000 {
		t.Fatalf("official rate was not frozen at dispatch: %+v", committed)
	}
	expected := "0.0064"
	if multiplier, ok := new(big.Rat).SetString(price.Multiplier); ok && multiplier.Cmp(big.NewRat(1, 2)) == 0 {
		expected = "0.0032"
	}
	if committed.Charged.String() != expected {
		t.Fatalf("official token buckets charged %s, expected %s", committed.Charged, expected)
	}
	originalLedger, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	changedDocument := strings.Replace(string(document), ">4.6<", ">9.2<", 1)
	if changedDocument == string(document) {
		t.Fatal("coefficient fixture did not change")
	}
	if _, err = server.glmRateStore.Sync(context.Background(), glmDocumentFixture{body: changedDocument}); err != nil {
		t.Fatal(err)
	}
	ratePath := filepath.Join(filepath.Dir(ledger), "data", "glm-rate-catalog.json")
	lastGood, err := os.ReadFile(ratePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.glmRateStore.Sync(context.Background(), glmDocumentFixture{body: "the documentation format changed"}); err == nil {
		t.Fatal("invalid documentation unexpectedly replaced rates")
	}
	retained, err := os.ReadFile(ratePath)
	if err != nil || !bytes.Equal(lastGood, retained) {
		t.Fatalf("failed sync changed persisted rates: %v", err)
	}
	reopened, err := glmrates.Open(ratePath)
	if err != nil {
		t.Fatal(err)
	}
	server.cfg.GLMRateSource = reopened.RatesAt
	second := nativeAPIRequest(server, request)
	if second.Code != http.StatusOK || calls.Load() != 2 {
		t.Fatalf("persisted last good rates stopped working: status=%d calls=%d body=%s", second.Code, calls.Load(), second.Body.String())
	}
	latest := nativeAPILastAttempt(t, ledger)
	if latest.Policy.Rates.Catalog["glm-5.4:standard"].Input != "9.2" {
		t.Fatal("later request did not use the newly verified rate")
	}
	updatedLedger, err := os.ReadFile(ledger)
	if err != nil || !bytes.HasPrefix(updatedLedger, originalLedger) {
		t.Fatalf("rate update rewrote committed ledger records: %v", err)
	}
	if err = helps.CloseManagedQuotaLedgers(); err != nil {
		t.Fatal(err)
	}
}
