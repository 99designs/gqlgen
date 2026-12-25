package tableimpl

import (
	"cmp"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

// SchemaSource is a schema file of generated code.
type SchemaSource struct {
	Source *ast.Source
	// Run orders the files whose order is not that of their names, such as those of the
	// second pattern of the schema in the config: SortSources puts a file after those of a
	// lower Run.
	Run int
}

// SortSources returns the sources in the order in which gqlgen loaded them: by Run, and then
// by CompareSourceNames. Generated code lists them in another order, which lets Git merge the
// files that several branches add. The order of the sources is that of the fields that they
// add to one type.
func SortSources(sources ...SchemaSource) []*ast.Source {
	slices.SortStableFunc(sources, func(a, b SchemaSource) int {
		return cmp.Or(
			cmp.Compare(a.Run, b.Run),
			CompareSourceNames(a.Source.Name, b.Source.Name),
		)
	})
	res := make([]*ast.Source, len(sources))
	for i, s := range sources {
		res[i] = s.Source
	}
	return res
}

// CompareSourceNames compares the paths that name two schema files by their elements, which is
// the order in which gqlgen finds the files of a pattern.
func CompareSourceNames(a, b string) int {
	return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/"))
}
