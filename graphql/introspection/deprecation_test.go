package introspection

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestIncludeDeprecatedInputValues(t *testing.T) {
	schema := WrapSchema(gqlparser.MustLoadSchema(&ast.Source{Name: "schema.graphql", Input: `
		directive @dir(old: Int @deprecated(reason: "gone"), current: Int) on FIELD
		input In {
			old: Int @deprecated(reason: "gone")
			current: Int
		}
		type Query {
			f(old: Int @deprecated(reason: "gone"), current: Int): Int
		}
	`}))

	var dir *Directive
	for _, d := range schema.Directives() {
		if d.Name == "dir" {
			dir = &d
		}
	}
	require.NotNil(t, dir)
	field := schema.QueryType().Fields(false)[0]
	var input *Type
	for _, typ := range schema.Types() {
		if *typ.Name() == "In" {
			input = &typ
		}
	}
	require.NotNil(t, input)

	sources := map[string]func(includeDeprecated bool) []InputValue{
		"__Directive.args":   dir.VisibleArgs,
		"__Field.args":       field.VisibleArgs,
		"__Type.inputFields": input.VisibleInputFields,
	}
	for name, visible := range sources {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, []string{"current"}, inputValueNames(visible(false)))

			all := visible(true)
			require.Equal(t, []string{"old", "current"}, inputValueNames(all))
			require.True(t, all[0].IsDeprecated())
			require.Equal(t, "gone", *all[0].DeprecationReason())
			require.False(t, all[1].IsDeprecated())
		})
	}
}

func inputValueNames(values []InputValue) []string {
	names := make([]string, len(values))
	for i, v := range values {
		names[i] = v.Name
	}
	return names
}

func TestDefaultDeprecationReason(t *testing.T) {
	schema := WrapSchema(gqlparser.MustLoadSchema(&ast.Source{Name: "schema.graphql", Input: `
		input In {
			old: Int @deprecated
			explicit: Int @deprecated(reason: "gone")
			current: Int
		}
		enum E {
			OLD @deprecated
			EXPLICIT @deprecated(reason: "gone")
			CURRENT
		}
		type Query {
			f(in: In): E
		}
	`}))

	var input, enum *Type
	for _, typ := range schema.Types() {
		switch *typ.Name() {
		case "In":
			input = &typ
		case "E":
			enum = &typ
		}
	}
	require.NotNil(t, input)
	require.NotNil(t, enum)

	inputFields := input.VisibleInputFields(true)
	require.Len(t, inputFields, 3)
	require.Equal(t, "No longer supported", *inputFields[0].DeprecationReason())
	require.Equal(t, "gone", *inputFields[1].DeprecationReason())
	require.Nil(t, inputFields[2].DeprecationReason())

	enumValues := enum.EnumValues(true)
	require.Len(t, enumValues, 3)
	require.Equal(t, "No longer supported", *enumValues[0].DeprecationReason())
	require.Equal(t, "gone", *enumValues[1].DeprecationReason())
	require.Nil(t, enumValues[2].DeprecationReason())
}
