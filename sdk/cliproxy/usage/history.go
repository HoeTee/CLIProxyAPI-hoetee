package usage

import (
	"context"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/quotameter"
)

// HistoryRecorder receives one completed model request and its separate upstream token observations.
type HistoryRecorder interface {
	RecordRequest(HistoryResult)
	RecordTokens(id string, at time.Time, record Record)
}

type HistoryResult struct {
	ID, ClientID, Provider, Model, Outcome string
	TraceID                                string
	At                                     time.Time
	StatusCode                             int
}

// RequestIdentity is trusted request-start attribution, never caller-supplied data.
type RequestIdentity struct {
	TenantID   string
	TenantName string
	UserName   string
}

type HistoryStart struct {
	Result   HistoryResult
	Identity *RequestIdentity
}

// HistoryStartRecorder is optional so existing SDK recorders remain compatible.
type HistoryStartRecorder interface {
	RecordRequestStart(HistoryStart)
}

// BillingSnapshot is a rebuildable projection of a committed quota journal entry.
type BillingSnapshot = quotameter.AttemptSnapshot

// BillingRecorder receives durable transitions, independently of lifecycle completion.
// A projection failure must never roll back or refund an authoritative charge.
type BillingRecorder interface {
	RecordBilling(BillingSnapshot) error
}

func ObserveHistoryBilling(ctx context.Context, snapshot BillingSnapshot) error {
	if request := historyFromContext(ctx).request; request != nil {
		if recorder, ok := request.recorder.(BillingRecorder); ok {
			return recorder.RecordBilling(snapshot)
		}
	}
	return nil
}

type historyContextKey struct{}

type historyContext struct {
	request          *HistoryRequest
	observeProvider  bool
	providerInstance string
}

type HistoryRequest struct {
	recorder HistoryRecorder
	result   HistoryResult
	mu       sync.Mutex
	once     sync.Once
}

// BeginHistoryRequest correlates retries and nested executor calls with their top-level request.
func BeginHistoryRequest(ctx context.Context, recorder HistoryRecorder, result HistoryResult) (context.Context, *HistoryRequest) {
	return BeginHistoryRequestWithIdentity(ctx, recorder, result, nil)
}

func BeginHistoryRequestWithIdentity(ctx context.Context, recorder HistoryRecorder, result HistoryResult, identity *RequestIdentity) (context.Context, *HistoryRequest) {
	if ctx == nil || recorder == nil {
		return ctx, nil
	}
	if current := historyFromContext(ctx); current.request != nil {
		return context.WithValue(ctx, historyContextKey{}, historyContext{request: current.request}), nil
	}
	if result.ClientID == "" {
		return ctx, nil
	}
	request := &HistoryRequest{recorder: recorder, result: result}
	if start, ok := recorder.(HistoryStartRecorder); ok {
		if identity != nil {
			copyIdentity := *identity
			identity = &copyIdentity
		}
		start.RecordRequestStart(HistoryStart{Result: result, Identity: identity})
	}
	return context.WithValue(ctx, historyContextKey{}, historyContext{request: request, observeProvider: true}), request
}

func historyFromContext(ctx context.Context) historyContext {
	if ctx != nil {
		if current, ok := ctx.Value(historyContextKey{}).(historyContext); ok {
			return current
		}
	}
	return historyContext{}
}

// WithHistoryProviderInstance scopes attribution without changing executor or billing protocols.
func WithHistoryProviderInstance(ctx context.Context, instance string) context.Context {
	current := historyFromContext(ctx)
	current.providerInstance = instance
	return context.WithValue(ctx, historyContextKey{}, current)
}

func ObserveHistoryProvider(ctx context.Context, provider string) {
	current := historyFromContext(ctx)
	if current.request == nil || !current.observeProvider || provider == "" {
		return
	}
	if current.providerInstance != "" {
		provider = current.providerInstance
	}
	current.request.mu.Lock()
	current.request.result.Provider = provider
	current.request.mu.Unlock()
}

func (r *HistoryRequest) Complete(outcome string, statusCode int) {
	if r == nil {
		return
	}
	r.once.Do(func() {
		r.mu.Lock()
		result := r.result
		r.mu.Unlock()
		result.Outcome = outcome
		result.StatusCode = statusCode
		r.recorder.RecordRequest(result)
	})
}

func observeHistoryTokens(ctx context.Context, record Record) {
	if request := historyFromContext(ctx).request; request != nil {
		if instance := historyFromContext(ctx).providerInstance; instance != "" {
			record.Provider = instance
		}
		request.recorder.RecordTokens(request.result.ID, request.result.At, record)
	}
}

// ReportedTokenFields distinguishes explicitly reported zero counts from absent fields.
type ReportedTokenFields uint8

const (
	ReportedInput ReportedTokenFields = 1 << iota
	ReportedOutput
	ReportedCacheRead
)
