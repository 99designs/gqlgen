package graph

import (
	"context"

	"example.com/app/graph/generated"
)

func (r *queryResolver) Version(ctx context.Context) (string, error) {
	return "v1", nil
}

func (r *Resolver) Query() generated.QueryResolver { return &queryResolver{r} }

type queryResolver struct{ *Resolver }
