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

// The elements of deprecationSchema, one of each kind @deprecated applies to, each have an omitted,
// an explicit and a null reason, and one that is not deprecated.
const deprecationSchema = `
	directive @dir(
		omitted: Int @deprecated
		explicit: Int @deprecated(reason: "custom")
		nulled: Int @deprecated(reason: null)
		current: Int
	) on FIELD_DEFINITION
	input In {
		omitted: Int @deprecated
		explicit: Int @deprecated(reason: "custom")
		nulled: Int @deprecated(reason: null)
		current: Int
	}
	enum E {
		omitted @deprecated
		explicit @deprecated(reason: "custom")
		nulled @deprecated(reason: null)
		current
	}
	type Args {
		f(
			omitted: Int @deprecated
			explicit: Int @deprecated(reason: "custom")
			nulled: Int @deprecated(reason: null)
			current: Int
		): Int
	}
	type Query {
		omitted: E @deprecated
		explicit: Int @deprecated(reason: "custom")
		nulled: Args @deprecated(reason: null)
		current: Int
	}
`

// An omitted reason takes the default that the schema declares for @deprecated, and a null
// reason is reported as null, as graphql-js reports them.
func TestDeprecationReason(t *testing.T) {
	schemas := map[string]struct {
		sdl           string
		defaultReason string
	}{
		"@deprecated of the prelude": {
			sdl:           deprecationSchema,
			defaultReason: "No longer supported",
		},
		"@deprecated declared by the schema": {
			sdl: `directive @deprecated(reason: String = "Gone")
				on FIELD_DEFINITION | ARGUMENT_DEFINITION | INPUT_FIELD_DEFINITION | ENUM_VALUE` +
				deprecationSchema,
			defaultReason: "Gone",
		},
	}
	for name, tc := range schemas {
		t.Run(name, func(t *testing.T) {
			schema := WrapSchema(
				gqlparser.MustLoadSchema(&ast.Source{Name: "schema.graphql", Input: tc.sdl}),
			)
			custom := "custom"
			want := map[string]*string{
				"omitted":  &tc.defaultReason,
				"explicit": &custom,
				"nulled":   nil,
				"current":  nil,
			}
			for kind, reasons := range deprecationReasons(t, schema) {
				t.Run(kind, func(t *testing.T) {
					require.Equal(t, want, reasons)
				})
			}
		})
	}
}

// deprecationReasons returns the deprecation reason of every element of deprecationSchema by
// name, grouped by the introspection field that reports the element.
func deprecationReasons(t *testing.T, schema *Schema) map[string]map[string]*string {
	t.Helper()

	types := map[string]Type{}
	for _, typ := range schema.Types() {
		types[*typ.Name()] = typ
	}
	var dir Directive
	for _, d := range schema.Directives() {
		if d.Name == "dir" {
			dir = d
		}
	}
	require.Equal(t, "dir", dir.Name)
	args := types["Args"]
	query := types["Query"]
	input := types["In"]
	enum := types["E"]

	inputValues := func(values []InputValue) map[string]*string {
		reasons := map[string]*string{}
		for _, v := range values {
			reasons[v.Name] = v.DeprecationReason()
		}
		return reasons
	}
	fields := map[string]*string{}
	for _, f := range query.Fields(true) {
		fields[f.Name] = f.DeprecationReason()
	}
	enumValues := map[string]*string{}
	for _, v := range enum.EnumValues(true) {
		enumValues[v.Name] = v.DeprecationReason()
	}

	return map[string]map[string]*string{
		"__Type.fields":      fields,
		"__Field.args":       inputValues(args.Fields(true)[0].VisibleArgs(true)),
		"__Directive.args":   inputValues(dir.VisibleArgs(true)),
		"__Type.inputFields": inputValues(input.VisibleInputFields(true)),
		"__Type.enumValues":  enumValues,
	}
}
