package followschema

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/apollofederatedtracingv1"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestNestedQueryKeepsFieldContextWithFederatedTrace(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.DeprecatedField = func(ctx context.Context) (string, error) {
		return "ok", nil
	}
	resolvers.MutationResolver.NestedQueryPayload = func(ctx context.Context) (*NestedQueryPayload, error) {
		return &NestedQueryPayload{}, nil
	}

	srv := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
	srv.AddTransport(transport.POST{})
	srv.Use(&apollofederatedtracingv1.Tracer{})
	c := client.New(srv)

	ftv1 := client.AddHeader("apollo-federation-include-trace", "ftv1")

	t.Run("nested query", func(t *testing.T) {
		var resp struct {
			NestedQueryPayload struct {
				Query struct {
					DeprecatedField string
				}
			}
		}
		err := c.Post(`mutation {
			nestedQueryPayload {
				query { deprecatedField }
			}
		}`, &resp, ftv1)
		require.NoError(t, err)
		require.Equal(t, "ok", resp.NestedQueryPayload.Query.DeprecatedField)
	})

	t.Run("root query", func(t *testing.T) {
		var resp struct {
			DeprecatedField string
		}
		err := c.Post(`{ deprecatedField }`, &resp, ftv1)
		require.NoError(t, err)
		require.Equal(t, "ok", resp.DeprecatedField)
	})
}
