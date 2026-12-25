package tablemode_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/testserver/tablemode/functions"
	"github.com/99designs/gqlgen/codegen/testserver/tablemode/models"
	"github.com/99designs/gqlgen/codegen/testserver/tablemode/table"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
)

func TestDirectiveOrder(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		calls      []string
	}{
		{"normal", `{"n":42}`, []string{"field", "trace", "auth ADMIN", "return auth", "return trace", "return field"}},
		{"short", `{"n":7}`, []string{"field", "trace", "return trace", "return field"}},
		{"twice", `{"n":42}`, []string{"field", "trace", "auth ADMIN", "return auth", "auth ADMIN", "return auth", "return trace", "return field"}},
		{"error", `{"n":null}`, []string{"field", "trace", "auth ADMIN", "return auth", "return trace", "return field"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type traceKey struct{}
			var calls []string
			record := func(s string) { calls = append(calls, s) }
			trace := func(ctx context.Context, _ any, next graphql.Resolver, label *string) (any, error) {
				record("trace")
				defer record("return trace")
				if tc.name == "short" {
					return new(7), nil
				}
				ctx = context.WithValue(ctx, traceKey{}, *label)
				if tc.name == "twice" {
					if _, err := next(ctx); err != nil {
						return nil, err
					}
				}
				return next(ctx)
			}
			auth := func(ctx context.Context, _ any, next graphql.Resolver, role models.Role) (any, error) {
				record("auth " + string(role))
				defer record("return auth")
				if ctx.Value(traceKey{}) != "probe" {
					return nil, errors.New("missing trace context")
				}
				if tc.name == "error" {
					return nil, errors.New("denied")
				}
				return next(ctx)
			}
			run := func(es graphql.ExecutableSchema) string {
				calls = nil
				ex := executor.New(es)
				ex.AroundFields(func(ctx context.Context, next graphql.Resolver) (any, error) {
					record("field")
					defer record("return field")
					return next(ctx)
				})
				ctx := graphql.StartOperationTrace(t.Context())
				op, errs := ex.CreateOperationContext(
					ctx,
					&graphql.RawParams{Query: `{ n:secretNumber @trace(label:"probe") }`},
				)
				require.Empty(t, errs)
				handler, ctx := ex.DispatchOperation(ctx, op)
				resp := handler(ctx)
				require.Equal(t, tc.calls, calls)
				require.Equal(t, tc.data, string(resp.Data))
				if tc.name == "error" {
					require.Len(t, resp.Errors, 1)
					require.Equal(t, "n", resp.Errors[0].Path.String())
					require.Equal(t, "denied", resp.Errors[0].Message)
				} else {
					require.Empty(t, resp.Errors)
				}
				return marshal(t, []*graphql.Response{resp}, false)
			}
			fn := functions.NewExecutableSchema(
				functions.Config{
					Resolvers:  functions.Resolver{},
					Directives: functions.DirectiveRoot{Auth: auth, Trace: trace},
				},
			)
			tbl := table.NewExecutableSchema(
				table.Config{
					Resolvers:  table.Resolver{},
					Directives: table.DirectiveRoot{Auth: auth, Trace: trace},
				},
			)
			require.Equal(t, run(fn), run(tbl))
		})
	}
}
