package followschema

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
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

// marshalSliceGeneratedFile holds the generated list marshalers for
// marshal_slice.graphql.
const marshalSliceGeneratedFile = "marshal_slice.generated.go"

func TestMarshalSliceStrategy(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.PlainItems = func(_ context.Context, count int) ([]*PlainItem, error) {
		items := make([]*PlainItem, count)
		for i := range items {
			items[i] = &PlainItem{Key: fmt.Sprintf("k%d", i), Value: fmt.Sprintf("v%d", i)}
		}
		return items, nil
	}
	resolvers.QueryResolver.ResolvedItems = func(_ context.Context, count int) ([]*ResolvedItem, error) {
		items := make([]*ResolvedItem, count)
		for i := range items {
			items[i] = &ResolvedItem{ID: i}
		}
		return items, nil
	}

	srv := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
	srv.AddTransport(transport.POST{})
	c := client.New(srv)

	t.Run(
		"list of plain objects stays concurrent when a FIELD directive exists",
		func(t *testing.T) {
			assert.Contains(t, listMarshalCall(t, "PlainItem"), "graphql.MarshalSliceConcurrently(")

			var resp struct {
				PlainItems []struct {
					Key   string
					Value string
				}
			}
			c.MustPost(`query { plainItems(count: 3) { key value } }`, &resp)

			require.Len(t, resp.PlainItems, 3)
			for i, item := range resp.PlainItems {
				assert.Equal(t, fmt.Sprintf("k%d", i), item.Key)
				assert.Equal(t, fmt.Sprintf("v%d", i), item.Value)
			}
		},
	)

	t.Run("query FIELD directive on a plain field runs concurrently", func(t *testing.T) {
		// The @logged implementation on each element's key waits until every
		// element has reached it, so the query only succeeds if the elements are
		// marshalled concurrently.
		const count = 3
		var started atomic.Int32
		allStarted := make(chan struct{})
		cfg := Config{Resolvers: resolvers}
		cfg.Directives.Logged = func(ctx context.Context, _ any, next graphql.Resolver, _ string) (any, error) {
			if started.Add(1) == count {
				close(allStarted)
			}
			select {
			case <-allStarted:
				return next(ctx)
			case <-time.After(5 * time.Second):
				return nil, errors.New("list elements were not marshalled concurrently")
			}
		}
		srv := handler.New(NewExecutableSchema(cfg))
		srv.AddTransport(transport.POST{})

		var resp struct {
			PlainItems []struct {
				Key string
			}
		}
		client.New(srv).MustPost(fmt.Sprintf(
			`query { plainItems(count: %d) { key @logged(id: "aa6d6e38-1e4b-4c0e-9a2a-6bd1a4bd6ad3") } }`,
			count,
		), &resp)

		require.Len(t, resp.PlainItems, count)
		for i, item := range resp.PlainItems {
			assert.Equal(t, fmt.Sprintf("k%d", i), item.Key)
		}
	})

	t.Run("list of objects with resolvers keeps concurrent marshalling", func(t *testing.T) {
		assert.Contains(t, listMarshalCall(t, "ResolvedItem"), "graphql.MarshalSliceConcurrently(")

		// Every label resolver waits until all of them have started, so the
		// query only succeeds if the elements are marshalled concurrently.
		const count = 3
		var started atomic.Int32
		allStarted := make(chan struct{})
		resolvers.ResolvedItemResolver.Label = func(_ context.Context, obj *ResolvedItem) (string, error) {
			if started.Add(1) == count {
				close(allStarted)
			}
			select {
			case <-allStarted:
				return fmt.Sprintf("label-%d", obj.ID), nil
			case <-time.After(5 * time.Second):
				return "", errors.New("list elements were not marshalled concurrently")
			}
		}

		var resp struct {
			ResolvedItems []struct {
				ID    int
				Label string
			}
		}
		c.MustPost(fmt.Sprintf(`query { resolvedItems(count: %d) { id label } }`, count), &resp)

		require.Len(t, resp.ResolvedItems, count)
		for i, item := range resp.ResolvedItems {
			assert.Equal(t, i, item.ID)
			assert.Equal(t, fmt.Sprintf("label-%d", i), item.Label)
		}
	})
}

// listMarshalCall returns the line of the generated non-null list marshaler
// for typeName that calls into the graphql package to marshal the elements.
func listMarshalCall(t *testing.T, typeName string) string {
	t.Helper()

	f, err := os.Open(marshalSliceGeneratedFile)
	require.NoError(t, err)
	defer f.Close()

	header := "func (ec *executionContext) marshalN" + typeName + "2ᚕ"
	inFunc := false
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, header) {
			inFunc = true
			continue
		}
		if inFunc && strings.Contains(line, "graphql.MarshalSlice") {
			return strings.TrimSpace(line)
		}
		if inFunc && line == "}" {
			break
		}
	}
	require.NoError(t, scanner.Err())
	t.Fatalf("no list marshaler for %s in %s", typeName, marshalSliceGeneratedFile)
	return ""
}
