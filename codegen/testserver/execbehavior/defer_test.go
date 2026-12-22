package execbehavior

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDefer(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.DeferItem = func(ctx context.Context) (*DeferItem, error) {
		return &DeferItem{ID: 1}, nil
	}
	resolvers.QueryResolver.DeferItems = func(ctx context.Context) ([]*DeferItem, error) {
		return []*DeferItem{{ID: 1}, {ID: 2}}, nil
	}
	resolvers.DeferItemResolver.Slow = func(ctx context.Context, obj *DeferItem) (string, error) {
		return "slow", nil
	}
	resolvers.DeferItemResolver.Failing = func(ctx context.Context, obj *DeferItem) (*string, error) {
		return nil, errors.New("failing field failed")
	}
	resolvers.DeferItemResolver.NonNullFailing = func(ctx context.Context, obj *DeferItem) (string, error) {
		return "", errors.New("non-null field failed")
	}
	es := NewExecutableSchema(Config{Resolvers: resolvers})

	t.Run("without defer", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { id slow } }`)
		require.JSONEq(t, `[{"data":{"deferItem":{"id":1,"slow":"slow"}}}]`, got)
	})

	// KNOWN BUG: a deferred field is sent as null in the first response, and with its
	// value in the response of its label.
	// Expected: the first response leaves the deferred field out, because the @defer
	// proposal sends a deferred field only with its label. slow is non-null, so the
	// null breaks the schema, and a client cannot tell it from a resolved null.
	// Issue: https://github.com/99designs/gqlgen/issues/4458
	t.Run("deferred field", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { id ... @defer(label: "later") { slow } } }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1,"slow":null}},"hasNext":true},
			{"data":{"slow":"slow"},"label":"later","path":["deferItem"]}
		]`, got)
	})

	t.Run("defer with if false", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { id ... @defer(label: "later", if: false) { slow } } }`)
		require.JSONEq(t, `[{"data":{"deferItem":{"id":1,"slow":"slow"}}}]`, got)
	})

	t.Run("fields that are not resolved concurrently are not deferred", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { ... @defer(label: "later") { id } slow } }`)
		require.JSONEq(t, `[{"data":{"deferItem":{"id":1,"slow":"slow"}}}]`, got)
	})

	// KNOWN BUG: as in "deferred field", the first response holds the deferred fields
	// as null.
	// Expected: the first response leaves them out, for the same reason.
	// Issue: https://github.com/99designs/gqlgen/issues/4458
	t.Run("two labels", func(t *testing.T) {
		got := execute(t, es, `{ deferItem {
			id
			... @defer(label: "a") { slow }
			... @defer(label: "b") { failing }
		} }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1,"slow":null,"failing":null}},"hasNext":true},
			{"data":{"slow":"slow"},"label":"a","path":["deferItem"]},
			{"data":{"failing":null},"label":"b","path":["deferItem"],
			 "errors":[{"message":"failing field failed","path":["deferItem","failing"]}]}
		]`, got)
	})

	// KNOWN BUG: as in "deferred field", the first response holds the deferred fields
	// as null.
	// Expected: the first response leaves them out, for the same reason.
	// Issue: https://github.com/99designs/gqlgen/issues/4458
	t.Run("a null non-null field nulls its deferred group", func(t *testing.T) {
		got := execute(
			t,
			es,
			`{ deferItem { id ... @defer(label: "later") { slow nonNullFailing } } }`,
		)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1,"slow":null,"nonNullFailing":null}},"hasNext":true},
			{"data":null,"label":"later","path":["deferItem"],
				"errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]}
		]`, got)
	})

	// KNOWN BUG: as in "deferred field", the first response holds the deferred fields
	// as null.
	// Expected: the first response leaves them out, for the same reason.
	// Issue: https://github.com/99designs/gqlgen/issues/4458
	//
	// As in graphql-js 17, the label nulled by nonNullFailing reports only its own
	// error, and failing goes with its error in label a, whichever label completes
	// first.
	t.Run("a nulled label leaves a shared field to the other label", func(t *testing.T) {
		got := execute(t, es, `{ deferItem {
			id
			... @defer(label: "a") { slow failing }
			... @defer(label: "b") { failing nonNullFailing }
		} }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1,"slow":null,"failing":null,"nonNullFailing":null}},
			 "hasNext":true},
			{"data":{"slow":"slow","failing":null},"label":"a","path":["deferItem"],
			 "errors":[{"message":"failing field failed","path":["deferItem","failing"]}]},
			{"data":null,"label":"b","path":["deferItem"],
			 "errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]}
		]`, got)
	})

	// KNOWN BUG: as in "deferred field", the first response holds the deferred fields
	// as null.
	// Expected: the first response leaves them out, for the same reason.
	// Issue: https://github.com/99designs/gqlgen/issues/4458
	//
	// As in graphql-js 17, every label nulled by the shared field reports its error.
	t.Run("a null shared non-null field nulls each of its labels", func(t *testing.T) {
		got := execute(t, es, `{ deferItem {
			id
			... @defer(label: "a") { slow nonNullFailing }
			... @defer(label: "b") { nonNullFailing }
		} }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1,"slow":null,"nonNullFailing":null}},"hasNext":true},
			{"data":null,"label":"a","path":["deferItem"],
			 "errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]},
			{"data":null,"label":"b","path":["deferItem"],
			 "errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]}
		]`, got)
	})

	// KNOWN BUG: as in "deferred field", the first response holds the deferred fields
	// as null.
	// Expected: the first response leaves them out, for the same reason.
	// Issue: https://github.com/99designs/gqlgen/issues/4458
	t.Run("deferred fields of list elements", func(t *testing.T) {
		got := execute(t, es, `{ deferItems { id ... @defer(label: "later") { slow } } }`)
		require.JSONEq(t, `[
			{"data":{"deferItems":[{"id":1,"slow":null},{"id":2,"slow":null}]},"hasNext":true},
			{"data":{"slow":"slow"},"label":"later","path":["deferItems",0]},
			{"data":{"slow":"slow"},"label":"later","path":["deferItems",1]}
		]`, got)
	})
}
