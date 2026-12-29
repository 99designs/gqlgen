package graphql

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestPathAtOrUnder(t *testing.T) {
	t.Parallel()

	field := ast.Path{ast.PathName("items")}
	index := func(i int) ast.Path { return ast.Path{ast.PathName("items"), ast.PathIndex(i)} }
	cases := map[string]struct {
		path, ancestor ast.Path
		want           bool
	}{
		"index under its field":      {index(0), field, true},
		"equal paths":                {field, field, true},
		"ancestor is longer":         {field, index(0), false},
		"sibling index":              {index(0), index(1), false},
		"[1] is not under [10]":      {index(1), index(10), false},
		"[10] is not under [1]":      {index(10), index(1), false},
		"every path is under root":   {index(0), nil, true},
		"root is under root":         {nil, nil, true},
		"root is not under a field":  {nil, field, false},
		"sibling field":              {ast.Path{ast.PathName("nodes")}, field, false},
		"index under a nested field": {append(index(0), ast.PathName("child")), index(0), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, pathAtOrUnder(tc.path, tc.ancestor))
		})
	}
}
