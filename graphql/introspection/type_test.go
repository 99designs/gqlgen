package introspection

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestType(t *testing.T) {
	schemaType := Type{
		def: &ast.Definition{
			Name:        "Query",
			Description: "test description",
			Fields: ast.FieldList{
				&ast.FieldDefinition{Name: "__schema"},
				&ast.FieldDefinition{Name: "test"},
				&ast.FieldDefinition{Name: "deprecated", Directives: ast.DirectiveList{
					&ast.Directive{Name: "deprecated"},
				}},
			},
			Kind: ast.Object,
		},
	}

	t.Run("name", func(t *testing.T) {
		require.Equal(t, "Query", *schemaType.Name())
	})

	t.Run("description", func(t *testing.T) {
		require.Equal(t, "test description", *schemaType.Description())
	})

	t.Run("fields", func(t *testing.T) {
		fields := schemaType.Fields(false)
		require.Len(t, fields, 1)
		require.Equal(t, "test", fields[0].Name)
	})

	t.Run("fields includeDeprecated", func(t *testing.T) {
		fields := schemaType.Fields(true)
		require.Len(t, fields, 2)
		require.Equal(t, "test", fields[0].Name)
		require.Equal(t, "deprecated", fields[1].Name)
	})
}

func TestTypeListsByKind(t *testing.T) {
	schema := gqlparser.MustLoadSchema(&ast.Source{Name: "schema.graphql", Input: `
		scalar Date
		enum Color { RED }
		input Input { name: String }
		union Search = Query
		interface Node { id: ID! }
		type Query implements Node { id: ID! }
	`})

	lookup := func(t *testing.T, name string) *Type {
		t.Helper()
		def := schema.Types[name]
		require.NotNil(t, def)
		return WrapTypeFromDef(schema, def)
	}

	listType := WrapTypeFromType(schema, ast.ListType(ast.NamedType("Color", nil), nil))
	nonNullType := WrapTypeFromType(schema, ast.NonNullNamedType("Color", nil))
	require.NotNil(t, listType)
	require.NotNil(t, nonNullType)
	require.Equal(t, "LIST", listType.Kind())
	require.Equal(t, "NON_NULL", nonNullType.Kind())

	assertNilLists := func(t *testing.T, typ *Type) {
		t.Helper()
		require.Nil(t, typ.Fields(false))
		require.Nil(t, typ.Fields(true))
		require.Nil(t, typ.InputFields())
		require.Nil(t, typ.VisibleInputFields(false))
		require.Nil(t, typ.VisibleInputFields(true))
		require.Nil(t, typ.Interfaces())
		require.Nil(t, typ.PossibleTypes())
		require.Nil(t, typ.EnumValues(false))
		require.Nil(t, typ.EnumValues(true))
	}

	t.Run("SCALAR", func(t *testing.T) {
		assertNilLists(t, lookup(t, "Date"))
	})
	t.Run("LIST", func(t *testing.T) {
		assertNilLists(t, listType)
	})
	t.Run("NON_NULL", func(t *testing.T) {
		assertNilLists(t, nonNullType)
	})

	t.Run("ENUM", func(t *testing.T) {
		typ := lookup(t, "Color")
		require.Nil(t, typ.Fields(false))
		require.Nil(t, typ.Fields(true))
		require.Nil(t, typ.InputFields())
		require.Nil(t, typ.VisibleInputFields(false))
		require.Nil(t, typ.VisibleInputFields(true))
		require.Nil(t, typ.Interfaces())
		require.Nil(t, typ.PossibleTypes())
		require.NotNil(t, typ.EnumValues(false))
		require.NotNil(t, typ.EnumValues(true))
		require.Len(t, typ.EnumValues(false), 1)
	})

	t.Run("INPUT_OBJECT", func(t *testing.T) {
		typ := lookup(t, "Input")
		require.Nil(t, typ.Fields(false))
		require.Nil(t, typ.Fields(true))
		require.NotNil(t, typ.InputFields())
		require.NotNil(t, typ.VisibleInputFields(false))
		require.NotNil(t, typ.VisibleInputFields(true))
		require.Len(t, typ.VisibleInputFields(false), 1)
		require.Len(t, typ.VisibleInputFields(true), 1)
		require.Nil(t, typ.Interfaces())
		require.Nil(t, typ.PossibleTypes())
		require.Nil(t, typ.EnumValues(false))
		require.Nil(t, typ.EnumValues(true))
	})

	t.Run("UNION", func(t *testing.T) {
		typ := lookup(t, "Search")
		require.Nil(t, typ.Fields(false))
		require.Nil(t, typ.Fields(true))
		require.Nil(t, typ.InputFields())
		require.Nil(t, typ.VisibleInputFields(false))
		require.Nil(t, typ.VisibleInputFields(true))
		require.Nil(t, typ.Interfaces())
		require.NotNil(t, typ.PossibleTypes())
		require.Len(t, typ.PossibleTypes(), 1)
		require.Nil(t, typ.EnumValues(false))
		require.Nil(t, typ.EnumValues(true))
	})

	t.Run("INTERFACE", func(t *testing.T) {
		typ := lookup(t, "Node")
		require.NotNil(t, typ.Fields(false))
		require.NotNil(t, typ.Fields(true))
		require.Len(t, typ.Fields(false), 1)
		require.Nil(t, typ.InputFields())
		require.Nil(t, typ.VisibleInputFields(false))
		require.Nil(t, typ.VisibleInputFields(true))
		require.NotNil(t, typ.Interfaces())
		require.Empty(t, typ.Interfaces())
		require.NotNil(t, typ.PossibleTypes())
		require.Len(t, typ.PossibleTypes(), 1)
		require.Nil(t, typ.EnumValues(false))
		require.Nil(t, typ.EnumValues(true))
	})

	t.Run("OBJECT", func(t *testing.T) {
		typ := lookup(t, "Query")
		require.NotNil(t, typ.Fields(false))
		require.NotNil(t, typ.Fields(true))
		require.Nil(t, typ.InputFields())
		require.Nil(t, typ.VisibleInputFields(false))
		require.Nil(t, typ.VisibleInputFields(true))
		require.NotNil(t, typ.Interfaces())
		require.Len(t, typ.Interfaces(), 1)
		require.Nil(t, typ.PossibleTypes())
		require.Nil(t, typ.EnumValues(false))
		require.Nil(t, typ.EnumValues(true))
	})
}

