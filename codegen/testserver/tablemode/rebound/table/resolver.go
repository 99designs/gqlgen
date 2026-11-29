//go:generate go run -tags gqlgen_table ../../../../../testdata/gqlgen.go -config gqlgen.yml

package table

import (
	"context"

	"github.com/99designs/gqlgen/graphql"
)

type Resolver struct{}

func (Resolver) Query() QueryResolver { return Resolver{} }

func (Resolver) Name(context.Context) (*string, error) { return new("name"), nil }

func (Resolver) Old(context.Context) (*string, error) { return new("old"), nil }

func (Resolver) Flag(_ context.Context, on *bool) (*bool, error) { return on, nil }

// NewSchema returns the executable schema with the resolvers.
func NewSchema() graphql.ExecutableSchema {
	return NewExecutableSchema(Config{Resolvers: Resolver{}})
}
