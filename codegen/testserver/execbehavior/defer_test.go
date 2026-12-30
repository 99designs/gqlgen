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
	resolvers.DeferItemResolver.Child = func(ctx context.Context, obj *DeferItem) (*DeferChild, error) {
		return &DeferChild{ID: obj.ID}, nil
	}
	resolvers.DeferChildResolver.Slow = func(ctx context.Context, obj *DeferChild) (string, error) {
		return "slow", nil
	}
	es := NewExecutableSchema(Config{Resolvers: resolvers})

	t.Run("without defer", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { id slow } }`)
		require.JSONEq(t, `[{"data":{"deferItem":{"id":1,"slow":"slow"}}}]`, got)
	})

	// The first response leaves the deferred field out, because the @defer proposal
	// sends a deferred field only with its label. A null in its place would break the
	// schema when the field is non-null, and a client could not tell it from a
	// resolved null.
	t.Run("deferred field", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { id ... @defer(label: "later") { slow } } }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1}},"hasNext":true},
			{"data":{"slow":"slow"},"label":"later","path":["deferItem"]}
		]`, got)
	})

	t.Run("only deferred fields", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { ... @defer(label: "later") { slow } } }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{}},"hasNext":true},
			{"data":{"slow":"slow"},"label":"later","path":["deferItem"]}
		]`, got)
	})

	// A field without a resolver is written when its object is, so it goes in the
	// response that carries the object even inside a deferred fragment. The
	// @defer proposal lets a server send deferred data early, and the merged
	// result is the same.
	t.Run("deferred field without a resolver", func(t *testing.T) {
		got := execute(t, es, `{ deferItem { ... @defer(label: "later") { id __typename slow } } }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1,"__typename":"DeferItem"}},"hasNext":true},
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

	t.Run("two labels", func(t *testing.T) {
		got := execute(t, es, `{ deferItem {
			id
			... @defer(label: "a") { slow }
			... @defer(label: "b") { failing }
		} }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1}},"hasNext":true},
			{"data":{"slow":"slow"},"label":"a","path":["deferItem"]},
			{"data":{"failing":null},"label":"b","path":["deferItem"],
			 "errors":[{"message":"failing field failed","path":["deferItem","failing"]}]}
		]`, got)
	})

	t.Run("a null non-null field nulls its deferred group", func(t *testing.T) {
		got := execute(
			t,
			es,
			`{ deferItem { id ... @defer(label: "later") { slow nonNullFailing } } }`,
		)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1}},"hasNext":true},
			{"data":null,"label":"later","path":["deferItem"],
				"errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]}
		]`, got)
	})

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
			{"data":{"deferItem":{"id":1}},"hasNext":true},
			{"data":{"slow":"slow","failing":null},"label":"a","path":["deferItem"],
			 "errors":[{"message":"failing field failed","path":["deferItem","failing"]}]},
			{"data":null,"label":"b","path":["deferItem"],
			 "errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]}
		]`, got)
	})

	// As in graphql-js 17, every label nulled by the shared field reports its error.
	t.Run("a null shared non-null field nulls each of its labels", func(t *testing.T) {
		got := execute(t, es, `{ deferItem {
			id
			... @defer(label: "a") { slow nonNullFailing }
			... @defer(label: "b") { nonNullFailing }
		} }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1}},"hasNext":true},
			{"data":null,"label":"a","path":["deferItem"],
			 "errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]},
			{"data":null,"label":"b","path":["deferItem"],
			 "errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]}
		]`, got)
	})

	t.Run("deferred fields of list elements", func(t *testing.T) {
		got := execute(t, es, `{ deferItems { id ... @defer(label: "later") { slow } } }`)
		require.JSONEq(t, `[
			{"data":{"deferItems":[{"id":1},{"id":2}]},"hasNext":true},
			{"data":{"slow":"slow"},"label":"later","path":["deferItems",0]},
			{"data":{"slow":"slow"},"label":"later","path":["deferItems",1]}
		]`, got)
	})

	// As in graphql-js 17 ("Cancels deferred fields when initial result exhibits
	// null bubbling cancelling the defer"), a null that bubbles over a deferred
	// fragment's location leaves the first response as the only one.
	t.Run("a null over a deferred fragment's location drops its payload", func(t *testing.T) {
		got := execute(
			t,
			es,
			`{ deferItems { id nonNullFailing ... @defer(label: "later") { slow } } }`,
		)
		require.JSONEq(t, `[
			{"data":null,"errors":[
				{"message":"non-null field failed","path":["deferItems",0,"nonNullFailing"]},
				{"message":"non-null field failed","path":["deferItems",1,"nonNullFailing"]}
			]}
		]`, got)
	})

	// A fragment deferred inside a deferred fragment is sent after it, at the
	// location its payload delivered. Each payload omits fields deferred to the next.
	t.Run("a deferred fragment nested in a deferred payload", func(t *testing.T) {
		got := execute(t, es, `{ deferItem {
			id
			... @defer(label: "a") { child { id ... @defer(label: "b") { slow } } }
		} }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1}},"hasNext":true},
			{"data":{"child":{"id":1}},"label":"a","path":["deferItem"]},
			{"data":{"slow":"slow"},"label":"b","path":["deferItem","child"]}
		]`, got)
	})

	// As in graphql-js 17 ("Cancels deferred fields when deferred result exhibits
	// null bubbling"), no payload follows for a location under a null: label b
	// would be placed in the child of label a, which nonNullFailing nulled.
	t.Run("a deferred fragment nested in a nulled deferred payload", func(t *testing.T) {
		got := execute(t, es, `{ deferItem {
			id
			... @defer(label: "a") { child { id ... @defer(label: "b") { slow } } nonNullFailing }
		} }`)
		require.JSONEq(t, `[
			{"data":{"deferItem":{"id":1}},"hasNext":true},
			{"data":null,"label":"a","path":["deferItem"],
			 "errors":[{"message":"non-null field failed","path":["deferItem","nonNullFailing"]}]}
		]`, got)
	})
}
