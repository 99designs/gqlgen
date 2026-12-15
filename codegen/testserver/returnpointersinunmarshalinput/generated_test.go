package returnpointersinunmarshalinput_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/codegen/testserver/returnpointersinunmarshalinput"
	"github.com/99designs/gqlgen/graphql/handler"
)

// TestUnmarshalInputReturnsPointer checks that, with return_pointers_in_unmarshalinput,
// the exported UnmarshalSearchFilters yields a non-nil pointer for every input, null
// included. The option changes only what the unmarshalers return: the resolver still
// receives SearchFilters by value, because the schema declares the argument non-null.
//
// The exported unmarshaler finds the generated one through the index of input
// unmarshalers, which only a request carries, so each case calls it from a resolver.
func TestUnmarshalInputReturnsPointer(t *testing.T) {
	name := "bob"
	limit := 7

	tests := []struct {
		name string
		obj  any
		want returnpointersinunmarshalinput.SearchFilters
	}{
		{
			name: "every field present",
			obj:  map[string]any{"name": name, "limit": limit},
			want: returnpointersinunmarshalinput.SearchFilters{Name: &name, Limit: &limit},
		},
		{
			name: "no fields present",
			obj:  map[string]any{},
			want: returnpointersinunmarshalinput.SearchFilters{},
		},
		{
			// A null input yields a pointer to the zero value, matching what the
			// value-returning configuration produces for the same input.
			name: "null input",
			obj:  nil,
			want: returnpointersinunmarshalinput.SearchFilters{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				called bool
				got    *returnpointersinunmarshalinput.SearchFilters
				gotErr error
			)

			resolvers := &returnpointersinunmarshalinput.Stub{}
			resolvers.QueryResolver.Search = func(
				ctx context.Context,
				_ returnpointersinunmarshalinput.SearchFilters,
			) (string, error) {
				called = true
				got, gotErr = returnpointersinunmarshalinput.UnmarshalSearchFilters(ctx, tt.obj)
				return "ok", nil
			}

			schema := returnpointersinunmarshalinput.NewExecutableSchema(
				returnpointersinunmarshalinput.Config{Resolvers: resolvers},
			)
			srv := handler.NewDefaultServer(schema)

			var resp struct{ Search string }
			require.NoError(t, client.New(srv).Post(`query { search(filters: {}) }`, &resp))

			require.True(t, called, "the resolver never ran, so nothing was exercised")
			require.NoError(t, gotErr)
			require.NotNil(t, got, "the unmarshaler must never return a nil pointer")
			assert.Equal(t, tt.want, *got)
		})
	}
}
