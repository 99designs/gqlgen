package graphql

import (
	"context"
	"slices"
	"sync"

	"golang.org/x/sync/semaphore"
)

// MarshalSliceConcurrently marshals a slice of elements concurrently, writing
// each result into the returned Array.
//
// The marshalElement callback is called for each index and receives a context
// that already has a FieldContext with Index set. The callback should set
// FieldContext.Result and perform the actual marshaling.
//
// workerLimit of 0 means unlimited concurrency.
//
// Every element of the returned Array is set, because Array.MarshalGQL
// marshals each one. An element that could not be marshalled holds Null, as
// one whose resolver returned an error would: one whose marshalElement
// panicked (recovered unless omitPanicHandler), or, with a workerLimit, one
// not yet started when ctx is cancelled, reported once as ctx.Err(). A
// nullable element thus reports null in place, and for non-null elements the
// caller's non-null check nulls the whole list.
func MarshalSliceConcurrently(
	ctx context.Context,
	length int,
	workerLimit int64,
	omitPanicHandler bool,
	marshalElement func(ctx context.Context, i int) Marshaler,
) Array {
	ret := make(Array, length)
	if length == 0 {
		return ret
	}

	isLen1 := length == 1

	if isLen1 {
		i := 0
		fc := &FieldContext{
			Index: &i,
		}
		childCtx := WithFieldContext(ctx, fc)
		if omitPanicHandler {
			ret[0] = marshalElement(childCtx, 0)
		} else {
			func() {
				defer func() {
					if r := recover(); r != nil {
						AddError(childCtx, Recover(childCtx, r))
						ret[0] = Null
					}
				}()
				ret[0] = marshalElement(childCtx, 0)
			}()
		}
		return ret
	}

	// Multiple elements: use goroutines.
	var wg sync.WaitGroup
	var sm *semaphore.Weighted
	if workerLimit > 0 {
		sm = semaphore.NewWeighted(workerLimit)
	}

	for i := range length {
		fc := &FieldContext{
			Index: &i,
		}
		childCtx := WithFieldContext(ctx, fc)

		f := func(i int) {
			defer wg.Done()
			if sm != nil {
				defer sm.Release(1)
			}
			if !omitPanicHandler {
				defer func() {
					if r := recover(); r != nil {
						AddError(childCtx, Recover(childCtx, r))
						ret[i] = Null
					}
				}()
			}
			ret[i] = marshalElement(childCtx, i)
		}

		if sm != nil {
			if err := sm.Acquire(ctx, 1); err != nil {
				AddError(childCtx, ctx.Err())
				// No worker owns these slots, so they are safe to write here.
				for j := i; j < length; j++ {
					ret[j] = Null
				}
				break
			}
		}

		wg.Add(1)
		go f(i)
	}

	wg.Wait()
	return ret
}

// MarshalSliceInOrder marshals the elements of a list of scalars one after
// another on the calling goroutine. marshalElement receives a context whose
// FieldContext is the list field's with the index of the element added, so an
// error recorded for an element, such as a null in a list of non-null scalars,
// ends its path with the index, and a context-aware scalar still sees its field.
//
// That FieldContext is only built when something asks for it, which on the normal
// path nothing does, so a list costs one allocation more than a plain loop. The
// context passed to marshalElement is only valid during that call: a Marshaler
// made by [WrapContextMarshaler], and a nested list, are given a fixed copy, while
// a context kept in any other way reports the list's position after the loop.
func MarshalSliceInOrder(
	ctx context.Context,
	length int,
	marshalElement func(ctx context.Context, i int) Marshaler,
) Array {
	ret := make(Array, length)
	if length == 0 {
		return ret
	}

	// A nested list is an element of its outer list, so fix that position first.
	if outer, ok := ctx.(*listElementContext); ok && !outer.done {
		ctx = outer.detach()
	}

	elements := &listElementContext{Context: ctx, list: GetFieldContext(ctx)}
	for i := range length {
		elements.index, elements.element = i, nil
		ret[i] = marshalElement(elements, i)

		// A context marshaler writes, and may report an error, after the loop.
		if m, ok := ret[i].(contextMarshalerAdapter); ok && m.Context == context.Context(elements) {
			m.Context = elements.detach()
			ret[i] = m
		}
	}
	elements.done = true
	return ret
}

// listElementContext is the context MarshalSliceInOrder passes to each element of
// one list. It stands for the element at index, and answers a request for the
// FieldContext with that element's, built on the first request. Once the loop is
// done it answers with the list field's own, so a context kept past its element
// can report the list's position but never another element's.
//
// It is not safe for concurrent use. MarshalSliceInOrder alone moves index and sets
// done, and element is built from index on demand and dropped when index moves.
type listElementContext struct {
	context.Context

	list    *FieldContext // the list field's, nil outside a field
	index   int
	element *FieldContext // the element's, built on demand
	done    bool
}

func (c *listElementContext) Value(key any) any {
	if key != resolverCtx {
		return c.Context.Value(key)
	}
	if c.done {
		return c.list
	}
	return c.fieldContext()
}

// fieldContext returns the FieldContext of the element at index: a copy of the
// list field's, so that a context-aware scalar sees what it would see for the
// field, with Parent and Index set so that its path ends with the index.
func (c *listElementContext) fieldContext() *FieldContext {
	if c.element == nil {
		var fc FieldContext
		if c.list != nil {
			fc = *c.list
		}
		index := c.index
		fc.Parent, fc.Index = c.list, &index
		c.element = &fc
	}
	return c.element
}

// detach returns a context fixed at the current element, for one that outlives
// the call to marshalElement.
func (c *listElementContext) detach() context.Context {
	// Not WithFieldContext, which would set Parent on the shared FieldContext.
	return context.WithValue(c.Context, resolverCtx, c.fieldContext())
}

// NullIfAnyNull returns Null when an element of list is Null, and list otherwise.
// Generated code calls it for a list whose elements are non-null, so that a null
// element nulls the list, as the spec propagates a null to the nearest nullable
// position. The element has already reported the error that explains the null.
func NullIfAnyNull(list Array) Marshaler {
	if slices.Contains(list, Marshaler(Null)) {
		return Null
	}
	return list
}
