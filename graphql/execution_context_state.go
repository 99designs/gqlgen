package graphql

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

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
	deferred atomic.Pointer[deferState]
}

// deferState is the deferred delivery of an operation after BindDeferred.
type deferState struct {
	queue deferQueue
	// firstResponse holds the deferred groups registered while the first
	// response is built, until ReleaseDeferred starts them.
	firstResponse deferHold
}

// holdFor returns the hold of the payload being built at ctx: the deferred
// field ctx resolves under, or else the first response.
func (s *deferState) holdFor(ctx context.Context) *deferHold {
	if h, ok := ctx.Value(deferHoldKey{}).(*deferHold); ok {
		return h
	}
	return &s.firstResponse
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
	s := ec.deferred.Load()
	if s == nil {
		// No group registered while the first response resolved, and only a
		// deferred group can register another, so none ever will.
		return DeferredResult{}, false
	}
	return s.queue.next(ctx, ec.deferOperation)
}

// HasNextDeferred reports whether a deferred result is still pending, which is
// what a response's hasNext field reports. A deferred group nested in another
// is counted before its parent's result is queued, so it is pending before the
// parent's result can be taken.
func (ec *ExecutionContextState[R, D, C]) HasNextDeferred() bool {
	if ec.deferOperation == nil {
		return atomic.LoadInt32(&ec.PendingDeferred) > 0
	}
	s := ec.deferred.Load()
	return s != nil && s.queue.hasNext()
}

// FilterDeferredUnder reports that null propagation removed the location at
// ctx's path from the payload being built, the first response or the value of
// a deferred field, so that no deferred group registered under that location
// is started. At the operation root, where the path is empty, every group the
// first response holds is dropped.
//
// Generated code calls it when an object or a list resolves to null after its
// children have resolved, so every group under the location is already held.
// Before BindDeferred it does nothing: groups then start as they register.
func (ec *ExecutionContextState[R, D, C]) FilterDeferredUnder(ctx context.Context) {
	s := ec.deferred.Load()
	if s == nil {
		// No group is held: only ProcessDeferredGroup after BindDeferred
		// creates the state, and only a held group can register another.
		return
	}
	s.holdFor(ctx).dropUnder(GetPath(ctx))
}

// ReleaseDeferred starts resolving the deferred groups registered while the
// first response was built, except those under a location null propagation
// removed from it. Call it once, after the first response's data is built and
// before HasNextDeferred reports on it, so that hasNext counts exactly the
// payloads that follow. Before BindDeferred there is nothing to release.
func (ec *ExecutionContextState[R, D, C]) ReleaseDeferred() {
	s := ec.deferred.Load()
	if s == nil {
		return
	}
	groups := s.firstResponse.take()
	if len(groups) == 0 {
		return
	}
	s.queue.expect(labelCount(groups))
	ec.start(&s.queue, groups)
}

// state returns the execution's deferred state, creating it on first use.
// Groups can register from concurrent resolvers, so the first one to install
// a state wins and the others use it.
func (ec *ExecutionContextState[R, D, C]) state() *deferState {
	if s := ec.deferred.Load(); s != nil {
		return s
	}
	ec.deferred.CompareAndSwap(nil, &deferState{queue: newDeferQueue()})
	return ec.deferred.Load()
}

func (ec *ExecutionContextState[R, D, C]) Schema() *ast.Schema {
	if ec.SchemaData != nil {
		return ec.SchemaData
	}
	return ec.ParsedSchema
}

