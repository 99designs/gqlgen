package graphql

import (
	"context"
	"errors"
	"io"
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

// deferredClaims decides which payload of a group with several labels
// delivers each field, so that a field's value and its errors travel together,
// as graphql-js 17 sends them. A label claims its fields when it completes:
//
//   - A label with a valid payload takes the value and errors of every field
//     that no earlier label took.
//   - A label nulled by an invalid field takes no values. It reports the errors
//     of its invalid fields, as does every other label they null, and the
//     errors of the fields no other label holds. Its other fields are left to
//     the labels still pending.
//
// A shared field whose labels are all nulled is never delivered, nor are its
// errors, as graphql-js drops a result that no pending label owns.
//
// A group with one label needs none of this: its view is its payload and the
// group's errors are all its own.
type deferredClaims struct {
	// mu makes each claim of values and errors atomic with respect to the
	// claims of labels completing at the same time.
	mu sync.Mutex
	// fields holds one record per field of the group's field set. The task
	// that resolves a field writes its errs and invalid once, before the field's
	// result reaches any view, so a claim, which runs only once every field of
	// its view has resolved, reads them complete.
	fields []deferredField
}

type deferredField struct {
	// errs holds the field's errors until a label consumes them.
	errs gqlerror.List
	// invalid reports that the field resolved to its invalid result, which
	// nulls every label holding it.
	invalid bool
	// labels counts the labels holding the field. It is set before dispatch.
	labels int
	// callerCounted reports that the field's task was scheduled with
	// Concurrently and counts its own invalid result, so invalid is never set.
	// A group of such tasks nulls every label once any field is invalid (see
	// FieldSetView.payloadInvalid), so when a label holding the field is
	// nulled, no label is left to deliver it. Set before dispatch; remove with
	// that compatibility fallback.
	callerCounted bool
}

// route reports whether a label delivers f's errors when it completes, and
// whether it consumes them, so that no later label does. nulled reports that
// the label's payload is null.
func (f deferredField) route(nulled bool) (deliver, consume bool) {
	switch {
	case !nulled:
		// The label delivers the field's value, so its errors go with it.
		return true, true
	case f.invalid:
		// Each label the field nulls says why.
		return true, false
	case f.labels > 1 && !f.callerCounted:
		// A label still pending may deliver the value, and the errors with it.
		return false, false
	default:
		// No other label holds the field.
		return true, true
	}
}

// newDeferredClaims returns the claims of dg, a group with several labels.
//
// It also rewraps every task of dg.FieldSet, so that each runs under a
// response context of its own and records its field's errors and validity. It
// must be called once, before dg.FieldSet is dispatched.
func newDeferredClaims(dg DeferredGroup) *deferredClaims {
	fs := dg.FieldSet
	c := &deferredClaims{fields: make([]deferredField, len(fs.Values))}
	for _, view := range dg.Defers {
		for _, i := range view.indices {
			c.fields[i].labels++
		}
	}
	for i := range fs.delayed {
		task := fs.delayed[i]
		field := &c.fields[task.i]
		field.callerCounted = task.invalidResult == nil
		fs.delayed[i].f = func(ctx context.Context) Marshaler {
			ctx = WithFreshResponseContext(ctx)
			result := task.f(ctx)
			field.errs = GetErrors(ctx)
			field.invalid = task.marksInvalid(result)
			return result
		}
	}
	return c
}

// claim returns the payload and errors of view, whose fields have all
// resolved. nulled reports that its payload is null. The payload holds the
// values claimed now, so the order in which payloads are marshaled no longer
// decides which of them delivers a shared field.
func (c *deferredClaims) claim(view *FieldSetView, nulled bool) (Marshaler, gqlerror.List) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var errs gqlerror.List
	for _, i := range view.indices {
		deliver, consume := c.fields[i].route(nulled)
		if deliver {
			errs = append(errs, c.fields[i].errs...)
		}
		if consume {
			c.fields[i].errs = nil
		}
	}
	if nulled {
		return Null, errs
	}
	return deferredPayload{view: view, values: view.fieldSet.takeValues(view.indices)}, errs
}

