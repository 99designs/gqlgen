package tableimpl

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

const deriveSchema = `
scalar Shout
type Dog { id: Int }
input Point { x: Int, y: Int, note: String }
type Query { dog: Dog }
`

type dog struct{}

// deriveTestSchema returns a schema with the tables of Dog and Point registered, which
// the derived Outs and Ins of their types use.
func deriveTestSchema() *Schema[*testEC] {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: deriveSchema}))
	var o Object[*testEC]
	o.Init(s, "Dog", nil, nil)
	s.inputs["Point"] = pointInput()
	return s
}

// typeOf returns the GraphQL type written as typ, such as "[Dog!]".
func typeOf(typ string) *ast.Type {
	res := &ast.Type{NamedType: strings.TrimSuffix(typ, "!")}
	if inner, ok := strings.CutPrefix(res.NamedType, "["); ok {
		res = &ast.Type{Elem: typeOf(strings.TrimSuffix(inner, "]"))}
	}
	res.NonNull = strings.HasSuffix(typ, "!")
	return res
}

// Link derives the Out of a type reference from its GraphQL type and its Go type, as the
// generated code would build it, once per pair.
func TestDerivedOut(t *testing.T) {
	s := deriveTestSchema()
	ctx := responseCtx()
	v := shout("hey")

	out := s.derivedOut(typeOf("Shout!"), reflect.TypeFor[*shout]())
	require.Same(t, out, s.derivedOut(typeOf("Shout!"), reflect.TypeFor[*shout]()))
	require.NotSame(t, out, s.derivedOut(typeOf("Shout"), reflect.TypeFor[*shout]()))
	require.True(t, out.accept(&v))
	require.Equal(t, `"hey"`, render(out.marshal(ctx, nil, nil, &v)))
	require.Equal(t, graphql.Null, out.marshal(ctx, nil, nil, (*shout)(nil)))
	require.Len(t, graphql.GetErrors(ctx), 1)

	tagsOut := s.derivedOut(typeOf("Shout"), reflect.TypeFor[tags]())
	require.Equal(t, "1", render(tagsOut.marshal(ctx, nil, nil, tags{"a"})))
	require.Equal(t, graphql.Null, tagsOut.marshal(ctx, nil, nil, tags(nil)))

	dogOut := s.derivedOut(typeOf("Dog"), reflect.TypeFor[*dog]())
	require.True(t, dogOut.accept((*dog)(nil)))
	require.False(t, dogOut.accept(dog{}))
	require.Equal(t, graphql.Null, dogOut.marshal(ctx, nil, nil, (*dog)(nil)))

	require.Panics(t, func() { s.derivedOut(typeOf("Dog"), reflect.TypeFor[dog]()) })
	require.Panics(t, func() { s.derivedOut(typeOf("Point"), reflect.TypeFor[*point]()) })
	require.Panics(t, func() { s.derivedOut(typeOf("[[Shout]]"), reflect.TypeFor[[][]*shout]()) })
	require.Panics(t, func() { s.derivedOut(typeOf("[Dog]"), reflect.TypeFor[*dog]()) })

	// A type that marshals itself is bound to a list as a whole, as in the functions mode.
	ctx = responseCtx()
	listTags := s.derivedOut(typeOf("[Shout!]!"), reflect.TypeFor[tags]())
	require.Equal(t, "2", render(listTags.marshal(ctx, nil, nil, tags{"a", "b"})))
	require.Equal(t, graphql.Null, listTags.marshal(ctx, nil, nil, tags(nil)))
	require.ErrorContains(t, graphql.GetErrors(ctx), "[Shout!]!")
	listShout := s.derivedOut(typeOf("[Shout]"), reflect.TypeFor[*shout]())
	require.Equal(t, `"hey"`, render(listShout.marshal(ctx, nil, nil, &v)))

	// Lists of lists bound to one type that marshals itself keep their GraphQL types,
	// which their errors name, apart.
	ctx = responseCtx()
	matrixA := s.derivedOut(typeOf("[[Shout!]!]!"), reflect.TypeFor[tags]())
	matrixB := s.derivedOut(typeOf("[[Int!]!]!"), reflect.TypeFor[tags]())
	require.NotSame(t, matrixA, matrixB)
	require.Same(t, matrixB, s.derivedOut(typeOf("[[Int!]!]!"), reflect.TypeFor[tags]()))
	require.Equal(t, graphql.Null, matrixB.marshal(ctx, nil, nil, tags(nil)))
	require.ErrorContains(t, graphql.GetErrors(ctx), "[[Int!]!]!")
}

