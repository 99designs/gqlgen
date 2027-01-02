package tableimpl

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

const linkSchema = `
directive @tag(name: String!, level: Int = 1) on FIELD_DEFINITION | OBJECT | ARGUMENT_DEFINITION | INPUT_FIELD_DEFINITION | SCALAR
directive @onInput(x: Int) on INPUT_OBJECT | OBJECT
directive @goField(name: String) on FIELD_DEFINITION

scalar Time @tag(name: "time")

interface Node {
	id: ID!
}

union Pet = Dog | Cat

type Dog implements Node @tag(name: "dog") @onInput {
	id: ID!
	name: String
}

type Cat implements Node {
	id: ID!
}

type Query {
	dog(id: ID! @tag(name: "arg"), limit: Int): Dog @tag(name: "field", level: 2) @goField(name: "x")
	pets: [Pet!]!
	node: Node
	when: Time!
	query: Query!
}

type Mutation {
	rename(input: RenameInput!): Dog
}

input RenameInput @onInput(x: 3) {
	id: ID!
	name: String = "anon" @tag(name: "in")
}
`

func linkTestSchema(t *testing.T) (map[string]*Object[*testEC], *Input[*testEC]) {
	t.Helper()
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: linkSchema}))
	s.ArgumentDirectivesWithNull = true
	call := func(context.Context, *testEC, any, graphql.Resolver, []any) (any, error) {
		return nil, nil
	}
	var tag, onInput DirectiveDef[*testEC]
	tagArgs := []Arg[*testEC]{{Name: "name", In: inString.In}, {Name: "level", In: inInt.In}}
	tag.Init(s, "tag", tagArgs, call, nil)
	onInput.Init(s, "onInput", []Arg[*testEC]{{Name: "x", In: inInt.In}}, call, nil)

	objects := map[string]*Object[*testEC]{}
	for _, name := range []string{"Dog", "Cat", "Query", "Mutation"} {
		objects[name] = &Object[*testEC]{}
	}
	objects["Dog"].Init(s, "Dog", nil, []Field[*testEC]{
		{Name: "id"},
		{Name: "name", IsMethod: true},
	})
	objects["Cat"].Init(s, "Cat", nil, []Field[*testEC]{{Name: "id"}})
	objects["Query"].Init(s, "Query", nil, []Field[*testEC]{
		{
			Name: "dog", Out: &Out[*testEC]{},
			IsResolver: true,
			Args: []Arg[*testEC]{
				{Name: "id", In: inString.In},
				{Name: "limit", In: inInt.In},
			},
		},
		{Out: &Out[*testEC]{}, Name: "pets", IsResolver: true},
		{Out: &Out[*testEC]{}, Name: "node", IsResolver: true},
		{Out: &Out[*testEC]{}, Name: "when"},
		{Out: &Out[*testEC]{}, Name: "query"},
	})
	objects["Mutation"].Init(s, "Mutation", nil, []Field[*testEC]{
		{
			Out:        &Out[*testEC]{},
			Name:       "rename",
			IsResolver: true,
			Args:       []Arg[*testEC]{{Name: "input", In: inInt.In}},
		},
	})
	var in Input[*testEC]
	in.Init(s, Input[*testEC]{Name: "RenameInput"}, []InputField[*testEC]{
		{Name: "id", In: inInt.In},
		{Name: "name", In: inString.In},
	})
	s.Link()
	return objects, &in
}

