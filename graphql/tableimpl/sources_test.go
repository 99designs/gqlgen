package tableimpl

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestSortSources(t *testing.T) {
	source := func(name string, run int) SchemaSource {
		return SchemaSource{Source: &ast.Source{Name: name}, Run: run}
	}
	var names []string
	for _, s := range SortSources(
		source("../a/z.graphql", 1),
		source("../b/order-list.graphql", 0),
		source("../b/order/create.graphql", 0),
		source("../b/b.graphql", 0),
		source("../a/a.graphql", 1),
	) {
		names = append(names, s.Name)
	}
	require.Equal(t, []string{
		"../b/b.graphql",
		// As filepath.Walk finds them, although "-" is before "/".
		"../b/order/create.graphql",
		"../b/order-list.graphql",
		"../a/a.graphql",
		"../a/z.graphql",
	}, names)
}
