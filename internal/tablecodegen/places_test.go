package tablecodegen

import (
	"go/token"
	"go/types"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
)

// The places have every type and extension of the schema in its order, whether or not the
// generated code has something for it.
func TestTablePlaces(t *testing.T) {
	sources := []*ast.Source{
		{Name: "a.graphql", Input: `
			type Query { a: Int }
			enum Unused { A }
			extend type Query { b: Int c: Int }
			input In { x: Int }
			union U = Query
		`},
		{Name: "b.graphql", Input: `
			extend enum Unused { B }
			interface I { id: ID }
			scalar S
			extend type Query { d: Int }
		`},
	}
	schema, err := gqlparser.LoadSchema(sources...)
	require.NoError(t, err)
	query := &codegen.Object{Definition: schema.Query}
	for _, f := range schema.Query.Fields {
		query.Fields = append(query.Fields, &codegen.Field{FieldDefinition: f, Object: query})
	}
	inType := types.NewNamed(
		types.NewTypeName(token.NoPos, nil, "In", nil),
		types.NewStruct(nil, nil),
		nil,
	)
	d := newData(&codegen.Data{
		Config:  &config.Config{Schema: schema, Sources: sources},
		Objects: codegen.Objects{query},
		Inputs:  codegen.Objects{{Definition: schema.Types["In"], Type: inType}},
	})
	places, err := d.tablePlaces()
	require.NoError(t, err)

	var names []string
	for _, o := range places.types {
		if o.Position != nil {
			names = append(names, o.Name)
		}
		require.Equal(t, o.Kind == "", d.TableIsPlace(o), o.Name)
	}
	require.Equal(t, []string{
		"a.graphql",
		"Query",
		"Unused",
		"extend Query",
		"In",
		"U",
		"end of a.graphql",
		"b.graphql",
		"extend Unused",
		"I",
		"S",
		"extend Query",
		"end of b.graphql",
	}, names)
	require.Contains(t, places.types, query)

	d.info = &tableInfo{places: places}
	var fields []string
	for _, f := range d.TableWithExtensions(query).Fields {
		if f.Position != nil && !f.Position.Src.BuiltIn {
			fields = append(fields, f.Name)
			require.Equal(t, f.Name == "extend Query", tableIsPlace(f), f.Name)
		}
	}
	require.Equal(t, []string{"a", "extend Query", "b", "c", "extend Query", "d"}, fields)
	plain := &codegen.Object{Definition: schema.Types["In"]}
	require.Same(t, plain, d.TableWithExtensions(plain))
}

// Only the Go types with the methods that the generated code calls are registered without a
// field that uses them.
func TestTableMarshalsItself(t *testing.T) {
	pkg := types.NewPackage("github.com/x/app/model", "model")
	stdlib := func(path, name string) types.Type {
		return types.NewNamed(
			types.NewTypeName(token.NoPos, types.NewPackage(path, path), name, nil),
			types.NewInterfaceType(nil, nil), nil,
		)
	}
	writer, ctx := stdlib("io", "Writer"), stdlib("context", "Context")
	empty, str := types.NewInterfaceType(nil, nil), types.Typ[types.String]
	err := types.Universe.Lookup("error").Type()
	tuple := func(ts ...types.Type) *types.Tuple {
		var vars []*types.Var
		for _, t := range ts {
			vars = append(vars, types.NewVar(token.NoPos, pkg, "p", t))
		}
		return types.NewTuple(vars...)
	}
	type method struct {
		name            string
		pointer         bool
		params, results []types.Type
	}
	named := func(methods ...method) types.Type {
		res := types.NewNamed(types.NewTypeName(token.NoPos, pkg, "T", nil), str, nil)
		for _, m := range methods {
			var recv types.Type = res
			if m.pointer {
				recv = types.NewPointer(res)
			}
			res.AddMethod(types.NewFunc(token.NoPos, pkg, m.name, types.NewSignatureType(
				types.NewVar(token.NoPos, pkg, "t", recv), nil, nil,
				tuple(m.params...), tuple(m.results...), false,
			)))
		}
		return res
	}
	ts := func(ts ...types.Type) []types.Type { return ts }
	marshal := method{"MarshalGQL", false, ts(writer), nil}
	unmarshal := method{"UnmarshalGQL", true, ts(empty), ts(err)}

	require.True(t, tableMarshalsItself(named(marshal, unmarshal), false))
	require.False(t, tableMarshalsItself(named(marshal), false))
	require.False(t, tableMarshalsItself(named(marshal, unmarshal), true))
	// The value does not have the method of the pointer.
	require.False(t, tableMarshalsItself(
		named(method{"MarshalGQL", true, ts(writer), nil}, unmarshal), false,
	))
	require.False(t, tableMarshalsItself(
		named(marshal, method{"UnmarshalGQL", true, ts(str), ts(err)}), false,
	))
	require.False(t, tableMarshalsItself(str, false))
	require.True(t, tableMarshalsItself(named(
		method{"MarshalGQLContext", false, ts(ctx, writer), ts(err)},
		method{"UnmarshalGQLContext", true, ts(ctx, empty), ts(err)},
	), true))
}
