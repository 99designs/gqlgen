//go:generate go run -tags gqlgen_table ../gen -config gqlgen.yml

package table

import (
	"sync"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/testserver/tablemode/resolvers"
	"github.com/99designs/gqlgen/graphql"
)

type Resolver struct{}

func (Resolver) Query() QueryResolver                 { return resolvers.Query{} }
func (Resolver) Mutation() MutationResolver           { return resolvers.Mutation{} }
func (Resolver) Human() HumanResolver                 { return resolvers.Human{} }
func (Resolver) Droid() DroidResolver                 { return resolvers.Droid{} }
func (Resolver) Starship() StarshipResolver           { return resolvers.Starship{} }
func (Resolver) ResolvedInput() ResolvedInputResolver { return resolvers.ResolvedInput{} }
func (Resolver) Subscription() SubscriptionResolver   { return resolvers.Subscription{} }

// NewColdSchema simulates the first call in a fresh package for the serial
// startup benchmark. Restore the shared tables before returning.
func NewColdSchema() graphql.ExecutableSchema {
	previous := builtTables
	defer func() { builtTables = previous }()
	builtTables = sync.OnceValue(func() *tables { return newTables(linkedSchema()) })
	return NewSchema()
}

// NewSchema returns the executable schema with the shared resolvers and directives.
func NewSchema() graphql.ExecutableSchema { return NewSchemaFor(nil) }

// NewSchemaFor is NewSchema with schema in the Config, which the executor validates
// requests against and answers introspection from in place of the generated schema. A
// nil schema keeps the generated one.
func NewSchemaFor(schema *ast.Schema) graphql.ExecutableSchema {
	cfg := Config{
		Resolvers: Resolver{},
		Directives: DirectiveRoot{
			Upper:           resolvers.Upper,
			Auth:            resolvers.Auth,
			Length:          resolvers.Length,
			Nullify:         resolvers.Nullify,
			ValidReview:     resolvers.ValidReview,
			Trace:           resolvers.Trace,
			LogQuery:        resolvers.LogQuery,
			LogMutation:     resolvers.LogMutation,
			Tagged:          resolvers.Tagged,
			ArgNote:         resolvers.ArgNote,
			Explode:         resolvers.Explode,
			LogSubscription: resolvers.LogSubscription,
			TrimArg:         resolvers.TrimArg,
			Note:            resolvers.Note,
			Nulled:          resolvers.Nulled,
			Probe:           resolvers.Probe,
			Order:           resolvers.Order,
			Retype:          resolvers.Retype,
			// Missing is left out, as a directive without an implementation.
		},
		Schema: schema,
	}
	cfg.Complexity.Human.Height = resolvers.HeightComplexity
	cfg.Complexity.Droid.Friends = resolvers.FriendsComplexity
	cfg.Complexity.Priced.LowCost = resolvers.CostComplexity(100)
	cfg.Complexity.Priced.HighCost = resolvers.CostTimesComplexity(1000)
	cfg.Complexity.Priced.Plain = resolvers.CostComplexity(10000)
	cfg.Complexity.Priced.Scaled = resolvers.CostTimesComplexity(100000)
	return NewExecutableSchema(cfg)
}
