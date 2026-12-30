package execbehavior

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/validator/rules"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestVariableCoercion(t *testing.T) {
	failIfCalled := func(name string) {
		t.Helper()
		t.Fatalf("%s ran after a variable failed coercion", name)
	}

	resolvers := &Stub{}
	resolvers.QueryResolver.Ping = func(ctx context.Context) (string, error) {
		failIfCalled("ping")
		return "pong", nil
	}
	resolvers.QueryResolver.ArgProbe = func(ctx context.Context, strict *Strict, withDefault *int, plain *string) (*string, error) {
		failIfCalled("argProbe")
		return nil, nil
	}
	resolvers.QueryResolver.StrictList = func(ctx context.Context, values []Strict) (*string, error) {
		failIfCalled("strictList")
		return nil, nil
	}
	resolvers.QueryResolver.Coerce = func(ctx context.Context, input *CoerceInput, numbers []int, nested [][]int) (*string, error) {
		failIfCalled("coerce")
		return nil, nil
	}
	resolvers.QueryResolver.NestedStrict = func(ctx context.Context, input *CoerceInput) (*string, error) {
		failIfCalled("nestedStrict")
		return nil, nil
	}
	resolvers.QueryResolver.MixedStrict = func(ctx context.Context, input *MixedStrictInput) (*string, error) {
		if input != nil && input.B != nil && *input.B == "bad-literal-ok" {
			s := "ok"
			return &s, nil
		}
		failIfCalled("mixedStrict")
		return nil, nil
	}
	resolvers.QueryResolver.IntWidths = func(ctx context.Context, in IntWidthsInput) (*IntWidths, error) {
		failIfCalled("intWidths")
		return nil, nil
	}
	resolvers.QueryResolver.CtxMaybe = func(ctx context.Context, v *string) (*string, error) {
		return v, nil
	}
	resolvers.QueryResolver.NullableCoordinates = func(ctx context.Context, at *Coordinates) (string, error) {
		if at == nil {
			return "nil", nil
		}
		failIfCalled("nullableCoordinates")
		return "", nil
	}
	resolvers.QueryResolver.PathScalar = func(ctx context.Context, v *PathScalar) (*string, error) {
		failIfCalled("pathScalar")
		return nil, nil
	}
	resolvers.QueryResolver.IgnoredInvalid = func(ctx context.Context, input *IgnoredInvalidInput) (*string, error) {
		failIfCalled("ignoredInvalid")
		return nil, nil
	}
	resolvers.QueryResolver.WidthIface = func(ctx context.Context) (WidthIface, error) {
		failIfCalled("widthIface")
		return WidthWide{}, nil
	}
	srv := newServer(resolvers, DirectiveRoot{
		IgnoreInvalidInput: func(ctx context.Context, obj any, next graphql.Resolver) (any, error) {
			return "ignored", nil
		},
	})

	requestError := func(message, path string) string {
		return `{"data":null,"errors":[{"message":"` + message + `","path":` + path +
			`,"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	}

	t.Run("list of custom scalars", func(t *testing.T) {
		got := postVars(t, srv, `query($v: [Strict!]) { strictList(values: $v) }`,
			map[string]any{"v": []any{"ok", "bad"}})
		require.JSONEq(t, requestError("strict rejects this value", `["variable","v",1]`), got)
	})

	t.Run("nested input", func(t *testing.T) {
		got := postVars(t, srv, `query($i: CoerceInput) { nestedStrict(input: $i) }`,
			map[string]any{"i": map[string]any{"items": []any{map[string]any{"value": "bad"}}}})
		require.JSONEq(
			t,
			requestError("strict rejects this value", `["variable","i","items",0,"value"]`),
			got,
		)
	})

	t.Run("sibling field does not run", func(t *testing.T) {
		got := postVars(t, srv, `query($s: Strict) { ping argProbe(strict: $s) }`,
			map[string]any{"s": "bad"})
		require.JSONEq(t, requestError("strict rejects this value", `["variable","s"]`), got)
	})

	t.Run("mixed literal keeps a field error", func(t *testing.T) {
		okResolvers := &Stub{}
		okResolvers.QueryResolver.MixedStrict = func(ctx context.Context, input *MixedStrictInput) (*string, error) {
			s := "ran"
			return &s, nil
		}
		got := post(
			t,
			newServer(okResolvers, DirectiveRoot{}),
			`{ mixedStrict(input: { a: "ok", b: "bad" }) }`,
		)
		require.JSONEq(t, `{"data":{"mixedStrict":null},"errors":[
			{"message":"strict rejects this value","path":["mixedStrict","input","b"]}]}`, got)
	})

	t.Run("mixed literal still coerces the variable", func(t *testing.T) {
		got := postVars(t, srv, `query($x: Strict) { mixedStrict(input: { a: $x, b: "bad" }) }`,
			map[string]any{"x": "bad"})
		require.JSONEq(t, requestError("strict rejects this value", `["variable","x"]`), got)
	})

	t.Run("invalid literal beside a valid variable stays a field error", func(t *testing.T) {
		okResolvers := &Stub{}
		okResolvers.QueryResolver.MixedStrict = func(ctx context.Context, input *MixedStrictInput) (*string, error) {
			s := "ran"
			return &s, nil
		}
		got := postVars(t, newServer(okResolvers, DirectiveRoot{}),
			`query($x: Strict) { mixedStrict(input: { a: $x, b: "bad" }) }`,
			map[string]any{"x": "ok"})
		require.JSONEq(t, `{"data":{"mixedStrict":null},"errors":[
			{"message":"strict rejects this value","path":["mixedStrict","input","b"]}]}`, got)
	})

	intQuery := func(first, second string) string {
		return `query($n: Int!) { ` + first + ` ` + second + ` }`
	}
	narrow := `intWidths(input: { narrow: $n, wide: 1 }) { narrow }`
	wide := `wide: intWidths(input: { narrow: 1, wide: $n }) { wide }`

	t.Run("same Int variable used as int32 then int64", func(t *testing.T) {
		got := postVars(t, srv, intQuery(narrow, wide), map[string]any{"n": 2147483648})
		require.JSONEq(
			t,
			requestError("2147483648 overflows signed 32-bit integer", `["variable","n"]`),
			got,
		)
	})

	t.Run("same Int variable used as int64 then int32", func(t *testing.T) {
		got := postVars(t, srv, intQuery(wide, narrow), map[string]any{"n": 2147483648})
		require.JSONEq(
			t,
			requestError("2147483648 overflows signed 32-bit integer", `["variable","n"]`),
			got,
		)
	})

	t.Run("same Int variable used through a fragment", func(t *testing.T) {
		got := postVars(t, srv, `
			fragment Widths on Query {
				intWidths(input: { narrow: $n, wide: 1 }) { narrow }
			}
			query($n: Int!) {
				wide: intWidths(input: { narrow: 1, wide: $n }) { wide }
				...Widths
			}`, map[string]any{"n": 2147483648})
		require.JSONEq(
			t,
			requestError("2147483648 overflows signed 32-bit integer", `["variable","n"]`),
			got,
		)
	})

	t.Run("UnmarshalGQLContext", func(t *testing.T) {
		got := postVars(t, srv, `query($v: CtxMaybe) { ctxMaybe(v: $v) }`,
			map[string]any{"v": "bad"})
		require.JSONEq(t, requestError("bad CtxMaybe", `["variable","v"]`), got)
	})

	t.Run("explicit null of a nullable variable", func(t *testing.T) {
		got := postVars(t, srv, `query($at: Coordinates) { nullableCoordinates(at: $at) }`,
			map[string]any{"at": nil})
		require.JSONEq(t, `{"data":{"nullableCoordinates":"nil"}}`, got)
	})

	t.Run("invalid default of a custom scalar", func(t *testing.T) {
		got := post(t, srv, `query($s: Strict = "bad") { argProbe(strict: $s) }`)
		require.JSONEq(t, requestError("strict rejects this value", `["variable","s"]`), got)
	})

	t.Run("unused variable", func(t *testing.T) {
		unused := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
		unused.AddTransport(transport.POST{})
		unused.SetValidationRulesFn(func() *rules.Rules {
			r := rules.NewDefaultRules()
			r.RemoveRule("NoUnusedVariables")
			return r
		})
		got := postVars(t, unused, `query($s: Strict) { ping }`, map[string]any{"s": "bad"})
		require.JSONEq(t, requestError("strict rejects this value", `["variable","s"]`), got)
	})

	t.Run("custom path of a gqlerror is kept", func(t *testing.T) {
		got := postVars(t, srv, `query($v: PathScalar) { pathScalar(v: $v) }`,
			map[string]any{"v": "bad"})
		require.JSONEq(t, requestError("path scalar rejects this value", `["custom","path"]`), got)
	})

	t.Run("input directive that skips next", func(t *testing.T) {
		got := postVars(t, srv, `query($i: IgnoredInvalidInput) { ignoredInvalid(input: $i) }`,
			map[string]any{"i": map[string]any{"value": "bad"}})
		require.JSONEq(
			t,
			requestError("strict rejects this value", `["variable","i","value"]`),
			got,
		)
	})

	t.Run("interface argument uses every implementor width", func(t *testing.T) {
		got := postVars(t, srv, `query($n: Int!) { widthIface { width(n: $n) } }`,
			map[string]any{"n": 2147483648})
		require.JSONEq(
			t,
			requestError("2147483648 overflows signed 32-bit integer", `["variable","n"]`),
			got,
		)
	})

	t.Run("complexity does not run after a coercion error", func(t *testing.T) {
		called := false
		cfg := Config{Resolvers: resolvers}
		cfg.Complexity.Query.ArgProbe = func(
			childComplexity int,
			strict *Strict,
			withDefault *int,
			plain *string,
		) int {
			called = true
			return 1
		}
		complexitySrv := handler.New(NewExecutableSchema(cfg))
		complexitySrv.AddTransport(transport.POST{})
		complexitySrv.Use(extension.FixedComplexityLimit(1))
		got := postVars(t, complexitySrv, `query($s: Strict) { argProbe(strict: $s) }`,
			map[string]any{"s": "bad"})
		require.JSONEq(t, requestError("strict rejects this value", `["variable","s"]`), got)
		require.False(t, called)
	})
}
