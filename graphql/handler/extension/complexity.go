package extension

import (
	"context"
	"errors"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/complexity"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/errcode"
)

const (
	errComplexityLimit        = "COMPLEXITY_LIMIT_EXCEEDED"
	defaultMaxSelectionVisits = 100_000
)

// ComplexityLimit allows you to define a limit on query complexity
//
// Operations that exceed either the selection visit budget or the calculated
// complexity limit return a COMPLEXITY_LIMIT_EXCEEDED error.
type ComplexityLimit struct {
	Func func(ctx context.Context, opCtx *graphql.OperationContext) int

	// MaxSelectionVisits limits the work of calculating complexity. A
	// non-positive value uses the default of 100,000 selection visits.
	MaxSelectionVisits int

	es   graphql.ExecutableSchema
	opts []complexity.Option
}

var _ interface {
	graphql.OperationContextMutator
	graphql.HandlerExtension
} = &ComplexityLimit{}

const complexityExtension = "ComplexityLimit"

type ComplexityStats struct {
	// The calculated complexity for this request
	Complexity int

	// The complexity limit for this request returned by the extension func
	ComplexityLimit int
}

// FixedComplexityLimit sets a complexity limit that does not change
func FixedComplexityLimit(limit int, opts ...complexity.Option) *ComplexityLimit {
	return &ComplexityLimit{
		Func: func(ctx context.Context, opCtx *graphql.OperationContext) int {
			return limit
		},
		opts: opts,
	}
}

func (c ComplexityLimit) ExtensionName() string {
	return complexityExtension
}

func (c *ComplexityLimit) Validate(schema graphql.ExecutableSchema) error {
	if c.Func == nil {
		return errors.New("ComplexityLimit func can not be nil")
	}
	c.es = schema
	return nil
}

func (c ComplexityLimit) MutateOperationContext(
	ctx context.Context,
	opCtx *graphql.OperationContext,
) *gqlerror.Error {
	op := opCtx.Doc.Operations.ForName(opCtx.OperationName)
	maxVisits := c.MaxSelectionVisits
	if maxVisits <= 0 {
		maxVisits = defaultMaxSelectionVisits
	}
	complexityCalcs, complete := complexity.CalculateWithSelectionLimit(
		ctx, c.es, op, opCtx.Variables, maxVisits, c.opts...,
	)
	if !complete {
		err := gqlerror.Errorf(
			"complexity calculation exceeded the selection visit limit of %d",
			maxVisits,
		)
		errcode.Set(err, errComplexityLimit)
		return err
	}

	limit := c.Func(ctx, opCtx)

	opCtx.Stats.SetExtension(complexityExtension, &ComplexityStats{
		Complexity:      complexityCalcs,
		ComplexityLimit: limit,
	})

	if complexityCalcs > limit {
		err := gqlerror.Errorf(
			"operation has complexity %d, which exceeds the limit of %d",
			complexityCalcs,
			limit,
		)
		errcode.Set(err, errComplexityLimit)
		return err
	}

	return nil
}

func GetComplexityStats(ctx context.Context) *ComplexityStats {
	opCtx := graphql.GetOperationContext(ctx)
	if opCtx == nil {
		return nil
	}

	s, _ := opCtx.Stats.GetExtension(complexityExtension).(*ComplexityStats)
	return s
}
