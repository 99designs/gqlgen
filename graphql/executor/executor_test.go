package executor_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/errcode"
	"github.com/99designs/gqlgen/graphql/executor/testexecutor"
)

func TestExecutor(t *testing.T) {
	exec := testexecutor.New()

	t.Run("calls query on executable schema", func(t *testing.T) {
		resp := query(exec, "", "{name}")
		assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))
	})

	t.Run("validates operation", func(t *testing.T) {
		t.Run("no operation", func(t *testing.T) {
			resp := query(exec, "", "")
			assert.Empty(t, string(resp.Data))
			assert.Len(t, resp.Errors, 1)
			assert.Equal(t, errcode.ValidationFailed, resp.Errors[0].Extensions["code"])
		})

		t.Run("bad operation", func(t *testing.T) {
			resp := query(exec, "badOp", "query test { name }")
			assert.Empty(t, string(resp.Data))
			assert.Len(t, resp.Errors, 1)
			assert.Equal(t, errcode.ValidationFailed, resp.Errors[0].Extensions["code"])
		})
	})

	t.Run("invokes operation middleware in order", func(t *testing.T) {
		var calls []string
		exec.AroundOperations(
			func(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
				calls = append(calls, "first")
				return next(ctx)
			},
		)
		exec.AroundOperations(
			func(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
				calls = append(calls, "second")
				return next(ctx)
			},
		)

		resp := query(exec, "", "{name}")
		assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))
		assert.Equal(t, []string{"first", "second"}, calls)
	})

	t.Run("invokes response middleware in order", func(t *testing.T) {
		var calls []string
		exec.AroundResponses(
			func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
				calls = append(calls, "first")
				return next(ctx)
			},
		)
		exec.AroundResponses(
			func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
				calls = append(calls, "second")
				return next(ctx)
			},
		)

		resp := query(exec, "", "{name}")
		assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))
		assert.Equal(t, []string{"first", "second"}, calls)
	})

	t.Run("invokes root field middleware in order", func(t *testing.T) {
		var calls []string
		exec.AroundRootFields(
			func(ctx context.Context, next graphql.RootResolver) graphql.Marshaler {
				calls = append(calls, "first")
				return next(ctx)
			},
		)
		exec.AroundRootFields(
			func(ctx context.Context, next graphql.RootResolver) graphql.Marshaler {
				calls = append(calls, "second")
				return next(ctx)
			},
		)

		resp := query(exec, "", "{name}")
		assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))
		assert.Equal(t, []string{"first", "second"}, calls)
	})

	t.Run("invokes field middleware in order", func(t *testing.T) {
		var calls []string
		exec.AroundFields(func(ctx context.Context, next graphql.Resolver) (res any, err error) {
			calls = append(calls, "first")
			return next(ctx)
		})
		exec.AroundFields(func(ctx context.Context, next graphql.Resolver) (res any, err error) {
			calls = append(calls, "second")
			return next(ctx)
		})

		resp := query(exec, "", "{name}")
		assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))
		assert.Equal(t, []string{"first", "second"}, calls)
	})

	t.Run("invokes operation mutators", func(t *testing.T) {
		var calls []string
		exec.Use(&testParamMutator{
			Mutate: func(ctx context.Context, req *graphql.RawParams) *gqlerror.Error {
				calls = append(calls, "param")
				return nil
			},
		})
		exec.Use(&testCtxMutator{
			Mutate: func(ctx context.Context, opCtx *graphql.OperationContext) *gqlerror.Error {
				calls = append(calls, "context")
				return nil
			},
		})
		resp := query(exec, "", "{name}")
		assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))
		assert.Equal(t, []string{"param", "context"}, calls)
	})

	t.Run("get query parse error in AroundResponses", func(t *testing.T) {
		var errors1 gqlerror.List
		var errors2 gqlerror.List
		exec.AroundResponses(
			func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
				resp := next(ctx)
				errors1 = graphql.GetErrors(ctx)
				errors2 = resp.Errors
				return resp
			},
		)

		resp := query(exec, "", "invalid")
		assert.Empty(t, string(resp.Data))
		assert.Len(t, resp.Errors, 1)
		assert.Len(t, errors1, 1)
		assert.Len(t, errors2, 1)
	})

	t.Run("query caching", func(t *testing.T) {
		ctx := context.Background()
		cache := &graphql.MapCache[*ast.QueryDocument]{}
		exec.SetQueryCache(cache)
		qry := `query Foo {name}`

		t.Run("cache miss populates cache", func(t *testing.T) {
			resp := query(exec, "Foo", qry)
			assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))

			cacheDoc, ok := cache.Get(ctx, qry)
			require.True(t, ok)
			require.Equal(t, "Foo", cacheDoc.Operations[0].Name)
		})

		t.Run("cache hits use document from cache", func(t *testing.T) {
			doc, err := parser.ParseQuery(&ast.Source{Input: `query Bar {name}`})
			require.NoError(t, err)
			cache.Add(ctx, qry, doc)

			resp := query(exec, "Bar", qry)
			assert.JSONEq(t, `{"name":"test"}`, string(resp.Data))

			cacheDoc, ok := cache.Get(ctx, qry)
			require.True(t, ok)
			require.Equal(t, "Bar", cacheDoc.Operations[0].Name)
		})
	})
}

