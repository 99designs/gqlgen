package graphql

import (
	"bytes"
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestExecutionContextState_FilterDeferredUnder(t *testing.T) {
	t.Parallel()

	t.Run("drops a pending group and reports hasNext false", func(t *testing.T) {
		t.Parallel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		ec.BindDeferred(context.Background())

		release := make(chan struct{})
		fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
		fs.Concurrently(0, func(ctx context.Context) Marshaler {
			<-release
			return MarshalString("ok")
		})
		view := fs.NewView()
		view.AddIndices(0)

		path := ast.Path{ast.PathName("deferMultiple"), ast.PathIndex(0)}
		ec.ProcessDeferredGroup(DeferredGroup{
			Path:     path,
			Defers:   map[string]*FieldSetView{"lbl": view},
			FieldSet: fs,
			Context: WithResponseContext(
				context.Background(),
				DefaultErrorPresenter,
				DefaultRecover,
			),
		})
		assert.True(t, ec.HasNextDeferred())

		ec.FilterDeferredUnder(ast.Path{ast.PathName("deferMultiple")})
		assert.False(t, ec.HasNextDeferred())

		close(release)
		_, ok := ec.NextDeferredResult(context.Background())
		assert.False(t, ok)
	})

	t.Run("cancels the resolvers of a filtered group only", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(context.Background())

			// The filtered group's resolver waits for its context to end; if
			// it is never cancelled the bubble deadlocks and the test fails.
			causes := make(chan error, 1)
			filtered := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			filtered.Concurrently(0, func(ctx context.Context) Marshaler {
				<-ctx.Done()
				causes <- context.Cause(ctx)
				return Null
			})
			filteredView := filtered.NewView()
			filteredView.AddIndices(0)
			ec.ProcessDeferredGroup(DeferredGroup{
				Path:     ast.Path{ast.PathName("deferMultiple"), ast.PathIndex(0)},
				Defers:   map[string]*FieldSetView{"filtered": filteredView},
				FieldSet: filtered,
				Context: WithResponseContext(
					context.Background(),
					DefaultErrorPresenter,
					DefaultRecover,
				),
			})

			release := make(chan struct{})
			kept := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			kept.Concurrently(0, func(ctx context.Context) Marshaler {
				<-release
				if err := context.Cause(ctx); err != nil {
					return MarshalString(err.Error())
				}
				return MarshalString("ok")
			})
			keptView := kept.NewView()
			keptView.AddIndices(0)
			ec.ProcessDeferredGroup(DeferredGroup{
				Path:     ast.Path{ast.PathName("other")},
				Defers:   map[string]*FieldSetView{"kept": keptView},
				FieldSet: kept,
				Context: WithResponseContext(
					context.Background(),
					DefaultErrorPresenter,
					DefaultRecover,
				),
			})

			ec.FilterDeferredUnder(ast.Path{ast.PathName("deferMultiple")})
			require.ErrorIs(t, <-causes, errDeferFiltered)

			close(release)
			res, ok := ec.NextDeferredResult(context.Background())
			require.True(t, ok)
			assert.Equal(t, "kept", res.Label)
			var buf bytes.Buffer
			res.Result.MarshalGQL(&buf)
			assert.JSONEq(t, `{"value":"ok"}`, buf.String())
			assert.False(t, ec.HasNextDeferred())
		})
	})

	t.Run("empty path FilterDeferredUnder is a no-op", func(t *testing.T) {
		t.Parallel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		ec.BindDeferred(context.Background())

		fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
		fs.Concurrently(0, func(ctx context.Context) Marshaler {
			return MarshalString("ok")
		})
		view := fs.NewView()
		view.AddIndices(0)

		ec.ProcessDeferredGroup(DeferredGroup{
			Path:     ast.Path{ast.PathName("root")},
			Defers:   map[string]*FieldSetView{"lbl": view},
			FieldSet: fs,
			Context: WithResponseContext(
				context.Background(),
				DefaultErrorPresenter,
				DefaultRecover,
			),
		})
		ec.FilterDeferredUnder(nil)
		assert.True(t, ec.HasNextDeferred())
		_, ok := ec.NextDeferredResult(context.Background())
		require.True(t, ok)
	})

	t.Run("FilterAllDeferred clears sibling groups when the root is nulled", func(t *testing.T) {
		t.Parallel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		ec.BindDeferred(context.Background())

		fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
		fs.Concurrently(0, func(ctx context.Context) Marshaler {
			return MarshalString("ok")
		})
		view := fs.NewView()
		view.AddIndices(0)

		ec.ProcessDeferredGroup(DeferredGroup{
			Path:     ast.Path{ast.PathName("deferSingle")},
			Defers:   map[string]*FieldSetView{"lbl": view},
			FieldSet: fs,
			Context: WithResponseContext(
				context.Background(),
				DefaultErrorPresenter,
				DefaultRecover,
			),
		})
		assert.True(t, ec.HasNextDeferred())

		// Simulates object.gotpl when the Query root is invalid and GetPath is empty.
		ec.FilterAllDeferred()
		assert.False(t, ec.HasNextDeferred())
		_, ok := ec.NextDeferredResult(context.Background())
		assert.False(t, ok)
	})
}
