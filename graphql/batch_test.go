package graphql

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestBatchErrorList_UnwrapFiltersNil(t *testing.T) {
	sentinel := errors.New("sentinel")
	list := BatchErrorList{nil, sentinel, nil}

	type unwrapper interface {
		Unwrap() []error
	}
	u, ok := any(list).(unwrapper)
	require.True(t, ok)

	got := u.Unwrap()
	require.Len(t, got, 1)
	require.Equal(t, sentinel, got[0])
}

func TestBatchErrorList_ErrorsIs(t *testing.T) {
	sentinel := errors.New("sentinel")
	other := errors.New("other")
	list := BatchErrorList{nil, sentinel, other}

	require.ErrorIs(t, list, sentinel)
	require.ErrorIs(t, list, other)
	require.NotErrorIs(t, list, errors.New("missing"))
}

func TestBatchErrorList_ErrorsIsWithAllNil(t *testing.T) {
	list := BatchErrorList{nil, nil}

	require.NotErrorIs(t, list, errors.New("missing"))
}

func TestWithBatchParentValues(t *testing.T) {
	type edge struct{ ID string }

	cases := map[string]struct {
		values []edge
	}{
		"nil":      {values: nil},
		"empty":    {values: []edge{}},
		"single":   {values: []edge{{ID: "a"}}},
		"multiple": {values: []edge{{ID: "a"}, {ID: "b"}, {ID: "c"}}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := WithBatchParentValues(context.Background(), "Edge", tc.values)

			group := GetBatchParentGroup(ctx, "Edge")
			require.NotNil(t, group)
			require.Nil(t, group.IndexMap)

			// Generated batch resolvers recover the parents with exactly this
			// assertion; a []edge here is the bug this helper exists to prevent.
			parents, ok := group.Parents.([]*edge)
			require.True(t, ok)
			require.Len(t, parents, len(tc.values))

			// Parents must alias the source slice rather than copy it, so that
			// parents[i] is the same object the marshaler reports as fc.Result.
			for i := range tc.values {
				require.Same(t, &tc.values[i], parents[i])
			}
		})
	}
}

func newBatchTestContext() context.Context {
	ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, nil)
	ctx = WithPathContext(ctx, NewPathWithField("users"))
	ctx = WithPathContext(ctx, NewPathWithIndex(0))
	ctx = WithPathContext(ctx, NewPathWithField("profile"))
	return ctx
}

func TestResolveBatchGroupResult_Success(t *testing.T) {
	ctx := newBatchTestContext()
	result := &BatchFieldResult{
		Results: []string{"a", "b"},
	}

	got, err := ResolveBatchGroupResult[string](
		ctx,
		ast.PathIndex(1),
		2,
		result,
		"User.profile",
		nil,
	)
	require.NoError(t, err)
	require.Equal(t, "b", got)
	require.Empty(t, GetErrors(ctx))
}

func TestResolveBatchGroupResult_ResultLenMismatch(t *testing.T) {
	ctx := newBatchTestContext()
	result := &BatchFieldResult{
		Results: []string{"a"},
	}

	got, err := ResolveBatchGroupResult[string](
		ctx,
		ast.PathIndex(1),
		2,
		result,
		"User.profile",
		nil,
	)
	require.NoError(t, err)
	require.Nil(t, got)

	errs := GetErrors(ctx)
	require.Len(t, errs, 1)
	require.Equal(
		t,
		"index 1: batch resolver User.profile returned 1 results for 2 "+
			"parents",
		errs[0].Message,
	)
	require.Equal(
		t,
		ast.Path{
			ast.PathName("users"),
			ast.PathIndex(1),
			ast.PathName("profile"),
		},
		errs[0].Path,
	)
}

func TestResolveBatchSingleResult_BatchErrors(t *testing.T) {
	ctx := newBatchTestContext()

	got, err := ResolveBatchSingleResult[string](
		ctx,
		[]string{"a"},
		BatchErrorList{errors.New("boom")},
		"User.profile",
	)
	require.NoError(t, err)
	require.Nil(t, got)

	errs := GetErrors(ctx)
	require.Len(t, errs, 1)
	require.Equal(t, "boom", errs[0].Message)
}

