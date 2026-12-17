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

	// PendingDeferred counts the deferred results that code generated before
	// BindDeferred has yet to receive from DeferredResults; that code reads it
	// to decide whether to wait for another result and whether a payload
	// reports hasNext. After BindDeferred the queue keeps the count instead and
	// this field stays zero: use HasNextDeferred.
	PendingDeferred int32
	// DeferredResults carries deferred results to code generated before
	// BindDeferred. Code that calls BindDeferred passes nil.
	DeferredResults chan DeferredResult

	// deferOperation is the context passed to BindDeferred, or nil before it.
	// It is kept here, an exception to passing contexts explicitly, because
	// ProcessDeferredGroup runs deep in generated resolver code with no path
	// to it, and the execution state lives exactly as long as the operation.
	// A closure capturing it would cost an allocation in every operation.
	deferOperation context.Context
	// deferred is created by the first deferred group, so an operation that
	// uses no @defer allocates nothing for deferred delivery.
	deferred atomic.Pointer[deferQueue]

	// filteredMu guards filteredPaths and dropAll, recorded even before a
	// defer queue exists so a later ProcessDeferredGroup sees them.
	filteredMu    sync.Mutex
	filteredPaths []ast.Path
	dropAll       bool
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
	ec.deferOperation = ctx
}

// NextDeferredResult returns the next deferred result. It returns false when
// no deferred results are pending, or when ctx or the context passed to
// BindDeferred is done before one arrives.
//
// It panics if BindDeferred has not been called.
func (ec *ExecutionContextState[R, D, C]) NextDeferredResult(
	ctx context.Context,
) (DeferredResult, bool) {
	if ec.deferOperation == nil {
		panic("graphql: NextDeferredResult called before BindDeferred")
	}
	q := ec.deferred.Load()
	if q == nil {
		// No group registered while the first response resolved, and only a
		// deferred group can register another, so none ever will.
		return DeferredResult{}, false
	}
	return q.next(ctx, ec.deferOperation)
}

// HasNextDeferred reports whether a deferred result is still pending, which is
// what a response's hasNext field reports. A deferred group nested in another
// is counted while its parent resolves, so it is pending before the parent's
// result can be taken.
func (ec *ExecutionContextState[R, D, C]) HasNextDeferred() bool {
	if ec.deferOperation == nil {
		return atomic.LoadInt32(&ec.PendingDeferred) > 0
	}
	q := ec.deferred.Load()
	return q != nil && q.hasNext()
}

// FilterDeferredUnder drops deferred payloads at or under path after null
// bubbling removed that location from the initial response. An empty path is a
// no-op; use FilterAllDeferred when the operation root itself is nulled.
// Filters are recorded even before any deferred group exists so a later
// ProcessDeferredGroup at or under path is refused.
func (ec *ExecutionContextState[R, D, C]) FilterDeferredUnder(path ast.Path) {
	if len(path) == 0 {
		return
	}
	ec.filteredMu.Lock()
	ec.filteredPaths = append(ec.filteredPaths, path)
	ec.filteredMu.Unlock()

	if q := ec.deferred.Load(); q != nil {
		q.filterUnder(path)
	}
}

// FilterAllDeferred drops every deferred payload. Used when the operation root
// object is invalid: GetPath is empty there, so FilterDeferredUnder would be a
// no-op, yet sibling fields may already have registered groups under data that
// is about to become null.
func (ec *ExecutionContextState[R, D, C]) FilterAllDeferred() {
	ec.filteredMu.Lock()
	ec.dropAll = true
	ec.filteredMu.Unlock()

	if q := ec.deferred.Load(); q != nil {
		q.filterAll()
	}
}

func (ec *ExecutionContextState[R, D, C]) pathFiltered(path ast.Path) bool {
	ec.filteredMu.Lock()
	defer ec.filteredMu.Unlock()
	if ec.dropAll {
		return true
	}
	for _, prefix := range ec.filteredPaths {
		if pathAtOrUnder(path, prefix) {
			return true
		}
	}
	return false
}

// queue returns the execution's deferred queue, creating it on first use and
// seeding it with any filters recorded before the first group registered.
func (ec *ExecutionContextState[R, D, C]) queue() *deferQueue {
	if q := ec.deferred.Load(); q != nil {
		return q
	}

	q := newDeferQueue()
	ec.filteredMu.Lock()
	q.filtered = append([]ast.Path(nil), ec.filteredPaths...)
	q.dropAll = ec.dropAll
	ec.filteredMu.Unlock()

	if ec.deferred.CompareAndSwap(nil, q) {
		// A Filter* may have run between the copy and the swap. Re-apply under
		// the queue lock so expect cannot race ahead of a concurrent filter.
		ec.filteredMu.Lock()
		paths := append([]ast.Path(nil), ec.filteredPaths...)
		dropAll := ec.dropAll
		ec.filteredMu.Unlock()
		if dropAll {
			q.filterAll()
		}
		for _, p := range paths {
			q.filterUnder(p)
		}
		return q
	}
	return ec.deferred.Load()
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
// Each field's errors are delivered with its value. When labels share a
// field, the first label to complete with a valid payload delivers both, and a
// label nulled by an invalid field reports the errors that nulled it; see
// [deferredClaims].
//
// If the group's path lies at or under a path previously passed to
// FilterDeferredUnder (or FilterAllDeferred was called), the group is ignored
// so no payload is sent for a location the initial response nulled.
func (ec *ExecutionContextState[R, D, C]) ProcessDeferredGroup(dg DeferredGroup) {
	if len(dg.Defers) == 0 {
		return
	}
	path := dg.Path
	if path == nil {
		path = GetPath(dg.Context)
	}

	groupCtx, stop := dg.Context, func() {}
	var (
		q   *deferQueue
		exp *deferExpect
	)
	if ec.deferOperation != nil {
		q = ec.queue()
		var ok bool
		exp, ok = q.expect(path, len(dg.Defers))
		if !ok {
			return
		}
		groupCtx, stop = detachTo(dg.Context, ec.deferOperation)
	} else {
		if ec.pathFiltered(path) {
			return
		}
		atomic.AddInt32(&ec.PendingDeferred, int32(len(dg.Defers)))
	}
	ctx := WithFreshResponseContext(groupCtx)
	var claims *deferredClaims
	if len(dg.Defers) > 1 {
		claims = newDeferredClaims(dg)
	}

	for label, view := range dg.Defers {
		// Runs once, on the goroutine that resolves the view's last field.
		view.SetOnComplete(func(ctx context.Context) {
			ds := DeferredResult{Path: path, Label: label}
			// An invalid non-null field nulls its label's payload, the
			// incremental form of bubbling null to the parent.
			nulled := view.payloadInvalid()
			switch {
			case claims != nil:
				ds.Result, ds.Errors = claims.claim(view, nulled)
			case nulled:
				ds.Result, ds.Errors = Null, GetErrors(ctx)
			default:
				ds.Result, ds.Errors = view, GetErrors(ctx)
			}
			if q != nil {
				q.push(exp, ds)
				return
			}
			if ec.pathFiltered(path) {
				atomic.AddInt32(&ec.PendingDeferred, -1)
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
