package graphql

import (
	"context"
	"io"

	"github.com/vektah/gqlparser/v2/ast"
)

func ResolveField[T any](
	ctx context.Context,
	oc *OperationContext,
	field CollectedField,
	initializeFieldContext func(ctx context.Context, field CollectedField) (*FieldContext, error),
	fieldResolver func(ctx context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	marshal func(ctx context.Context, sel ast.SelectionSet, v T) Marshaler,
	recoverFromPanic bool,
	nonNull bool,
) Marshaler {
	return resolveField[T, Marshaler](
		ctx,
		oc,
		field,
		initializeFieldContext,
		fieldResolver,
		middlewareChain,
		recoverFromPanic,
		nonNull,
		Null,
		RequiredNull,
		nilFieldResult,
		func(ctx context.Context, res T) Marshaler {
			return propagateMarkedNull(ctx, nonNull, marshal(ctx, field.Selections, res))
		},
	)
}

// ResolveFieldStream resolves a subscription field. The function it returns
// yields one marshaler for each event sent on the field's channel, and nil once
// the channel is closed or the context is canceled.
//
// When the subscription cannot start, because the resolver failed, panicked or
// produced no channel, ResolveFieldStream records an error for the field and
// returns a stream that has already ended. The executor answers with that error
// and never reads the stream. It returns nil only when a directive or
// middleware returns a nil stream function itself.
func ResolveFieldStream[T any](
	ctx context.Context,
	oc *OperationContext,
	field CollectedField,
	initializeFieldContext func(ctx context.Context, field CollectedField) (*FieldContext, error),
	fieldResolver func(context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	marshal func(ctx context.Context, sel ast.SelectionSet, v T) Marshaler,
	recoverFromPanic bool,
	nonNull bool,
) func(context.Context) Marshaler {
	return resolveField(
		ctx,
		oc,
		field,
		initializeFieldContext,
		fieldResolver,
		middlewareChain,
		recoverFromPanic,
		nonNull,
		endedStream,
		endedStream,
		nilStreamResult,
		func(ctx context.Context, res <-chan T) func(context.Context) Marshaler {
			fc := GetFieldContext(ctx)
			if res == nil {
				return nilStreamResult(ctx, fc, nonNull)
			}
			efc := eventFieldContext(fc)
			return func(ctx context.Context) Marshaler {
				select {
				case v, ok := <-res:
					if !ok {
						return nil
					}
					return marshalEvent(withEventFieldContext(ctx, efc), field, nonNull, marshal, v)
				case <-ctx.Done():
					return nil
				}
			}
		},
	)
}

// ResolveFieldStreamWithEventContext is the streaming-field resolver used for
// subscription fields marked with @subscriptionContext. Like
// [ResolveFieldStream] it returns a function that yields one marshaler per
// channel receive, but the channel element type is [Event][T] rather than T,
// and the returned function emits both the per-event context (from
// [Event].Context) and the marshaler. When [Event].Context is nil the input
// context is passed through unchanged. When the subscription cannot start, it
// records an error and returns an ended stream, as [ResolveFieldStream] does.
func ResolveFieldStreamWithEventContext[T any](
	ctx context.Context,
	oc *OperationContext,
	field CollectedField,
	initializeFieldContext func(ctx context.Context, field CollectedField) (*FieldContext, error),
	fieldResolver func(context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	marshal func(ctx context.Context, sel ast.SelectionSet, v T) Marshaler,
	recoverFromPanic bool,
	nonNull bool,
) func(context.Context) (context.Context, Marshaler) {
	return resolveField(
		ctx,
		oc,
		field,
		initializeFieldContext,
		fieldResolver,
		middlewareChain,
		recoverFromPanic,
		nonNull,
		endedEventStream,
		endedEventStream,
		nilEventStreamResult,
		func(ctx context.Context, res <-chan Event[T]) func(context.Context) (context.Context, Marshaler) {
			fc := GetFieldContext(ctx)
			if res == nil {
				return nilEventStreamResult(ctx, fc, nonNull)
			}
			efc := eventFieldContext(fc)
			return func(ctx context.Context) (context.Context, Marshaler) {
				select {
				case ev, ok := <-res:
					if !ok {
						return ctx, nil
					}
					eventCtx := ev.Context
					if eventCtx == nil {
						eventCtx = ctx
					}
					ctx = withEventFieldContext(ctx, efc)
					return eventCtx, marshalEvent(ctx, field, nonNull, marshal, ev.Value)
				case <-ctx.Done():
					return ctx, nil
				}
			}
		},
	)
}

// eventFieldContext returns a copy of fc that the events of the field are
// marshaled with, marked so that a nil event is reported as one rather than as a
// nil from the resolver. It is copied once per subscription, because fc remains
// the context the resolver ran with.
func eventFieldContext(fc *FieldContext) *FieldContext {
	efc := *fc
	efc.isEvent = true
	return &efc
}

// withEventFieldContext puts the field context of a subscription field on the
// context of one of its events. The executor builds that context for each event,
// so without this the errors of the event have no path. WithFieldContext is not
// used because it would reset fc.Parent.
func withEventFieldContext(ctx context.Context, fc *FieldContext) context.Context {
	return context.WithValue(ctx, resolverCtx, fc)
}

// SubscriptionEventContext returns the function that prepares the context of each event
// of a subscription field for marshaling, as [ResolveFieldStream] does. fc is the context
// that the resolver of the field ran with. It serves executors that marshal the events
// themselves, such as that of the table mode.
func SubscriptionEventContext(fc *FieldContext) func(ctx context.Context) context.Context {
	efc := eventFieldContext(fc)
	return func(ctx context.Context) context.Context {
		return withEventFieldContext(ctx, efc)
	}
}

// marshalEvent marshals one event of a subscription field as the data of its
// response. A null in a non-null field, or in one marked with [MarkNonNull],
// makes that data null, as it would for a field of a query.
func marshalEvent[T any](
	ctx context.Context,
	field CollectedField,
	nonNull bool,
	marshal func(ctx context.Context, sel ast.SelectionSet, v T) Marshaler,
	v T,
) Marshaler {
	value := propagateMarkedNull(ctx, nonNull, marshal(ctx, field.Selections, v))
	if value == RequiredNull || (nonNull && value == Null) {
		return Null
	}
	return WriterFunc(func(w io.Writer) {
		w.Write([]byte{'{'})
		MarshalString(field.Alias).MarshalGQL(w)
		w.Write([]byte{':'})
		value.MarshalGQL(w)
		w.Write([]byte{'}'})
	})
}

func resolveField[T, R any](
	ctx context.Context,
	oc *OperationContext,
	field CollectedField,
	initializeFieldContext func(ctx context.Context, field CollectedField) (*FieldContext, error),
	fieldResolver func(ctx context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	recoverFromPanic bool,
	nonNull bool,
	defaultResult R,
	requiredNullResult R,
	nilResult func(ctx context.Context, fc *FieldContext, nonNull bool) R,
	result func(ctx context.Context, res T) R,
) (ret R) {
	fc, err := initializeFieldContext(ctx, field)
	if err != nil {
		return defaultResult
	}
	ctx = WithFieldContext(ctx, fc)

	if recoverFromPanic {
		defer func() {
			if r := recover(); r != nil {
				oc.Error(ctx, oc.Recover(ctx, r))
				ret = defaultResult
			}
		}()
	}

	next := func(rctx context.Context) (any, error) {
		ctx = rctx // use context from middleware stack in children
		return fieldResolver(rctx)
	}

	if middlewareChain != nil {
		next = middlewareChain(ctx, next)
	}

	resTmp, err := oc.ResolverMiddleware(ctx, next)
	if err != nil {
		oc.Error(ctx, AddFieldLocationToError(ctx, err))
		if fc.NonNull && !nonNull {
			return requiredNullResult
		}
		return defaultResult
	}
	if resTmp == nil {
		return nilResult(ctx, fc, nonNull)
	}
	if res, ok := resTmp.(T); ok {
		fc.Result = resTmp
		return result(ctx, res)
	}
	if res, ok := resTmp.(R); ok {
		fc.Result = resTmp
		return res
	}
	var t T
	oc.Errorf(
		ctx,
		`unexpected type %T from middleware/directive chain, should be %T`,
		resTmp,
		t,
	)
	return defaultResult
}

// nilFieldResult is the result of a field whose resolver chain returned nil: null,
// or an invalid-null error when the field is non-null.
func nilFieldResult(ctx context.Context, fc *FieldContext, nonNull bool) Marshaler {
	if nonNull || fc.NonNull {
		AddInvalidNullError(ctx, "")
	}
	if fc.NonNull && !nonNull {
		return RequiredNull
	}
	return Null
}

// propagateMarkedNull returns RequiredNull in place of the Null that a field
// marked with [MarkNonNull], and nullable in the schema, was marshaled to, so
// the null propagates to the parent as it would for a non-null field. Any other
// value is returned unchanged.
//
// The check runs on the marshaled value rather than on the resolver's result
// because the marshaler is what decides that a nullable field is null: the
// result may be a nil pointer, slice or map, which is not == nil once it is an
// any, a value the marshaler maps to null, or an object or list that a non-null
// child nulled. That child already recorded the error that explains the null,
// so an invalid-null error is added only when nothing within the field's path
// has errored. The comparison relies on the contract documented on [Null].
func propagateMarkedNull(ctx context.Context, nonNull bool, v Marshaler) Marshaler {
	if v != Null || nonNull {
		return v
	}
	fc := GetFieldContext(ctx)
	if !fc.NonNull {
		return v
	}
	if !hasErrorWithin(ctx, fc.Path()) {
		AddInvalidNullError(ctx, "")
	}
	return RequiredNull
}

// PropagateMarkedNull returns what [ResolveField] returns for a field, nullable in the
// schema, that was marshaled to v: [RequiredNull] where v is [Null] and the field was marked
// with [MarkNonNull]. It serves executors that resolve the fields themselves, such as that
// of the table mode.
func PropagateMarkedNull(ctx context.Context, v Marshaler) Marshaler {
	return propagateMarkedNull(ctx, false, v)
}

// endedStream and endedEventStream are the streams of a subscription that could
// not start. Every path that returns one has recorded an error, or left it to
// initializeFieldContext as generated code's NewFieldContextWithArgs does, and
// the executor answers with that error without reading the stream. Returning
// them instead of nil means a path that missed its error ends the subscription
// rather than calling a nil function.
func endedStream(context.Context) Marshaler { return nil }

func endedEventStream(ctx context.Context) (context.Context, Marshaler) { return ctx, nil }

// nilStreamResult and nilEventStreamResult take nonNull only to fit resolveField's
// nilResult. A missing stream is reported the same way at either nullability.
func nilStreamResult(
	ctx context.Context,
	fc *FieldContext,
	_ bool,
) func(context.Context) Marshaler {
	addNilStreamError(ctx, fc)
	return endedStream
}

func nilEventStreamResult(
	ctx context.Context,
	fc *FieldContext,
	_ bool,
) func(context.Context) (context.Context, Marshaler) {
	addNilStreamError(ctx, fc)
	return endedEventStream
}

// addNilStreamError reports a subscription field that produced no stream,
// either as nil or as a nil channel. It is not an invalid null: the field's
// type describes its events, and a missing stream means the subscription could
// not start, whatever that type's nullability.
func addNilStreamError(ctx context.Context, fc *FieldContext) {
	if HasFieldError(ctx, fc) {
		return
	}
	name := fieldName(fc)
	if fc.Object != "" {
		name = fc.Object + "." + name
	}
	AddErrorf(ctx, "cannot subscribe to field %s: the resolver returned a nil stream", name)
}
