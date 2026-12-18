package graphql

import (
	"context"
	"io"

	"github.com/vektah/gqlparser/v2/ast"
)

// ResolveField resolves field for the generated executor: it builds the field's
// FieldContext from info, runs fieldResolver through middlewareChain and the operation's
// resolver middleware, and marshals the result. ec is the generated execution context,
// which info's argument parser and FieldContext.Child need. A resolver panic is reported
// as a field error when recoverFromPanic is set, and nonNull is whether the schema
// declares the field non-null.
func ResolveField[EC FieldInfoLookup[EC], T any](
	ctx context.Context,
	oc *OperationContext,
	ec EC,
	field CollectedField,
	info *FieldInfo[EC],
	fieldResolver func(ctx context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	marshal func(ctx context.Context, sel ast.SelectionSet, v T) Marshaler,
	recoverFromPanic bool,
	nonNull bool,
) Marshaler {
	return resolveField[EC, T, Marshaler](
		ctx,
		oc,
		ec,
		field,
		info,
		fieldResolver,
		middlewareChain,
		recoverFromPanic,
		nonNull,
		Null,
		RequiredNull,
		func(ctx context.Context, res T) Marshaler {
			return marshal(ctx, field.Selections, res)
		},
	)
}

// ResolveFieldStream is ResolveField for a subscription field: the resolver returns a
// channel, and the returned function yields one marshaler per value received from it, or
// nil once the channel is closed or ctx is done.
func ResolveFieldStream[EC FieldInfoLookup[EC], T any](
	ctx context.Context,
	oc *OperationContext,
	ec EC,
	field CollectedField,
	info *FieldInfo[EC],
	fieldResolver func(context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	marshal func(ctx context.Context, sel ast.SelectionSet, v T) Marshaler,
	recoverFromPanic bool,
	nonNull bool,
) func(context.Context) Marshaler {
	return resolveField(
		ctx,
		oc,
		ec,
		field,
		info,
		fieldResolver,
		middlewareChain,
		recoverFromPanic,
		nonNull,
		nil,
		nil,
		func(ctx context.Context, res <-chan T) func(context.Context) Marshaler {
			return func(ctx context.Context) Marshaler {
				select {
				case v, ok := <-res:
					if !ok {
						return nil
					}
					return WriterFunc(func(w io.Writer) {
						w.Write([]byte{'{'})
						MarshalString(field.Alias).MarshalGQL(w)
						w.Write([]byte{':'})
						marshal(ctx, field.Selections, v).MarshalGQL(w)
						w.Write([]byte{'}'})
					})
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
// context is passed through unchanged.
func ResolveFieldStreamWithEventContext[EC FieldInfoLookup[EC], T any](
	ctx context.Context,
	oc *OperationContext,
	ec EC,
	field CollectedField,
	info *FieldInfo[EC],
	fieldResolver func(context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	marshal func(ctx context.Context, sel ast.SelectionSet, v T) Marshaler,
	recoverFromPanic bool,
	nonNull bool,
) func(context.Context) (context.Context, Marshaler) {
	return resolveField(
		ctx,
		oc,
		ec,
		field,
		info,
		fieldResolver,
		middlewareChain,
		recoverFromPanic,
		nonNull,
		nil,
		nil,
		func(ctx context.Context, res <-chan Event[T]) func(context.Context) (context.Context, Marshaler) {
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
					return eventCtx, WriterFunc(func(w io.Writer) {
						w.Write([]byte{'{'})
						MarshalString(field.Alias).MarshalGQL(w)
						w.Write([]byte{':'})
						marshal(ctx, field.Selections, ev.Value).MarshalGQL(w)
						w.Write([]byte{'}'})
					})
				case <-ctx.Done():
					return ctx, nil
				}
			}
		},
	)
}

func resolveField[EC FieldInfoLookup[EC], T, R any](
	ctx context.Context,
	oc *OperationContext,
	ec EC,
	field CollectedField,
	info *FieldInfo[EC],
	fieldResolver func(ctx context.Context) (any, error),
	middlewareChain func(ctx context.Context, next Resolver) Resolver,
	recoverFromPanic bool,
	nonNull bool,
	defaultResult R,
	requiredNullResult R,
	result func(ctx context.Context, res T) R,
) (ret R) {
	fc, err := NewFieldContext(ctx, oc, ec, field, info, recoverFromPanic)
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
		if nonNull || fc.NonNull {
			AddInvalidNullError(ctx, "")
		}
		if fc.NonNull && !nonNull {
			return requiredNullResult
		}
		return defaultResult
	}
	if res, ok := resTmp.(T); ok {
		fc.Result = res
		return result(ctx, res)
	}
	if res, ok := resTmp.(R); ok {
		fc.Result = res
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
