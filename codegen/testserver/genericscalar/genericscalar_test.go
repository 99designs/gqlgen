//go:generate go run ../../../testdata/gqlgen.go -config gqlgen.yml -stub generated/stub.go

package genericscalar_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/codegen/testserver/genericscalar"
	"github.com/99designs/gqlgen/codegen/testserver/genericscalar/generated"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

// Two instantiations of one generic type (ID[UserKind] and ID[PostKind]) are
// bound to the same scalar. Each must get its own generated marshaler.
func TestGenericScalar(t *testing.T) {
	stub := &generated.Stub{}
	stub.QueryResolver.Posts = func(context.Context) ([]*genericscalar.Post, error) {
		return []*genericscalar.Post{
			{
				ID:       genericscalar.NewID[genericscalar.PostKind]("1"),
				AuthorID: genericscalar.NewID[genericscalar.UserKind]("2"),
				RelatedPostIDs: []genericscalar.PostID{
					genericscalar.NewID[genericscalar.PostKind]("3"),
				},
			},
		}, nil
	}
	stub.QueryResolver.User = func(context.Context) (*genericscalar.User, error) {
		return &genericscalar.User{
			ID:   genericscalar.NewID[genericscalar.UserKind]("2"),
			Name: "u",
		}, nil
	}
	stub.MutationResolver.CreatePost = func(_ context.Context, input generated.NewPost) (*genericscalar.Post, error) {
		return &genericscalar.Post{
			ID:             genericscalar.NewID[genericscalar.PostKind]("new"),
			AuthorID:       input.AuthorID,
			RelatedPostIDs: input.RelatedPostIds,
		}, nil
	}

	srv := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: stub}))
	srv.AddTransport(transport.POST{})
	c := client.New(srv)

	t.Run("output", func(t *testing.T) {
		var resp struct {
			Posts []struct {
				ID             string
				AuthorID       string
				RelatedPostIds []string
			}
			User struct{ ID string }
		}
		c.MustPost(`{ posts { id authorId relatedPostIds } user { id } }`, &resp)

		require.Len(t, resp.Posts, 1)
		require.Equal(t, "Post:1", resp.Posts[0].ID)
		require.Equal(t, "User:2", resp.Posts[0].AuthorID)
		require.Equal(t, []string{"Post:3"}, resp.Posts[0].RelatedPostIds)
		require.Equal(t, "User:2", resp.User.ID)
	})

	t.Run("input", func(t *testing.T) {
		var resp struct {
			CreatePost struct {
				AuthorID       string
				RelatedPostIds []string
			}
		}
		c.MustPost(`mutation {
			createPost(input: { authorId: "User:7", relatedPostIds: ["Post:8"] }) { authorId relatedPostIds }
		}`, &resp)

		require.Equal(t, "User:7", resp.CreatePost.AuthorID)
		require.Equal(t, []string{"Post:8"}, resp.CreatePost.RelatedPostIds)
	})

	t.Run("input uses the marshaler of its own instantiation", func(t *testing.T) {
		var resp struct{}
		err := c.Post(`mutation {
			createPost(input: { authorId: "Post:7", relatedPostIds: [] }) { authorId }
		}`, &resp)

		require.ErrorContains(t, err, `is not a User ID`)
		require.ErrorContains(t, err, `"path":["createPost","input","authorId"]`)
	})
}