// deferredPayload is the data of one label, fixed when the label completes.
type deferredPayload struct {
	view   *FieldSetView
	values []Marshaler
}

func (p deferredPayload) MarshalGQL(writer io.Writer) {
	p.view.writeValues(writer, p.values)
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
	// cancel stops the group's resolvers when it is filtered, so work whose
	// results can no longer be delivered does not run to completion.
	cancel context.CancelCauseFunc
}

// errDeferFiltered is the cause given to the context of a deferred group
// whose location null propagation removed from the response.
var errDeferFiltered = errors.New("graphql: deferred group filtered by null propagation")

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
	// expects holds the registrations that may still be owed results, so
	// filterUnder can drop in-flight counts by path without waiting for
	// producers to push. Each filter's scan removes the registrations it
	// drops and those that have finished, so between filters it holds only
	// the groups still resolving plus those finished since the last scan.
	expects []*deferExpect
	// filtered holds the path prefixes nulled by bubbling under which a group
	// was still resolving, so expect can refuse the groups it nests. Compared
	// segment by segment, never as strings, so [1] does not match [10].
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

// expect records that n more results will be pushed at path, by a group whose
// resolvers cancel stops. It returns the registration token, or false when
// path is already filtered; the caller must not dispatch when ok is false.
func (q *deferQueue) expect(
	path ast.Path,
	n int,
	cancel context.CancelCauseFunc,
) (exp *deferExpect, ok bool) {
	if n <= 0 {
		return nil, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.isFilteredLocked(path) {
		return nil, false
	}
	exp = &deferExpect{path: path, left: n, cancel: cancel}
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
	dropped := q.dropMatchingLocked(func(path ast.Path) bool {
		return pathAtOrUnder(path, ancestor)
	})
	// Only a group still resolving under ancestor can register another there:
	// every other group under it has already registered all it nests. When
	// none was resolving, there is nothing for expect to refuse later.
	if dropped {
		q.filtered = append(q.filtered, ancestor)
	}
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

// dropMatchingLocked drops the ready results and the resolving groups whose
// path matches, cancels the dropped groups' resolvers, and reports whether any
// resolving group was dropped.
//
// Cancelling under q.mu is safe: cancellation only closes channels and
// propagates to child contexts, and context.AfterFunc callbacks run on their
// own goroutines, so nothing it runs can call back into the queue here.
func (q *deferQueue) dropMatchingLocked(match func(ast.Path) bool) (droppedResolving bool) {
	kept := q.ready[:0]
	for _, r := range q.ready {
		if match(r.Path) {
			q.pending--
			continue
		}
		kept = append(kept, r)
	}
	clear(q.ready[len(kept):])
	q.ready = kept

	resolving := q.expects[:0]
	for _, exp := range q.expects {
		switch {
		case exp.left == 0:
			// Finished: every result was pushed, so forget it.
		case match(exp.path):
			q.pending -= exp.left
			exp.dead = true
			exp.cancel(errDeferFiltered)
			droppedResolving = true
		default:
			resolving = append(resolving, exp)
		}
	}
	clear(q.expects[len(resolving):])
	q.expects = resolving
	return droppedResolving
}

// hasNext reports whether any expected result has not been taken yet.
func (q *deferQueue) hasNext() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pending > 0
}

// push delivers r for exp. A dead registration absorbs the push without
// changing pending or enqueueing. A live one is never under a filtered path:
// filterUnder kills every live registration it matches, and expect refuses
// later ones.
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
	if exp.dead {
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
// returned context; it does not cancel it. cancel cancels it with a cause.
func detachTo(
	values, lifetime context.Context,
) (ctx context.Context, stop func(), cancel context.CancelCauseFunc) {
	ctx, cancelCause := context.WithCancelCause(context.WithoutCancel(values))
	cancelDeadline := context.CancelFunc(func() {})
	if deadline, ok := lifetime.Deadline(); ok {
		ctx, cancelDeadline = context.WithDeadline(ctx, deadline)
	}
	cancel = func(cause error) {
		cancelCause(cause)
		cancelDeadline()
	}
	stopAfter := context.AfterFunc(lifetime, func() { cancel(context.Cause(lifetime)) })
	return ctx, func() { stopAfter() }, cancel
}
