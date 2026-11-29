package execbehavior

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/testserver/execbehavior/internal/exectest"
	"github.com/99designs/gqlgen/graphql"
)

// described, OneOfInput and @tag are from introspection.graphql.
func TestOneOf(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Described = func(ctx context.Context, _ *DescribedInput, choice *OneOfInput) (*Described, error) {
		// The name lists the fields of choice that are set.
		var set []string
		if choice.ByName != nil {
			set = append(set, "byName")
		}
		if choice.ByID != nil {
			set = append(set, "byId")
		}
		return &Described{Name: strings.Join(set, ",")}, nil
	}
	srv := newServer(resolvers, DirectiveRoot{
		Tag: func(ctx context.Context, _ any, next graphql.Resolver, _ string) (any, error) {
			return next(ctx)
		},
	})

	t.Run("one field", func(t *testing.T) {
		got := post(t, srv, `{ described(choice: { byName: "a" }) { name } }`)
		require.JSONEq(t, `{"data":{"described":{"name":"byName"}}}`, got)
	})

	t.Run("one field from a variable", func(t *testing.T) {
		got := postVars(t, srv, `query($c: OneOfInput) { described(choice: $c) { name } }`,
			map[string]any{"c": map[string]any{"byId": "1"}})
		require.JSONEq(t, `{"data":{"described":{"name":"byId"}}}`, got)
	})

	t.Run("two fields", func(t *testing.T) {
		got := post(t, srv, `{ described(choice: { byName: "a", byId: "1" }) { name } }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"OneOf Input Object \"OneOfInput\" must specify exactly one key.",
			 "extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, got)
	})

	t.Run("status of a validation error", func(t *testing.T) {
		query := `{ described(choice: { byName: "a", byId: "1" }) { name } }`
		w := exectest.RawPost(t, srv, query, nil)
		require.Equal(t, http.StatusUnprocessableEntity, w.Code)
	})

	t.Run("no field", func(t *testing.T) {
		got := post(t, srv, `{ described(choice: {}) { name } }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"OneOf Input Object \"OneOfInput\" must specify exactly one key.",
			 "extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, got)
	})

	t.Run("a null field", func(t *testing.T) {
		got := post(t, srv, `{ described(choice: { byName: null }) { name } }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"Field \"OneOfInput.byName\" must be non-null.",
			 "extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, got)
	})

	t.Run("a nullable variable in a field", func(t *testing.T) {
		got := post(t, srv, `query($n: String) { described(choice: { byName: $n }) { name } }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"Variable \"$n\" is of type \"String\" but must be non-nullable to be used for OneOf Input Object \"OneOfInput\".",
			 "extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, got)
	})

	t.Run("two fields from a variable", func(t *testing.T) {
		got := postVars(t, srv, `query($c: OneOfInput) { described(choice: $c) { name } }`,
			map[string]any{"c": map[string]any{"byName": "a", "byId": "1"}})
		// KNOWN BUG: the value of a variable of a OneOf input object is not checked, so
		// the resolver receives both fields.
		// Expected: a request error and no data, because the coercion of the variables
		// in the spec requires exactly one non-null field of a OneOf input object.
		// Issue: https://github.com/99designs/gqlgen/issues/4473
		require.JSONEq(t, `{"data":{"described":{"name":"byName,byId"}}}`, got)
	})

	t.Run("a null field from a variable", func(t *testing.T) {
		got := postVars(t, srv, `query($c: OneOfInput) { described(choice: $c) { name } }`,
			map[string]any{"c": map[string]any{"byName": nil}})
		// KNOWN BUG: as for two fields from a variable, the resolver receives no field.
		// Expected: a request error and no data, as above.
		// Issue: https://github.com/99designs/gqlgen/issues/4473
		require.JSONEq(t, `{"data":{"described":{"name":""}}}`, got)
	})
}
