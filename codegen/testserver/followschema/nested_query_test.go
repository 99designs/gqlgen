package followschema

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/apollofederatedtracingv1"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

// A root type below the top of the operation runs like any other object: its
// fields keep the parent's field context, so federated tracing can name the
// parent, and they neither rerun root field middleware nor replace the root
// field context.
func TestNestedQueryRunsAsOrdinaryObject(t *testing.T) {
	cases := map[string]struct {
		query            string
		wantData         map[string]any
		wantRootFields   []string
		wantResolverRoot string
	}{
		"nested query": {
			query: `mutation { nestedQueryPayload { query { deprecatedField } } }`,
			wantData: map[string]any{
				"nestedQueryPayload": map[string]any{
					"query": map[string]any{"deprecatedField": "ok"},
				},
			},
			wantRootFields:   []string{"nestedQueryPayload"},
			wantResolverRoot: "nestedQueryPayload",
		},
		"root query": {
			query:            `{ deprecatedField }`,
			wantData:         map[string]any{"deprecatedField": "ok"},
			wantRootFields:   []string{"deprecatedField"},
			wantResolverRoot: "deprecatedField",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var resolverRoot string
			resolvers := &Stub{}
			resolvers.QueryResolver.DeprecatedField = func(ctx context.Context) (string, error) {
				resolverRoot = graphql.GetRootFieldContext(ctx).Field.Name
				return "ok", nil
			}
			resolvers.MutationResolver.NestedQueryPayload = func(ctx context.Context) (*NestedQueryPayload, error) {
				return &NestedQueryPayload{}, nil
			}

			var mu sync.Mutex
			var rootFields []string
			srv := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
			srv.AddTransport(transport.POST{})
			srv.Use(&apollofederatedtracingv1.Tracer{})
			srv.AroundRootFields(
				func(ctx context.Context, next graphql.RootResolver) graphql.Marshaler {
					mu.Lock()
					rootFields = append(rootFields, graphql.GetRootFieldContext(ctx).Field.Name)
					mu.Unlock()
					return next(ctx)
				},
			)

			var data map[string]any
			err := client.New(srv).Post(tc.query, &data,
				client.AddHeader("apollo-federation-include-trace", "ftv1"))

			require.NoError(t, err)
			require.Equal(t, tc.wantData, data)
			require.Equal(t, tc.wantRootFields, rootFields)
			require.Equal(t, tc.wantResolverRoot, resolverRoot)
		})
	}
}
