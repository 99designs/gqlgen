package code

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTypeKey(t *testing.T) {
	cases := map[string]struct {
		a, b string
		same bool
	}{
		"named":                      {"Bar", "Bar", true},
		"alias of named":             {"BarAlias", "Bar", true},
		"alias of instantiation":     {"GenBar", "Gen[Bar]", true},
		"alias inside type argument": {"Gen[BarAlias]", "Gen[Bar]", true},
		"alias inside pointer":       {"*GenBar", "*Gen[Bar]", true},
		"byte is uint8":              {"[]byte", "[]uint8", true},
		"rune is int32":              {"rune", "int32", true},
		"any is empty interface":     {"any", "interface{}", true},
		"embedded or spelled methods": {
			"interface{Reader; Closer}",
			"interface{Close(); Read()}",
			true,
		},
		"embedding order": {
			"interface{Reader; Closer}",
			"interface{Closer; Reader}",
			true,
		},
		"variadic": {"func(...int)", "func(...int)", true},

		"distinct named":            {"Bar", "Baz", false},
		"type arguments":            {"Gen[Bar]", "Gen[Baz]", false},
		"pointer type argument":     {"Gen[*Bar]", "Gen[Bar]", false},
		"nested type arguments":     {"Gen[Gen[Bar]]", "Gen[Gen[Baz]]", false},
		"type argument order":       {"Pair[Bar, Baz]", "Pair[Baz, Bar]", false},
		"map type argument":         {"Gen[map[string]int]", "Gen[map[string]bool]", false},
		"array length":              {"Gen[[2]int]", "Gen[[3]int]", false},
		"struct field name":         {"Gen[struct{A int}]", "Gen[struct{B int}]", false},
		"struct tag":                {"struct{A int `json:\"a\"`}", "struct{A int}", false},
		"embedded field":            {"struct{Bar}", "struct{Bar Bar}", false},
		"channel direction":         {"Gen[chan int]", "Gen[<-chan int]", false},
		"function results":          {"Gen[func() int]", "Gen[func() bool]", false},
		"variadic or slice":         {"func(...int)", "func([]int)", false},
		"interface methods":         {"Gen[interface{Read()}]", "Gen[interface{Close()}]", false},
		"universe and package type": {"Gen[error]", "Gen[Bar]", false},
		"generic or not":            {"Gen[Bar]", "Bar", false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			a := TypeKey(parseTypeStr(t, tc.a))
			b := TypeKey(parseTypeStr(t, tc.b))
			if tc.same {
				require.Equal(t, a, b)
			} else {
				require.NotEqual(t, a, b)
			}
		})
	}
}