func TestLinkObjects(t *testing.T) {
	objects, _ := linkTestSchema(t)
	dog, query, mutation := objects["Dog"], objects["Query"], objects["Mutation"]

	require.ElementsMatch(t, []string{"Dog", "Node", "Pet"}, dog.implementors)
	require.Equal(t, []string{"Query"}, query.implementors)

	// The directives of an object type run around the fields that return it, also one
	// that is declared on input objects as well.
	require.Len(t, dog.directives, 2)
	require.Equal(t, "tag", dog.directives[0].def.Name)
	require.Equal(t, map[string]any{"name": "dog", "level": 1}, dog.directives[0].args)
	require.Equal(t, "onInput", dog.directives[1].def.Name)

	id, name := dog.index["id"], dog.index["name"]
	require.True(t, id.nonNull)
	require.EqualError(t, noChildErr(id), "field of type ID does not have child fields")
	require.False(t, id.IsMethod)
	require.False(t, name.nonNull)
	require.True(t, name.IsMethod)
	require.False(t, name.Concurrent)

	f := query.index["dog"]
	require.False(t, f.nonNull)
	require.Same(t, dog, f.children)
	require.False(t, f.IsMethod)
	require.True(t, f.takesArgs)
	require.True(t, f.Concurrent)
	// The directive the tables do not implement is left out.
	require.Len(t, f.directives, 1)
	require.Equal(t, map[string]any{"name": "field", "level": 2}, f.directives[0].args)
	require.Len(t, f.args, 2)
	require.Equal(t, "id", f.args[0].name)
	require.Same(t, inString.In, f.args[0].typ)
	require.True(t, f.args[0].nilOK)
	require.True(t, f.args[0].withNull)
	require.Equal(t, map[string]any{"name": "arg", "level": 1}, f.args[0].directives[0].args)
	require.Equal(t, "limit", f.args[1].name)
	require.False(t, f.args[1].nilOK)
	require.Empty(t, f.args[1].directives)

	require.EqualError(t, noChildErr(query.index["pets"]),
		"field of type Pet does not have child fields")
	require.True(t, query.index["pets"].nonNull)
	require.EqualError(t, noChildErr(query.index["node"]),
		"FieldContext.Child cannot be called on type INTERFACE")
	require.Nil(t, query.index["node"].children)

	// The directives of a scalar run around the fields that return it.
	when := query.index["when"]
	require.EqualError(t, noChildErr(when), "field of type Time does not have child fields")
	require.Len(t, when.directives, 1)
	require.Equal(t, map[string]any{"name": "time", "level": 1}, when.directives[0].args)

	require.True(t, query.index["query"].rootValue)
	require.Same(t, query, query.index["query"].children)

	// The fields of the mutation type are not resolved concurrently.
	require.False(t, mutation.index["rename"].Concurrent)
	require.True(t, mutation.index["rename"].takesArgs)
}

func TestLinkInputs(t *testing.T) {
	_, in := linkTestSchema(t)

	require.Len(t, in.directives, 1)
	require.Equal(t, "onInput", in.directives[0].def.Name)
	require.Equal(t, map[string]any{"x": 3}, in.directives[0].args)

	require.Nil(t, in.fields[0].defaultValue)
	require.Empty(t, in.fields[0].directives)
	require.False(t, in.fields[0].nilOK)
	require.Equal(t, "anon", in.fields[1].defaultValue)
	require.Len(t, in.fields[1].directives, 1)
	require.Equal(t, map[string]any{"name": "in", "level": 1}, in.fields[1].directives[0].args)
	require.True(t, in.fields[1].nilOK)
}

