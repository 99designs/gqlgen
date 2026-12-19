package tableimpl

import (
	"hash/fnv"
	"maps"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

// FieldOrder fingerprints the field positions used by generated tables. A rebuild
// can pick up edits to go:embed files without regenerating the resolver switches.
func FieldOrder(schema *ast.Schema) uint64 {
	h := fnv.New64a()
	for _, name := range slices.Sorted(maps.Keys(schema.Types)) {
		def := schema.Types[name]
		if (def.Kind != ast.Object && def.Kind != ast.InputObject) ||
			strings.HasPrefix(name, "__") {
			continue
		}
		// GraphQL names cannot contain the separators.
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte(":"))
		for _, field := range def.Fields {
			if !strings.HasPrefix(field.Name, "__") {
				_, _ = h.Write([]byte(field.Name))
				_, _ = h.Write([]byte(","))
			}
		}
		_, _ = h.Write([]byte(";"))
	}
	return h.Sum64()
}
