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

// errDirectedFails is the error of the resolver of the directed field, when it fails.
var errDirectedFails = errors.New("the resolver of the directed field fails")

// inputFieldResolverServer returns a server whose resolvers of the fields of
// ResolvedInput record the values they receive in the returned function's result.
// The resolver of the directed field returns directedErr, after recording its value.
func inputFieldResolverServer(directedErr error) (http.Handler, func() []string) {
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
		if directedErr != nil {
			return directedErr
		}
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
		srv, received := inputFieldResolverServer(nil)
		got := post(t, srv, `{ resolvedInput(input: { plain: "p", resolved: "r" }) }`)
		require.JSONEq(t, `{"data":{"resolvedInput":
			"plain=p resolved=set by the resolver from r directed=null"}}`, got)
		require.Equal(t, []string{"resolved=r"}, received())
	})

	t.Run("the resolver receives what the directive returns", func(t *testing.T) {
		srv, received := inputFieldResolverServer(nil)
		got := post(t, srv, `{ resolvedInput(input: { directed: "d" }) }`)
		require.JSONEq(t, `{"data":{"resolvedInput":
			"plain=null resolved=null directed=replaced"}}`, got)
		require.Equal(t, []string{"directed=replaced"}, received())
	})

	t.Run("the resolver receives null when the directive returns nil", func(t *testing.T) {
		srv, received := inputFieldResolverServer(nil)
		got := post(t, srv, `{ resolvedInput(input: { directed: "drop" }) }`)
		require.JSONEq(t, `{"data":{"resolvedInput":
			"plain=null resolved=null directed=null"}}`, got)
		require.Equal(t, []string{"directed=null"}, received())
	})

	t.Run("error of the resolver", func(t *testing.T) {
		srv, received := inputFieldResolverServer(nil)
		got := post(t, srv, `{ resolvedInput(input: { resolved: "fail" }) }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"the resolver of the input field fails",
			"path":["resolvedInput","input","resolved"]}]}`, got)
		require.Equal(t, []string{"resolved=fail"}, received())
	})

	t.Run("error of the resolver after the directive", func(t *testing.T) {
		srv, received := inputFieldResolverServer(errDirectedFails)
		got := post(t, srv, `{ resolvedInput(input: { directed: "d" }) }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"the resolver of the directed field fails",
			"path":["resolvedInput","input","directed"]}]}`, got)
		require.Equal(t, []string{"directed=replaced"}, received())
	})

	t.Run("error of the resolver when the directive returns nil", func(t *testing.T) {
		srv, received := inputFieldResolverServer(errDirectedFails)
		got := post(t, srv, `{ resolvedInput(input: { directed: "drop" }) }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"the resolver of the directed field fails",
			"path":["resolvedInput","input","directed"]}]}`, got)
		require.Equal(t, []string{"directed=null"}, received())
	})
}
