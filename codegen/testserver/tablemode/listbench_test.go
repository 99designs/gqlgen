package tablemode_test

import (
	"context"
	"testing"

	listbenchfunctions "github.com/99designs/gqlgen/codegen/testserver/tablemode/listbench/functions"
	listbenchtable "github.com/99designs/gqlgen/codegen/testserver/tablemode/listbench/table"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
)

// listQuery selects 100 products with 10 variants each. The resolvers return them from
// memory, and @hasRole with an argument guards the query and every field of the
// products and the variants.
const listQuery = `{
	products(first: 100) {
		nodes {
			id code createdAt updatedAt title description status vendor tags totalVariants
			variants(first: 10) {
				nodes { id sku index title barcode price { amount currencyCode } stock status }
				pageInfo { hasNextPage endCursor }
			}
		}
		pageInfo { hasNextPage endCursor }
	}
}`

// BenchmarkListModes compares the modes on a large list, where the executor, not the
// resolvers, takes the time: most fields of the products and the variants are resolvers,
// each running on a goroutine of its own, and they call a directive with an argument.
func BenchmarkListModes(b *testing.B) {
	for _, mode := range []struct {
		name   string
		schema graphql.ExecutableSchema
	}{
		{"functions", listbenchfunctions.NewSchema()},
		{"table", listbenchtable.NewSchema()},
	} {
		b.Run(mode.name, func(b *testing.B) {
			exec := executor.New(mode.schema)
			b.ReportAllocs()
			for b.Loop() {
				ctx := graphql.StartOperationTrace(context.Background())
				opCtx, errs := exec.CreateOperationContext(
					ctx,
					&graphql.RawParams{Query: listQuery},
				)
				if errs != nil {
					b.Fatal(errs)
				}
				handler, ctx := exec.DispatchOperation(ctx, opCtx)
				if resp := handler(ctx); len(resp.Errors) > 0 {
					b.Fatal(resp.Errors)
				}
			}
		})
	}
}
