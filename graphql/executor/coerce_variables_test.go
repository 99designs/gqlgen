package executor_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/errcode"
	"github.com/99designs/gqlgen/graphql/executor"
)

type fakeCoerceSchema struct {
	schema *ast.Schema

	coerceErr error
	coerced   bool
	executed  bool
}

func (s *fakeCoerceSchema) Schema() *ast.Schema { return s.schema }

func (s *fakeCoerceSchema) Complexity(
	context.Context, string, string, int, map[string]any,
) (int, bool) {
	return 0, false
}

func (s *fakeCoerceSchema) Exec(context.Context) graphql.ResponseHandler {
	s.executed = true
	return graphql.OneShot(&graphql.Response{Data: []byte(`{"ping":"pong"}`)})
}

func (s *fakeCoerceSchema) CoerceVariables(ctx context.Context) error {
	s.coerced = true
	if graphql.GetOperationContext(ctx) == nil {
		return errors.New("missing operation context")
	}
	return s.coerceErr
}

func newCoerceSchema(coerceErr error) *fakeCoerceSchema {
	return &fakeCoerceSchema{
		schema: gqlparser.MustLoadSchema(&ast.Source{Input: `
			type Query { ping(s: String): String }
		`}),
		coerceErr: coerceErr,
	}
}

func TestCreateOperationContextVariableCoercionHook(t *testing.T) {
	t.Run("coercion error becomes a validation failure", func(t *testing.T) {
		inner := gqlerror.Errorf("strict rejects this value")
		es := newCoerceSchema(fmt.Errorf("coerce: %w", inner))
		exec := executor.New(es)

		ctx := graphql.StartOperationTrace(context.Background())
		_, errs := exec.CreateOperationContext(ctx, &graphql.RawParams{
			Query:     `query($s: String) { ping(s: $s) }`,
			Variables: map[string]any{"s": "bad"},
		})
		require.True(t, es.coerced)
		require.False(t, es.executed)
		require.Len(t, errs, 1)
		require.Equal(t, "strict rejects this value", errs[0].Message)
		require.Equal(t, errcode.ValidationFailed, errs[0].Extensions["code"])
		require.Nil(t, inner.Extensions)
	})

	t.Run("operations without variables skip coercion", func(t *testing.T) {
		es := newCoerceSchema(gqlerror.Errorf("should not run"))
		exec := executor.New(es)

		ctx := graphql.StartOperationTrace(context.Background())
		_, errs := exec.CreateOperationContext(ctx, &graphql.RawParams{
			Query: `{ ping }`,
		})
		require.Empty(t, errs)
		require.False(t, es.coerced)
		require.False(t, es.executed)
	})
}
