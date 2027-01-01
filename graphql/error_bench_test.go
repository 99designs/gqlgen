package graphql_test

import (
	"context"
	"errors"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
)

// BenchmarkAddErrorInField measures adding an error inside a field, which
// records the field's path and location on it.
func BenchmarkAddErrorInField(b *testing.B) {
	for name, err := range map[string]error{
		"plain error": errors.New("failed"),
		"gqlerror":    &gqlerror.Error{Message: "failed"},
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				ctx := graphql.WithResponseContext(
					context.Background(), graphql.DefaultErrorPresenter, graphql.DefaultRecover)
				ctx = fieldContext(ctx, "alpha", 3)
				graphql.AddError(ctx, err)
			}
		})
	}
}
