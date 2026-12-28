package graphql

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestJsonWriter(t *testing.T) {
	obj := NewFieldSet([]CollectedField{
		{Field: &ast.Field{Alias: "test"}},
		{Field: &ast.Field{Alias: "array"}},
		{Field: &ast.Field{Alias: "emptyArray"}},
		{Field: &ast.Field{Alias: "child"}},
	})
	obj.Values[0] = MarshalInt(10)

	obj.Values[1] = &Array{
		MarshalInt(1),
		MarshalString("2"),
		MarshalBoolean(true),
		False,
		Null,
		MarshalFloat(1.3),
		True,
	}

	obj.Values[2] = &Array{}

	child2 := NewFieldSet([]CollectedField{
		{Field: &ast.Field{Alias: "child"}},
	})
	child2.Values[0] = Null

	child1 := NewFieldSet([]CollectedField{
		{Field: &ast.Field{Alias: "child"}},
	})
	child1.Values[0] = child2

	obj.Values[3] = child1

	b := &bytes.Buffer{}
	obj.MarshalGQL(b)

	require.JSONEq(
		t,
		`{"test":10,"array":[1,"2",true,false,null,1.3,true],"emptyArray":[],"child":{"child":{"child":null}}}`,
		b.String(),
	)
}

func TestWrapContextMarshalerErrorPropagation(t *testing.T) {
	newCtx := func() (context.Context, *OperationContext) {
		ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, nil)
		oc := &OperationContext{
			ResolverMiddleware: func(ctx context.Context, next Resolver) (any, error) {
				return next(ctx)
			},
		}
		return ctx, oc
	}

	resolveWith := func(
		ctx context.Context,
		oc *OperationContext,
		nonNull bool,
		marked bool,
		partial bool,
		marshalErr error,
	) Marshaler {
		field := CollectedField{Field: &ast.Field{Alias: "value", Name: "value"}}
		return ResolveField(
			ctx,
			oc,
			field,
			func(ctx context.Context, field CollectedField) (*FieldContext, error) {
				return &FieldContext{Object: "Query", Field: field}, nil
			},
			func(ctx context.Context) (any, error) {
				if marked {
					MarkNonNull(ctx)
				}
				return "ok", nil
			},
			nil,
			func(ctx context.Context, _ ast.SelectionSet, _ string) Marshaler {
				cm := ContextWriterFunc(func(ctx context.Context, w io.Writer) error {
					if partial {
						_, _ = io.WriteString(w, `"unterminated`)
					}
					if marshalErr != nil {
						return marshalErr
					}
					_, err := io.WriteString(w, `"complete"`)
					return err
				})
				return WrapContextMarshaler(ctx, cm)
			},
			false,
			nonNull,
		)
	}

	t.Run("nullable field writes buffered output on success", func(t *testing.T) {
		ctx, oc := newCtx()
		m := resolveWith(ctx, oc, false, false, false, nil)
		var b bytes.Buffer
		m.MarshalGQL(&b)
		require.Equal(t, `"complete"`, b.String())
		require.Empty(t, GetErrors(ctx))
	})

	t.Run("nullable field error returns Null and records path", func(t *testing.T) {
		ctx, oc := newCtx()
		m := resolveWith(ctx, oc, false, false, true, errors.New("write failed"))
		require.True(t, m == Null)
		var b bytes.Buffer
		m.MarshalGQL(&b)
		require.Equal(t, "null", b.String())
		require.EqualError(t, GetErrors(ctx), "input: value write failed\n")
	})

	t.Run("non-null field error propagates Null to enclosing object", func(t *testing.T) {
		ctx, oc := newCtx()
		m := resolveWith(ctx, oc, true, false, true, errors.New("write failed"))
		require.True(t, m == Null, "non-null fields must return Null on marshaler failure")

		obj := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
		obj.Values[0] = m
		if obj.Values[0] == Null {
			obj.Invalids++
		}
		require.Equal(t, uint32(1), obj.Invalids)
		var result Marshaler = obj
		if obj.Invalids > 0 {
			result = Null
		}
		var b bytes.Buffer
		result.MarshalGQL(&b)
		require.Equal(t, "null", b.String())
	})

	t.Run("non-null list element error nulls the list", func(t *testing.T) {
		ctx, oc := newCtx()
		require.NotNil(t, oc)
		listField := CollectedField{Field: &ast.Field{Alias: "items", Name: "items"}}
		listCtx := WithFieldContext(ctx, &FieldContext{Object: "Query", Field: listField})
		arr := MarshalSliceInOrder(listCtx, 2, func(ctx context.Context, i int) Marshaler {
			if i == 1 {
				cm := ContextWriterFunc(func(ctx context.Context, w io.Writer) error {
					_, _ = io.WriteString(w, `"partial`)
					return errors.New("element failed")
				})
				return WrapContextMarshaler(ctx, cm)
			}
			return WrapContextMarshaler(ctx, ContextWriterFunc(func(ctx context.Context, w io.Writer) error {
				_, err := io.WriteString(w, `"ok"`)
				return err
			}))
		})
		list := NullIfAnyNull(arr)
		require.True(t, list == Null, "non-null elements must be Null so NullIfAnyNull nulls the list")
		var b bytes.Buffer
		list.MarshalGQL(&b)
		require.EqualError(t, GetErrors(ctx), "input: items[1] element failed\n")
		require.Equal(t, ast.Path{ast.PathName("items"), ast.PathIndex(1)}, GetErrors(ctx)[0].Path)
	})

	t.Run("marked field error propagates RequiredNull", func(t *testing.T) {
		ctx, oc := newCtx()
		m := resolveWith(ctx, oc, false, true, false, errors.New("write failed"))
		require.True(t, m == RequiredNull)
		require.EqualError(t, GetErrors(ctx), "input: value write failed\n")
	})
}
