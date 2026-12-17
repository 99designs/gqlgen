package graphql

import (
	"context"
	"sync"
	"testing"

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

	t.Run("refuses registration after the ancestor was filtered", func(t *testing.T) {
		t.Parallel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		ec.BindDeferred(context.Background())
		ec.FilterDeferredUnder(ast.Path{ast.PathName("deferMultiple")})

		fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
		fs.Concurrently(0, func(ctx context.Context) Marshaler {
			return MarshalString("ok")
		})
		view := fs.NewView()
		view.AddIndices(0)

		ec.ProcessDeferredGroup(DeferredGroup{
			Path:     ast.Path{ast.PathName("deferMultiple"), ast.PathIndex(0)},
			Defers:   map[string]*FieldSetView{"lbl": view},
			FieldSet: fs,
			Context: WithResponseContext(
				context.Background(),
				DefaultErrorPresenter,
				DefaultRecover,
			),
		})
		assert.False(t, ec.HasNextDeferred())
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

	t.Run("concurrent filter and first registration", func(t *testing.T) {
		t.Parallel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		ec.BindDeferred(context.Background())

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			ec.FilterDeferredUnder(ast.Path{ast.PathName("deferMultiple")})
		}()
		go func() {
			defer wg.Done()
			fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			fs.Concurrently(0, func(ctx context.Context) Marshaler {
				return MarshalString("ok")
			})
			view := fs.NewView()
			view.AddIndices(0)
			ec.ProcessDeferredGroup(DeferredGroup{
				Path:     ast.Path{ast.PathName("deferMultiple"), ast.PathIndex(0)},
				Defers:   map[string]*FieldSetView{"lbl": view},
				FieldSet: fs,
				Context: WithResponseContext(
					context.Background(),
					DefaultErrorPresenter,
					DefaultRecover,
				),
			})
		}()
		wg.Wait()
		assert.False(t, ec.HasNextDeferred())
	})
}
