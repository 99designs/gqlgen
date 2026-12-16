package execbehavior

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/graphql"
)

// inputFieldResolverServer returns a server whose resolvers of the fields of
// ResolvedInput record the values they receive in the returned function's result.
func inputFieldResolverServer() (http.Handler, func() []string) {
	describe := func(p *string) string {
		if p == nil {
			return "null"
		}
		return *p
	}
	var received []string
	resolvers := &Stub{}
	resolvers.QueryResolver.ResolvedInput = func(_ context.Context, in ResolvedInput) (string, error) {
		return fmt.Sprintf("plain=%s resolved=%s directed=%s",
			describe(in.Plain), describe(in.Resolved), describe(in.Directed)), nil
	}
	resolvers.ResolvedInputResolver.Resolved = func(_ context.Context, obj *ResolvedInput, v *string) error {
		received = append(received, "resolved="+describe(v))
		if v != nil && *v == "fail" {
			return errors.New("the resolver of the input field fails")
		}
		set := "set by the resolver from " + describe(v)
		obj.Resolved = &set
		return nil
	}
	resolvers.ResolvedInputResolver.Directed = func(_ context.Context, obj *ResolvedInput, v *string) error {
		received = append(received, "directed="+describe(v))
		obj.Directed = v
		return nil
	}
	srv := newServer(resolvers, DirectiveRoot{
		ReplaceInput: func(ctx context.Context, _ any, next graphql.Resolver, with *string) (any, error) {
			v, err := next(ctx)
			if err != nil {
				return nil, err
			}
			if s, ok := v.(*string); ok && s != nil && *s == "drop" {
				return nil, nil // a bare nil, not a typed (*string)(nil)
			}
			return with, nil
		},
	})
	return srv, func() []string { return received }
}

func TestInputFieldResolver(t *testing.T) {
	t.Run("resolvers set the fields", func(t *testing.T) {
		srv, received := inputFieldResolverServer()
		got := post(t, srv, `{ resolvedInput(input: { plain: "p", resolved: "r" }) }`)
		require.JSONEq(t, `{"data":{"resolvedInput":
			"plain=p resolved=set by the resolver from r directed=null"}}`, got)
		require.Equal(t, []string{"resolved=r"}, received())
	})

	t.Run("the resolver receives what the directive returns", func(t *testing.T) {
		srv, received := inputFieldResolverServer()
		got := post(t, srv, `{ resolvedInput(input: { directed: "d" }) }`)
		require.JSONEq(t, `{"data":{"resolvedInput":
			"plain=null resolved=null directed=replaced"}}`, got)
		require.Equal(t, []string{"directed=replaced"}, received())
	})

	t.Run("the resolver receives null when the directive returns nil", func(t *testing.T) {
		srv, received := inputFieldResolverServer()
		got := post(t, srv, `{ resolvedInput(input: { directed: "drop" }) }`)
		require.JSONEq(t, `{"data":{"resolvedInput":
			"plain=null resolved=null directed=null"}}`, got)
		require.Equal(t, []string{"directed=null"}, received())
	})

	t.Run("error of the resolver", func(t *testing.T) {
		srv, received := inputFieldResolverServer()
		got := post(t, srv, `{ resolvedInput(input: { resolved: "fail" }) }`)
		// KNOWN BUG: the path of the error of the resolver of an input field ends with
		// the argument, without the input field.
		// Expected: the path ends with the input field, ["resolvedInput","input",
		// "resolved"], as for the other errors of the fields of an input.
		// Issue: https://github.com/99designs/gqlgen/issues/4475
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"the resolver of the input field fails","path":["resolvedInput","input"]}]}`, got)
		require.Equal(t, []string{"resolved=fail"}, received())
	})
}
