package execbehavior

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPanicInResolver(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Ping = func(ctx context.Context) (string, error) {
		return "pong", nil
	}
	resolvers.QueryResolver.Panicking = func(ctx context.Context) (*string, error) {
		panic("resolver panicked")
	}
	resolvers.QueryResolver.PanickingNonNull = func(ctx context.Context) (string, error) {
		panic("resolver panicked")
	}
	resolvers.MutationResolver.Panicking = func(ctx context.Context) (*string, error) {
		panic("mutation panicked")
	}
	srv := newServer(resolvers, DirectiveRoot{})

	for name, tc := range map[string]struct{ query, want string }{
		"nullable field": {
			query: `{ ping panicking }`,
			want: `{"data":{"ping":"pong","panicking":null},"errors":[
				{"message":"internal system error","path":["panicking"]}]}`,
		},
		"non-null field": {
			query: `{ ping panickingNonNull }`,
			want: `{"data":null,"errors":[
				{"message":"internal system error","path":["panickingNonNull"]}]}`,
		},
		"mutation": {
			query: `mutation { panicking }`,
			want: `{"data":{"panicking":null},"errors":[
				{"message":"internal system error","path":["panicking"]}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.JSONEq(t, tc.want, post(t, srv, tc.query))
		})
	}
}
