package graphql

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

// fieldInfoEC stands in for a generated execution context.
type fieldInfoEC struct {
	argsErr   error
	argsPanic any
	// argsSeen is the FieldContext in scope while the arguments were parsed.
	argsSeen *FieldContext
	// lookups records each LookupFieldInfo call as "Object.field".
	lookups []string
}

func (ec *fieldInfoEC) args(ctx context.Context, rawArgs map[string]any) (map[string]any, error) {
	ec.argsSeen = GetFieldContext(ctx)
	if ec.argsPanic != nil {
		panic(ec.argsPanic)
	}
	if ec.argsErr != nil {
		return nil, ec.argsErr
	}
	return map[string]any{"id": rawArgs["id"]}, nil
}

// LookupFieldInfo knows a single field, "name", on every object.
func (ec *fieldInfoEC) LookupFieldInfo(object, field string) *FieldInfo[*fieldInfoEC] {
	ec.lookups = append(ec.lookups, object+"."+field)
	if field != "name" {
		return nil
	}
	return &FieldInfo[*fieldInfoEC]{
		Object: object,
		Child: func(context.Context, CollectedField) (*FieldContext, error) {
			return nil, errors.New("field of type String does not have child fields")
		},
	}
}

func TestNewFieldContext(t *testing.T) {
	field := CollectedField{Field: &ast.Field{
		Name:  "user",
		Alias: "user",
		Arguments: ast.ArgumentList{
			{Name: "id", Value: &ast.Value{Kind: ast.Variable, Raw: "userID"}},
		},
		Definition: &ast.FieldDefinition{
			Name:      "user",
			Arguments: ast.ArgumentDefinitionList{{Name: "id", Type: ast.NamedType("Int", nil)}},
		},
	}}
	leafErr := errors.New("field of type String does not have child fields")
	leafChild := func(context.Context, CollectedField) (*FieldContext, error) { return nil, leafErr }

	tests := map[string]struct {
		info             FieldInfo[*fieldInfoEC]
		ec               *fieldInfoEC
		recoverFromPanic bool
		wantArgs         map[string]any
		wantErr          string
		wantPanic        any
	}{
		"leaf field without arguments": {
			info: FieldInfo[*fieldInfoEC]{Object: "Query", Child: leafChild, IsMethod: true},
			ec:   &fieldInfoEC{},
		},
		"object field without arguments": {
			info: FieldInfo[*fieldInfoEC]{
				Object:      "Query",
				ChildObject: "User",
				IsMethod:    true,
				IsResolver:  true,
			},
			ec: &fieldInfoEC{},
		},
		"parses arguments with the field context in scope": {
			info: FieldInfo[*fieldInfoEC]{
				Object:      "Query",
				ChildObject: "User",
				Args:        (*fieldInfoEC).args,
			},
			ec:               &fieldInfoEC{},
			recoverFromPanic: true,
			wantArgs:         map[string]any{"id": int64(7)},
		},
		"reports an argument error and returns it": {
			info: FieldInfo[*fieldInfoEC]{
				Object:      "Query",
				ChildObject: "User",
				Args:        (*fieldInfoEC).args,
			},
			ec:               &fieldInfoEC{argsErr: errors.New("bad id")},
			recoverFromPanic: true,
			wantErr:          "bad id",
		},
		"recovers an argument panic when asked to": {
			info: FieldInfo[*fieldInfoEC]{
				Object:      "Query",
				ChildObject: "User",
				Args:        (*fieldInfoEC).args,
			},
			ec:               &fieldInfoEC{argsPanic: "boom"},
			recoverFromPanic: true,
			wantErr:          "recovered: boom",
		},
		"lets an argument panic through otherwise": {
			info: FieldInfo[*fieldInfoEC]{
				Object:      "Query",
				ChildObject: "User",
				Args:        (*fieldInfoEC).args,
			},
			ec:        &fieldInfoEC{argsPanic: "boom"},
			wantPanic: "boom",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			recoverFunc := func(_ context.Context, r any) error { return fmt.Errorf("recovered: %v", r) }
			ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, recoverFunc)
			oc := &OperationContext{
				Variables:   map[string]any{"userID": int64(7)},
				RecoverFunc: recoverFunc,
			}
			build := func() (*FieldContext, error) {
				return NewFieldContext(ctx, oc, tc.ec, field, &tc.info, tc.recoverFromPanic)
			}

			if tc.wantPanic != nil {
				require.PanicsWithValue(t, tc.wantPanic, func() { _, _ = build() })
				require.Empty(t, GetErrors(ctx))
				return
			}
			fc, err := build()
			require.NotNil(t, fc, "the FieldContext is returned even with an error")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.Len(t, GetErrors(ctx), 1)
				require.Equal(t, tc.wantErr, GetErrors(ctx)[0].Message)
				require.Equal(t, ast.Path{ast.PathName("user")}, GetErrors(ctx)[0].Path)
				return
			}
			require.NoError(t, err)
			require.Empty(t, GetErrors(ctx))
			require.Equal(t, tc.info.Object, fc.Object)
			require.Equal(t, field, fc.Field)
			require.Equal(t, tc.info.IsMethod, fc.IsMethod)
			require.Equal(t, tc.info.IsResolver, fc.IsResolver)
			require.Equal(t, tc.wantArgs, fc.Args)
			if tc.info.Args != nil {
				require.Same(t, fc, tc.ec.argsSeen)
			}

			child := CollectedField{Field: &ast.Field{Name: "name"}}
			childFC, err := fc.Child(ctx, child)
			if tc.info.Child != nil {
				require.ErrorIs(t, err, leafErr)
				require.Empty(t, tc.ec.lookups, "a leaf Child must not look anything up")
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{tc.info.ChildObject + ".name"}, tc.ec.lookups)
			require.Equal(t, tc.info.ChildObject, childFC.Object)
			require.Equal(t, child, childFC.Field)

			_, err = fc.Child(ctx, CollectedField{Field: &ast.Field{Name: "missing"}})
			require.EqualError(
				t,
				err,
				`no field named "missing" was found under type `+tc.info.ChildObject,
			)
		})
	}
}
