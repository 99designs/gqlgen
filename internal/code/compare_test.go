package code

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCompatibleTypes(t *testing.T) {
	valid := []struct {
		expected string
		actual   string
	}{
		{"string", "string"},
		{"*string", "string"},
		{"string", "*string"},
		{"*string", "*string"},
		{"[]string", "[]string"},
		{"*[]string", "[]string"},
		{"*[]string", "[]*string"},
		{"*[]*[]*[]string", "[][][]string"},
		{"map[string]any", "map[string]any"},
		{"map[string]string", "map[string]string"},
		{"Bar", "Bar"},
		{"any", "any"},
		{"interface{Foo() bool}", "interface{Foo() bool}"},
		{"struct{Foo bool}", "struct{Foo bool}"},
		{"Gen[Bar]", "Gen[Bar]"},
		{"*Gen[Bar]", "Gen[Bar]"},
		{"Gen[BarAlias]", "Gen[Bar]"},
		{"GenBar", "Gen[Bar]"},
		{"Gen[Gen[Bar]]", "Gen[Gen[Bar]]"},
		{"Pair[Bar, Baz]", "Pair[Bar, Baz]"},
	}

	for _, tc := range valid {
		t.Run(tc.expected+"="+tc.actual, func(t *testing.T) {
			expectedType := parseTypeStr(t, tc.expected)
			actualType := parseTypeStr(t, tc.actual)
			require.NoError(t, CompatibleTypes(expectedType, actualType))
		})
	}

	invalid := []struct {
		expected string
		actual   string
	}{
		{"string", "int"},
		{"*string", "[]string"},
		{"[]string", "[][]string"},
		{"Bar", "Baz"},
		{"map[string]any", "map[string]string"},
		{"map[string]string", "[]string"},
		{"interface{Foo() bool}", "any"},
		{"struct{Foo bool}", "struct{Bar bool}"},
		{"Gen[Bar]", "Gen[Baz]"},
		{"Gen[*Bar]", "Gen[Bar]"},
		{"Gen[map[string]int]", "Gen[map[string]bool]"},
		{"Gen[Gen[Bar]]", "Gen[Gen[Baz]]"},
		{"Pair[Bar, Baz]", "Pair[Baz, Bar]"},
		{"Gen[Bar]", "Bar"},
	}

	for _, tc := range invalid {
		t.Run(tc.expected+"!="+tc.actual, func(t *testing.T) {
			expectedType := parseTypeStr(t, tc.expected)
			actualType := parseTypeStr(t, tc.actual)
			require.Error(t, CompatibleTypes(expectedType, actualType))
		})
	}
}

func parseTypeStr(t *testing.T, s string) types.Type {
	t.Helper()

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "test.go", `package test
		type Bar string
		type Baz string
		type Gen[T any] struct{ V T }
		type Pair[K, V any] struct{ Key K; Val V }
		type BarAlias = Bar
		type GenBar = Gen[Bar]
		type Reader interface{ Read() }
		type Closer interface{ Close() }

		type Foo struct {
			Field `+s+`
		}
	`, 0)
	require.NoError(t, err)

	conf := types.Config{Importer: importer.Default()}
	pkg, err := conf.Check("test", fset, []*ast.File{f}, nil)
	require.NoError(t, err)

	return pkg.Scope().Lookup("Foo").Type().(*types.Named).Underlying().(*types.Struct).Field(0).
		Type()
}
