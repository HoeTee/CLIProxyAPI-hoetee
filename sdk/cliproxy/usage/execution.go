package usage

import "context"

type executionIdentityKey struct{}

// WithExecutionID keeps the execution identifier distinct from the inbound trace.
func WithExecutionID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, executionIdentityKey{}, id)
}
func ExecutionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(executionIdentityKey{}).(string)
	return v
}
