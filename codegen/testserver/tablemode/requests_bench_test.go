package tablemode_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/codegen/testserver/tablemode/functions"
	"github.com/99designs/gqlgen/codegen/testserver/tablemode/table"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
	"github.com/99designs/gqlgen/graphql/handler/extension"
)

// BenchmarkRequests runs every request of TestTableModeMatchesFunctionsMode in both modes,
// one after the other, so that a pattern on which table mode is slower than the functions
// mode shows up as a pair of results. It leaves out subscriptions, whose responses arrive
// over time.
func BenchmarkRequests(b *testing.B) {
	modes := []struct {
		name string
		exec *executor.Executor
	}{
		{"functions", benchExecutor(functions.NewSchema())},
		{"table", benchExecutor(table.NewSchema())},
	}
	// The mode that runs second may gain or lose from the state the first one leaves,
	// such as the heap, so the order can be reversed to check for that.
	if os.Getenv("GQLGEN_BENCH_TABLE_FIRST") != "" {
		slices.Reverse(modes)
	}
	for _, req := range requests {
		params := benchParams(b, req)
		ctx := graphql.StartOperationTrace(context.Background())
		opCtx, errs := modes[0].exec.CreateOperationContext(ctx, params)
		if errs == nil && opCtx.Operation.Operation == ast.Subscription {
			continue
		}
		// Some requests panic outside the resolvers on purpose, which the executor does
		// not recover.
		if panics(modes[0].exec, params) || panics(modes[1].exec, params) {
			continue
		}
		b.Run(req.name, func(b *testing.B) {
			for _, mode := range modes {
				b.Run(mode.name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						benchRequest(mode.exec, params)
					}
				})
			}
		})
	}
}

// benchExecutor returns an executor of es with the extensions that every request of the
// equivalence tests has, and a recover function that does not print the stack of the
// panics that some requests cause.
func benchExecutor(es graphql.ExecutableSchema) *executor.Executor {
	exec := executor.New(es)
	exec.Use(extension.Introspection{})
	exec.SetRecoverFunc(func(ctx context.Context, err any) error {
		return gqlerror.Errorf("internal system error")
	})
	return exec
}

// benchParams returns the parameters of req, with its variables decoded from JSON as the
// HTTP transports decode them.
func benchParams(b *testing.B, req request) *graphql.RawParams {
	var variables map[string]any
	if req.variables != nil {
		buf, err := json.Marshal(req.variables)
		if err != nil {
			b.Fatal(err)
		}
		d := json.NewDecoder(bytes.NewReader(buf))
		d.UseNumber()
		if err := d.Decode(&variables); err != nil {
			b.Fatal(err)
		}
	}
	return &graphql.RawParams{
		Query:         req.query,
		Variables:     variables,
		OperationName: req.operationName,
	}
}

// panics reports whether running the request panics.
func panics(exec *executor.Executor, params *graphql.RawParams) (res bool) {
	defer func() {
		if recover() != nil {
			res = true
		}
	}()
	benchRequest(exec, params)
	return false
}

// benchRequest runs one request and reads all of its responses, the deferred ones too.
func benchRequest(exec *executor.Executor, params *graphql.RawParams) {
	ctx := graphql.StartOperationTrace(context.Background())
	opCtx, errs := exec.CreateOperationContext(ctx, params)
	if errs != nil {
		exec.DispatchError(graphql.WithOperationContext(ctx, opCtx), errs)
		return
	}
	handler, ctx := exec.DispatchOperation(ctx, opCtx)
	for resp := handler(ctx); resp != nil; resp = handler(ctx) {
		if resp.HasNext == nil || !*resp.HasNext {
			return
		}
	}
}
