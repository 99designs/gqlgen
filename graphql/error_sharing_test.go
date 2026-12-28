package graphql_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

func errorTestFieldContext(name string, line, column int) context.Context {
	ctx := graphql.WithPathContext(context.Background(), graphql.NewPathWithField(name))
	return graphql.WithFieldContext(ctx, &graphql.FieldContext{
		Field: graphql.CollectedField{
			Field: &ast.Field{
				Name:     name,
				Position: &ast.Position{Line: line, Column: column},
			},
		},
	})
}

func TestErrorOnPathDoesNotMutateSharedGqlError(t *testing.T) {
	shared := &gqlerror.Error{Message: "boom"}
	ctxA := errorTestFieldContext("alpha", 2, 3)
	ctxB := errorTestFieldContext("beta", 5, 6)

	errA := graphql.ErrorOnPath(ctxA, shared)
	errB := graphql.ErrorOnPath(ctxB, shared)

	gqlA, ok := errors.AsType[*gqlerror.Error](errA)
	require.True(t, ok)
	gqlB, ok := errors.AsType[*gqlerror.Error](errB)
	require.True(t, ok)

	assert.Equal(t, ast.Path{ast.PathName("alpha")}, gqlA.Path)
	assert.Equal(t, ast.Path{ast.PathName("beta")}, gqlB.Path)
	assert.Nil(t, shared.Path, "original shared error must remain unmodified")

	// A third request without a path should not inherit a path from earlier calls.
	gqlPlain, ok := errors.AsType[*gqlerror.Error](graphql.ErrorOnPath(context.Background(), shared))
	require.True(t, ok)
	assert.Nil(t, gqlPlain.Path)
}

func TestErrorOnPathConcurrentSharedGqlError(t *testing.T) {
	shared := &gqlerror.Error{Message: "shared sentinel"}

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprintf("field%d", i)
			ctx := errorTestFieldContext(name, i+1, i+10)
			err := graphql.AddFieldLocationToError(ctx, shared)
			err = graphql.ErrorOnPath(ctx, err)
			gqlErr, ok := errors.AsType[*gqlerror.Error](err)
			if !ok || len(gqlErr.Path) != 1 || gqlErr.Path[0] != ast.PathName(name) {
				t.Errorf("expected path [%s], got %v", name, err)
				return
			}
			if len(gqlErr.Locations) != 1 || gqlErr.Locations[0].Line != i+1 {
				t.Errorf("expected location line %d, got %v", i+1, gqlErr.Locations)
			}
		}(i)
	}
	wg.Wait()
	assert.Nil(t, shared.Path)
	assert.Nil(t, shared.Locations)
}

func TestAddFieldLocationToErrorDoesNotMutateSharedGqlError(t *testing.T) {
	shared := &gqlerror.Error{Message: "forbidden"}

	errA := graphql.AddFieldLocationToError(errorTestFieldContext("first", 1, 3), shared)
	errB := graphql.AddFieldLocationToError(errorTestFieldContext("second", 4, 9), shared)

	gqlA, ok := errors.AsType[*gqlerror.Error](errA)
	require.True(t, ok)
	gqlB, ok := errors.AsType[*gqlerror.Error](errB)
	require.True(t, ok)

	assert.Equal(t, []gqlerror.Location{{Line: 1, Column: 3}}, gqlA.Locations)
	assert.Equal(t, []gqlerror.Location{{Line: 4, Column: 9}}, gqlB.Locations)
	assert.Equal(t, ast.Path{ast.PathName("first")}, gqlA.Path)
	assert.Equal(t, ast.Path{ast.PathName("second")}, gqlB.Path)
	assert.Nil(t, shared.Path)
	assert.Nil(t, shared.Locations)
}
