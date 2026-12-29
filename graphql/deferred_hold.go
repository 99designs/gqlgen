package graphql

import (
	"context"
	"slices"
	"sync"

	"github.com/vektah/gqlparser/v2/ast"
)

// deferHold keeps the deferred groups registered while one payload is built,
// so that none starts before the payload is complete and none under a location
// that null propagation removed from the payload starts at all. A payload is
// the first response, or the value of one field of a started deferred group,
// which the label that delivers the field sends.
type deferHold struct {
	// mu guards groups: sibling fields and list elements of the payload
	// register groups and report nulls from goroutines of their own.
	mu     sync.Mutex
	groups []heldGroup
}

type heldGroup struct {
	group DeferredGroup
	// path is where the group's payloads are placed.
	path ast.Path
}

// hold keeps g until take.
func (h *deferHold) hold(g heldGroup) {
	h.mu.Lock()
	h.groups = append(h.groups, g)
	h.mu.Unlock()
}

// dropUnder drops the held groups at or under location, which null
// propagation removed from the payload. An empty location is the payload's
// root, and drops every group.
//
// Dropping at once rather than when the payload is taken is sound because a
// location is nulled only after all of it has resolved, so every group under
// it is already held; none can be held later.
func (h *deferHold) dropUnder(location ast.Path) {
	h.mu.Lock()
	h.groups = slices.DeleteFunc(h.groups, func(g heldGroup) bool {
		return pathAtOrUnder(g.path, location)
	})
	h.mu.Unlock()
}

// take returns the held groups and empties the hold. The caller owns the
// returned slice.
func (h *deferHold) take() []heldGroup {
	h.mu.Lock()
	defer h.mu.Unlock()
	groups := h.groups
	h.groups = nil
	return groups
}

// pathAtOrUnder reports whether path equals ancestor or is nested under it.
// Paths are compared segment by segment, never as strings, so [1] is not
// under [10]. Every path is under the empty path, the operation root.
func pathAtOrUnder(path, ancestor ast.Path) bool {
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

type deferHoldKey struct{}

// withDeferHold returns a context under which deferred groups and nulls are
// recorded in h.
func withDeferHold(ctx context.Context, h *deferHold) context.Context {
	return context.WithValue(ctx, deferHoldKey{}, h)
}

// holdFields gives each field of fs a hold of its own, carried in the context
// the field resolves under, so that the groups registered while the field
// resolves wait for the label that delivers its value. It returns the holds
// indexed by field and must be called before fs is dispatched.
func holdFields(fs *FieldSet) []deferHold {
	holds := make([]deferHold, len(fs.Values))
	for i := range fs.delayed {
		task := fs.delayed[i]
		h := &holds[task.i]
		fs.delayed[i].f = func(ctx context.Context) Marshaler {
			return task.f(withDeferHold(ctx, h))
		}
	}
	return holds
}

// labelCount returns the number of payloads groups will send, one per label.
func labelCount(groups []heldGroup) int {
	n := 0
	for _, g := range groups {
		n += len(g.group.Defers)
	}
	return n
}
