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

type DeferredGroup struct {
	Path     ast.Path
	FieldSet *FieldSet
	Defers   map[string]*FieldSetView
	Context  context.Context
}

// NewDeferredGroup returns an empty group ready to collect the @defer'd fields
// of the object being resolved at ctx. The incremental payloads the group
// eventually emits are labelled with ctx's path and resolved under ctx, so it
// must be the same context the object's fields are collected and dispatched
// with.
func NewDeferredGroup(ctx context.Context) DeferredGroup {
	return DeferredGroup{
		Path:     GetPath(ctx),
		FieldSet: NewFieldSet(nil),
		Defers:   make(map[string]*FieldSetView),
		Context:  ctx,
	}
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
	// scope returns the context a deferred group resolves under: the group's
	// values with the operation's cancellation, cause and deadline. stop
	// releases the operation's hold on that context. It does not cancel it,
	// because a ContextMarshaler marshals with it after the group resolves.
	scope func(group context.Context) (ctx context.Context, stop func())
	// operationDone is closed when the operation ends.
	operationDone <-chan struct{}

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

// newDeferQueue returns a queue whose deferred groups live as long as
// operation. The queue belongs to one execution, which ends with operation, so
// capturing operation in scope does not outlive it.
func newDeferQueue(operation context.Context) *deferQueue {
	return &deferQueue{
		scope: func(group context.Context) (context.Context, func()) {
			return detachTo(group, operation)
		},
		operationDone: operation.Done(),
		notify:        make(chan struct{}, 1),
	}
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
// returns false if no results are expected, or if ctx is done or the operation
// ends first.
func (q *deferQueue) next(ctx context.Context) (DeferredResult, bool) {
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
		case <-q.operationDone:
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