func TestTypeEmptyListsStayNonNil(t *testing.T) {
	schema := gqlparser.MustLoadSchema(&ast.Source{Name: "schema.graphql", Input: `
		type Query {
			ok: Boolean
		}
		type EmptyObject {
			old: Int @deprecated
		}
		input EmptyInput {
			old: Int @deprecated
		}
		enum EmptyEnum {
			OLD @deprecated
		}
	`})

	lookup := func(t *testing.T, name string) *Type {
		t.Helper()
		def := schema.Types[name]
		require.NotNil(t, def)
		return WrapTypeFromDef(schema, def)
	}

	t.Run("OBJECT fields", func(t *testing.T) {
		typ := lookup(t, "EmptyObject")
		fields := typ.Fields(false)
		require.NotNil(t, fields)
		require.Empty(t, fields)
		require.Len(t, typ.Fields(true), 1)
		require.NotNil(t, typ.Interfaces())
		require.Empty(t, typ.Interfaces())
	})

	t.Run("INPUT_OBJECT inputFields", func(t *testing.T) {
		typ := lookup(t, "EmptyInput")
		require.NotNil(t, typ.InputFields())
		require.Len(t, typ.InputFields(), 1)

		visible := typ.VisibleInputFields(false)
		require.NotNil(t, visible)
		require.Empty(t, visible)

		all := typ.VisibleInputFields(true)
		require.NotNil(t, all)
		require.Len(t, all, 1)
	})

	t.Run("ENUM enumValues", func(t *testing.T) {
		typ := lookup(t, "EmptyEnum")
		values := typ.EnumValues(false)
		require.NotNil(t, values)
		require.Empty(t, values)
		require.Len(t, typ.EnumValues(true), 1)
	})
}