func TestLinkMismatch(t *testing.T) {
	schema := gqlparser.MustLoadSchema(&ast.Source{Input: linkSchema})
	call := func(context.Context, *testEC, any, graphql.Resolver, []any) (any, error) {
		return nil, nil
	}

	s := NewSchema[*testEC](schema)
	new(
		Object[*testEC],
	).Init(s, "Dog", nil, []Field[*testEC]{{Name: "color", Out: &Out[*testEC]{}}})
	require.PanicsWithError(t, "tableimpl:type Dog has no field color", s.Link)

	s = NewSchema[*testEC](schema)
	new(
		Object[*testEC],
	).Init(s, "Query", nil, []Field[*testEC]{{Name: "dog", Out: &Out[*testEC]{}}})
	new(Object[*testEC]).Init(s, "Dog", nil, nil)
	require.PanicsWithError(t, "tableimpl:the tables have no argument id of field dog\n"+
		"tableimpl:the tables have no argument limit of field dog", s.Link)

	s = NewSchema[*testEC](schema)
	new(DirectiveDef[*testEC]).Init(s, "nope", nil, call, nil)
	require.PanicsWithError(t, `tableimpl:the schema declares no directive "nope"`, s.Link)

	s = NewSchema[*testEC](schema)
	new(Object[*testEC]).Init(s, "Dog", nil, nil)
	require.PanicsWithValue(t, `tableimpl:object "Dog" registered twice`, func() {
		new(Object[*testEC]).Init(s, "Dog", nil, nil)
	})
}

// The tables give the arguments in the order in which the functions mode unmarshals them,
// which Link keeps, and may give the Go type of an argument that errors name.
func TestArgs(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{
		Input: `type Query { f(a: Int, b: Int, c: Int): Int }`,
	}))
	decls := s.schema.Query.Fields.ForName("f").Arguments
	names := func(args []arg[*testEC]) []string {
		var res []string
		for _, a := range args {
			res = append(res, a.name)
		}
		return res
	}

	args := s.args(decls, []Arg[*testEC]{
		{Name: "c", In: inInt.In},
		{Name: "a", In: inInt.In, GoType: "int32"},
		// An argument that is not bound to Go is left out.
		{Name: "b"},
	}, "field f")
	require.Equal(t, []string{"c", "a"}, names(args))
	require.Empty(t, args[0].goType)
	require.Equal(t, "int32", args[1].goType)
	require.Same(t, inInt.In, args[1].typ)

	// A method may take one argument in two parameters whose names differ in case only.
	args = s.args(decls, []Arg[*testEC]{
		{Name: "a", In: inInt.In},
		{Name: "a", In: inInt.In},
		{Name: "b"},
		{Name: "c"},
	}, "field f")
	require.Equal(t, []string{"a", "a"}, names(args))
}

// Link matches the arguments of the tables with those of the schema by name: the
// tables keep working when the schema declares the arguments in another order, as the
// generated code reads them by name, and Link panics when the schema renames, adds or
// removes one.
func TestLinkArgsByName(t *testing.T) {
	call := func(_ context.Context, _ *testEC, _ any, _ graphql.Resolver, args []any) (any, error) {
		return args, nil
	}
	link := func(schema string) (*Object[*testEC], *DirectiveDef[*testEC]) {
		s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: schema}))
		var query Object[*testEC]
		query.Init(s, "Query", nil, []Field[*testEC]{{
			Name: "f",
			Args: []Arg[*testEC]{{Name: "n", In: inInt.In}, {Name: "s", In: inString.In}},
		}})
		var d DirectiveDef[*testEC]
		dArgs := []Arg[*testEC]{{Name: "n", In: inInt.In}, {Name: "s", In: inString.In}}
		d.Init(s, "d", dArgs, call, nil)
		s.Link()
		return &query, &d
	}

	query, d := link(`
		directive @d(s: String, n: Int) on FIELD_DEFINITION
		type Query { f(s: String, n: Int): Int @d(s: "x", n: 2) }
	`)
	f := query.index["f"]
	got, err := parseArgs(context.Background(), nil, f.args, map[string]any{"n": 1, "s": "y"}, true)
	require.NoError(t, err)
	y := "y"
	require.Equal(t, map[string]any{"n": 1, "s": &y}, got)
	require.Len(t, f.directives, 1)
	// The values of the arguments of a directive keep the order of the tables, in which
	// the generated code reads them.
	gotList, err := parseArgList(
		context.Background(),
		nil,
		d.args,
		len(d.Args),
		f.directives[0].args,
	)
	require.NoError(t, err)
	x := "x"
	require.Equal(t, []any{2, &x}, gotList)

	// A renamed argument.
	require.PanicsWithError(
		t,
		"tableimpl:field f has no argument s\ntableimpl:the tables have no argument t of field f",
		func() {
			link(`
			directive @d(n: Int, s: String) on FIELD_DEFINITION
			type Query { f(n: Int, t: String): Int }
		`)
		},
	)
	// A removed argument.
	require.PanicsWithError(t, "tableimpl:field f has no argument s", func() {
		link(`
			directive @d(n: Int, s: String) on FIELD_DEFINITION
			type Query { f(n: Int): Int }
		`)
	})
	require.PanicsWithError(
		t,
		"tableimpl:directive @d has no argument n\ntableimpl:the tables have no argument m of directive @d",
		func() {
			link(`
			directive @d(m: Int, s: String) on FIELD_DEFINITION
			type Query { f(n: Int, s: String): Int }
		`)
		},
	)
}

