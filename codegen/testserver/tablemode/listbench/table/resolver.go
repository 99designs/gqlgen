//go:generate go run -tags gqlgen_table ../../gen -config gqlgen.yml

package table

import (
	"github.com/99designs/gqlgen/codegen/testserver/tablemode/listbench"
	"github.com/99designs/gqlgen/graphql"
)

type Resolver struct{}

func (Resolver) Query() QueryResolver     { return listbench.Query{} }
func (Resolver) Product() ProductResolver { return listbench.Product{} }
func (Resolver) Variant() VariantResolver { return listbench.Variant{} }

// NewSchema returns the executable schema with the shared resolvers.
func NewSchema() graphql.ExecutableSchema {
	return NewExecutableSchema(Config{
		Resolvers:  Resolver{},
		Directives: DirectiveRoot{HasRole: listbench.HasRole},
	})
}
