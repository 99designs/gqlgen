package tableimpl

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

type largeItem struct {
	F0, F1, F2, F3, F4 string
	F5, F6, F7, F8, F9 int
}

func buildLargeSchemaSource(numTypes int) *ast.Source {
	var sb strings.Builder
	sb.WriteString("type Query {\n")
	for i := range numTypes {
		fmt.Fprintf(&sb, "  item%d: Type%d\n", i, i)
	}
	sb.WriteString("}\n")
	for i := range numTypes {
		fmt.Fprintf(&sb, "type Type%d {\n", i)
		for f := range 5 {
			fmt.Fprintf(&sb, "  f%d: String!\n", f)
		}
		for f := 5; f < 10; f++ {
			fmt.Fprintf(&sb, "  f%d: Int!\n", f)
		}
		sb.WriteString("}\n")
	}
	return &ast.Source{Name: "large.graphql", Input: sb.String()}
}

func newLargeTableSchema(astSchema *ast.Schema, numTypes int) *Schema[*testEC] {
	s := NewSchema[*testEC](astSchema)
	objs := make([]Object[*testEC], numTypes+1)
	objs[0].InitSparse(s, "Query", nil, nil, nil)
	for i := range numTypes {
		objs[i+1].InitSparse(s, fmt.Sprintf("Type%d", i), nil, (**largeItem)(nil), nil)
	}
	s.Link()
	return s
}

// BenchmarkLargeSchemaLink (#6a) measures Schema.Link on a 500-type, 5,500-field schema
// with sparse objects and direct struct readers.
func BenchmarkLargeSchemaLink(b *testing.B) {
	const numTypes = 500
	astSchema := gqlparser.MustLoadSchema(buildLargeSchemaSource(numTypes))
	b.ReportAllocs()
	for b.Loop() {
		newLargeTableSchema(astSchema, numTypes)
	}
}

var benchComplexitySink int

// BenchmarkLargeSchemaComplexity (#6b) measures Schema.Complexity on a 500-type,
// 5,500-field schema when few (sparse) vs many (dense) complexity functions are set.
func BenchmarkLargeSchemaComplexity(b *testing.B) {
	const numTypes = 500
	astSchema := gqlparser.MustLoadSchema(buildLargeSchemaSource(numTypes))

	// Build a dynamic ComplexityRoot struct type matching the 500 types.
	fnType := reflect.TypeFor[func(int) int]()
	itemFields := make([]reflect.StructField, 10)
	for f := range 10 {
		itemFields[f] = reflect.StructField{Name: fmt.Sprintf("F%d", f), Type: fnType}
	}
	itemRootType := reflect.StructOf(itemFields)

	rootFields := make([]reflect.StructField, numTypes)
	for i := range numTypes {
		rootFields[i] = reflect.StructField{Name: fmt.Sprintf("Type%d", i), Type: itemRootType}
	}
	rootType := reflect.StructOf(rootFields)

	type probe struct {
		typ, field string
	}
	probes := make([]probe, 0, 50)
	for i := 0; i < numTypes; i += 10 {
		probes = append(probes, probe{fmt.Sprintf("Type%d", i), "f0"})
	}

	costFn := reflect.ValueOf(func(child int) int { return child + 1 })
	for _, tc := range []struct {
		name      string
		populated int
	}{
		{"sparse_5_funcs", 5},
		{"dense_500_funcs", numTypes},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s := newLargeTableSchema(astSchema, numTypes)
			rootVal := reflect.New(rootType)
			for i := range tc.populated {
				rootVal.Elem().Field(i).Field(0).Set(costFn)
			}
			c := s.ComplexitiesOf(rootVal.Interface())
			ctx := context.Background()
			b.ReportAllocs()
			total := 0
			for b.Loop() {
				for _, p := range probes {
					cval, _ := s.Complexity(ctx, nil, c, p.typ, p.field, 1, nil)
					total += cval
				}
			}
			benchComplexitySink = total
		})
	}
}
