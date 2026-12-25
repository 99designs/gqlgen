package tableimpl

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

func newExtendSchema() *Schema[*testEC] {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(
		&ast.Source{Name: "a.graphql", Input: `type Query { a: String! }`},
		&ast.Source{Name: "b.graphql", Input: `extend type Query { b1: String! b2: String! }`},
	))
	s.RegisterOut("String!", s.Scalars.String.NonNull.Out)
	return s
}

func resolvePart(names ...string) Resolve[*testEC] {
	return func(_ context.Context, _ *testEC, _ any, field int, _ map[string]any) (any, error) {
		if field < 1 || field > len(names) {
			return nil, NoCase(field)
		}
		return names[field-1], nil
	}
}

func resolverFields(names ...string) []Field[*testEC] {
	fields := make([]Field[*testEC], len(names))
	for i, name := range names {
		fields[i] = Field[*testEC]{Name: name, Case: i + 1, IsResolver: true}
	}
	return fields
}

// Each part resolves its fields by their Case, in whatever order the parts
// and their fields are, while the index of the field stays that of the object.
func TestExtendObject(t *testing.T) {
	s := newExtendSchema()
	var query Object[*testEC]
	query.InitSparse(s, "Query", nil, nil, nil)
	s.ExtendObject("Query", resolvePart("b2", "b1"), resolverFields("b2", "b1"))
	s.ExtendObject("Query", resolvePart("a"), []Field[*testEC]{
		{Name: "a", Case: 1, IsMethod: true, IsResolver: true},
	})
	s.Link()

	for i, name := range []string{"a", "b1", "b2"} {
		f := query.index[name]
		require.Equal(t, i, f.index)
		res, err := f.resolver(t.Context(), nil, nil, f.Case, nil)
		require.NoError(t, err)
		require.Equal(t, name, res)
	}
	require.True(t, query.index["a"].IsMethod)
	require.True(t, query.index["a"].IsResolver)
}

func TestExtendObjectMismatch(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		init       func(s *Schema[*testEC], query *Object[*testEC])
	}{
		{
			"missing part", "tableimpl:no Resolve for Query.b1\ntableimpl:no Resolve for Query.b2",
			func(s *Schema[*testEC], query *Object[*testEC]) {
				query.InitSparse(s, "Query", nil, nil, nil)
				s.ExtendObject("Query", resolvePart("a"), resolverFields("a"))
			},
		},
		{
			"unknown field", "tableimpl:type Query has no field gone",
			func(s *Schema[*testEC], query *Object[*testEC]) {
				query.InitSparse(s, "Query", nil, nil, nil)
				s.ExtendObject("Query", resolvePart("a"), resolverFields("a", "b1", "b2", "gone"))
			},
		},
		{
			"field of two parts", "tableimpl:Query.a registered twice",
			func(s *Schema[*testEC], query *Object[*testEC]) {
				query.InitSparse(s, "Query", nil, nil, nil)
				s.ExtendObject("Query", resolvePart("a"), resolverFields("a"))
				s.ExtendObject("Query", resolvePart("a", "b1", "b2"), resolverFields("a", "b1", "b2"))
			},
		},
		{
			"unknown object", `tableimpl:ExtendObject of unknown object "Gone"`,
			func(s *Schema[*testEC], query *Object[*testEC]) {
				query.InitSparse(
					s, "Query", resolvePart("a", "b1", "b2"), nil, resolverFields("a", "b1", "b2"),
				)
				s.ExtendObject("Gone", resolvePart("a"), resolverFields("a"))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newExtendSchema()
			var query Object[*testEC]
			tc.init(s, &query)
			require.PanicsWithError(t, tc.want, s.Link)
		})
	}
}
