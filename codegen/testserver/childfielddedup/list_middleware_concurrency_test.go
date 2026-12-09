package childfielddedup

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestListFieldMiddlewareCanWaitForAnotherElement(t *testing.T) {
	srv := handler.New(NewExecutableSchema(Config{Resolvers: &Stub{}}))
	srv.AddTransport(transport.POST{})
	srv.Use(extension.Introspection{})

	var entered atomic.Int32
	bothEntered := make(chan struct{})
	srv.AroundFields(func(ctx context.Context, next graphql.Resolver) (any, error) {
		fc := graphql.GetFieldContext(ctx)
		if fc.Object != "__Field" || fc.Field.Name != "name" {
			return next(ctx)
		}
		if entered.Add(1) == 2 {
			close(bothEntered)
		}
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		select {
		case <-bothEntered:
			return next(ctx)
		case <-ctx.Done():
			return nil, errors.New("another list element did not reach field middleware")
		}
	})

	var result any
	err := client.New(srv).Post(`{ __type(name: "Query") { fields { name } } }`, &result)
	require.NoError(t, err)
}
