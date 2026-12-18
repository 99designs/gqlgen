package graphql

import (
	"context"
	"fmt"
)

// FieldInfo is what the generated executor knows about a schema field before any request
// arrives: everything a FieldContext needs except the request's CollectedField and the
// arguments parsed from it. Generated code declares one per field as a package-level
// variable and passes its address, so building a FieldContext needs no per-field code.
//
// EC is the generated execution context. A FieldInfo is never modified after
// initialization and is shared by every request.
type FieldInfo[EC any] struct {
	// Object is the name of the object type that declares the field.
	Object string
	// Child is the FieldContext.Child of a field whose type has no fields to select: a
	// scalar, enum, interface or union. Generated code shares one per type. It is nil
	// when the field returns an object; ChildObject is set instead.
	Child func(ctx context.Context, field CollectedField) (*FieldContext, error)
	// ChildObject is the name of the object type the field returns, whose fields'
	// FieldInfo the FieldContext.Child looks up through EC. It is empty when Child is set.
	// A name rather than a function, because the generated lookup refers to every
	// FieldInfo, and a FieldInfo referring back to it would be an initialization cycle in
	// any schema with a recursive type.
	ChildObject string
	// Args parses the field's raw arguments. It is nil when the field takes none.
	Args func(ec EC, ctx context.Context, rawArgs map[string]any) (map[string]any, error)
	// IsMethod and IsResolver become the FieldContext fields of the same names.
	IsMethod, IsResolver bool
}

// FieldInfoLookup is implemented by the generated execution context, EC, so that the
// FieldContext.Child of a field returning an object can find the FieldInfo of its fields.
type FieldInfoLookup[EC any] interface {
	// LookupFieldInfo returns the FieldInfo of the named field of the named object type,
	// or nil when the object has no field of that name.
	LookupFieldInfo(object, field string) *FieldInfo[EC]
}

// NewFieldContext builds the FieldContext of field from info and parses its arguments, if
// it takes any. ResolveField calls it for every field, and generated code for fields that
// return a root type.
//
// Requires: info describes field's definition.
// Ensures:  the FieldContext is returned even with an error, which is non-nil only when
// parsing the arguments failed and has already been reported through oc. When
// recoverFromPanic is set, a panic while parsing is reported and returned the same way,
// as a resolver panic would be.
func NewFieldContext[EC FieldInfoLookup[EC]](
	ctx context.Context,
	oc *OperationContext,
	ec EC,
	field CollectedField,
	info *FieldInfo[EC],
	recoverFromPanic bool,
) (*FieldContext, error) {
	fc := &FieldContext{
		Object:     info.Object,
		Field:      field,
		IsMethod:   info.IsMethod,
		IsResolver: info.IsResolver,
		Child:      info.Child,
	}
	if fc.Child == nil {
		fc.Child = func(ctx context.Context, child CollectedField) (*FieldContext, error) {
			childInfo := ec.LookupFieldInfo(info.ChildObject, child.Name)
			if childInfo == nil {
				return nil, fmt.Errorf(
					"no field named %q was found under type %s",
					child.Name,
					info.ChildObject,
				)
			}
			return NewFieldContext(ctx, oc, ec, child, childInfo, recoverFromPanic)
		}
	}
	if info.Args == nil {
		return fc, nil
	}
	return fc, parseFieldArgs(ctx, oc, ec, fc, info.Args, recoverFromPanic)
}

// parseFieldArgs sets fc.Args from fc.Field's raw arguments. It is kept apart from
// NewFieldContext so that the deferred recover is paid only by fields that take
// arguments.
func parseFieldArgs[EC any](
	ctx context.Context,
	oc *OperationContext,
	ec EC,
	fc *FieldContext,
	args func(ec EC, ctx context.Context, rawArgs map[string]any) (map[string]any, error),
	recoverFromPanic bool,
) (err error) {
	if recoverFromPanic {
		defer func() {
			if r := recover(); r != nil {
				err = oc.Recover(ctx, r)
				oc.Error(ctx, err)
			}
		}()
	}
	ctx = WithFieldContext(ctx, fc)
	if fc.Args, err = args(ec, ctx, fc.Field.ArgumentMap(oc.Variables)); err != nil {
		oc.Error(ctx, err)
		return err
	}
	return nil
}
