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

	// PendingDeferred counts deferred results that ProcessDeferredGroup has
	// registered but the response handler has not yet taken. It is never less
	// than the number of results waiting to be taken, and it stays consistent
	// with them without a shared lock because of ordering:
	//   - ProcessDeferredGroup adds a group's results before it starts the
	//     goroutine that resolves them, so it counts every result before that
	//     result can arrive.
	//   - A nested group is registered while its parent group resolves, so
	//     before the parent's result arrives, and the count stays above zero
	//     until the nested result has been taken too.
	//   - Only the single consumer subtracts, and only after taking a result.
	// Generated code reads it to decide whether to wait for another result and
	// whether a payload reports hasNext.
	//
	// TODO: The next time the templates need regenerating anyway, make the
	// queue the single source of truth: keep this count under deferQueue's
	// lock and have generated code get hasNext from the runtime instead of
	// reading this field. Keep the field updated for code generated before
	// BindDeferred, and keep it updated after BindDeferred too if a released
	// template reads it there, or that code silently reports hasNext false.
	PendingDeferred int32
	DeferredResults chan DeferredResult

	// deferred is set by BindDeferred. While it is nil, deferred results go
	// through DeferredResults, as code generated before BindDeferred expects.
	deferred *deferQueue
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

// BindDeferred ties deferred work to ctx, the context the execution was
// started with. Deferred fields then resolve under ctx's cancellation and
// deadline, not under those of the response that spawned them, and their
// results are queued for NextDeferredResult instead of sent on
// DeferredResults.
//
// Must be called once, before ProcessDeferredGroup or NextDeferredResult.
func (ec *ExecutionContextState[R, D, C]) BindDeferred(ctx context.Context) {
	ec.deferred = newDeferQueue(ctx)
}

// NextDeferredResult returns the next deferred result and decrements
// PendingDeferred. It returns false when no deferred results are pending, or
// when ctx or the context passed to BindDeferred is done before one arrives.
//
// It panics if BindDeferred has not been called.
func (ec *ExecutionContextState[R, D, C]) NextDeferredResult(
	ctx context.Context,
) (DeferredResult, bool) {
	if ec.deferred == nil {
		panic("graphql: NextDeferredResult called before BindDeferred")
	}
	if atomic.LoadInt32(&ec.PendingDeferred) <= 0 {
		return DeferredResult{}, false
	}
	result, ok := ec.deferred.next(ctx)
	if ok {
		atomic.AddInt32(&ec.PendingDeferred, -1)
	}
	return result, ok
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

	groupCtx, stop := dg.Context, func() {}
	if ec.deferred != nil {
		groupCtx, stop = ec.deferred.scope(dg.Context)
	}

	atomic.AddInt32(&ec.PendingDeferred, int32(len(dg.Defers)))
	ctx := WithFreshResponseContext(groupCtx)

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
			if ec.deferred != nil {
				ec.deferred.push(ds)
				return
			}
			select {
			case ec.DeferredResults <- ds:
			case <-ctx.Done():
			}
		})
	}

	go func() {
		defer stop()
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