// The Out of a list that Link derives marshals as marshalList does.
func TestDerivedListOut(t *testing.T) {
	s := deriveTestSchema()
	ctx := responseCtx()
	v := shout("hey")

	list := s.derivedOut(typeOf("[Shout]!"), reflect.TypeFor[[]*shout]())
	require.True(t, list.accept([]*shout{}))
	require.False(t, list.accept([]shout{}))
	require.Equal(t, "[]*tableimpl.shout", list.name)
	require.Equal(t, `["hey",null]`, render(list.marshal(ctx, nil, nil, []*shout{&v, nil})))
	require.Equal(t, `[]`, render(list.marshal(ctx, nil, nil, []*shout(nil))))
	require.Equal(t, `[]`, render(list.marshal(ctx, nil, nil, nil)))

	nonNull := s.derivedOut(typeOf("[Shout!]"), reflect.TypeFor[[]*shout]())
	require.Equal(t, graphql.Null, nonNull.marshal(ctx, nil, nil, []*shout(nil)))
	require.Equal(t, graphql.Null, nonNull.marshal(ctx, nil, nil, []*shout{&v, nil}))
	// A null anywhere in a list of non-null elements makes the list null.
	require.Equal(t, graphql.Null, nonNull.marshal(ctx, nil, nil, []*shout{&v, &v, &v, nil}))

	// An error for an element ends its path with the index of the element.
	ctx = responseCtx()
	require.Equal(t, graphql.Null, nonNull.marshal(ctx, nil, nil, []*shout{&v, nil}))
	require.Len(t, graphql.GetErrors(ctx), 1)
	require.Equal(t, ast.Path{ast.PathIndex(1)}, graphql.GetErrors(ctx)[0].Path)

	// The elements of a list of objects are marshaled in their own field contexts, whose
	// result is the address of the element.
	dogs := s.derivedOut(typeOf("[Dog]"), reflect.TypeFor[[]*dog]())
	require.Equal(t, `[null,null]`, render(dogs.marshal(ctx, nil, nil, []*dog{nil, nil})))
	nonNullDogs := s.derivedOut(typeOf("[Dog!]!"), reflect.TypeFor[[]*dog]())
	require.Equal(t, graphql.Null, nonNullDogs.marshal(ctx, nil, nil, []*dog{nil}))
}

// Link derives the In of a type reference as it derives its Out.
func TestDerivedIn(t *testing.T) {
	s := deriveTestSchema()
	ctx := context.Background()

	in := s.derivedIn(typeOf("Shout"), reflect.TypeFor[*shout]())
	require.Same(t, in, s.derivedIn(typeOf("Shout"), reflect.TypeFor[*shout]()))
	v, err := in.unmarshal(ctx, nil, nil)
	require.NoError(t, err)
	require.Equal(t, (*shout)(nil), v)
	v, err = in.unmarshal(ctx, nil, "hi")
	require.NoError(t, err)
	require.Equal(t, shout("hi!"), *v.(*shout))

	// A non-null reference unmarshals null through the method.
	_, err = s.derivedIn(typeOf("Shout!"), reflect.TypeFor[*shout]()).unmarshal(ctx, nil, nil)
	require.EqualError(t, err, "input: not a string")
	v, err = s.derivedIn(typeOf("Shout!"), reflect.TypeFor[shout]()).unmarshal(ctx, nil, "a")
	require.NoError(t, err)
	require.Equal(t, shout("a!"), v)

	p, err := s.derivedIn(typeOf("Point!"), reflect.TypeFor[point]()).
		unmarshal(ctx, nil, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, point{X: 1, Y: 7}, p)
	ptr := s.derivedIn(typeOf("Point"), reflect.TypeFor[*point]())
	p, err = ptr.unmarshal(ctx, nil, nil)
	require.NoError(t, err)
	require.Equal(t, (*point)(nil), p)
	p, err = ptr.unmarshal(ctx, nil, map[string]any{"x": 2})
	require.NoError(t, err)
	require.Equal(t, &point{X: 2, Y: 7}, p)

	require.Panics(t, func() { s.derivedIn(typeOf("Point"), reflect.TypeFor[**point]()) })
	require.Panics(t, func() { s.derivedIn(typeOf("Dog"), reflect.TypeFor[*dog]()) })

	// A type that unmarshals itself is bound to a list as a whole, as for the Out.
	listTags := s.derivedIn(typeOf("[Shout!]"), reflect.TypeFor[tags]())
	v, err = listTags.unmarshal(ctx, nil, nil)
	require.NoError(t, err)
	require.Equal(t, tags(nil), v)
	v, err = listTags.unmarshal(ctx, nil, "a")
	require.NoError(t, err)
	require.Equal(t, tags{"a"}, v)
	v, err = s.derivedIn(typeOf("[Shout]"), reflect.TypeFor[*shout]()).unmarshal(ctx, nil, "hi")
	require.NoError(t, err)
	require.Equal(t, shout("hi!"), *v.(*shout))
}

