//go:generate rm -f resolver.go
//go:generate go run ../../../testdata/gqlgen.go -config gqlgen.yml -stub stub.go

package interfaceimplements

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

// The package compiling is the regression test for #4442. This checks each
// value reaches its own object's case in Node's type switch and is marshaled
// as that object.
func TestNode(t *testing.T) {
	cases := map[string]struct {
		node         Node
		wantTypename string
		wantCaption  string
	}{
		"post value": {
			node:         Post{ID: "1", Caption: "sunset"},
			wantTypename: "Post",
			wantCaption:  "sunset",
		},
		"post pointer": {
			node:         &Post{ID: "1", Caption: "sunset"},
			wantTypename: "Post",
			wantCaption:  "sunset",
		},
		"object satisfying another interface in Go only": {
			node:         Article{ID: "1", Caption: "sunset"},
			wantTypename: "Article",
		},
		"object bound to a Go interface": {
			node:         Photo(photo{id: "1"}),
			wantTypename: "Photo",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resolvers := &Stub{}
			resolvers.QueryResolver.Node = func(ctx context.Context, id string) (Node, error) {
				return tc.node, nil
			}
			srv := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
			srv.AddTransport(transport.POST{})
			c := client.New(srv)

			var resp struct {
				Node struct {
					Typename string `json:"__typename"`
					ID       string
					Caption  string
				}
			}
			c.MustPost(`{ node(id: "1") { __typename id ... on Captioned { caption } } }`, &resp)

			require.Equal(t, tc.wantTypename, resp.Node.Typename)
			require.Equal(t, "1", resp.Node.ID)
			require.Equal(t, tc.wantCaption, resp.Node.Caption)
		})
	}
}
