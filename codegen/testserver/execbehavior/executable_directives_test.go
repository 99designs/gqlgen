package execbehavior

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/graphql"
)

// executableDirectives returns resolvers, directives that record their calls, and a
// function that returns the calls recorded so far. ping and appendLog are from
// schema.graphql and root_fields.graphql.
func executableDirectives(t *testing.T) (*Stub, DirectiveRoot, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	record := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, s)
	}
	resolvers := &Stub{}
	resolvers.QueryResolver.Ping = func(ctx context.Context) (string, error) {
		return "pong", nil
	}
	resolvers.QueryResolver.Wrapped = func(ctx context.Context) (string, error) {
		record("resolver")
		return "wrapped", nil
	}
	resolvers.MutationResolver.AppendLog = func(ctx context.Context, entry string) ([]string, error) {
		return []string{entry}, nil
	}
	directives := DirectiveRoot{
		Wrap: func(ctx context.Context, _ any, next graphql.Resolver, name string) (any, error) {
			record("wrap " + name)
			return next(ctx)
		},
		InDefinition: func(ctx context.Context, _ any, next graphql.Resolver) (any, error) {
			record("definition")
			return next(ctx)
		},
		StrictField: func(ctx context.Context, _ any, next graphql.Resolver, _ Strict) (any, error) {
			record("strictField")
			return next(ctx)
		},
		StrictOperation: func(ctx context.Context, _ any, next graphql.Resolver, _ Strict) (any, error) {
			record("strictOperation")
			return next(ctx)
		},
		Operation: func(ctx context.Context, _ any, next graphql.Resolver, mode string) (any, error) {
			switch mode {
			case "fail":
				return nil, errors.New("the operation directive fails")
			case "int":
				return 42, nil
			case "marshaler":
				return graphql.MarshalString("replaced"), nil
			}
			return next(ctx)
		},
	}
	return resolvers, directives, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}
}

func TestFieldDirectives(t *testing.T) {
	t.Run("order", func(t *testing.T) {
		resolvers, directives, calls := executableDirectives(t)
		srv := newServer(resolvers, directives)
		got := post(t, srv, `{ wrapped @wrap(name: "a") @wrap(name: "b") }`)
		require.JSONEq(t, `{"data":{"wrapped":"wrapped"}}`, got)
		// The directive written last runs first, and the directives of the query wrap
		// those of the schema.
		require.Equal(t, []string{"wrap b", "wrap a", "definition", "resolver"}, calls())
	})

	t.Run("argument", func(t *testing.T) {
		resolvers, directives, calls := executableDirectives(t)
		srv := newServer(resolvers, directives)
		got := post(t, srv, `{ wrapped @strictField(v: "good") }`)
		require.JSONEq(t, `{"data":{"wrapped":"wrapped"}}`, got)
		require.Equal(t, []string{"strictField", "definition", "resolver"}, calls())
	})

	t.Run("argument that fails to unmarshal", func(t *testing.T) {
		resolvers, directives, calls := executableDirectives(t)
		srv := newServer(resolvers, directives)
		got := post(t, srv, `{ wrapped @strictField(v: "bad") }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"strict rejects this value","path":["wrapped","v"]}]}`, got)
		require.Empty(t, calls())
	})

	t.Run("argument that fails to unmarshal between other directives", func(t *testing.T) {
		resolvers, directives, calls := executableDirectives(t)
		srv := newServer(resolvers, directives)
		got := post(t, srv, `{ wrapped @wrap(name: "a") @strictField(v: "bad") @wrap(name: "b") }`)
		// The other directives do not run either, whether they are before or after it.
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"strict rejects this value","path":["wrapped","v"]}]}`, got)
		require.Empty(t, calls())
	})

	t.Run("argument that fails to unmarshal on a nullable field", func(t *testing.T) {
		resolvers, directives, calls := executableDirectives(t)
		srv := newServer(resolvers, directives)
		// failingRoot is from resolver_errors.graphql. It has no resolver here, so calling
		// it would add an internal system error.
		got := post(t, srv, `{ ping failingRoot @strictField(v: "bad") }`)
		require.JSONEq(t, `{"data":{"ping":"pong","failingRoot":null},"errors":[
			{"message":"strict rejects this value","path":["failingRoot","v"]}]}`, got)
		require.Empty(t, calls())
	})

	t.Run("directive without an implementation", func(t *testing.T) {
		resolvers, directives, calls := executableDirectives(t)
		srv := newServer(resolvers, directives)
		got := post(t, srv, `{ wrapped @unimplementedField }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"directive unimplementedField is not implemented","path":["wrapped"]}]}`, got)
		require.Empty(t, calls())
	})
}

func TestOperationDirectives(t *testing.T) {
	resolvers, directives, _ := executableDirectives(t)
	srv := newServer(resolvers, directives)

	t.Run("directive that calls next", func(t *testing.T) {
		got := post(t, srv, `query @operation(mode: "next") { ping }`)
		require.JSONEq(t, `{"data":{"ping":"pong"}}`, got)
	})

	const fails = `{"data":null,"errors":[{"message":"the operation directive fails"}]}`

	t.Run("error", func(t *testing.T) {
		got := post(t, srv, `query @operation(mode: "fail") { ping }`)
		require.JSONEq(t, fails, got)
	})

	t.Run("error of a mutation", func(t *testing.T) {
		got := post(t, srv, `mutation @operation(mode: "fail") { appendLog(entry: "x") }`)
		require.JSONEq(t, fails, got)
	})

	t.Run("value that is not a marshaler", func(t *testing.T) {
		got := post(t, srv, `query @operation(mode: "int") { ping }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"unexpected type int from directive, should be graphql.Marshaler"}]}`, got)
	})

	t.Run("marshaler that replaces the data", func(t *testing.T) {
		got := post(t, srv, `query @operation(mode: "marshaler") { ping }`)
		require.JSONEq(t, `{"data":"replaced"}`, got)
	})

	t.Run("argument that fails to unmarshal", func(t *testing.T) {
		got := post(t, srv, `query @strictOperation(v: "bad") { ping }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"strict rejects this value","path":["v"]}]}`, got)
	})
}