// The copy of a value written in the schema, which a request may change, shares none of
// its lists and maps, however deep.
func TestCloneValue(t *testing.T) {
	v := map[string]any{"a": []any{map[string]any{"b": []any{1}}}, "c": "d"}
	c := cloneValue(v).(map[string]any)
	require.Equal(t, v, c)
	c["c"] = "changed"
	c["a"].([]any)[0].(map[string]any)["b"].([]any)[0] = 2
	c["a"].([]any)[0].(map[string]any)["e"] = true
	require.Equal(t, map[string]any{"a": []any{map[string]any{"b": []any{1}}}, "c": "d"}, v)
}

func TestAsGenerated(t *testing.T) {
	require.Equal(t, 3, asGenerated(int64(3)))
	require.Equal(t, "s", asGenerated("s"))
	// Floats keep six decimals, as the functions mode writes them with %f.
	require.Equal(t, "0.123457", fmt.Sprint(asGenerated(0.1234567)))
	require.Equal(t, "0", fmt.Sprint(asGenerated(0.0000001)))
	// The generated code writes -0 as a Go constant, which is 0.
	require.Equal(t, "0", fmt.Sprint(asGenerated(math.Copysign(0, -1))))
	require.Equal(
		t,
		map[string]any{"a": []any{1, 2.5, map[string]any{"b": 4}}},
		asGenerated(map[string]any{"a": []any{int64(1), 2.5, map[string]any{"b": int64(4)}}}),
	)
	// The functions mode does not compile an integer that int cannot hold.
	require.Equal(t, math.MaxInt, asGenerated(int64(math.MaxInt)))
	if strconv.IntSize == 32 {
		require.Panics(t, func() { asGenerated(int64(math.MaxInt32) + 1) })
	}
}

// A directive copies the values of its arguments for every call, as the functions mode
// builds them, only when the implementation may change them.
func TestCloneArgs(t *testing.T) {
	decls := func(types map[string]*ast.Type) ast.ArgumentDefinitionList {
		var res ast.ArgumentDefinitionList
		for name, typ := range types {
			res = append(res, &ast.ArgumentDefinition{Name: name, Type: typ})
		}
		return res
	}
	scalar := ast.NamedType("Any", nil)
	list := ast.ListType(ast.NonNullNamedType("Int", nil), nil)
	listOfLists := ast.ListType(ast.ListType(scalar, nil), nil)

	require.False(t, cloneArgs(nil, nil))
	require.False(t, cloneArgs(
		map[string]any{"n": 1, "s": "x"},
		decls(map[string]*ast.Type{"n": scalar, "s": scalar}),
	))
	// A list is unmarshaled into a new slice, element by element.
	require.False(
		t,
		cloneArgs(map[string]any{"l": []any{1}}, decls(map[string]*ast.Type{"l": list})),
	)
	require.False(t, cloneArgs(
		map[string]any{"l": []any{[]any{1}}},
		decls(map[string]*ast.Type{"l": listOfLists}),
	))
	// A list written for a scalar, such as Any, reaches the implementation as it is.
	require.True(
		t,
		cloneArgs(map[string]any{"l": []any{1}}, decls(map[string]*ast.Type{"l": scalar})),
	)
	require.True(t, cloneArgs(
		map[string]any{"l": []any{[]any{1}}},
		decls(map[string]*ast.Type{"l": ast.ListType(scalar, nil)}),
	))
	// An input object gets the defaults of its absent fields stored into its map.
	require.True(t, cloneArgs(
		map[string]any{"o": map[string]any{"k": 1}},
		decls(map[string]*ast.Type{"o": ast.NamedType("In", nil)}),
	))
	require.True(t, cloneArgs(
		map[string]any{"l": []any{map[string]any{"k": 1}}},
		decls(map[string]*ast.Type{"l": ast.ListType(ast.NamedType("In", nil), nil)}),
	))
}

