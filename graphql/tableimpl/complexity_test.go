package tableimpl

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestSchemaComplexity(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
		type Query { a: Int b(n: Int): Int unset(n: Int): Int other: Other }
		type Other { x: Int }
	`}))
	// unmarshaled counts the arguments of unset that were unmarshaled.
	unmarshaled := 0
	inCounted := InOf(func(ctx context.Context, ec *testEC, v any) (int, error) {
		unmarshaled++
		return unmarshalInt(ctx, ec, v)
	})
	var query, other Object[*testEC]
	query.Init(s, "Query", nil, []Field[*testEC]{
		{Name: "a"},
		{Name: "b", Args: []Arg[*testEC]{{Name: "n", In: inInt.In}}},
		{Name: "unset", Args: []Arg[*testEC]{{Name: "n", In: inCounted.In}}},
		{Name: "other", Out: &Out[*testEC]{}},
	})
	other.Init(s, "Other", nil, []Field[*testEC]{{Name: "x"}})

	type queryRoot struct {
		A     func(childComplexity int) int
		B     func(childComplexity, n int) int
		Unset func(childComplexity, n int) int
		Other func(childComplexity int) int
	}
	root := struct{ Query queryRoot }{queryRoot{
		A: func(child int) int { return child + 1 },
		B: func(child, n int) int { return child * n },
	}}
	r := &root.Query
	query.SetComplexity("Query", []string{"A", "", "", "Other"},
		func(_ *testEC, field, child int, rawArgs FieldArgs[*testEC]) (int, bool) {
			switch field {
			case 1:
				if args, ok := rawArgs.ParseIf(r.B != nil); ok {
					return r.B(child, args["n"].(int)), true
				}
			case 2:
				if args, ok := rawArgs.ParseIf(r.Unset != nil); ok {
					return r.Unset(child, args["n"].(int)), true
				}
			}
			return 0, false
		})
	// Generated code sets the complexity before Link, which registers the objects that
	// have it.
	s.Link()
	c := s.ComplexitiesOf(&root)

	ctx := context.Background()
	complexity := func(typeName, field string, rawArgs map[string]any) (int, bool) {
		return s.Complexity(ctx, nil, c, typeName, field, 3, rawArgs)
	}
	got, ok := complexity("Query", "a", nil)
	require.True(t, ok)
	require.Equal(t, 4, got)
	// The functions of the fields without arguments are those that root held when
	// ComplexitiesOf read it, as the functions mode reads the ComplexityRoot of the Config
	// when the executable schema is created.
	root.Query.A = nil
	got, ok = complexity("Query", "a", nil)
	require.True(t, ok)
	require.Equal(t, 4, got)
	// Another call, which reuses the fields that the first one found, reads the
	// functions that root holds then.
	_, ok = s.Complexity(ctx, nil, s.ComplexitiesOf(&root), "Query", "a", 3, nil)
	require.False(t, ok)
	got, ok = complexity("Query", "b", map[string]any{"n": 5})
	require.True(t, ok)
	require.Equal(t, 15, got)

	for _, c := range []struct {
		name, typeName, field string
		rawArgs               map[string]any
	}{
		{"arguments that do not unmarshal", "Query", "b", map[string]any{"n": "five"}},
		{"a field without a function", "Query", "unset", map[string]any{"n": 5}},
		{"a field without arguments without a function", "Query", "other", nil},
		{"a field that the type does not have", "Query", "missing", nil},
		{"a type without a function", "Other", "x", nil},
		{"a type that the schema does not have", "Missing", "x", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := complexity(c.typeName, c.field, c.rawArgs)
			require.False(t, ok)
			require.Zero(t, got)
		})
	}
	// The arguments of a field without a function are left alone.
	require.Zero(t, unmarshaled)
}

func TestSchemaComplexityAutoMatch(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
		type Query { id: ID! b(n: Int): Int }
		type Item { id: ID! name: String! }
	`}))
	var query, item Object[*testEC]
	query.Init(s, "Query", nil, []Field[*testEC]{
		{Name: "id"},
		{Name: "b", Args: []Arg[*testEC]{{Name: "n", In: inInt.In}}},
	})
	item.Init(s, "Item", nil, []Field[*testEC]{
		{Name: "id"},
		{Name: "name"},
	})

	type queryRoot struct {
		ID func(childComplexity int) int
		B  func(childComplexity, n int) int
	}
	type itemRoot struct {
		ID   func(childComplexity int) int
		Name func(childComplexity int) int
	}
	root := struct {
		Query queryRoot
		Item  itemRoot
	}{
		Query: queryRoot{
			ID: func(child int) int { return child + 2 },
			B:  func(child, n int) int { return child * n },
		},
		Item: itemRoot{
			ID:   func(child int) int { return child + 5 },
			Name: func(child int) int { return child + 10 },
		},
	}
	// Query omits complexityNames (auto-matching ID), while Item omits SetComplexity altogether.
	query.SetComplexity("Query", nil,
		func(_ *testEC, field, child int, rawArgs FieldArgs[*testEC]) (int, bool) {
			if field == 1 {
				if args, ok := rawArgs.ParseIf(root.Query.B != nil); ok {
					return root.Query.B(child, args["n"].(int)), true
				}
			}
			return 0, false
		})
	s.Link()
	c := s.ComplexitiesOf(&root)

	ctx := context.Background()
	got, ok := s.Complexity(ctx, nil, c, "Query", "id", 3, nil)
	require.True(t, ok)
	require.Equal(t, 5, got)
	got, ok = s.Complexity(ctx, nil, c, "Query", "b", 3, map[string]any{"n": 4})
	require.True(t, ok)
	require.Equal(t, 12, got)
	got, ok = s.Complexity(ctx, nil, c, "Item", "id", 3, nil)
	require.True(t, ok)
	require.Equal(t, 8, got)
	got, ok = s.Complexity(ctx, nil, c, "Item", "name", 3, nil)
	require.True(t, ok)
	require.Equal(t, 13, got)
}

