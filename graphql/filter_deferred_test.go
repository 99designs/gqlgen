package graphql

import (
	"bytes"
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

// at returns a context whose path is segments, each a field name or a list
// index, as generated code builds it while resolving.
func at(ctx context.Context, segments ...any) context.Context {
	for _, segment := range segments {
		switch s := segment.(type) {
		case string:
			ctx = WithFieldContext(ctx, &FieldContext{
				Field: CollectedField{Field: &ast.Field{Alias: s}},
			})
		case int:
			ctx = WithFieldContext(ctx, &FieldContext{Index: &s})
		}
	}
	return ctx
}

// deferredGroup returns a group at ctx's path whose label holds one field per
// resolver, named by the resolvers' keys. A field that resolves to Null is
// invalid and nulls every label holding it.
func deferredGroup(
	ctx context.Context,
	labels map[string][]string,
	resolvers map[string]func(context.Context) Marshaler,
) DeferredGroup {
	fs := NewFieldSet(nil)
	index := make(map[string]int, len(resolvers))
	for name, resolve := range resolvers {
		fs.AddField(CollectedField{Field: &ast.Field{Alias: name}})
		index[name] = len(fs.Values) - 1
		fs.concurrentlyCounting(index[name], Null, resolve)
	}
	defers := make(map[string]*FieldSetView, len(labels))
	for label, names := range labels {
		view := fs.NewView()
		for _, name := range names {
			view.AddIndices(index[name])
		}
		defers[label] = view
	}
	return DeferredGroup{
		FieldSet: fs,
		Defers:   defers,
		Context:  WithResponseContext(ctx, DefaultErrorPresenter, DefaultRecover),
	}
}

func newBoundExecutionContextState(t *testing.T) *ExecutionContextState[
	testResolverRoot, testDirectiveRoot, testComplexityRoot,
] {
	t.Helper()
	ec := newTestExecutionContextState(nil, nil, makeSchemaWithType("Foo"), nil)
	ec.BindDeferred(context.Background())
	return ec
}

func marshal(m Marshaler) string {
	var buf bytes.Buffer
	m.MarshalGQL(&buf)
	return buf.String()
}

func resolveOK(context.Context) Marshaler { return MarshalString("ok") }

func TestExecutionContextState_FilterDeferredUnder(t *testing.T) {
	t.Parallel()

	t.Run("a group under a nulled location never starts", func(t *testing.T) {
		t.Parallel()
		ec := newBoundExecutionContextState(t)
		var started atomic.Bool
		ec.ProcessDeferredGroup(deferredGroup(
			at(context.Background(), "deferMultiple", 0),
			map[string][]string{"lbl": {"value"}},
			map[string]func(context.Context) Marshaler{
				"value": func(context.Context) Marshaler {
					started.Store(true)
					return MarshalString("ok")
				},
			},
		))

		ec.FilterDeferredUnder(at(context.Background(), "deferMultiple"))
		ec.ReleaseDeferred()

		assert.False(t, ec.HasNextDeferred())
		_, ok := ec.NextDeferredResult(context.Background())
		assert.False(t, ok)
		assert.False(t, started.Load())
	})

	t.Run("a group at a sibling location still starts", func(t *testing.T) {
		t.Parallel()
		ec := newBoundExecutionContextState(t)
		for _, i := range []int{1, 10} {
			ec.ProcessDeferredGroup(deferredGroup(
				at(context.Background(), "items", i),
				map[string][]string{"lbl": {"value"}},
				map[string]func(context.Context) Marshaler{"value": resolveOK},
			))
		}

		ec.FilterDeferredUnder(at(context.Background(), "items", 1))
		ec.ReleaseDeferred()

		require.True(t, ec.HasNextDeferred())
		res, ok := ec.NextDeferredResult(context.Background())
		require.True(t, ok)
		assert.Equal(t, ast.Path{ast.PathName("items"), ast.PathIndex(10)}, res.Path)
		assert.False(t, ec.HasNextDeferred())
	})

	t.Run("a null at the operation root drops every group", func(t *testing.T) {
		t.Parallel()
		ec := newBoundExecutionContextState(t)
		for _, field := range []string{"a", "b"} {
			ec.ProcessDeferredGroup(deferredGroup(
				at(context.Background(), field),
				map[string][]string{"lbl": {"value"}},
				map[string]func(context.Context) Marshaler{"value": resolveOK},
			))
		}

		ec.FilterDeferredUnder(context.Background())
		ec.ReleaseDeferred()

		assert.False(t, ec.HasNextDeferred())
	})

	t.Run("releasing nothing creates no queue", func(t *testing.T) {
		t.Parallel()
		ec := newBoundExecutionContextState(t)

		ec.FilterDeferredUnder(at(context.Background(), "deferMultiple"))
		ec.ReleaseDeferred()

		assert.Nil(t, ec.deferred.Load())
		_, ok := ec.NextDeferredResult(context.Background())
		assert.False(t, ok)
	})

	t.Run("a group nested in a nulled label never starts", func(t *testing.T) {
		t.Parallel()
		ec := newBoundExecutionContextState(t)
		var nestedStarted atomic.Bool
		ec.ProcessDeferredGroup(deferredGroup(
			at(context.Background(), "item"),
			map[string][]string{"a": {"child", "nonNull"}},
			map[string]func(context.Context) Marshaler{
				"child": func(ctx context.Context) Marshaler {
					ec.ProcessDeferredGroup(deferredGroup(
						at(ctx, "child"),
						map[string][]string{"b": {"value"}},
						map[string]func(context.Context) Marshaler{
							"value": func(context.Context) Marshaler {
								nestedStarted.Store(true)
								return MarshalString("ok")
							},
						},
					))
					return MarshalString("child")
				},
				"nonNull": func(context.Context) Marshaler { return Null },
			},
		))
		ec.ReleaseDeferred()

		res, ok := ec.NextDeferredResult(context.Background())
		require.True(t, ok)
		assert.Equal(t, "a", res.Label)
		assert.Equal(t, Null, res.Result)
		assert.False(t, ec.HasNextDeferred())
		_, ok = ec.NextDeferredResult(context.Background())
		assert.False(t, ok)
		assert.False(t, nestedStarted.Load())
	})

	t.Run("a group nested in a nulled field never starts", func(t *testing.T) {
		t.Parallel()
		ec := newBoundExecutionContextState(t)
		var nestedStarted atomic.Bool
		ec.ProcessDeferredGroup(deferredGroup(
			at(context.Background(), "item"),
			map[string][]string{"a": {"child"}},
			map[string]func(context.Context) Marshaler{
				"child": func(ctx context.Context) Marshaler {
					childCtx := at(ctx, "child")
					ec.ProcessDeferredGroup(deferredGroup(
						at(childCtx, "grandchild"),
						map[string][]string{"b": {"value"}},
						map[string]func(context.Context) Marshaler{
							"value": func(context.Context) Marshaler {
								nestedStarted.Store(true)
								return MarshalString("ok")
							},
						},
					))
					// The child object is invalid, so it is nulled after the
					// group under it registered.
					ec.FilterDeferredUnder(childCtx)
					return RequiredNull
				},
			},
		))
		ec.ReleaseDeferred()

		res, ok := ec.NextDeferredResult(context.Background())
		require.True(t, ok)
		assert.Equal(t, "a", res.Label)
		assert.False(t, ec.HasNextDeferred())
		assert.False(t, nestedStarted.Load())
	})

	t.Run("a nested group starts after the label that delivers its field", func(t *testing.T) {
		t.Parallel()
		ec := newBoundExecutionContextState(t)
		ec.ProcessDeferredGroup(deferredGroup(
			at(context.Background(), "item"),
			map[string][]string{"a": {"child"}},
			map[string]func(context.Context) Marshaler{
				"child": func(ctx context.Context) Marshaler {
					ec.ProcessDeferredGroup(deferredGroup(
						at(ctx, "child"),
						map[string][]string{"b": {"value"}},
						map[string]func(context.Context) Marshaler{"value": resolveOK},
					))
					return MarshalString("child")
				},
			},
		))
		ec.ReleaseDeferred()

		res, ok := ec.NextDeferredResult(context.Background())
		require.True(t, ok)
		assert.Equal(t, "a", res.Label)
		assert.True(t, ec.HasNextDeferred(), "the nested group is pending")

		res, ok = ec.NextDeferredResult(context.Background())
		require.True(t, ok)
		assert.Equal(t, "b", res.Label)
		assert.Equal(t, ast.Path{ast.PathName("item"), ast.PathName("child")}, res.Path)
		assert.JSONEq(t, `{"value":"ok"}`, marshal(res.Result))
		assert.False(t, ec.HasNextDeferred())
	})

	t.Run("a shared field's nested group goes with the label that delivers it",
		func(t *testing.T) {
			t.Parallel()
			ec := newBoundExecutionContextState(t)
			ec.ProcessDeferredGroup(deferredGroup(
				at(context.Background(), "item"),
				map[string][]string{"a": {"child", "nonNull"}, "b": {"child"}},
				map[string]func(context.Context) Marshaler{
					"child": func(ctx context.Context) Marshaler {
						ec.ProcessDeferredGroup(deferredGroup(
							at(ctx, "child"),
							map[string][]string{"c": {"value"}},
							map[string]func(context.Context) Marshaler{
								"value": resolveOK,
							},
						))
						return MarshalString("child")
					},
					"nonNull": func(context.Context) Marshaler { return Null },
				},
			))
			ec.ReleaseDeferred()

			var labels []string
			for {
				res, ok := ec.NextDeferredResult(context.Background())
				if !ok {
					break
				}
				labels = append(labels, res.Label)
			}
			// a completes on its own, before or after c.
			require.ElementsMatch(t, []string{"a", "b", "c"}, labels)
			assert.Less(t, slices.Index(labels, "b"), slices.Index(labels, "c"),
				"c follows b, which delivers child")
		})

	t.Run("a shared field whose labels are all nulled drops its nested group",
		func(t *testing.T) {
			t.Parallel()
			ec := newBoundExecutionContextState(t)
			var nestedStarted atomic.Bool
			ec.ProcessDeferredGroup(deferredGroup(
				at(context.Background(), "item"),
				map[string][]string{"a": {"child", "nonNull"}, "b": {"child", "nonNull"}},
				map[string]func(context.Context) Marshaler{
					"child": func(ctx context.Context) Marshaler {
						ec.ProcessDeferredGroup(deferredGroup(
							at(ctx, "child"),
							map[string][]string{"c": {"value"}},
							map[string]func(context.Context) Marshaler{
								"value": func(context.Context) Marshaler {
									nestedStarted.Store(true)
									return MarshalString("ok")
								},
							},
						))
						return MarshalString("child")
					},
					"nonNull": func(context.Context) Marshaler { return Null },
				},
			))
			ec.ReleaseDeferred()

			var labels []string
			for {
				res, ok := ec.NextDeferredResult(context.Background())
				if !ok {
					break
				}
				labels = append(labels, res.Label)
			}
			assert.ElementsMatch(t, []string{"a", "b"}, labels)
			assert.False(t, nestedStarted.Load())
		})
}
