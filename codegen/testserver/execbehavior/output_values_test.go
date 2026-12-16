package execbehavior

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/testserver/execbehavior/internal/exectest"
	"github.com/99designs/gqlgen/graphql"
)

func TestMapOutput(t *testing.T) {
	var value map[string]any
	resolvers := &Stub{}
	resolvers.QueryResolver.MapOut = func(ctx context.Context) (map[string]any, error) {
		return value, nil
	}
	srv := newServer(resolvers, DirectiveRoot{})

	t.Run("values and pointers", func(t *testing.T) {
		text := "pointer"
		value = map[string]any{"text": &text, "count": 3}
		got := post(t, srv, `{ mapOut { text count } }`)
		require.JSONEq(t, `{"data":{"mapOut":{"text":"pointer","count":3}}}`, got)
	})

	t.Run("missing keys", func(t *testing.T) {
		value = map[string]any{}
		got := post(t, srv, `{ mapOut { text count } }`)
		require.JSONEq(t, `{"data":{"mapOut":{"text":null,"count":null}}}`, got)
	})

	t.Run("value of another type", func(t *testing.T) {
		value = map[string]any{"text": 1}
		got := post(t, srv, `{ mapOut { text count } }`)
		require.JSONEq(t, `{"data":{"mapOut":{"text":null,"count":null}},"errors":[
			{"message":"unexpected type int for field text","path":["mapOut","text"]}]}`, got)
	})
}

func TestInfiniteFloat(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Infinite = func(ctx context.Context) (float64, error) {
		return math.Inf(1), nil
	}
	resolvers.QueryResolver.NullableInfinite = func(ctx context.Context) (*float64, error) {
		v := math.Inf(-1)
		return &v, nil
	}
	srv := newServer(resolvers, DirectiveRoot{})

	t.Run("nullable field", func(t *testing.T) {
		got := post(t, srv, `{ nullableInfinite }`)
		require.JSONEq(t, `{"data":{"nullableInfinite":null},"errors":[
			{"message":"cannot marshal infinite no NaN float values","path":["nullableInfinite"]}]}`, got)
	})

	t.Run("non-null field", func(t *testing.T) {
		got := post(t, srv, `{ infinite }`)
		// KNOWN BUG: Float is a context marshaler, whose error is added when the response
		// is written, after null propagation, so the non-null field is written as null
		// and its parent is not nulled.
		// Expected: data null, because a non-null field that cannot be marshaled
		// propagates null to its parent, as for any other field error.
		// Issue: https://github.com/99designs/gqlgen/issues/4462
		require.JSONEq(t, `{"data":{"infinite":null},"errors":[
			{"message":"cannot marshal infinite no NaN float values","path":["infinite"]}]}`, got)
	})
}

// TestFieldContextResult checks what FieldContext.Result holds for the parents of a field:
// the value of the field whose resolver returned it, and a pointer to the element of a
// list. animals is from abstract_types.graphql.
func TestFieldContextResult(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Animals = func(ctx context.Context) ([]Animal, error) {
		return []Animal{&Dog{Name: "rex"}, nil}, nil
	}
	srv := newServer(resolvers, DirectiveRoot{})
	var mu sync.Mutex
	var seen []string
	srv.AroundFields(func(ctx context.Context, next graphql.Resolver) (any, error) {
		fc := graphql.GetFieldContext(ctx)
		if fc.Field.Name == "name" {
			mu.Lock()
			parent, list := fc.Parent.Result, fc.Parent.Parent.Result
			seen = append(seen, fmt.Sprintf("%s: %T in %T", fc.Path(), parent, list))
			mu.Unlock()
		}
		return next(ctx)
	})

	got := post(t, srv, `{ animals { name } }`)
	require.JSONEq(t, `{"data":{"animals":[{"name":"rex"},null]}}`, got)
	want := "animals[0].name: *execbehavior.Animal in []execbehavior.Animal"
	require.Equal(t, []string{want}, seen)
}

// TestResponseOrder compares the raw response, as the other tests compare responses
// without the order of their keys: the fields of a response come in the order in which
// the query first selects them, whether directly or in fragments. animals is from
// abstract_types.graphql.
func TestResponseOrder(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Ping = func(ctx context.Context) (string, error) {
		return "pong", nil
	}
	resolvers.QueryResolver.Animals = func(ctx context.Context) ([]Animal, error) {
		return []Animal{&Dog{Name: "rex", Barks: true}, &Cat{Name: "tom", Lives: 9}}, nil
	}
	srv := newServer(resolvers, DirectiveRoot{})

	w := exectest.RawPost(t, srv,
		`{ animals { ... on Dog { barks } name __typename ... on Animal { name } } ping }`, nil)
	require.Equal(t, http.StatusOK, w.Code)
	want := `{"data":{"animals":[` +
		`{"barks":true,"name":"rex","__typename":"Dog"},` +
		`{"name":"tom","__typename":"Cat"}` +
		`],"ping":"pong"}}`
	require.Equal(t, want, strings.TrimSpace(w.Body.String()))
}
