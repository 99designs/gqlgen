package graphql

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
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
