package graphql

import (
	"context"
	"io"
	"strconv"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
)

type benchEchoField struct {
	Key   string
	Value string
}

// BenchmarkMarshalObjectList resolves and marshals a list of 1000 objects with
// two scalar fields each, the shape of a `[EchoField!]!` key/value list. Each
// field goes through ResolveField and each object through FieldSet.MarshalGQL,
// as generated code does.
func BenchmarkMarshalObjectList(b *testing.B) {
	const n = 1000
	items := make([]benchEchoField, n)
	for i := range items {
		items[i] = benchEchoField{Key: "key" + strconv.Itoa(i), Value: "value" + strconv.Itoa(i)}
	}
	fields := []CollectedField{
		{Field: &ast.Field{Alias: "key", Name: "key"}},
		{Field: &ast.Field{Alias: "value", Name: "value"}},
	}
	oc := &OperationContext{
		ResolverMiddleware: func(ctx context.Context, next Resolver) (any, error) {
			return next(ctx)
		},
	}
	initFC := func(ctx context.Context, field CollectedField) (*FieldContext, error) {
		return &FieldContext{Object: "EchoField", Field: field}, nil
	}
	marshal := func(_ context.Context, _ ast.SelectionSet, v string) Marshaler {
		return MarshalString(v)
	}

	b.ReportAllocs()
	for b.Loop() {
		ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, nil)
		list := make(Array, n)
		for i := range items {
			item := &items[i]
			fs := NewFieldSet(fields)
			for j, field := range fields {
				resolver := func(context.Context) (any, error) { return item.Key, nil }
				if j == 1 {
					resolver = func(context.Context) (any, error) { return item.Value, nil }
				}
				fs.Values[j] = ResolveField(
					ctx, oc, field, initFC, resolver, nil, marshal, false, true,
				)
			}
			list[i] = fs
		}
		list.MarshalGQL(io.Discard)
	}
}
