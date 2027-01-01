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
	errWrite := errors.New("write failed")

	// A field resolved through ResolveField, whose ContextMarshaler writes written
	// and then returns err.
	resolve := func(ctx context.Context, nonNull, marked bool, written string, err error) Marshaler {
		oc := &OperationContext{
			ResolverMiddleware: func(ctx context.Context, next Resolver) (any, error) {
				return next(ctx)
			},
		}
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
				return WrapContextMarshaler(ctx, ContextWriterFunc(
					func(ctx context.Context, w io.Writer) error {
						_, _ = io.WriteString(w, written)
						return err
					}))
			},
			false,
			nonNull,
		)
	}

	for _, tc := range []struct {
		name    string
		nonNull bool
		marked  bool
		written string
		err     error
		// wantNull is Null or RequiredNull, compared by identity because the
		// executor propagates them by identity; nil when the field has a value.
		wantNull Marshaler
		wantJSON string
		wantErrs string
	}{
		{
			name:     "success writes what the marshaler wrote",
			written:  `"complete"`,
			wantJSON: `"complete"`,
		},
		{
			name:     "error discards the partial write of a nullable field",
			written:  `"unterminated`,
			err:      errWrite,
			wantNull: Null,
			wantJSON: `null`,
			wantErrs: "input: value write failed\n",
		},
		{
			name:     "error of a non-null field returns Null for its parent to propagate",
			nonNull:  true,
			written:  `"unterminated`,
			err:      errWrite,
			wantNull: Null,
			wantJSON: `null`,
			wantErrs: "input: value write failed\n",
		},
		{
			name:     "error of a field marked non-null returns RequiredNull",
			marked:   true,
			err:      errWrite,
			wantNull: RequiredNull,
			wantJSON: `null`,
			wantErrs: "input: value write failed\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, nil)
			m := resolve(ctx, tc.nonNull, tc.marked, tc.written, tc.err)

			if tc.wantNull != nil {
				require.Same(t, tc.wantNull, m)
			} else {
				require.NotSame(t, Null, m)
				require.NotSame(t, RequiredNull, m)
			}
			var b bytes.Buffer
			m.MarshalGQL(&b)
			require.Equal(t, tc.wantJSON, b.String())
			if tc.wantErrs == "" {
				require.Empty(t, GetErrors(ctx))
			} else {
				require.EqualError(t, GetErrors(ctx), tc.wantErrs)
			}
		})
	}

	t.Run("error of a non-null list element nulls the list", func(t *testing.T) {
		ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, nil)
		ctx = WithFieldContext(ctx, &FieldContext{
			Object: "Query",
			Field:  CollectedField{Field: &ast.Field{Alias: "items", Name: "items"}},
		})
		list := MarshalSliceInOrder(ctx, 2, func(ctx context.Context, i int) Marshaler {
			return WrapContextMarshaler(ctx, ContextWriterFunc(
				func(ctx context.Context, w io.Writer) error {
					if i == 1 {
						_, _ = io.WriteString(w, `"partial`)
						return errors.New("element failed")
					}
					_, err := io.WriteString(w, `"ok"`)
					return err
				}))
		})

		require.Same(t, Null, NullIfAnyNull(list))
		require.EqualError(t, GetErrors(ctx), "input: items[1] element failed\n")
	})
}
