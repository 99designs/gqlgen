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

	deferred deferredController
}

type deferredController struct {
	// opDone is the operation context's Done channel, bound once by generated
	// Exec before any resolver runs. ProcessDeferredGroup selects on it instead
	// of the per-group dg.Context.Done() so a response-scoped middleware
	// cancelling its derived context cannot drop a deferred payload and strand
	// the next call to NextDeferredResult.
	opDone        <-chan struct{}
	opDoneManaged bool

	// done is created on demand and closed when the consumer stops receiving
	// deferred results or a sender gives up on cancellation, so neither side
	// can block forever waiting on the other.
	mu      sync.Mutex
	aborted bool
	done    chan struct{}
}

func (d *deferredController) doneChan() (<-chan struct{}, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.aborted {
		return nil, true
	}
	if d.done == nil {
		d.done = make(chan struct{})
	}
	return d.done, false
}

func (d *deferredController) abort() {
	d.mu.Lock()
	if !d.aborted {
		d.aborted = true
		if d.done != nil {
			close(d.done)
		}
	}
	d.mu.Unlock()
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

// BindDeferred links deferred delivery for this execution to the operation
// context ctx: background senders abandon delivery when ctx is cancelled, when
// AbortDeferred is called on ctx, or when NextDeferredResult observes
// cancellation, rather than when a response-scoped middleware cancels its
// derived context.
//
// Must be called before ProcessDeferredGroup or NextDeferredResult.
func (ec *ExecutionContextState[R, D, C]) BindDeferred(ctx context.Context) {
	ec.deferred.opDone = ctx.Done()
	ec.deferred.opDoneManaged = true
	if rc := maybeResponseContext(ctx); rc != nil {
		rc.deferred = &ec.deferred
	}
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

	if ctx.Err() != nil {
		ec.deferred.abort()
		return DeferredResult{}, false
	}

	abortDone, aborted := ec.deferred.doneChan()
	if aborted {
		return DeferredResult{}, false
	}

	// Honor an already-aborted stream or cancelled operation even if a result
	// is simultaneously ready on DeferredResults.
	select {
	case <-abortDone:
		return DeferredResult{}, false
	case <-ec.deferred.opDone:
		ec.deferred.abort()
		return DeferredResult{}, false
	default:
	}

	select {
	case result := <-ec.DeferredResults:
		if ctx.Err() != nil {
			ec.deferred.abort()
			return DeferredResult{}, false
		}
		select {
		case <-abortDone:
			return DeferredResult{}, false
		case <-ec.deferred.opDone:
			ec.deferred.abort()
			return DeferredResult{}, false
		default:
		}
		atomic.AddInt32(&ec.PendingDeferred, -1)
		return result, true
	case <-ctx.Done():
		ec.deferred.abort()
		return DeferredResult{}, false
	case <-ec.deferred.opDone:
		ec.deferred.abort()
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

	abortDone, aborted := ec.deferred.doneChan()
	if aborted {
		return
	}

	atomic.AddInt32(&ec.PendingDeferred, int32(len(dg.Defers)))
	ctx := WithFreshResponseContext(dg.Context)
	sendDone := ctx.Done()
	if ec.deferred.opDoneManaged {
		sendDone = ec.deferred.opDone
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
			case <-sendDone:
				ec.deferred.abort()
				return
			default:
			}
			select {
			case ec.DeferredResults <- ds:
			case <-abortDone:
			case <-sendDone:
				ec.deferred.abort()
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