func TestDispatchOperationContextCancel(t *testing.T) {
	exec := testexecutor.New()

	ctx, cancel := context.WithCancel(graphql.StartOperationTrace(context.Background()))
	now := graphql.Now()
	rc, listErr := exec.CreateOperationContext(ctx, &graphql.RawParams{
		Query: "{name}",
		ReadTime: graphql.TraceTiming{
			Start: now,
			End:   now,
		},
	})
	require.Nil(t, listErr)

	responses, opCtx := exec.DispatchOperation(ctx, rc)
	require.NotNil(t, responses(opCtx))

	responses, opCtx = exec.DispatchOperation(ctx, rc)
	require.NotNil(t, responses(opCtx))

	cancel()
	responses, opCtx = exec.DispatchOperation(ctx, rc)
	assert.Nil(t, responses(opCtx))
}

func TestExecutorDisableSuggestion(t *testing.T) {
	t.Run("by default, the error message will include suggestions", func(t *testing.T) {
		exec := testexecutor.New()
		resp := query(exec, "", "{nam}")
		assert.Empty(t, string(resp.Data))
		assert.Equal(
			t,
			"input:1:2: Cannot query field \"nam\" on type \"Query\". Did you mean \"name\"?\n",
			resp.Errors.Error(),
		)
	})

	t.Run("disable suggestion, the error message will not include suggestions", func(t *testing.T) {
		exec := testexecutor.New()
		exec.SetDisableSuggestion(true)
		resp := query(exec, "", "{nam}")
		assert.Empty(t, string(resp.Data))
		assert.Len(t, resp.Errors, 1)
		assert.Equal(
			t,
			"input:1:2: Cannot query field \"nam\" on type \"Query\".\n",
			resp.Errors.Error(),
		)

		// check if the error message is displayed correctly even if an error occurs multiple times
		resp = query(exec, "", "{nam}")
		assert.Empty(t, string(resp.Data))
		assert.Len(t, resp.Errors, 1)
		assert.Equal(
			t,
			"input:1:2: Cannot query field \"nam\" on type \"Query\".\n",
			resp.Errors.Error(),
		)

		resp = query(exec, "", "{ user }")
		assert.Empty(t, string(resp.Data))
		assert.Len(t, resp.Errors, 1)
		assert.Equal(
			t,
			"input:1:3: Field \"user\" of type \"User!\" must have a selection of subfields.\n",
			resp.Errors.Error(),
		)
	})
}

type testParamMutator struct {
	Mutate func(context.Context, *graphql.RawParams) *gqlerror.Error
}

func (m *testParamMutator) ExtensionName() string {
	return "Operation: Mutate Parameters"
}

func (m *testParamMutator) Validate(s graphql.ExecutableSchema) error {
	return nil
}

func (m *testParamMutator) MutateOperationParameters(
	ctx context.Context,
	r *graphql.RawParams,
) *gqlerror.Error {
	return m.Mutate(ctx, r)
}

type testCtxMutator struct {
	Mutate func(context.Context, *graphql.OperationContext) *gqlerror.Error
}

