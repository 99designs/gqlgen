package sequentiallist

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

const count = 3

func TestSequentialListMarshaling(t *testing.T) {
	t.Run("generated list marshalers", func(t *testing.T) {
		src, err := os.ReadFile("schema.generated.go")
		require.NoError(t, err)
		for typeName, want := range map[string]string{
			"PlainItem":    "graphql.MarshalSlice(",
			"ResolvedItem": "graphql.MarshalSliceConcurrently(",
			"ArgItem":      "graphql.MarshalSliceConcurrently(",
			"InputItem":    "graphql.MarshalSliceConcurrently(",
		} {
			re := regexp.MustCompile(`func \(ec \*executionContext\) marshalN` + typeName +
				`2ᚕ[^\n]*\n\tret := (graphql\.MarshalSlice\w*\()`)
			m := re.FindSubmatch(src)
			require.NotNil(t, m, "no list marshaler for %s", typeName)
			assert.Equal(t, want, string(m[1]), typeName)
		}
	})

	t.Run("plain fields run in list order", func(t *testing.T) {
		resolvers := &Stub{}
		resolvers.QueryResolver.PlainItems = func(context.Context, int) ([]*PlainItem, error) {
			items := make([]*PlainItem, count)
			for i := range items {
				items[i] = &PlainItem{Key: fmt.Sprintf("k%d", i), Value: fmt.Sprintf("v%d", i)}
			}
			return items, nil
		}
		srv := newServer(Config{Resolvers: resolvers})
		var mu sync.Mutex
		var indices []int
		srv.AroundFields(func(ctx context.Context, next graphql.Resolver) (any, error) {
			fc := graphql.GetFieldContext(ctx)
			if fc.Object == "PlainItem" && fc.Field.Name == "key" {
				mu.Lock()
				indices = append(indices, *fc.Parent.Index)
				mu.Unlock()
			}
			return next(ctx)
		})

		var resp struct{ PlainItems []struct{ Key, Value string } }
		client.New(srv).MustPost(`{ plainItems(count: 3) { key value } }`, &resp)

		require.Len(t, resp.PlainItems, count)
		for i, item := range resp.PlainItems {
			assert.Equal(t, fmt.Sprintf("k%d", i), item.Key)
			assert.Equal(t, fmt.Sprintf("v%d", i), item.Value)
		}
		assert.Equal(t, []int{0, 1, 2}, indices)
	})

	// Each case below blocks in user code until every element has reached it,
	// so the query only succeeds if the elements are marshalled concurrently.

	t.Run("resolver fields stay concurrent", func(t *testing.T) {
		wait := newBarrier(count)
		resolvers := &Stub{}
		resolvers.QueryResolver.ResolvedItems = func(context.Context, int) ([]*ResolvedItem, error) {
			return []*ResolvedItem{{ID: 0}, {ID: 1}, {ID: 2}}, nil
		}
		resolvers.ResolvedItemResolver.Label = func(_ context.Context, obj *ResolvedItem) (string, error) {
			return fmt.Sprintf("label-%d", obj.ID), wait()
		}

		var resp struct{ ResolvedItems []struct{ Label string } }
		client.New(newServer(Config{Resolvers: resolvers})).
			MustPost(`{ resolvedItems(count: 3) { label } }`, &resp)
		require.Len(t, resp.ResolvedItems, count)
		assert.Equal(t, "label-2", resp.ResolvedItems[2].Label)
	})

	t.Run("argument directive keeps the list concurrent", func(t *testing.T) {
		wait := newBarrier(count)
		resolvers := &Stub{}
		resolvers.QueryResolver.ArgItems = func(context.Context, int) ([]*ArgItem, error) {
			return []*ArgItem{{ID: 0}, {ID: 1}, {ID: 2}}, nil
		}
		cfg := Config{Resolvers: resolvers}
		cfg.Directives.Check = func(ctx context.Context, _ any, next graphql.Resolver) (any, error) {
			if err := wait(); err != nil {
				return nil, err
			}
			return next(ctx)
		}

		var resp struct{ ArgItems []struct{ Value int } }
		client.New(newServer(cfg)).MustPost(`{ argItems(count: 3) { value(scale: 10) } }`, &resp)
		require.Len(t, resp.ArgItems, count)
		assert.Equal(t, 20, resp.ArgItems[2].Value)
	})

	t.Run("nested input resolver keeps the list concurrent", func(t *testing.T) {
		wait := newBarrier(count)
		resolvers := &Stub{}
		resolvers.QueryResolver.InputItems = func(context.Context, int) ([]*InputItem, error) {
			return []*InputItem{{ID: 0}, {ID: 1}, {ID: 2}}, nil
		}
		resolvers.FilterResolver.Min = func(_ context.Context, obj *Filter, data int) error {
			obj.Min = data
			return wait()
		}

		var resp struct{ InputItems []struct{ Echo int } }
		client.New(newServer(Config{Resolvers: resolvers})).
			MustPost(`{ inputItems(count: 3) { echo(filter: { inner: { min: 5 } }) } }`, &resp)
		require.Len(t, resp.InputItems, count)
		assert.Equal(t, 7, resp.InputItems[2].Echo)
	})
}

func newServer(cfg Config) *handler.Server {
	srv := handler.New(NewExecutableSchema(cfg))
	srv.AddTransport(transport.POST{})
	return srv
}

// newBarrier returns a function that blocks until n callers have called it, or
// fails after a timeout if the callers run one at a time.
func newBarrier(n int32) func() error {
	var arrived atomic.Int32
	all := make(chan struct{})
	return func() error {
		if arrived.Add(1) == n {
			close(all)
		}
		select {
		case <-all:
			return nil
		case <-time.After(5 * time.Second):
			return errors.New("list elements were not marshalled concurrently")
		}
	}
}