// The In of a list that Link derives unmarshals as unmarshalList does.
func TestDerivedListIn(t *testing.T) {
	s := deriveTestSchema()
	ctx := context.Background()

	list := s.derivedIn(typeOf("[Shout!]"), reflect.TypeFor[[]shout]())
	require.True(t, list.accept([]shout{}))
	require.False(t, list.accept([]*shout{}))
	require.Equal(t, []shout(nil), list.zero)
	require.True(t, list.nilable)
	require.Equal(
		t,
		"[]github.com/99designs/gqlgen/graphql/tableimpl.shout",
		typeString(list.goType),
	)
	v, err := list.unmarshal(ctx, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []shout(nil), v)
	v, err = list.unmarshal(ctx, nil, "a")
	require.NoError(t, err)
	require.Equal(t, []shout{"a!"}, v)
	// Every element is unmarshaled, however long the list.
	v, err = list.unmarshal(ctx, nil, []any{"a", "b", "c", "d"})
	require.NoError(t, err)
	require.Equal(t, []shout{"a!", "b!", "c!", "d!"}, v)
	v, err = list.unmarshal(ctx, nil, []any{"a", 1})
	require.Error(t, err)
	require.Equal(t, []shout(nil), v)

	// A non-null list unmarshals null as an empty list.
	v, err = s.derivedIn(typeOf("[Shout!]!"), reflect.TypeFor[[]shout]()).unmarshal(ctx, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []shout{}, v)

	points := s.derivedIn(typeOf("[Point]"), reflect.TypeFor[[]*point]())
	v, err = points.unmarshal(ctx, nil, []any{map[string]any{"x": 3}, nil})
	require.NoError(t, err)
	require.Equal(t, []*point{{X: 3, Y: 7}, nil}, v)
}

// Link derives the Outs and Ins that the tables give as Go types.
func TestLinkDerives(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
scalar Shout
type Query { echo(s: Shout, n: Int): Shout }
input In { s: Shout }
`}))
	var query Object[*testEC]
	query.Init(s, "Query", nil, []Field[*testEC]{
		{
			Name: "echo",
			Args: []Arg[*testEC]{{Name: "s", Type: (**shout)(nil)}, {Name: "n"}},
			Type: (**shout)(nil),
		},
	})
	var in Input[*testEC]
	in.Init(s, Input[*testEC]{
		Name: "In",
		Type: reflect.TypeFor[struct{ S *shout }](),
		Set:  func(any, string, any) error { return nil },
	}, []InputField[*testEC]{{Name: "s", Type: (**shout)(nil)}})
	s.Link()

	f := query.index["echo"]
	require.True(t, f.Out.accept((*shout)(nil)))
	require.Equal(t, "*tableimpl.shout", f.Out.name)
	require.Len(t, f.args, 1)
	require.True(t, f.args[0].typ.accept((*shout)(nil)))
	require.True(t, f.args[0].nilOK)
	// The argument and the input field share the In of their type.
	require.Same(t, f.args[0].typ, in.fields[0].In)
	require.True(t, in.fields[0].nilOK)

	// A Type must be a nil pointer to the Go type.
	s = NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
scalar Shout
type Query { echo: Shout }
`}))
	query.Init(s, "Query", nil, []Field[*testEC]{{Name: "echo", Type: shout("")}})
	require.PanicsWithError(t,
		"tableimpl:the type of field echo is tableimpl.shout, not a nil pointer to a Go type",
		s.Link)
}

