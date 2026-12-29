package graphql

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func pathName(parts ...string) ast.Path {
	p := make(ast.Path, len(parts))
	for i, part := range parts {
		p[i] = ast.PathName(part)
	}
	return p
}

func pathIndex(field string, index int) ast.Path {
	return ast.Path{ast.PathName(field), ast.PathIndex(index)}
}

func mustExpect(t *testing.T, q *deferQueue, path ast.Path, n int) *deferExpect {
	t.Helper()
	exp, ok := q.expect(path, n, func(error) {})
	require.True(t, ok)
	require.NotNil(t, exp)
	return exp
}

func TestPathAtOrUnder(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		path, ancestor ast.Path
		want           bool
	}{
		"index under its field": {
			pathIndex("deferMultiple", 0), pathName("deferMultiple"), true,
		},
		"equal paths": {pathName("deferMultiple"), pathName("deferMultiple"), true},
		"ancestor is longer": {
			pathName("deferMultiple"), pathIndex("deferMultiple", 0), false,
		},
		"sibling index": {
			pathIndex("deferMultiple", 0), pathIndex("deferMultiple", 1), false,
		},
		"[1] is not under [10]": {
			pathIndex("deferMultiple", 1), pathIndex("deferMultiple", 10), false,
		},
		"[10] is not under [1]": {
			pathIndex("deferMultiple", 10), pathIndex("deferMultiple", 1), false,
		},
		"empty ancestor never matches": {pathIndex("deferMultiple", 0), nil, false},
		"both empty":                   {nil, nil, false},
		"index under a nested field": {
			append(pathName("items", "edges"), ast.PathIndex(0)), pathName("items", "edges"), true,
		},
		"sibling field": {pathName("items", "nodes"), pathName("items", "edges"), false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, pathAtOrUnder(tc.path, tc.ancestor))
		})
	}
}