func TestResolveBatchSingleResult_ErrorLenMismatch(t *testing.T) {
	ctx := newBatchTestContext()

	got, err := ResolveBatchSingleResult[string](
		ctx,
		[]string{"a"},
		BatchErrorList{},
		"User.profile",
	)
	require.NoError(t, err)
	require.Nil(t, got)

	errs := GetErrors(ctx)
	require.Len(t, errs, 1)
	require.Equal(
		t,
		"batch resolver User.profile returned 0 errors for 1 "+
			"parents (index 0)",
		errs[0].Message,
	)
}

func TestBatchParentsFor(t *testing.T) {
	type edge struct{ ID string }
	edges := []edge{{ID: "a"}, {ID: "b"}}

	// withIndex puts a parent index on the path, as the slice marshaler does.
	withIndex := func(ctx context.Context) context.Context {
		ctx = WithPathContext(ctx, NewPathWithField("edges"))
		ctx = WithPathContext(ctx, NewPathWithIndex(1))
		return WithPathContext(ctx, NewPathWithField("node"))
	}

	cases := map[string]struct {
		ctx     func() context.Context
		wantOK  bool
		wantIdx ast.PathIndex
	}{
		"batched": {
			ctx: func() context.Context {
				return withIndex(WithBatchParentValues(context.Background(), "Edge", edges))
			},
			wantOK:  true,
			wantIdx: 1,
		},
		"no group registered": {
			ctx:    func() context.Context { return withIndex(context.Background()) },
			wantOK: false,
		},
		"group registered for another type": {
			ctx: func() context.Context {
				return withIndex(WithBatchParentValues(context.Background(), "Other", edges))
			},
			wantOK: false,
		},
		"group holds a different Go type": {
			ctx: func() context.Context {
				return withIndex(WithBatchParents(context.Background(), "Edge", edges, nil))
			},
			wantOK: false,
		},
		"no parent index on the path": {
			ctx: func() context.Context {
				return WithBatchParentValues(context.Background(), "Edge", edges)
			},
			wantOK: false,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			batch, ok := BatchParentsFor[*edge](tc.ctx(), "Edge")
			require.Equal(t, tc.wantOK, ok)
			if !tc.wantOK {
				// Callers fall back to a single-parent call; nothing else may be read.
				require.Empty(t, batch.Parents)
				return
			}
			require.Equal(t, tc.wantIdx, batch.Index)
			require.Len(t, batch.Parents, len(edges))
			require.Same(t, &edges[0], batch.Parents[0])
		})
	}
}

func TestBatchParents_FieldResultMemoizesPerResponseKey(t *testing.T) {
	type edge struct{ ID string }
	edges := []edge{{ID: "a"}, {ID: "b"}}
	ctx := WithBatchParentValues(context.Background(), "Edge", edges)
	ctx = WithPathContext(ctx, NewPathWithField("edges"))
	ctx = WithPathContext(ctx, NewPathWithIndex(0))
	ctx = WithPathContext(ctx, NewPathWithField("node"))

	batch, ok := BatchParentsFor[*edge](ctx, "Edge")
	require.True(t, ok)

	var calls int
	resolve := func() (any, error) {
		calls++
		return "resolved", nil
	}

	// Both sibling parents resolve the same field: one call, shared result.
	node := CollectedField{Field: &ast.Field{Name: "node", Alias: "node"}}
	require.Equal(t, "resolved", batch.FieldResult(node, resolve).Results)
	require.Equal(t, "resolved", batch.FieldResult(node, resolve).Results)
	require.Equal(t, 1, calls)

	// A different alias is a different response key, so it resolves separately.
	aliased := CollectedField{Field: &ast.Field{Name: "node", Alias: "other"}}
	require.Equal(t, "resolved", batch.FieldResult(aliased, resolve).Results)
	require.Equal(t, 2, calls)

	// An empty alias falls back to the field name, sharing the first key.
	unaliased := CollectedField{Field: &ast.Field{Name: "node"}}
	require.Equal(t, "resolved", batch.FieldResult(unaliased, resolve).Results)
	require.Equal(t, 2, calls)
}