// Link fills in default built-in scalars (and 1D lists of them) when Out/In and Type are
// omitted, and Input.Init derives Type and default GoType from Zero.
func TestLinkDefaultBuiltinsAndInputZero(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
type Query {
	id: ID!
	optName: String
	tags: [String!]!
	optScores: [Int]
}
input In {
	name: String!
	count: Int
	tags: [String!]
}
`}))
	var query Object[*testEC]
	query.Init(s, "Query", nil, []Field[*testEC]{
		{Name: "id"},
		{Name: "optName"},
		{Name: "tags"},
		{Name: "optScores"},
	})
	type inModel struct {
		Name  string
		Count *int
		Tags  []string
	}
	var in Input[*testEC]
	in.Init(s, Input[*testEC]{
		Name: "In",
		Zero: (*inModel)(nil),
		Set:  func(any, string, any) error { return nil },
	}, []InputField[*testEC]{
		{Name: "name"},
		{Name: "count"},
		{Name: "tags"},
	})
	s.Link()

	require.Equal(t, reflect.TypeFor[inModel](), in.Type)
	require.Equal(t, reflect.TypeFor[inModel]().String(), in.GoType)

	ctx := context.Background()
	require.Equal(t, `"abc"`, render(query.index["id"].Out.marshal(ctx, nil, nil, "abc")))
	require.Equal(
		t,
		"null",
		render(query.index["optName"].Out.marshal(ctx, nil, nil, (*string)(nil))),
	)
	require.Equal(
		t,
		`["a","b"]`,
		render(query.index["tags"].Out.marshal(ctx, nil, nil, []string{"a", "b"})),
	)
	one := 1
	require.Equal(
		t,
		`[1,null]`,
		render(query.index["optScores"].Out.marshal(ctx, nil, nil, []*int{&one, nil})),
	)

	v, err := in.fields[0].In.unmarshal(ctx, nil, "hi")
	require.NoError(t, err)
	require.Equal(t, "hi", v)
	v, err = in.fields[1].In.unmarshal(ctx, nil, nil)
	require.NoError(t, err)
	require.Nil(t, v)
	v, err = in.fields[2].In.unmarshal(ctx, nil, []any{"x", "y"})
	require.NoError(t, err)
	require.Equal(t, []string{"x", "y"}, v)
}

func TestInitSparseAndBatch(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
type Query {
	item(id: ID!): Item
}
type Item {
	id: ID!
	name: String!
}
type Extra {
	item: Item
	label: String!
}
`}))
	type itemModel struct {
		ID   string
		Name string
	}
	type extraModel struct {
		Item  *itemModel
		Label string
	}
	var query Object[*testEC]
	var objs [2]Object[*testEC]

	query.InitSparse(s, "Query", resolvePart("item", "__type", "__schema"), nil, []Field[*testEC]{
		{Name: "item", Case: 1, IsResolver: true},
		{Name: "__type", Case: 2, IsMethod: true},
		{Name: "__schema", Case: 3, IsMethod: true},
	})
	objs[0].InitSparse(s, "Item", nil, (**itemModel)(nil), nil)
	objs[1].InitSparse(s, "Extra", nil, (**extraModel)(nil), nil)
	s.RegisterOut("String!", s.Scalars.String.NonNull.Out)
	s.RegisterIn("ID!", s.Scalars.ID.InValue.In)
	s.Link()

	// Query fields: item at 0 (IsResolver=true with default arg), __type at 1, __schema at 2.
	require.Len(t, query.fields, 3)
	require.Equal(t, "item", query.fields[0].Name)
	require.True(t, query.fields[0].IsResolver)
	require.Len(t, query.fields[0].args, 1)
	require.Equal(t, "id", query.fields[0].args[0].name)
	require.Equal(t, "__type", query.fields[1].Name)
	require.Equal(t, "__schema", query.fields[2].Name)
	require.NotNil(t, query.fields[1].Out)
	require.NotNil(t, query.fields[2].Out)

	// Extra.item derived its Out from Item's registered default Go type.
	require.Len(t, objs[1].fields, 2)
	require.NotNil(t, objs[1].fields[0].Out)
	require.NotNil(t, objs[1].fields[1].Out)

	sBad := NewSchema[*testEC](
		gqlparser.MustLoadSchema(&ast.Source{Input: `type Query { id: ID! }`}),
	)
	var bad Object[*testEC]
	bad.InitSparse(sBad, "Query", nil, nil, []Field[*testEC]{{Name: "missing"}})
	require.PanicsWithError(t, "tableimpl:type Query has no field missing", func() {
		sBad.Link()
	})
}

type (
	testNode interface{ isTestNode() }
	nodePtr  struct{ ID string }
	nodeVal  struct{ ID string }
	nodeRaw  struct{}
	nodeBad  struct{}
)

