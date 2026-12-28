package graphql

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/validator/rules"
)

// collectFieldsMergeSchema is the schema from issue #3636 plus a union, so
// fields can be selected through sibling interfaces, a union, and the object.
var collectFieldsMergeSchema = gqlparser.MustLoadSchema(&ast.Source{
	Name: "collectFieldsMerge",
	Input: `
		interface PostInterface1 {
			id: ID!
			awards: [Award!]!
		}

		interface PostInterface2 {
			id: ID!
			awards: [Award!]!
		}

		type Award {
			id: ID!
			name: String!
		}

		type CompactPost implements PostInterface1 & PostInterface2 {
			id: ID!
			awards: [Award!]!
		}

		union SearchResult = CompactPost | Award

		type Query {
			posts: [PostInterface1!]!
			search: [SearchResult!]!
		}
	`,
})

// compactPostSatisfies is what generated code passes for a CompactPost.
var compactPostSatisfies = []string{
	"CompactPost",
	"PostInterface1",
	"PostInterface2",
	"SearchResult",
}

func TestCollectFields_MergesFieldsByResponseKey(t *testing.T) {
	tests := []struct {
		name  string
		query string
		// wantKeys are the response keys collected for a CompactPost.
		wantKeys []string
		// wantAwardKeys are the response keys collected from the first
		// entry's merged sub-selections for an Award, when it has any.
		wantAwardKeys []string
	}{
		{
			name: "sibling interfaces through an inline fragment",
			query: `{ posts {
				awards { id name }
				... on PostInterface2 { awards { __typename } }
			} }`,
			wantKeys:      []string{"awards"},
			wantAwardKeys: []string{"id", "name", "__typename"},
		},
		{
			name: "sibling interfaces through a fragment spread",
			query: `{ posts {
				awards { id }
				...P2
			} }
			fragment P2 on PostInterface2 { awards { name } }`,
			wantKeys:      []string{"awards"},
			wantAwardKeys: []string{"id", "name"},
		},
		{
			name: "interface and the object implementing it",
			query: `{ posts {
				awards { id }
				... on CompactPost { awards { name } }
			} }`,
			wantKeys:      []string{"awards"},
			wantAwardKeys: []string{"id", "name"},
		},
		{
			name: "union and a member object",
			query: `{ search {
				__typename
				... on CompactPost { __typename }
			} }`,
			wantKeys: []string{"__typename"},
		},
		{
			name: "union and an interface",
			query: `{ search {
				__typename
				... on PostInterface2 { __typename }
			} }`,
			wantKeys: []string{"__typename"},
		},
		{
			name: "different aliases stay separate",
			query: `{ posts {
				a: awards { id }
				... on PostInterface2 { b: awards { name } }
			} }`,
			wantKeys:      []string{"a", "b"},
			wantAwardKeys: []string{"id"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := gqlparser.MustLoadQueryWithRules(
				collectFieldsMergeSchema, tc.query, rules.NewDefaultRules(),
			)
			opCtx := &OperationContext{RawQuery: tc.query, Doc: doc, Operation: doc.Operations[0]}
			root := doc.Operations[0].SelectionSet[0].(*ast.Field)

			got := CollectFields(opCtx, root.SelectionSet, compactPostSatisfies)
			require.Equal(t, tc.wantKeys, responseKeys(got))

			if tc.wantAwardKeys != nil {
				awards := CollectFields(opCtx, got[0].Selections, []string{"Award"})
				require.Equal(t, tc.wantAwardKeys, responseKeys(awards))
			}
		})
	}
}

func responseKeys(fields []CollectedField) []string {
	keys := make([]string, 0, len(fields))
	for _, f := range fields {
		keys = append(keys, f.Alias)
	}
	return keys
}
