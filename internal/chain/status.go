package chain

import "context"

// Status state constants for live chain progress updates streamed via SSE.
const (
	StatusSubmitting = "submitting"
	StatusRetrying   = "retrying"
	StatusChecking   = "checking"
	StatusConfirmed  = "confirmed"
	StatusFailed     = "failed"
)

// StatusEvent describes a live chain operation progress update safe for end-user display.
// It must never contain raw RPC URLs, Go error stacks, or sensitive data.
type StatusEvent struct {
	Kind        string `json:"kind"`
	State       string `json:"state"`
	Attempt     int    `json:"attempt,omitempty"`
	MaxAttempts int    `json:"maxAttempts,omitempty"`
	Message     string `json:"message"`
	TxHash      string `json:"txHash,omitempty"`
}

// StatusCallback receives live chain progress events during read/write operations.
type StatusCallback func(StatusEvent)

type statusCallbackKey struct{}

// WithStatusCallback attaches a per-match status callback to ctx.
func WithStatusCallback(ctx context.Context, cb StatusCallback) context.Context {
	if cb == nil {
		return ctx
	}
	return context.WithValue(ctx, statusCallbackKey{}, cb)
}

// EmitStatus notifies any status callback attached to ctx.
func EmitStatus(ctx context.Context, ev StatusEvent) {
	if ctx == nil {
		return
	}
	if cb, ok := ctx.Value(statusCallbackKey{}).(StatusCallback); ok && cb != nil {
		cb(ev)
	}
}