func TestDeferQueueFilterUnder(t *testing.T) {
	t.Parallel()

	t.Run("empty ancestor is a no-op", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		mustExpect(t, q, pathIndex("a", 0), 1)
		q.filterUnder(nil)
		assert.True(t, q.hasNext())
	})

	t.Run("removes ready results and clears hasNext", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		path := pathIndex("deferMultiple", 0)
		exp := mustExpect(t, q, path, 1)
		q.push(exp, DeferredResult{Path: path, Label: "lbl", Result: Null})
		assert.True(t, q.hasNext())

		q.filterUnder(pathName("deferMultiple"))
		assert.False(t, q.hasNext())
		_, ok := q.next(context.Background(), context.Background())
		assert.False(t, ok)
	})

	t.Run("cancels in-flight expect so hasNext is false before push", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		path := pathIndex("deferMultiple", 0)
		exp := mustExpect(t, q, path, 1)
		assert.True(t, q.hasNext())

		q.filterUnder(pathName("deferMultiple"))
		assert.False(t, q.hasNext(), "in-flight outstanding must drop pending immediately")

		q.push(exp, DeferredResult{Path: path, Label: "lbl", Result: Null})
		assert.False(t, q.hasNext(), "late push must not revive pending")
	})

	t.Run("late push after filter does not double-decrement", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		keep := pathIndex("deferMultiple", 0)
		drop := pathIndex("deferMultiple", 1)
		keepExp := mustExpect(t, q, keep, 1)
		dropExp := mustExpect(t, q, drop, 2)

		q.filterUnder(drop)
		assert.True(t, q.hasNext())
		q.push(dropExp, DeferredResult{Path: drop, Label: "a", Result: Null})
		q.push(dropExp, DeferredResult{Path: drop, Label: "b", Result: Null})
		assert.True(t, q.hasNext(), "surviving path still pending")

		q.push(keepExp, DeferredResult{Path: keep, Label: "ok", Result: Null})
		got, ok := q.next(context.Background(), context.Background())
		require.True(t, ok)
		assert.Equal(t, keep, got.Path)
		assert.False(t, q.hasNext())
	})

	t.Run("index boundaries [1] vs [10]", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		p1 := pathIndex("items", 1)
		p10 := pathIndex("items", 10)
		e1 := mustExpect(t, q, p1, 1)
		e10 := mustExpect(t, q, p10, 1)
		q.push(e1, DeferredResult{Path: p1, Label: "one", Result: Null})
		q.push(e10, DeferredResult{Path: p10, Label: "ten", Result: Null})

		q.filterUnder(p1)
		assert.True(t, q.hasNext())
		got, ok := q.next(context.Background(), context.Background())
		require.True(t, ok)
		assert.Equal(t, p10, got.Path)
		assert.False(t, q.hasNext())
	})

	t.Run("refuses a group nested in one that was filtered while resolving", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		parent := pathIndex("deferMultiple", 0)
		mustExpect(t, q, parent, 1)
		q.filterUnder(pathName("deferMultiple"))
		_, ok := q.expect(append(parent, ast.PathName("child")), 1, func(error) {})
		assert.False(t, ok)
		assert.False(t, q.hasNext())
	})

	t.Run("a filter that drops no resolving group is not recorded", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		done := pathIndex("deferMultiple", 0)
		exp := mustExpect(t, q, done, 1)
		q.push(exp, DeferredResult{Path: done, Label: "l", Result: Null})

		q.filterUnder(pathName("deferMultiple"))
		assert.False(t, q.hasNext(), "the ready result is dropped")
		assert.Empty(t, q.filtered)
		assert.Empty(t, q.expects)
	})

	t.Run("filterAll drops every path", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		e0 := mustExpect(t, q, pathIndex("a", 0), 1)
		e1 := mustExpect(t, q, pathName("b"), 1)
		q.filterAll()
		assert.False(t, q.hasNext())
		q.push(e0, DeferredResult{Path: pathIndex("a", 0), Label: "l", Result: Null})
		q.push(e1, DeferredResult{Path: pathName("b"), Label: "l", Result: Null})
		assert.False(t, q.hasNext())
		_, ok := q.expect(pathName("c"), 1, func(error) {})
		assert.False(t, ok)
	})

	t.Run("wakes next when the last pending result is filtered", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			q := newDeferQueue()
			mustExpect(t, q, pathIndex("deferMultiple", 0), 1)

			done := make(chan bool)
			go func() {
				_, ok := q.next(context.Background(), context.Background())
				done <- ok
			}()
			// next is now durably blocked waiting for a result, so the filter
			// below must wake it; without the wake-up the bubble deadlocks.
			synctest.Wait()

			q.filterUnder(pathName("deferMultiple"))
			assert.False(t, <-done)
		})
	})

	t.Run("concurrent push and filter", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		const n = 50
		exps := make([]*deferExpect, n)
		for i := range n {
			exps[i] = mustExpect(t, q, pathIndex("items", i), 1)
		}

		var wg sync.WaitGroup
		wg.Add(n + 1)
		for i := range n {
			go func(i int) {
				defer wg.Done()
				q.push(
					exps[i],
					DeferredResult{Path: pathIndex("items", i), Label: "l", Result: Null},
				)
			}(i)
		}
		go func() {
			defer wg.Done()
			q.filterUnder(pathName("items"))
		}()
		wg.Wait()
		assert.False(t, q.hasNext())
	})

	t.Run("nullable sibling path is preserved", func(t *testing.T) {
		t.Parallel()
		q := newDeferQueue()
		sib0 := pathIndex("items", 0)
		sib1 := pathIndex("items", 1)
		e0 := mustExpect(t, q, sib0, 1)
		e1 := mustExpect(t, q, sib1, 1)
		q.push(e0, DeferredResult{Path: sib0, Label: "ok", Result: Null})
		q.push(e1, DeferredResult{Path: sib1, Label: "nulled", Result: Null})

		q.filterUnder(sib1)
		assert.True(t, q.hasNext())
		got, ok := q.next(context.Background(), context.Background())
		require.True(t, ok)
		assert.Equal(t, sib0, got.Path)
		assert.False(t, q.hasNext())
	})
}
