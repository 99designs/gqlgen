package nopanichandler

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/testserver/execbehavior/internal/exectest"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestSubscription(t *testing.T) {
	resolvers := &Stub{}
	resolvers.SubscriptionResolver.Count = func(ctx context.Context) (<-chan int, error) {
		ch := make(chan int, 2)
		ch <- 1
		ch <- 2
		close(ch)
		return ch, nil
	}
	resolvers.SubscriptionResolver.Failing = func(ctx context.Context) (<-chan int, error) {
		return nil, errors.New("failing stream")
	}
	resolvers.SubscriptionResolver.Panicking = func(ctx context.Context) (<-chan *int, error) {
		panic("subscription panicked")
	}
	exec := executor.New(NewExecutableSchema(Config{Resolvers: resolvers}))

	for _, tc := range []struct{ query, want string }{
		{`subscription { count }`, `[{"data":{"count":1}},{"data":{"count":2}}]`},
		{
			`subscription { failing }`,
			`[{"errors":[{"message":"failing stream","path":["failing"]}],"data":null}]`,
		},
		{`subscription { panicking }`, `"panic: subscription panicked"`},
		{
			`subscription { count @skip(if: true) }`,
			`[{"errors":[{"message":"must subscribe to exactly one stream"}],"data":null}]`,
		},
	} {
		t.Run(tc.query, func(t *testing.T) {
			require.JSONEq(t, tc.want, exectest.Subscribe(t, exec, tc.query))
		})
	}
}

// The transport holds both responses, which the generated handler writes to one buffer.
func TestMultipartSubscriptionErrorAfterStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resolvers := &Stub{}
		resolvers.SubscriptionResolver.Count = func(ctx context.Context) (<-chan int, error) {
			ch := make(chan int)
			go func() {
				defer close(ch)
				ch <- 10
				synctest.Wait() // the event is handled
				graphql.AddError(ctx, errors.New("upstream broke"))
			}()
			return ch, nil
		}
		srv := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
		srv.AddTransport(transport.MultipartMixed{DeliveryTimeout: time.Hour})
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Accept", "multipart/mixed")
			srv.ServeHTTP(w, r)
		})
		body := exectest.RawPost(t, h, `subscription { count }`, nil).Body.String()
		require.Contains(t, body, `{"data":{"count":10}}`)
		require.Contains(t, body,
			`{"errors":[{"message":"upstream broke","path":["count"]}],"data":null}`)
	})
}
