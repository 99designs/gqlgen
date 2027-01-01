package followschema

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestTime(t *testing.T) {
	resolvers := &Stub{}

	srv := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
	srv.AddTransport(transport.POST{})
	c := client.New(srv)

	resolvers.QueryResolver.User = func(ctx context.Context, id int) (user *User, e error) {
		return &User{}, nil
	}

	t.Run("zero value in nullable field", func(t *testing.T) {
		var resp struct {
			User struct {
				Updated *string
			}
		}

		err := c.Post(`query { user(id: 1) { updated } }`, &resp)
		require.NoError(t, err)

		require.Nil(t, resp.User.Updated)
	})

	t.Run("zero value in non nullable field", func(t *testing.T) {
		var resp struct {
			User struct {
				Created *string
			}
		}

		err := c.Post(`query { user(id: 1) { created } }`, &resp)
		require.EqualError(
			t,
			err,
			`[{"message":"cannot return null for non-null field User.created (Time!): `+
				`the marshaler returned null for a non-nil value","path":["user","created"],"locations":[{"line":1,"column":23}]}]`,
		)
	})

	t.Run("with values", func(t *testing.T) {
		resolvers.QueryResolver.User = func(ctx context.Context, id int) (user *User, e error) {
			updated := time.Date(2010, 1, 1, 0, 0, 20, 1, time.UTC)
			return &User{
				Created: time.Date(2010, 1, 1, 0, 0, 10, 1, time.UTC),
				Updated: &updated,
			}, nil
		}

		var resp struct {
			User struct {
				Created string
				Updated string
			}
		}

		err := c.Post(`query { user(id: 1) { created, updated } }`, &resp)
		require.NoError(t, err)

		require.Equal(t, "2010-01-01T00:00:10.000000001Z", resp.User.Created)
		require.Equal(t, "2010-01-01T00:00:20.000000001Z", resp.User.Updated)
	})
}
