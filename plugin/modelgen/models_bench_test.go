package modelgen

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

// BenchmarkMutateConfig generates models for a schema with many object and
// input types. Every field is bound through the Binder, so the benchmark shows
// how the cost of binding grows with the number of types.
func BenchmarkMutateConfig(b *testing.B) {
	const (
		objects = 500
		inputs  = 100
		enums   = 50
	)
	schema := benchmarkSchema(objects, inputs, enums)
	dir := b.TempDir()

	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		cfg := config.DefaultConfig()
		cfg.Model = config.PackageConfig{
			Filename: filepath.Join(dir, "models.go"),
			Package:  "model",
		}
		cfg.Sources = []*ast.Source{{Name: "schema.graphql", Input: schema}}
		require.NoError(b, cfg.Init())
		p := New().(*Plugin)
		b.StartTimer()

		require.NoError(b, p.MutateConfig(cfg))
	}
}

// benchmarkSchema returns a schema with the given numbers of object, input and
// enum types. Each type has fields of the built-in scalars, an enum, and
// references to other types, so that binding resolves types from the gqlgen
// runtime package as well as the generated model package.
func benchmarkSchema(objects, inputs, enums int) string {
	var sb strings.Builder
	sb.WriteString("type Query {\n")
	for i := range objects {
		fmt.Fprintf(&sb, "  object%d: Object%d\n", i, i)
	}
	sb.WriteString("}\n")

	for i := range enums {
		fmt.Fprintf(&sb, "enum Enum%d { A B C }\n", i)
	}
	for i := range objects {
		fmt.Fprintf(&sb, `type Object%d {
  id: ID!
  name: String!
  count: Int
  ratio: Float
  active: Boolean!
  kind: Enum%d
  next: Object%d
  list: [Object%d!]
}
`, i, i%enums, (i+1)%objects, (i+2)%objects)
	}
	for i := range inputs {
		fmt.Fprintf(&sb, `input Input%d {
  id: ID!
  name: String
  count: Int
  kind: Enum%d
  nested: Input%d
}
`, i, i%enums, (i+1)%inputs)
	}
	return sb.String()
}
