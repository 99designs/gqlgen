package execbehavior

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/testserver/execbehavior/internal/exectest"
)

// TestErrorLocations compares raw responses, as the other tests remove the locations of
// errors: which errors of a field carry its location. panicking, wrapped and mapOut are
// from panic.graphql, executable_directives.graphql and output_values.graphql.
func TestErrorLocations(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Panicking = func(ctx context.Context) (*string, error) {
		panic("the resolver panics")
	}
	resolvers.QueryResolver.MapOut = func(ctx context.Context) (map[string]any, error) {
		return map[string]any{"text": 1}, nil
	}
	srv := newServer(resolvers, DirectiveRoot{})

	for _, tc := range []struct {
		name, query, want string
	}{
		{
			name:  "panic",
			query: `{ panicking }`,
			want: `{"data":{"panicking":null},"errors":[
				{"message":"internal system error","path":["panicking"],"locations":[{"line":1,"column":3}]}]}`,
		},
		{
			name:  "directive without an implementation",
			query: `{ wrapped @unimplementedField }`,
			want: `{"data":null,"errors":[{"message":"directive unimplementedField is not implemented",
				"path":["wrapped"],"locations":[{"line":1,"column":3}]}]}`,
		},
		{
			name:  "argument of a directive that fails to unmarshal",
			query: `{ wrapped @strictField(v: "bad") }`,
			want: `{"data":null,"errors":[{"message":"strict rejects this value",
				"path":["wrapped","v"],"locations":[{"line":1,"column":3}]}]}`,
		},
		{
			name:  "value of another type",
			query: `{ mapOut { text } }`,
			want: `{"data":{"mapOut":{"text":null}},"errors":[{"message":"unexpected type int for field text",
				"path":["mapOut","text"],"locations":[{"line":1,"column":12}]}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := exectest.RawPost(t, srv, tc.query, nil)
			require.Equal(t, http.StatusOK, w.Code)
			require.JSONEq(t, tc.want, w.Body.String())
		})
	}
}
