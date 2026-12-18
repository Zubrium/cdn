package coordinator

import (
	"context"
	"errors"
	"fmt"

	corecoord "github.com/Zubrium/cdn/core/domain/coordination"
)

// operationFailure only contains a fixed operation and a classified cause.
// Raw store or handler errors may contain credentials, paths or user data.
type operationFailure struct {
	operation string
	reason    string
	status    error
}

func (f *operationFailure) Error() string { return fmt.Sprintf("%s: %s", f.operation, f.reason) }
func (f *operationFailure) Unwrap() error { return f.status }

func newOperationFailure(operation string, err, status error) *operationFailure {
	reason := "store error"
	switch {
	case errors.Is(err, corecoord.ErrStoreBusy):
		reason = "storage busy"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "deadline exceeded"
	case errors.Is(err, corecoord.ErrLeaseLost):
		reason = "instance lease lost"
	case errors.Is(err, corecoord.ErrTaskNotOwned):
		reason = "task lease lost"
	case errors.Is(err, context.Canceled):
		reason = "operation canceled"
	}
	return &operationFailure{operation: operation, reason: reason, status: status}
}

// An operation deadline or explicit writer contention can be retried while
// the last confirmed lease remains valid. Unknown errors remain fail-closed.
func isRetryableLeaseError(err error) bool {
	return errors.Is(err, corecoord.ErrStoreBusy) || errors.Is(err, context.DeadlineExceeded)
}

type coordinatorFailure struct {
	component string
	detail    *operationFailure
}

func (f *coordinatorFailure) Error() string {
	if f.detail == nil {
		return fmt.Sprintf("Coordinator %s failure stream closed", f.component)
	}
	return fmt.Sprintf("Coordinator %s: %s", f.component, f.detail)
}
func (f *coordinatorFailure) Unwrap() error {
	if f.detail == nil {
		return nil
	}
	return f.detail
}
