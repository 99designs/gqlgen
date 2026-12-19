package graphql

import (
	"context"
	"sync"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

type Deferrable struct {
	Label string
}

// DeferredGroup collects the @defer'd fields of one object. Build it with
// [NewDeferredGroup]: [FieldSet.ResolveConcurrently] fills in FieldSet and
// Defers when the first deferred field shows up, so a group whose object
// defers nothing stays empty and costs no allocations.
type DeferredGroup struct {
	// Deprecated: leave Path unset; incremental payloads are placed at the
	// path of Context. A non-nil Path still takes precedence, so groups built
	// by code generated before v0.17.96 keep the path they set.
	Path     ast.Path
	FieldSet *FieldSet
	Defers   map[string]*FieldSetView
	Context  context.Context
}

// NewDeferredGroup returns an empty group ready to collect the @defer'd fields
// of the object being resolved at ctx. The incremental payloads the group
// eventually emits are placed at ctx's path and resolved under ctx, so it must
// be the same context the object's fields are collected and dispatched with.
//
// The group holds only ctx: most objects defer nothing, and
// [FieldSet.ResolveConcurrently] builds the rest for the first deferred field.
func NewDeferredGroup(ctx context.Context) DeferredGroup {
	return DeferredGroup{Context: ctx}
}

// deferredErrors holds errors by field index. A single label can take the
// whole group's errors directly, so it needs no per-field storage.
type deferredErrors []gqlerror.List

func (g DeferredGroup) prepareErrors() deferredErrors {
	if len(g.Defers) == 1 {
		return nil
	}

	// A resolver can report an error long before its label completes. Keep
	// errors with the field that produced them, even if the presenter changed
	// the error path. Each field writes its own slot before the view's pending
	// count is decremented.
	byField := make(deferredErrors, len(g.FieldSet.Values))
	for i, task := range g.FieldSet.delayed {
		g.FieldSet.delayed[i].f = func(ctx context.Context) Marshaler {
			fieldCtx := WithFreshResponseContext(ctx)
			result := task.f(fieldCtx)
			byField[task.i] = GetErrors(fieldCtx)
			return result
		}
	}

	return byField
}

// The caller takes errors in delivery order. A field shared by multiple
// views contributes its errors only to the first.
func (byField deferredErrors) take(ctx context.Context, view *FieldSetView) gqlerror.List {
	if byField == nil {
		return GetErrors(ctx)
	}
	var errs gqlerror.List
	for _, i := range view.indices {
		errs = append(errs, byField[i]...)
		byField[i] = nil
	}
	return errs
}

type DeferredResult struct {
	Path   ast.Path
	Label  string
	Result Marshaler
	Errors gqlerror.List
}

// deferQueue carries deferred results from the goroutines that resolve them to
// the response handler. A push never blocks and never drops a result, so a
// producer cannot strand the consumer by giving up on a send, and cannot leak
// by waiting for a consumer that has gone away.
type deferQueue struct {
	// A mutex and slice rather than a buffered channel: the number of results
	// is unknown until the groups resolve, so no channel can be sized to keep
	// push from blocking.
	mu sync.Mutex
	// pending counts the results expected but not yet taken, so it is never
	// less than len(ready). It is the execution's one record of whether more
	// results are coming, and changes only together with ready, under mu.
	pending int
	ready   []DeferredResult
	// notify holds at most one wake-up, sent after each push.
	notify chan struct{}
}

func newDeferQueue() *deferQueue {
	return &deferQueue{notify: make(chan struct{}, 1)}
}

// expect records that n more results will be pushed. A group must call it
// before it starts resolving, so the count covers every result before that
// result can arrive.
func (q *deferQueue) expect(n int) {
	q.mu.Lock()
	q.pending += n
	q.mu.Unlock()
}

// hasNext reports whether any expected result has not been taken yet.
func (q *deferQueue) hasNext() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pending > 0
}

func (q *deferQueue) push(r DeferredResult) {
	q.mu.Lock()
	q.ready = append(q.ready, r)
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// next takes the oldest pushed result, waiting for one if none is ready. It
// returns false if no results are expected, or if ctx or operation is done
// first.
func (q *deferQueue) next(ctx, operation context.Context) (DeferredResult, bool) {
	for {
		q.mu.Lock()
		if len(q.ready) > 0 {
			r := q.ready[0]
			q.ready = q.ready[1:]
			q.pending--
			q.mu.Unlock()
			return r, true
		}
		expected := q.pending > 0
		q.mu.Unlock()
		if !expected {
			return DeferredResult{}, false
		}

		select {
		case <-q.notify:
		case <-ctx.Done():
			return DeferredResult{}, false
		case <-operation.Done():
			return DeferredResult{}, false
		}
	}
}

// detachTo returns a context with the values of values and the cancellation,
// cause and deadline of lifetime. stop stops lifetime from cancelling the
// returned context; it does not cancel it.
func detachTo(values, lifetime context.Context) (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(values))
	cancelDeadline := context.CancelFunc(func() {})
	if deadline, ok := lifetime.Deadline(); ok {
		ctx, cancelDeadline = context.WithDeadline(ctx, deadline)
	}
	stopAfter := context.AfterFunc(lifetime, func() {
		cancel(context.Cause(lifetime))
		cancelDeadline()
	})
	return ctx, func() { stopAfter() }
}
