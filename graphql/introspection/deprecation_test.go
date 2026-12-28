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

func TestDefaultDeprecationReasonOnInputAndEnumValues(t *testing.T) {
	schema := WrapSchema(gqlparser.MustLoadSchema(&ast.Source{Name: "schema.graphql", Input: `
		directive @dir(old: Int @deprecated) on FIELD_DEFINITION
		input In {
			old: Int @deprecated
			explicit: Int @deprecated(reason: "custom")
		}
		enum E {
			OLD @deprecated
			EXPLICIT @deprecated(reason: "custom")
		}
		type Query {
			f(x: Int @deprecated): E @deprecated
		}
	`}))

	defaultReason := "No longer supported"
	customReason := "custom"

	var field *Field
	for _, f := range schema.QueryType().Fields(true) {
		if f.Name == "f" {
			field = &f
			break
		}
	}
	require.NotNil(t, field)
	require.Equal(t, defaultReason, *field.DeprecationReason(), "field @deprecated without reason")
	require.Equal(t, defaultReason, *field.VisibleArgs(true)[0].DeprecationReason(), "argument @deprecated without reason")

	var dir *Directive
	for _, d := range schema.Directives() {
		if d.Name == "dir" {
			dir = &d
		}
	}
	require.NotNil(t, dir)
	require.Equal(t, defaultReason, *dir.VisibleArgs(true)[0].DeprecationReason(), "directive argument @deprecated without reason")

	var input, enumType *Type
	for _, typ := range schema.Types() {
		switch *typ.Name() {
		case "In":
			input = &typ
		case "E":
			enumType = &typ
		}
	}
	require.NotNil(t, input)
	require.NotNil(t, enumType)

	inVals := input.VisibleInputFields(true)
	require.Equal(t, &defaultReason, inVals[0].DeprecationReason(), "input field @deprecated without reason")
	require.Equal(t, &customReason, inVals[1].DeprecationReason(), "input field @deprecated with explicit reason")

	enumVals := enumType.EnumValues(true)
	require.Equal(t, &defaultReason, enumVals[0].DeprecationReason(), "enum value @deprecated without reason")
	require.Equal(t, &customReason, enumVals[1].DeprecationReason(), "enum value @deprecated with explicit reason")
}