func (*nodePtr) isTestNode() {}
func (nodeVal) isTestNode()  {}
func (nodeRaw) isTestNode()  {}
func (nodeBad) isTestNode()  {}

func (nodeRaw) MarshalGQL(w io.Writer) { _, _ = io.WriteString(w, `"raw"`) }

type opTestEC struct {
	op *graphql.OperationContext
}

func (e *opTestEC) OpCtx() *graphql.OperationContext { return e.op }

func (*opTestEC) AddDeferred(int32) {}

func (*opTestEC) ProcessDeferredGroup(graphql.DeferredGroup) {}

func (*opTestEC) FilterDeferredUnder(context.Context) {}

func TestInterfaceDispatchAndRegisterInterface(t *testing.T) {
	s := NewSchema[*opTestEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
interface Node { id: ID! }
type PtrNode implements Node { id: ID! }
type ValNode implements Node { id: ID! }
type Query {
	node: Node
	nodes: [Node!]!
}
`}))
	var query, ptrObj, valObj Object[*opTestEC]
	query.InitSparse(s, "Query", nil, nil, nil)
	ptrObj.InitSparse(
		s,
		"PtrNode",
		func(_ context.Context, _ *opTestEC, o any, field int, _ map[string]any) (any, error) {
			if field == 1 {
				return o.(*nodePtr).ID, nil
			}
			return nil, NoCase(field)
		},
		(**nodePtr)(nil),
		[]Field[*opTestEC]{{Name: "id", Case: 1}},
	)
	valObj.InitSparse(
		s,
		"ValNode",
		func(_ context.Context, _ *opTestEC, o any, field int, _ map[string]any) (any, error) {
			if field == 1 {
				return o.(*nodeVal).ID, nil
			}
			return nil, NoCase(field)
		},
		(**nodeVal)(nil),
		[]Field[*opTestEC]{{Name: "id", Case: 1}},
	)
	InitTables(s, []Table[*opTestEC]{{Name: "Node", Zero: (*testNode)(nil)}})
	s.Link()

	out := query.index["node"].Out
	require.NotNil(t, out)
	require.False(t, out.accept(nil))
	require.True(t, out.accept(&nodePtr{ID: "p1"}))
	require.True(t, out.accept(nodeVal{ID: "v1"}))
	require.False(t, out.accept("nope"))

	ec := &opTestEC{op: &graphql.OperationContext{
		ResolverMiddleware: func(ctx context.Context, next graphql.Resolver) (any, error) {
			return next(ctx)
		},
	}}
	ctx := graphql.WithOperationContext(responseCtx(), ec.op)
	sel := ast.SelectionSet{&ast.Field{Name: "id", Alias: "id"}}

	require.JSONEq(t, `{"id":"p1"}`, render(out.marshal(ctx, ec, sel, &nodePtr{ID: "p1"})))
	require.JSONEq(t, `{"id":"v1"}`, render(out.marshal(ctx, ec, sel, nodeVal{ID: "v1"})))
	require.Equal(t, `null`, render(out.marshal(ctx, ec, sel, (*nodePtr)(nil))))
	require.Equal(t, `null`, render(out.marshal(ctx, ec, sel, nil)))
	require.Equal(t, `"raw"`, render(out.marshal(ctx, ec, sel, nodeRaw{})))
	require.Panics(t, func() { out.marshal(ctx, ec, sel, nodeBad{}) })

	listOut := query.index["nodes"].Out
	require.NotNil(t, listOut)
	require.JSONEq(
		t,
		`[{"id":"p1"},{"id":"v1"}]`,
		render(listOut.marshal(ctx, ec, sel, []testNode{&nodePtr{ID: "p1"}, nodeVal{ID: "v1"}})),
	)

	// RegisterInterface custom callback path.
	s2 := NewSchema[*opTestEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
interface Node { id: ID! }
type Query { node: Node }
`}))
	var q2 Object[*opTestEC]
	q2.InitSparse(s2, "Query", nil, nil, nil)
	InitTables(s2, []Table[*opTestEC]{{
		Name: "Node",
		Zero: (*testNode)(nil),
		Interface: func(
			_ context.Context, _ *opTestEC, _ ast.SelectionSet, _ any,
		) graphql.Marshaler {
			return graphql.MarshalString("custom")
		},
	}})
	s2.Link()
	require.Equal(
		t,
		`"custom"`,
		render(q2.index["node"].Out.marshal(ctx, ec, sel, &nodePtr{ID: "p1"})),
	)
}