// ProcessDeferredGroup registers the deferred fields owned by dg, which send
// one DeferredResult per view.
//
// After BindDeferred a group does not start when it registers. It is held
// until the payload it was registered in is complete: ReleaseDeferred starts
// the groups of the first response, and a group registered while a deferred
// field resolves starts once the label that delivers that field is queued.
// A group under a location that null propagation removed from its payload
// never starts, so no payload is sent for a location the response nulled. As
// in graphql-js 17 by default, deferred work therefore begins only after the
// work it is deferred from.
//
// Before BindDeferred, as in code generated earlier, a group starts at once and
// sends its results on ec.DeferredResults.
//
// Each field's errors are delivered with its value. When labels share a
// field, the first label to complete with a valid payload delivers both, and a
// label nulled by an invalid field reports the errors that nulled it; see
// [deferredClaims].
func (ec *ExecutionContextState[R, D, C]) ProcessDeferredGroup(dg DeferredGroup) {
	if len(dg.Defers) == 0 {
		return
	}
	path := dg.Path
	if path == nil {
		path = GetPath(dg.Context)
	}
	if ec.deferOperation != nil {
		ec.state().holdFor(dg.Context).hold(heldGroup{group: dg, path: path})
		return
	}

	atomic.AddInt32(&ec.PendingDeferred, int32(len(dg.Defers)))
	ctx := WithFreshResponseContext(dg.Context)
	var claims *deferredClaims
	if len(dg.Defers) > 1 {
		claims = newDeferredClaims(dg)
	}
	for label, view := range dg.Defers {
		// Runs once, on the goroutine that resolves the view's last field.
		view.SetOnComplete(func(ctx context.Context) {
			ds := DeferredResult{Path: path, Label: label}
			ds.Result, ds.Errors, _ = labelResult(ctx, view, claims)
			select {
			case ec.DeferredResults <- ds:
			case <-ctx.Done():
			}
		})
	}
	go dg.FieldSet.Dispatch(ctx)
}

// start starts resolving groups, whose results q already expects.
func (ec *ExecutionContextState[R, D, C]) start(q *deferQueue, groups []heldGroup) {
	for _, g := range groups {
		ec.startGroup(q, g)
	}
}

// startGroup resolves g's fields under a context detached from the response
// that registered it and queues one result per label. Each field holds the
// groups registered while it resolves; the label that delivers the field
// starts them, and the groups of a field that no label delivers never start.
func (ec *ExecutionContextState[R, D, C]) startGroup(q *deferQueue, g heldGroup) {
	dg := g.group
	groupCtx, stop := detachTo(dg.Context, ec.deferOperation)
	ctx := WithFreshResponseContext(groupCtx)
	holds := holdFields(dg.FieldSet)
	var claims *deferredClaims
	if len(dg.Defers) > 1 {
		claims = newDeferredClaims(dg)
	}
	for label, view := range dg.Defers {
		// Runs once, on the goroutine that resolves the view's last field. The
		// groups held by the fields the label delivers are counted before its
		// result is queued, so hasNext stays true while they are pending, and
		// started after it, so none of their results precedes it.
		view.SetOnComplete(func(ctx context.Context) {
			ds := DeferredResult{Path: g.path, Label: label}
			var delivered []int
			ds.Result, ds.Errors, delivered = labelResult(ctx, view, claims)
			var nested []heldGroup
			for _, i := range delivered {
				nested = append(nested, holds[i].take()...)
			}
			q.expect(labelCount(nested))
			q.push(ds)
			ec.start(q, nested)
		})
	}
	go func() {
		defer stop()
		dg.FieldSet.Dispatch(ctx)
	}()
}

// labelResult returns the payload and errors of view, whose fields have all
// resolved under ctx, and the indices of the fields whose values the payload
// delivers.
func labelResult(
	ctx context.Context,
	view *FieldSetView,
	claims *deferredClaims,
) (result Marshaler, errs gqlerror.List, delivered []int) {
	// An invalid non-null field nulls its label's payload, the incremental
	// form of bubbling null to the parent.
	nulled := view.payloadInvalid()
	switch {
	case claims != nil:
		payload, claimed := claims.claim(view, nulled)
		if nulled {
			return Null, claimed, nil
		}
		return payload, claimed, payload.delivered()
	case nulled:
		return Null, GetErrors(ctx), nil
	default:
		return view, GetErrors(ctx), view.indices
	}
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
