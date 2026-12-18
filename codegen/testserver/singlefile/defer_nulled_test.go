package singlefile

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
)

// An element of deferMultiple registers its deferred fragment, and then the error of a
// non-null field of another element nulls the whole list. No payload may follow for a
// path under the null.
func TestReproDeferUnderNulledAncestor(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.DeferMultiple = func(ctx context.Context) ([]*DeferModel, error) {
		return []*DeferModel{{ID: "1", Name: "one"}, {ID: "2", Name: "two"}}, nil
	}
	resolvers.DeferModelResolver.OtherResolvedValue = func(ctx context.Context, obj *DeferModel) (string, error) {
		if obj.ID == "2" {
			return "", assert.AnError
		}
		return "ok", nil
	}
	resolvers.DeferModelResolver.Values = func(ctx context.Context, obj *DeferModel) ([]string, error) {
		return []string{"v"}, nil
	}
	exec := executor.New(NewExecutableSchema(Config{Resolvers: resolvers}))
	ctx := graphql.StartOperationTrace(context.Background())
	opCtx, errs := exec.CreateOperationContext(ctx, &graphql.RawParams{
		Query: `{ deferMultiple { id otherResolvedValue ... @defer { values } } }`,
	})
	require.Empty(t, errs)
	responses, ctx := exec.DispatchOperation(ctx, opCtx)

	var all []*graphql.Response
	for resp := responses(ctx); resp != nil && len(all) < 10; resp = responses(ctx) {
		resp.Data = append(json.RawMessage(nil), resp.Data...)
		for _, err := range resp.Errors {
			err.Locations = nil
		}
		out, err := json.Marshal(resp)
		require.NoError(t, err)
		t.Logf("response %d: %s", len(all), out)
		all = append(all, resp)
	}
	require.NotEmpty(t, all)
	require.JSONEq(t, `{"deferMultiple":null}`, string(all[0].Data))
	assert.Len(t, all, 1, "payloads follow for paths under deferMultiple, which is null")
	if all[0].HasNext != nil {
		assert.False(t, *all[0].HasNext, "initial response must not advertise more payloads")
	}
}

// A deferred field on one Query sibling must not deliver after another non-null
// root field nulls the whole operation (GetPath on Query is empty).
func TestDeferFilteredWhenQueryRootNulled(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.DeferSingle = func(ctx context.Context) (*DeferModel, error) {
		return &DeferModel{ID: "1", Name: "one"}, nil
	}
	resolvers.DeferModelResolver.Values = func(ctx context.Context, obj *DeferModel) ([]string, error) {
		return []string{"v"}, nil
	}
	resolvers.QueryResolver.Invalid = func(ctx context.Context) (string, error) {
		return "", assert.AnError
	}
	exec := executor.New(NewExecutableSchema(Config{Resolvers: resolvers}))
	ctx := graphql.StartOperationTrace(context.Background())
	opCtx, errs := exec.CreateOperationContext(ctx, &graphql.RawParams{
		Query: `{ deferSingle { id ... @defer { values } } invalid }`,
	})
	require.Empty(t, errs)
	responses, ctx := exec.DispatchOperation(ctx, opCtx)

	var all []*graphql.Response
	for resp := responses(ctx); resp != nil && len(all) < 10; resp = responses(ctx) {
		resp.Data = append(json.RawMessage(nil), resp.Data...)
		all = append(all, resp)
	}
	require.NotEmpty(t, all)
	require.JSONEq(t, `null`, string(all[0].Data))
	assert.Len(t, all, 1, "no deferred payload after the query root was nulled")
	if all[0].HasNext != nil {
		assert.False(t, *all[0].HasNext)
	}
}
