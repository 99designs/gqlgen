package graphql

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/validator/rules"
)

// collectUserFields collects the fields selected on the user field of query,
// a query against collectFieldsSchema.
func collectUserFields(t *testing.T, query string) []CollectedField {
	t.Helper()

	doc := gqlparser.MustLoadQueryWithRules(collectFieldsSchema, query, rules.NewDefaultRules())
	op := doc.Operations[0]
	user := op.SelectionSet[0].(*ast.Field)
	oc := &OperationContext{RawQuery: query, Doc: doc, Operation: op}
	return CollectFields(oc, user.SelectionSet, []string{"User"})
}

// Each label of a deferred field gets one view, which waits for one result per
// index it holds. A label recorded twice registers the field in its view twice
// while the field resolves once, so the view would never complete. Validation
// does not reject a repeated label, and an unlabeled @defer has the label "".
func TestCollectFields_RecordsEachDeferLabelOnce(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		query      string
		wantLabels []string
	}{
		"two unlabeled inline fragments": {
			query:      `{ user { ... @defer { name } ... @defer { name } } }`,
			wantLabels: []string{""},
		},
		"the same label nested": {
			query:      `{ user { ... @defer(label: "a") { ... @defer(label: "a") { name } } } }`,
			wantLabels: []string{"a"},
		},
		"two unlabeled fragment spreads": {
			query: `{ user { ...A @defer ...B @defer } }
				fragment A on User { name }
				fragment B on User { name }`,
			wantLabels: []string{""},
		},
		"distinct labels": {
			query: `{ user {
				... @defer(label: "a") { name }
				... @defer(label: "b") { name }
			} }`,
			wantLabels: []string{"a", "b"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fields := collectUserFields(t, tc.query)

			require.Len(t, fields, 1)
			labels := make([]string, 0, len(fields[0].Deferrables))
			for _, d := range fields[0].Deferrables {
				labels = append(labels, d.Label)
			}
			assert.Equal(t, tc.wantLabels, labels)
		})
	}
}

// A nullable variable with a default may be used in the if argument of @skip and @include, so
// validation accepts an explicit null for it, and collecting the selection is what fails.
func TestTryCollectFields_NullIfVariable(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		query      string
		satisfies  []string
		variables  map[string]any
		wantFields []string
		wantErrAt  int // column of the null variable, when collecting fails
	}{
		"null in include on a field": {
			query:     `query($v: Boolean = true) { search { name @include(if: $v) } }`,
			satisfies: []string{"User", "Node"},
			variables: map[string]any{"v": nil},
			wantErrAt: 56,
		},
		"null in skip on an inline fragment": {
			query:     `query($v: Boolean = true) { search { ... @skip(if: $v) { name } } }`,
			satisfies: []string{"User", "Node"},
			variables: map[string]any{"v": nil},
			wantErrAt: 52,
		},
		"null in include on a fragment spread": {
			query: `query($v: Boolean = true) { search { ...F @include(if: $v) } }
				fragment F on Node { name }`,
			satisfies: []string{"User", "Node"},
			variables: map[string]any{"v": nil},
			wantErrAt: 56,
		},
		"null under a fragment for another type": {
			query:      `query($v: Boolean = true) { search { name ... on Admin { secret @include(if: $v) } } }`,
			satisfies:  []string{"User", "Node"},
			variables:  map[string]any{"v": nil},
			wantFields: []string{"name"},
		},
		"null under a fragment for the type": {
			query:     `query($v: Boolean = true) { search { name ... on Admin { secret @include(if: $v) } } }`,
			satisfies: []string{"Admin", "Node"},
			variables: map[string]any{"v": nil},
			wantErrAt: 78,
		},
		"null under a skipped fragment": {
			query:      `query($v: Boolean = true) { search { name ... @skip(if: true) { email @include(if: $v) } } }`,
			satisfies:  []string{"User", "Node"},
			variables:  map[string]any{"v": nil},
			wantFields: []string{"name"},
		},
		"a boolean variable": {
			query:      `query($v: Boolean = true) { search { name @include(if: $v) } }`,
			satisfies:  []string{"User", "Node"},
			variables:  map[string]any{"v": true},
			wantFields: []string{"name"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			doc := gqlparser.MustLoadQueryWithRules(
				collectFieldsSchema,
				tc.query,
				rules.NewDefaultRules(),
			)
			op := doc.Operations[0]
			search := op.SelectionSet[0].(*ast.Field)
			oc := &OperationContext{
				RawQuery:  tc.query,
				Doc:       doc,
				Operation: op,
				Variables: tc.variables,
			}

			fields, err := TryCollectFields(oc, search.SelectionSet, tc.satisfies)
			if tc.wantErrAt != 0 {
				requireNullIfError(t, err, tc.wantErrAt)
				require.Nil(t, fields)
				return
			}
			require.NoError(t, err)
			var names []string
			for _, f := range fields {
				names = append(names, f.Name)
			}
			assert.Equal(t, tc.wantFields, names)
		})
	}
}

// CollectFields panics with the error TryCollectFields returns, and both Recover functions report
// it as it is, without the RecoverFunc, which is only for bugs in the server.
func TestRecover_CollectFieldsPanic(t *testing.T) {
	t.Parallel()

	const query = `query($v: Boolean = true) { search { name @include(if: $v) } }`

	newOperationContext := func(t *testing.T) (*OperationContext, ast.SelectionSet) {
		t.Helper()
		doc := gqlparser.MustLoadQueryWithRules(collectFieldsSchema, query, rules.NewDefaultRules())
		op := doc.Operations[0]
		return &OperationContext{
			RawQuery:  query,
			Doc:       doc,
			Operation: op,
			Variables: map[string]any{"v": nil},
			RecoverFunc: func(_ context.Context, err any) error {
				t.Errorf("RecoverFunc called with %v", err)
				return nil
			},
		}, op.SelectionSet[0].(*ast.Field).SelectionSet
	}

	t.Run("OperationContext.Recover", func(t *testing.T) {
		t.Parallel()

		oc, selSet := newOperationContext(t)
		var err error
		func() {
			defer func() { err = oc.Recover(context.Background(), recover()) }()
			CollectFields(oc, selSet, []string{"User", "Node"})
		}()
		requireNullIfError(t, err, 56)
	})

	t.Run("Recover", func(t *testing.T) {
		t.Parallel()

		oc, selSet := newOperationContext(t)
		ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, oc.RecoverFunc)
		var err error
		func() {
			defer func() { err = Recover(ctx, recover()) }()
			CollectFields(oc, selSet, []string{"User", "Node"})
		}()
		requireNullIfError(t, err, 56)
	})

	t.Run("any other panic goes to the RecoverFunc", func(t *testing.T) {
		t.Parallel()

		errRecovered := errors.New("recovered")
		oc := &OperationContext{
			RecoverFunc: func(context.Context, any) error { return errRecovered },
		}
		require.ErrorIs(t, oc.Recover(context.Background(), "boom"), errRecovered)
	})
}

// requireNullIfError requires err to be the error for a null variable in the if argument of
// @skip or @include, at the given column of the first line of the query.
func requireNullIfError(t *testing.T, err error, column int) {
	t.Helper()
	gqlErr, ok := errors.AsType[*gqlerror.Error](err)
	require.True(t, ok, "want a *gqlerror.Error, got %T: %v", err, err)
	assert.Equal(t, `Argument "if" of non-null type "Boolean!" must not be null.`, gqlErr.Message)
	assert.Equal(t, []gqlerror.Location{{Line: 1, Column: column}}, gqlErr.Locations)
}