func TestBatchParentsFor_BatchResults(t *testing.T) {
	type edge struct{ ID string }
	type node struct{ ID string }
	edges := []*edge{{ID: "e0"}, {ID: "e1"}, {ID: "e2"}}
	nodes := []*node{{ID: "n0"}, nil, {ID: "n2"}}
	field := func(name string) CollectedField {
		return CollectedField{Field: &ast.Field{Name: name, Alias: name}}
	}

	// atNode returns the context of the node field on the edge at list index i, after the
	// batch resolver of node returned results and err, and the field resolved to v.
	atNode := func(
		parents context.Context,
		i int,
		results []*node,
		err error,
		v any,
	) context.Context {
		ctx := WithResponseContext(parents, DefaultErrorPresenter, nil)
		ctx = WithFieldContext(ctx, &FieldContext{Field: field("edges")})
		ctx = WithFieldContext(ctx, &FieldContext{Index: &i})
		fc := &FieldContext{Object: "Edge", Field: field("node")}
		ctx = WithFieldContext(ctx, fc)
		batch, ok := BatchParentsFor[*edge](ctx, "Edge")
		require.True(t, ok)
		result := batch.FieldResult(field("node"), func() (any, error) { return results, err })
		_, resolveErr := ResolveBatchGroupResult[*node](
			ctx,
			batch.Index,
			len(batch.Parents),
			result,
			"Edge.node",
			batch.IndexMap,
		)
		require.NoError(t, resolveErr)
		fc.Result = v
		return ctx
	}
	// childOf returns the context of a field on the object resolved in ctx.
	childOf := func(ctx context.Context) context.Context {
		return WithFieldContext(ctx, &FieldContext{Object: "Node", Field: field("cover")})
	}

	t.Run("results are the parents of their fields", func(t *testing.T) {
		parents := WithBatchParents(context.Background(), "Edge", edges, nil)
		ctx := childOf(atNode(parents, 2, nodes, nil, nodes[2]))

		batch, ok := BatchParentsFor[*node](ctx, "Node")
		require.True(t, ok)
		// The nil result is left out, and the position of the result maps past it.
		require.Equal(t, []*node{nodes[0], nodes[2]}, batch.Parents)
		require.Equal(t, ast.PathIndex(2), batch.Index)
		require.Equal(t, map[int]int{0: 0, 2: 1}, batch.IndexMap)
	})

	t.Run("results with an error are left out", func(t *testing.T) {
		parents := WithBatchParents(context.Background(), "Edge", edges, nil)
		errs := BatchErrorList{errors.New("e0"), nil, nil}
		ctx := childOf(atNode(parents, 2, nodes, errs, nodes[2]))

		batch, ok := BatchParentsFor[*node](ctx, "Node")
		require.True(t, ok)
		require.Equal(t, []*node{nodes[2]}, batch.Parents)
		require.Equal(t, map[int]int{2: 0}, batch.IndexMap)
	})

	t.Run("results are indexed by position, not by list index", func(t *testing.T) {
		// Parents grouped from an interface list: list indices 1, 3 and 4 hold edges.
		indexMap := map[int]int{1: 0, 3: 1, 4: 2}
		parents := WithBatchParents(context.Background(), "Edge", edges, indexMap)
		ctx := childOf(atNode(parents, 4, nodes, nil, nodes[2]))

		batch, ok := BatchParentsFor[*node](ctx, "Node")
		require.True(t, ok)
		require.Equal(t, ast.PathIndex(2), batch.Index)
		require.Equal(t, map[int]int{0: 0, 2: 1}, batch.IndexMap)
	})

	t.Run("siblings share one group", func(t *testing.T) {
		parents := WithBatchParents(context.Background(), "Edge", edges, nil)
		first, ok := BatchParentsFor[*node](
			childOf(atNode(parents, 0, nodes, nil, nodes[0])),
			"Node",
		)
		require.True(t, ok)
		last, ok := BatchParentsFor[*node](
			childOf(atNode(parents, 2, nodes, nil, nodes[2])),
			"Node",
		)
		require.True(t, ok)

		var calls int
		resolve := func() (any, error) {
			calls++
			return nil, nil
		}
		first.FieldResult(field("cover"), resolve)
		last.FieldResult(field("cover"), resolve)
		require.Equal(t, 1, calls)
	})

	t.Run("not a batch", func(t *testing.T) {
		cases := map[string]func() context.Context{
			"value replaced after the resolver": func() context.Context {
				parents := WithBatchParents(context.Background(), "Edge", edges, nil)
				return childOf(atNode(parents, 0, nodes, nil, &node{ID: "n0"}))
			},
			"resolver failed as a whole": func() context.Context {
				parents := WithBatchParents(context.Background(), "Edge", edges, nil)
				return childOf(atNode(parents, 0, nodes, errors.New("failed"), nodes[0]))
			},
			"wrong number of results": func() context.Context {
				parents := WithBatchParents(context.Background(), "Edge", edges, nil)
				return childOf(atNode(parents, 0, nodes[:2], nil, nodes[0]))
			},
			"object returned by a field that is not batched": func() context.Context {
				parents := WithBatchParents(context.Background(), "Edge", edges, nil)
				ctx := atNode(parents, 0, nodes, nil, nodes[0])
				ctx = WithFieldContext(ctx, &FieldContext{
					Object: "Node",
					Field:  field("next"),
					Result: nodes[2],
				})
				return childOf(ctx)
			},
			"no parent batch": func() context.Context {
				ctx := WithFieldContext(context.Background(), &FieldContext{
					Object: "Edge",
					Field:  field("node"),
					Result: nodes[0],
				})
				return childOf(ctx)
			},
		}
		for name, setup := range cases {
			t.Run(name, func(t *testing.T) {
				batch, ok := BatchParentsFor[*node](setup(), "Node")
				require.False(t, ok)
				require.Empty(t, batch.Parents)
			})
		}
	})
}

