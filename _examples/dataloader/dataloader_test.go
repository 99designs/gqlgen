package dataloader

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/99designs/gqlgen/graphql/introspection"
)

func TestTodo(t *testing.T) {
	srv := handler.New(NewExecutableSchema(Config{Resolvers: &Resolver{}}))
	srv.AddTransport(transport.POST{})
	srv.Use(extension.Introspection{})
	c := client.New(LoaderMiddleware(srv))

	t.Run("create a new todo", func(t *testing.T) {
		var resp any
		c.MustPost(`{
		  customers {
			name
			address {
			  street

			}
			orders {
			  id
              amount
			  items {
				name
			  }
			}
		  }
		}`, &resp)
	})

	t.Run("2d array marshaling", func(t *testing.T) {
		var resp struct {
			Torture2d [][]Customer
		}
		c.MustPost(`{ torture2d(customerIds:[[1,2],[3,4,5]]) { id name } }`, &resp)

		require.EqualValues(t, [][]Customer{
			{{ID: 1, Name: "0 0"}, {ID: 2, Name: "0 1"}},
			{{ID: 3, Name: "1 0"}, {ID: 4, Name: "1 1"}, {ID: 5, Name: "1 2"}},
		}, resp.Torture2d)
	})

	// Input coercion on arrays should convert non array values into an array of the appropriate
	// depth
	// http://facebook.github.io/graphql/June2018/#sec-Type-System.List
	t.Run("array coercion", func(t *testing.T) {
		t.Run("1d", func(t *testing.T) {
			var resp struct {
				Torture1d []Customer
			}
			c.MustPost(`{ torture1d(customerIds: 1) { id name } }`, &resp)

			require.EqualValues(t, []Customer{
				{ID: 1, Name: "0"},
			}, resp.Torture1d)
		})

		t.Run("2d", func(t *testing.T) {
			var resp struct {
				Torture2d [][]Customer
			}
			c.MustPost(`{ torture2d(customerIds: 1) { id name } }`, &resp)

			require.EqualValues(t, [][]Customer{
				{{ID: 1, Name: "0 0"}},
			}, resp.Torture2d)
		})
	})

	t.Run("introspection", func(t *testing.T) {
		// Make sure we can run the graphiql introspection query without errors
		var resp any
		c.MustPost(introspection.Query, &resp)
	})

	t.Run("customer array torture malformed array query", func(t *testing.T) {
		var resp struct {
			Torture [][]Customer
		}
		err := c.Post(`{ torture2d(customerIds:{}) { id name } }`, &resp)

		require.EqualError(
			t,
			err,
			`http 422: {"errors":[{"message":"Int cannot represent non-integer value: {}","locations":[{"line":1,"column":25}],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
		)
	})
}
