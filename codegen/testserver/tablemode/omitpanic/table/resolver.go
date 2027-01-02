//go:generate go run -tags gqlgen_table ../../../../../testdata/gqlgen.go -config gqlgen.yml

package table

import (
	"context"

	"github.com/99designs/gqlgen/codegen/testserver/tablemode/omitpanic/models"
	"github.com/99designs/gqlgen/graphql"
)

type Resolver struct{}

func (Resolver) Query() QueryResolver       { return Resolver{} }
func (Resolver) Mutation() MutationResolver { return Resolver{} }

func (Resolver) Ok(context.Context) (*string, error) { return new("ok"), nil }

func (Resolver) Panics(context.Context) (*string, error) { panic("resolver panics") }

func (Resolver) Parses(_ context.Context, v *models.Boom) (*string, error) {
	if v == nil {
		return nil, nil
	}
	return new(string(*v)), nil
}

func (Resolver) Holder(_ context.Context, value models.Boom) (*models.Holder, error) {
	return &models.Holder{Value: value}, nil
}

// NewSchema returns the executable schema with the resolvers.
func NewSchema() graphql.ExecutableSchema {
	return NewExecutableSchema(Config{Resolvers: Resolver{}})
}
