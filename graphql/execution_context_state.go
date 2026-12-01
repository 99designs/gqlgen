package graphql

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql/introspection"
)

// ExecutionContextState stores generated execution context dependencies and state.
// Generated code defines its local executionContext type from this one.
type ExecutionContextState[R any, D any, C any] struct {
	*OperationContext
	*ExecutableSchemaState[R, D, C]
	ParsedSchema *ast.Schema

	// Deferred counts the @defer labels this request has produced. The
	// response writer reads it to decide whether a payload reports hasNext,
	// so a deferred query must have incremented it before its first response
	// is written.
	//
	// One counter serves the whole request, and every object resolved in that
	// request would otherwise touch it. Generated code therefore adds to it
	// only when an object carries deferred fields: adding zero from each of
	// them would put every query that uses no @defer on one contended cache
	// line. That is what the guard in the generated code is for — not
	// ProcessDeferredGroup, which already ignores an empty group.
	Deferred int32

	PendingDeferred int32
	DeferredResults chan DeferredResult

	// deferredOpDone is the operation context's Done channel, bound once by
	// generated Exec before any resolver runs. ProcessDeferredGroup selects on
	// it instead of the per-group dg.Context.Done() so a response-scoped
	// middleware cancelling its derived context cannot drop a deferred payload
	// and strand the next call to NextDeferredResult.
	deferredOpDone        <-chan struct{}
	deferredOpDoneManaged bool

	// deferredDone is created on demand and closed when the consumer stops
	// receiving deferred results or a sender gives up on cancellation, so
	// neither side can block forever waiting on the other.
	deferredDone     chan struct{}
	deferredDoneInit sync.Once
	deferredDoneOnce sync.Once
}

func NewExecutionContextState[R any, D any, C any](
	operationContext *OperationContext,
	executableSchemaState *ExecutableSchemaState[R, D, C],
	parsedSchema *ast.Schema,
	deferredResults chan DeferredResult,
) *ExecutionContextState[R, D, C] {
	return &ExecutionContextState[R, D, C]{
		OperationContext:      operationContext,
		ExecutableSchemaState: executableSchemaState,
		ParsedSchema:          parsedSchema,
		DeferredResults:       deferredResults,
	}
}

// SetDeferredDone binds the operation's cancellation channel so deferred
// senders abandon delivery only when the operation itself is cancelled (or
// NextDeferredResult aborts on context cancellation), rather than when a
// response-scoped middleware cancels its derived context.
//
// Must be called before ProcessDeferredGroup or NextDeferredResult.
func (ec *ExecutionContextState[R, D, C]) SetDeferredDone(done <-chan struct{}) {
	ec.deferredOpDone = done
	ec.deferredOpDoneManaged = true
}

func (ec *ExecutionContextState[R, D, C]) ensureDeferredDone() chan struct{} {
	ec.deferredDoneInit.Do(func() {
		ec.deferredDone = make(chan struct{})
	})
	return ec.deferredDone
}

func (ec *ExecutionContextState[R, D, C]) abortDeferred() {
	done := ec.ensureDeferredDone()
	ec.deferredDoneOnce.Do(func() {
		close(done)
	})
}

// NextDeferredResult waits for the next pending deferred payload and decrements
// PendingDeferred. It returns (result, true) on delivery, or (zero, false) when
// no deferred payloads remain, ctx is cancelled, or delivery was aborted.
//
// Cancelling ctx aborts further deferred delivery so background senders in
// ProcessDeferredGroup unblock and exit without leaking goroutines.
func (ec *ExecutionContextState[R, D, C]) NextDeferredResult(
	ctx context.Context,
) (DeferredResult, bool) {
	if atomic.LoadInt32(&ec.PendingDeferred) <= 0 {
		return DeferredResult{}, false
	}

	abortDone := ec.ensureDeferredDone()
	if ctx.Err() != nil {
		ec.abortDeferred()
		return DeferredResult{}, false
	}

	// Honor an already-aborted stream or cancelled operation even if a result
	// is simultaneously ready on DeferredResults.
	select {
	case <-abortDone:
		return DeferredResult{}, false
	case <-ec.deferredOpDone:
		ec.abortDeferred()
		return DeferredResult{}, false
	default:
	}

	select {
	case result := <-ec.DeferredResults:
		if ctx.Err() != nil {
			ec.abortDeferred()
			return DeferredResult{}, false
		}
		atomic.AddInt32(&ec.PendingDeferred, -1)
		return result, true
	case <-ctx.Done():
		ec.abortDeferred()
		return DeferredResult{}, false
	case <-ec.deferredOpDone:
		ec.abortDeferred()
		return DeferredResult{}, false
	case <-abortDone:
		return DeferredResult{}, false
	}
}

func (ec *ExecutionContextState[R, D, C]) Schema() *ast.Schema {
	if ec.SchemaData != nil {
		return ec.SchemaData
	}
	return ec.ParsedSchema
}

// ProcessDeferredGroup resolves the deferred fields owned by dg and sends one
// DeferredResult per view to ec.DeferredResults.
//
// Errors accumulate append-only on the group's shared response context. Each
// view's DeferredResult.Errors holds the suffix of errors that arrived after
// the previous view in this group completed, so every error appears in
// exactly one view's payload. This matters when two @defer fragments share a
// field that errors: without partitioning, the error would be duplicated
// across labels.
func (ec *ExecutionContextState[R, D, C]) ProcessDeferredGroup(dg DeferredGroup) {
	if len(dg.Defers) == 0 {
		return
	}

	atomic.AddInt32(&ec.PendingDeferred, int32(len(dg.Defers)))
	ctx := WithFreshResponseContext(dg.Context)
	abortDone := ec.ensureDeferredDone()
	sendDone := ctx.Done()
	if ec.deferredOpDoneManaged {
		sendDone = ec.deferredOpDone
	}

	var (
		errorsMu      sync.Mutex
		errorsEmitted int
	)

	for label, view := range dg.Defers {
		view.SetOnComplete(func(ctx context.Context) {
			errorsMu.Lock()
			allErrors := GetErrors(ctx)
			errs := allErrors[errorsEmitted:]
			errorsEmitted = len(allErrors)
			errorsMu.Unlock()

			ds := DeferredResult{
				Path:   dg.Path,
				Label:  label,
				Result: view,
				Errors: errs,
			}
			// An invalid non-null field nulls its label's payload, the
			// incremental form of bubbling null to the parent.
			if view.payloadInvalid() {
				ds.Result = Null
			}
			select {
			case <-abortDone:
				return
			default:
			}
			select {
			case ec.DeferredResults <- ds:
			case <-abortDone:
			case <-sendDone:
				ec.abortDeferred()
			}
		})
	}

	go func() {
		dg.FieldSet.Dispatch(ctx)
	}()
}

func (ec *ExecutionContextState[R, D, C]) IntrospectSchema() (*introspection.Schema, error) {
	if ec.DisableIntrospection {
		return nil, errors.New("introspection disabled")
	}
	return introspection.WrapSchema(ec.Schema()), nil
}

func (ec *ExecutionContextState[R, D, C]) IntrospectType(name string) (*introspection.Type, error) {
	if ec.DisableIntrospection {
		return nil, errors.New("introspection disabled")
	}
	return introspection.WrapTypeFromDef(ec.Schema(), ec.Schema().Types[name]), nil
}