func TestNewBatchResultGroup(t *testing.T) {
	type node struct{ ID string }
	n0, n1, n2 := &node{ID: "n0"}, &node{ID: "n1"}, &node{ID: "n2"}

	cases := map[string]struct {
		results []*node
		err     error
		// parents is nil when no result can be a parent, and no group is expected.
		parents  []*node
		indexMap map[int]int
	}{
		"all results kept": {
			results: []*node{n0, n1, n2},
			parents: []*node{n0, n1, n2},
		},
		"nil results left out": {
			results:  []*node{nil, n1, nil},
			parents:  []*node{n1},
			indexMap: map[int]int{1: 0},
		},
		"results with an error left out": {
			results:  []*node{n0, n1, n2},
			err:      BatchErrorList{nil, errors.New("e1"), nil},
			parents:  []*node{n0, n2},
			indexMap: map[int]int{0: 0, 2: 1},
		},
		"a repeated result kept at each position": {
			results: []*node{n0, n0},
			parents: []*node{n0, n0},
		},
		"no results": {},
		"only nil results": {
			results: []*node{nil, nil},
		},
		"resolver failed as a whole": {
			results: []*node{n0},
			err:     errors.New("failed"),
		},
		"wrong number of errors": {
			results: []*node{n0, n1},
			err:     BatchErrorList{nil},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			group := newBatchResultGroup(tc.results, tc.err)
			if tc.parents == nil {
				require.Nil(t, group)
				return
			}
			require.NotNil(t, group)
			require.Equal(t, tc.parents, group.Parents)
			require.Equal(t, tc.indexMap, group.IndexMap)
		})
	}

	t.Run("value results are not parents", func(t *testing.T) {
		require.Nil(t, newBatchResultGroup([]node{{ID: "n0"}}, nil))
	})
}
