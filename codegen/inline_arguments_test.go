package codegen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/formatter"
)

func TestExpandInlineArguments(t *testing.T) {
	ClearInlineArgsMetadata()

	schemaDoc := `
		directive @inlineArguments on ARGUMENT_DEFINITION
		directive @goModel(model: String) on INPUT_OBJECT

		input SearchArgs @goModel(model: "map[string]any") {
			query: String
			category: String
			minPrice: Float
		}

		type Product {
			id: ID!
			name: String!
		}

		type Query {
			searchProducts(args: SearchArgs @inlineArguments): [Product!]!
		}
	`

	schema, err := gqlparser.LoadSchema(&ast.Source{Input: schemaDoc})
	require.NoError(t, err)

	queryType := schema.Types["Query"]
	require.NotNil(t, queryType)

	// Find searchProducts field (gqlparser adds introspection fields)
	var searchField *ast.FieldDefinition
	for _, f := range queryType.Fields {
		if f.Name == "searchProducts" {
			searchField = f
			break
		}
	}
	require.NotNil(t, searchField)
	require.Len(t, searchField.Arguments, 1)
	require.Equal(t, "args", searchField.Arguments[0].Name)

	err = ExpandInlineArguments(schema)
	require.NoError(t, err)

	queryType = schema.Types["Query"]
	searchField = nil
	for _, f := range queryType.Fields {
		if f.Name == "searchProducts" {
			searchField = f
			break
		}
	}
	require.NotNil(t, searchField)

	// Should now have 3 arguments instead of 1
	require.Len(t, searchField.Arguments, 3, "Arguments should be expanded")
	require.Equal(t, "query", searchField.Arguments[0].Name)
	require.Equal(t, "category", searchField.Arguments[1].Name)
	require.Equal(t, "minPrice", searchField.Arguments[2].Name)

	metadata := GetInlineArgsMetadata("Query", "searchProducts")
	require.NotNil(t, metadata)
	require.Equal(t, "args", metadata.OriginalArgName)
	require.Equal(t, "SearchArgs", metadata.OriginalType)
	require.Equal(t, "map[string]any", metadata.GoType)
	require.Equal(t, []string{"query", "category", "minPrice"}, metadata.ExpandedArgs)
}

func TestSerializeTransformedSchema(t *testing.T) {
	cases := map[string]struct {
		sources    []*ast.Source
		wantSDL    string
		wantFields []string
	}{
		"user definitions are not built-in": {
			sources: []*ast.Source{{Name: "schema.graphql", Input: `
				directive @inlineArguments on ARGUMENT_DEFINITION

				input SearchArgs {
					query: String
					category: String
				}

				type Query {
					search(args: SearchArgs @inlineArguments): String
				}
			`}},
			wantSDL:    "search(query: String, category: String): String",
			wantFields: []string{"search"},
		},
		"built-in sources are kept": {
			sources: []*ast.Source{
				{Name: "federation/directives.graphql", BuiltIn: true, Input: `
					directive @key(fields: String!) repeatable on OBJECT | INTERFACE
					directive @inlineArguments on ARGUMENT_DEFINITION

					type _Service {
						sdl: String
					}

					extend type Query {
						_service: _Service!
					}
				`},
				{Name: "schema.graphql", Input: `
					input SearchArgs {
						query: String
					}

					type User @key(fields: "id") {
						id: ID!
					}

					type Query {
						search(args: SearchArgs @inlineArguments): User
					}
				`},
			},
			wantSDL:    `type User @key(fields: "id")`,
			wantFields: []string{"search", "_service"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ClearInlineArgsMetadata()
			t.Cleanup(ClearInlineArgsMetadata)

			schema, err := gqlparser.LoadSchema(tc.sources...)
			require.NoError(t, err)
			require.NoError(t, ExpandInlineArguments(schema))

			sources, err := SerializeTransformedSchema(schema, tc.sources)
			require.NoError(t, err)

			reloaded, err := gqlparser.LoadSchema(sources...)
			require.NoError(t, err)

			// The formatter leaves out built-in definitions unless told otherwise.
			var sdl strings.Builder
			formatter.NewFormatter(&sdl).FormatSchema(reloaded)
			require.Contains(t, sdl.String(), tc.wantSDL)
			for _, field := range tc.wantFields {
				require.NotNil(t, reloaded.Query.Fields.ForName(field), field)
			}
		})
	}
}

func TestExpandInlineArgumentsError(t *testing.T) {
	ClearInlineArgsMetadata()

	schemaDoc := `
		directive @inlineArguments on ARGUMENT_DEFINITION

		type Query {
			test(arg: String @inlineArguments): String
		}
	`

	schema, err := gqlparser.LoadSchema(&ast.Source{Input: schemaDoc})
	require.NoError(t, err)

	err = ExpandInlineArguments(schema)
	require.Error(t, err)
	require.Contains(t, err.Error(), "must be an INPUT_OBJECT")
}