// noChildErr returns the error of the FieldContext.Child of f, a field whose type is not
// an object.
func noChildErr(f *field[*testEC]) error {
	_, err := f.child(nil)(context.Background(), graphql.CollectedField{})
	return err
}

func TestLinkReportsAllMismatches(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
 scalar Custom
 type Query { value: Custom }
 type Subscription { changed: Int }
 `}))
	new(
		Object[*testEC],
	).Init(s, "Query", nil, []Field[*testEC]{{Name: "value"}, {Name: "z"}, {Name: "a"}})
	new(Object[*testEC]).Init(s, "Subscription", nil, []Field[*testEC]{{Name: "changed"}})
	require.PanicsWithError(t, `tableimpl:no Out for Query.value
tableimpl:no Stream for Subscription.changed
tableimpl:type Query has no field a
tableimpl:type Query has no field z`, s.Link)
}

// Link panics when the schema changed since the code was generated in a way that the types which
// the generated code asserts do not fit.
func TestLinkChangedSchema(t *testing.T) {
	type embedded struct{ Note *string }
	type pair struct {
		*embedded
		X int
	}
	set := func(it any, field string, v any) error {
		p := it.(*pair)
		switch field {
		case "x":
			x, ok := v.(int)
			if !ok && v != nil {
				return UnexpectedType(v, "Pair.x")
			}
			p.X = x
		case "note":
			// It panics without the embedded struct.
			p.Note = v.(*string)
		default:
			return NoField(field)
		}
		return nil
	}
	link := func(query, input string) func() {
		return func() {
			s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{
				Input: "type Query { " + query + " }\ninput Pair { " + input + " }",
			}))
			InitTables(s, []Table[*testEC]{
				{
					Object: new(Object[*testEC]), Name: "Query", Dense: true,
					Fields: []Field[*testEC]{{
						Name: "f", Decl: "(a: Int, b: [ID!]): String!", Out: &Out[*testEC]{},
						IsResolver: true,
						Args:       []Arg[*testEC]{{Name: "a"}, {Name: "b"}},
					}},
				},
				{
					Input: new(
						Input[*testEC],
					),
					Name:  "Pair",
					Zero:  (*pair)(nil),
					Dense: true,
					Set:   set,
					InputFields: []InputField[*testEC]{
						{Name: "x", In: inInt.In},
						{Name: "note", In: inString.In},
						{
							Name:    "r",
							Decl:    "Int",
							In:      inInt.In,
							SetWith: func(context.Context, *testEC, any, any) error { panic("not called") },
						},
					},
				},
			})
			s.Link()
		}
	}
	const query, input = "f(a: Int = 1, b: [ID!]): String!", "x: Int, note: String, r: Int"
	require.NotPanics(t, link(query, input))
	// The runtime reads the defaults from the schema.
	require.NotPanics(t, link("f(a: Int, b: [ID!] = []): String!", input))
	for _, tc := range []struct{ query, input, want string }{
		{
			"f(a: Int!, b: [ID!]): String!", input,
			`tableimpl:the schema declares Query.f as "(a: Int!, b: [ID!]): String!", ` +
				`but the code was generated for "(a: Int, b: [ID!]): String!"`,
		},
		{
			"f(a: Int, b: [ID!]): Int!", input,
			`tableimpl:the schema declares Query.f as "(a: Int, b: [ID!]): Int!", ` +
				`but the code was generated for "(a: Int, b: [ID!]): String!"`,
		},
		{
			query, "x: Int, note: String, r: Int!",
			`tableimpl:the schema declares Pair.r as "Int!", but the code was generated for "Int"`,
		},
	} {
		require.PanicsWithError(t, tc.want, link(tc.query, tc.input))
	}

	in := &Input[*testEC]{Name: "Pair", Type: reflect.TypeFor[pair](), Set: set}
	require.NotPanics(t, func() { in.checkSet("x", inInt.In) })
	require.NotPanics(t, func() { in.checkSet("note", inString.In) })
	require.PanicsWithValue(t, "tableimpl:input Pair: unexpected type *string for Pair.x",
		func() { in.checkSet("x", inString.In) })
	require.PanicsWithValue(t, "tableimpl:input Pair: "+NoField("y").Error(),
		func() { in.checkSet("y", inInt.In) })
	m := &Input[*testEC]{
		Name: "Map", Type: reflect.TypeFor[map[string]any](), IsMap: true,
		Set: func(it any, field string, v any) error {
			(*it.(*map[string]any))[field] = v
			return nil
		},
	}
	require.NotPanics(t, func() { m.checkSet("x", inInt.In) })
}

func TestInputFieldValidation(t *testing.T) {
	type fields struct{ ID, Id, X int }
	link := func(name string, typ *In[*testEC]) {
		s := NewSchema[*testEC](
			gqlparser.MustLoadSchema(
				&ast.Source{Input: `type Query { value: Int } input Point { id: Int x: Int }`},
			),
		)
		new(
			Input[*testEC],
		).Init(s, Input[*testEC]{Name: "Point", Zero: (*fields)(nil)}, []InputField[*testEC]{{Name: name, In: typ}})
		s.Link()
	}
	link("x", inInt.In)
	anyInput := InOf(func(_ context.Context, _ *testEC, v any) (any, error) { return v, nil })
	require.PanicsWithError(
		t,
		"tableimpl:unexpected type interface {} for Point.x",
		func() { link("x", anyInput.In) },
	)
	require.PanicsWithError(
		t,
		"tableimpl:ambiguous struct field for Point.id",
		func() { link("id", inInt.In) },
	)
	require.PanicsWithError(
		t,
		"tableimpl:unexpected type *string for Point.x",
		func() { link("x", inString.In) },
	)
}

func TestLinkComplexityArgument(t *testing.T) {
	anyInput := InOf(func(_ context.Context, _ *testEC, v any) (any, error) { return v, nil })
	type root struct {
		Query struct{ F func(int, string) int }
	}
	for _, tc := range []struct {
		typ string
		in  *In[*testEC]
	}{{"int", inInt.In}, {"interface {}", anyInput.In}} {
		t.Run(tc.typ, func(t *testing.T) {
			s := NewSchema[*testEC](
				gqlparser.MustLoadSchema(&ast.Source{Input: `type Query { f(n: Int): Int }`}),
			)
			fields := []Field[*testEC]{{Name: "f", Args: []Arg[*testEC]{{Name: "n", In: tc.in}}}}
			new(Object[*testEC]).Init(s, "Query", nil, fields)
			s.Link()
			require.PanicsWithValue(
				t,
				"tableimpl:unexpected type "+tc.typ+" for Query.f argument n (want string)",
				func() { s.LinkComplexity(reflect.TypeFor[root]()) },
			)
		})
	}
}