func (m *testCtxMutator) ExtensionName() string {
	return "Operation: Mutate the Context"
}

func (m *testCtxMutator) Validate(s graphql.ExecutableSchema) error {
	return nil
}

func (m *testCtxMutator) MutateOperationContext(
	ctx context.Context,
	opCtx *graphql.OperationContext,
) *gqlerror.Error {
	return m.Mutate(ctx, opCtx)
}

func TestErrorServer(t *testing.T) {
	exec := testexecutor.NewError()

	t.Run("get resolver error in AroundResponses", func(t *testing.T) {
		var errors1 gqlerror.List
		var errors2 gqlerror.List
		exec.AroundResponses(
			func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
				resp := next(ctx)
				errors1 = graphql.GetErrors(ctx)
				errors2 = resp.Errors
				return resp
			},
		)

		resp := query(exec, "", "{name}")
		assert.Equal(t, "null", string(resp.Data))
		assert.Len(t, errors1, 1)
		assert.Len(t, errors2, 1)
	})
}

func TestExecutorNullIfArgument(t *testing.T) {
	exec := testexecutor.New()
	create := func(q string, variables map[string]any) (*graphql.OperationContext, gqlerror.List) {
		ctx := graphql.StartOperationTrace(context.Background())
		return exec.CreateOperationContext(ctx, &graphql.RawParams{Query: q, Variables: variables})
	}

	for name, q := range map[string]string{
		"include on a field":   `query($v: Boolean = true) { name @include(if: $v) }`,
		"skip on a field":      `query($v: Boolean = true) { name @skip(if: $v) }`,
		"inline fragment":      `query($v: Boolean = true) { ... @include(if: $v) { name } }`,
		"fragment spread":      `query($v: Boolean = true) { ...F @include(if: $v) } fragment F on Query { name }`,
		"inside a fragment":    `query($v: Boolean = true) { ...F } fragment F on Query { name @skip(if: $v) }`,
		"next to a false skip": `query($v: Boolean = true) { name @skip(if: false) @include(if: $v) }`,
		"next to a true skip":  `query($v: Boolean = true) { name @skip(if: true) @include(if: $v) }`,
	} {
		t.Run("explicit null is rejected: "+name, func(t *testing.T) {
			_, errs := create(q, map[string]any{"v": nil})
			require.Len(t, errs, 1)
			assert.Equal(t, "input: variable.v cannot be null", errs[0].Error())
			assert.Equal(t, errcode.ValidationFailed, errs[0].Extensions["code"])
		})
	}

	for name, tc := range map[string]struct {
		query     string
		variables map[string]any
	}{
		"omitted variable uses its default": {
			query: `query($v: Boolean = true) { name @include(if: $v) }`,
		},
		"boolean value": {
			query:     `query($v: Boolean = true) { name @include(if: $v) }`,
			variables: map[string]any{"v": false},
		},
		"null under an excluded parent": {
			query:     `query($v: Boolean = true) { ... @skip(if: true) { name @include(if: $v) } }`,
			variables: map[string]any{"v": nil},
		},
		"null variable not used in a directive": {
			query:     `query($v: Int = 1) { name find(id: $v) }`,
			variables: map[string]any{"v": nil},
		},
	} {
		t.Run("is accepted: "+name, func(t *testing.T) {
			opCtx, errs := create(tc.query, tc.variables)
			require.Empty(t, errs)
			assert.NotPanics(t, func() {
				graphql.CollectFields(opCtx, opCtx.Operation.SelectionSet, []string{"Query"})
			})
		})
	}
}

func query(exec *testexecutor.TestExecutor, op, q string) *graphql.Response {
	ctx := graphql.StartOperationTrace(context.Background())
	now := graphql.Now()
	rc, err := exec.CreateOperationContext(ctx, &graphql.RawParams{
		Query:         q,
		OperationName: op,
		ReadTime: graphql.TraceTiming{
			Start: now,
			End:   now,
		},
	})
	if err != nil {
		return exec.DispatchError(ctx, err)
	}

	resp, ctx2 := exec.DispatchOperation(ctx, rc)
	return resp(ctx2)
}