func TestSchemaComplexityRuntimeArgs(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
		type Query {
			id: ID!
			scaled(limit: Int, factor: Int!): Int
			unset(n: Int): Int
			snake_field(n: Int!): Int
		}
	`}))
	unmarshaled := 0
	inCounted := InOf(func(ctx context.Context, ec *testEC, v any) (int, error) {
		unmarshaled++
		return unmarshalInt(ctx, ec, v)
	})
	var query Object[*testEC]
	query.InitSparse(s, "Query", nil, nil, []Field[*testEC]{
		{Name: "unset", Args: []Arg[*testEC]{{Name: "n", In: inCounted.In}}},
	})
	query.SetComplexity("Query", []string{"ID", "Scaled", "Unset", "SnakeField"}, nil)
	s.Link()

	type queryRoot struct {
		ID         func(childComplexity int) int
		Scaled     func(childComplexity int, limit *int, factor int) int
		Unset      func(childComplexity int, n int) int
		SnakeField func(childComplexity int, n int) int
	}
	root := struct{ Query queryRoot }{
		Query: queryRoot{
			ID: func(child int) int { return child + 1 },
			Scaled: func(child int, limit *int, factor int) int {
				if limit == nil {
					return child * factor
				}
				return child * (*limit) * factor
			},
			SnakeField: func(child, n int) int { return child + n },
		},
	}
	c := s.ComplexitiesOf(&root)
	ctx := context.Background()

	got, ok := s.Complexity(ctx, nil, c, "Query", "id", 2, nil)
	require.True(t, ok)
	require.Equal(t, 3, got)

	got, ok = s.Complexity(
		ctx,
		nil,
		c,
		"Query",
		"scaled",
		2,
		map[string]any{"limit": 5, "factor": 3},
	)
	require.True(t, ok)
	require.Equal(t, 30, got)

	// Absent nullable pointer arg passes typed nil pointer.
	got, ok = s.Complexity(ctx, nil, c, "Query", "scaled", 2, map[string]any{"factor": 4})
	require.True(t, ok)
	require.Equal(t, 8, got)

	// Invalid arg returns false.
	got, ok = s.Complexity(ctx, nil, c, "Query", "scaled", 2, map[string]any{"factor": "bad"})
	require.False(t, ok)
	require.Zero(t, got)

	// Explicit complexityNames matches snake_case field with arguments.
	got, ok = s.Complexity(ctx, nil, c, "Query", "snake_field", 2, map[string]any{"n": 9})
	require.True(t, ok)
	require.Equal(t, 11, got)

	// Unset arg complexity function does not unmarshal its arguments.
	got, ok = s.Complexity(ctx, nil, c, "Query", "unset", 2, map[string]any{"n": 7})
	require.False(t, ok)
	require.Zero(t, got)
	require.Zero(t, unmarshaled)

	// Auto-matched arg complexity without SetComplexity.
	s2 := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
		type Query { scaled(limit: Int, factor: Int!): Int }
	`}))
	var q2 Object[*testEC]
	q2.InitSparse(s2, "Query", nil, nil, nil)
	s2.Link()
	c2 := s2.ComplexitiesOf(&root)
	got, ok = s2.Complexity(ctx, nil, c2, "Query", "scaled", 3, map[string]any{"factor": 5})
	require.True(t, ok)
	require.Equal(t, 15, got)
}
