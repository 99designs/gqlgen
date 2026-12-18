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

// deferExpect tracks one ProcessDeferredGroup registration: n results at path
// still owed by producers. When dead, pending has already been reduced and a
// late push must not touch pending again.
type deferExpect struct {
	path ast.Path
	left int
	dead bool
}

// deferQueue carries deferred results from the goroutines that resolve them to
// the response handler. A push never blocks. Results whose path has been
// filtered by null bubbling are dropped without being delivered.
type deferQueue struct {
	// A mutex and slice rather than a buffered channel: the number of results
	// is unknown until the groups resolve, so no channel can be sized to keep
	// push from blocking.
	mu sync.Mutex
	// pending counts the results expected but not yet taken, so it is never
	// less than len(ready). It is the execution's one record of whether more
	// results are coming, and changes only together with ready / expects,
	// under mu.
	pending int
	ready   []DeferredResult
	// expects records outstanding registrations so filterUnder can drop
	// in-flight counts by path without waiting for producers to push.
	expects []*deferExpect
	// filtered holds path prefixes nulled by bubbling. Compared segment by
	// segment, never as strings, so [1] does not match [10].
	filtered []ast.Path
	// dropAll is set when the operation root itself was nulled; every path is
	// then treated as filtered.
	dropAll bool
	// notify holds at most one wake-up, sent after each push or filter that
	// may unblock next.
	notify chan struct{}
}

func newDeferQueue() *deferQueue {
	return &deferQueue{notify: make(chan struct{}, 1)}
}

func (q *deferQueue) wake() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// pathAtOrUnder reports whether path equals ancestor or is nested under it.
// An empty ancestor never matches (filter no-op), so a stray empty path cannot
// wipe the queue — use filterAll for root invalidation instead.
func pathAtOrUnder(path, ancestor ast.Path) bool {
	if len(ancestor) == 0 {
		return false
	}
	if len(path) < len(ancestor) {
		return false
	}
	for i := range ancestor {
		if path[i] != ancestor[i] {
			return false
		}
	}
	return true
}

func (q *deferQueue) isFilteredLocked(path ast.Path) bool {
	if q.dropAll {
		return true
	}
	for _, prefix := range q.filtered {
		if pathAtOrUnder(path, prefix) {
			return true
		}
	}
	return false
}

// expect records that n more results will be pushed at path. It returns the
// registration token and false when path is already filtered; the caller must
// not dispatch when ok is false.
func (q *deferQueue) expect(path ast.Path, n int) (exp *deferExpect, ok bool) {
	if n <= 0 {
		return nil, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.isFilteredLocked(path) {
		return nil, false
	}
	exp = &deferExpect{path: path, left: n}
	q.expects = append(q.expects, exp)
	q.pending += n
	return exp, true
}

// filterUnder drops ready and in-flight results at or under ancestor and wakes
// a consumer blocked in next. An empty ancestor is a no-op.
func (q *deferQueue) filterUnder(ancestor ast.Path) {
	if len(ancestor) == 0 {
		return
	}
	q.mu.Lock()
	q.filtered = append(q.filtered, ancestor)
	q.dropMatchingLocked(func(path ast.Path) bool {
		return pathAtOrUnder(path, ancestor)
	})
	q.mu.Unlock()
	q.wake()
}

// filterAll drops every deferred result, used when the operation root itself
// becomes null and GetPath is empty.
func (q *deferQueue) filterAll() {
	q.mu.Lock()
	q.dropAll = true
	q.dropMatchingLocked(func(ast.Path) bool { return true })
	q.mu.Unlock()
	q.wake()
}

func (q *deferQueue) dropMatchingLocked(match func(ast.Path) bool) {
	kept := q.ready[:0]
	for _, r := range q.ready {
		if match(r.Path) {
			q.pending--
			continue
		}
		kept = append(kept, r)
	}
	q.ready = kept

	for _, exp := range q.expects {
		if exp.dead || exp.left == 0 {
			continue
		}
		if match(exp.path) {
			q.pending -= exp.left
			exp.dead = true
		}
	}
}

// hasNext reports whether any expected result has not been taken yet.
func (q *deferQueue) hasNext() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pending > 0
}

// push delivers r for exp. A dead or filtered registration absorbs the push
// without changing pending or enqueueing.
func (q *deferQueue) push(exp *deferExpect, r DeferredResult) {
	if exp == nil {
		return
	}
	q.mu.Lock()
	if exp.left <= 0 {
		q.mu.Unlock()
		return
	}
	exp.left--
	if exp.dead || q.isFilteredLocked(r.Path) {
		q.mu.Unlock()
		return
	}
	q.ready = append(q.ready, r)
	q.mu.Unlock()
	q.wake()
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
