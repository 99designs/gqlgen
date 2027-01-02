package tableimpl

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

type testEC struct{}

func (*testEC) OpCtx() *graphql.OperationContext { return nil }

func (*testEC) AddDeferred(int32) {}

func (*testEC) ProcessDeferredGroup(graphql.DeferredGroup) {}

func (*testEC) FilterDeferredUnder(context.Context) {}

type point struct {
	X, Y int
	Note *string
}

func unmarshalInt(_ context.Context, _ *testEC, v any) (int, error) {
	i, ok := v.(int)
	if !ok {
		return 0, errors.New("not an int")
	}
	return i, nil
}

func unmarshalString(_ context.Context, _ *testEC, v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, errors.New("not a string")
	}
	return &s, nil
}

var (
	inInt    = InOf(unmarshalInt)
	inString = InOf(unmarshalString)
)

func pointInput() *Input[*testEC] {
	return &Input[*testEC]{
		Name: "Point",
		Type: reflect.TypeFor[point](),
		Set: func(it any, field string, v any) error {
			p := it.(*point)
			switch field {
			case "x":
				p.X, _ = v.(int)
			case "y":
				p.Y, _ = v.(int)
			case "note":
				p.Note, _ = v.(*string)
			}
			return nil
		},
		fields: []inputField[*testEC]{
			{InputField: InputField[*testEC]{Name: "x", In: inInt.In}},
			{InputField: InputField[*testEC]{Name: "y", In: inInt.In}, defaultValue: 7},
			{InputField: InputField[*testEC]{Name: "note", In: inString.In}},
		},
	}
}

func TestInputUnmarshal(t *testing.T) {
	ctx := context.Background()
	in := pointInput()

	p, err := InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, point{X: 1, Y: 7}, p)

	p, err = InputValue[*testEC, point](ctx, nil, in, nil)
	require.NoError(t, err)
	require.Equal(t, point{}, p)

	pp, err := InputPointer[*testEC, point](ctx, nil, in, map[string]any{"x": 2, "y": 3})
	require.NoError(t, err)
	require.Equal(t, &point{X: 2, Y: 3}, pp)

	_, err = InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": "one"})
	require.EqualError(t, err, "not an int")
}

// The index of input unmarshalers unmarshals the inputs of the tables as InputValue and
// InputPointer do, into either shape of target.
func TestInputUnmarshalers(t *testing.T) {
	s := NewSchema[*testEC](nil)
	value, pointer := pointInput(), pointInput()
	pointer.Name, pointer.Pointer = "PointPointer", true
	s.inputs[value.Name], s.inputs[pointer.Name] = value, pointer
	ctx := graphql.WithInputUnmarshalerIndex(
		context.Background(),
		graphql.NewInputUnmarshalerIndex(s.InputUnmarshalers(nil)...),
	)
	unmarshal := func(name string, raw, v any) error {
		return graphql.UnmarshalNamedInputFromContext(ctx, name, raw, v)
	}
	x := func(x int) map[string]any { return map[string]any{"x": x} }

	for _, name := range []string{"Point", "PointPointer"} {
		t.Run(name, func(t *testing.T) {
			var p point
			require.NoError(t, unmarshal(name, x(4), &p))
			require.Equal(t, point{X: 4, Y: 7}, p)

			var pp *point
			require.NoError(t, unmarshal(name, nil, &pp))
			require.Equal(t, &point{}, pp)

			require.EqualError(t, unmarshal(name, map[string]any{"x": "one"}, &p), "not an int")
		})
	}

	value.directives = returning(point{X: 9}, nil)
	var p point
	require.NoError(t, unmarshal("Point", x(1), &p))
	require.Equal(t, point{X: 9}, p)

	// With pointers a directive may replace the input with nil.
	pointer.directives = returning((*point)(nil), nil)
	pp := &point{X: 1}
	require.NoError(t, unmarshal("PointPointer", x(1), &pp))
	require.Nil(t, pp)

	const wrong = "input: unexpected type %s from INPUT_OBJECT directive, should be %s"
	value.directives = returning(&point{}, nil)
	require.EqualError(
		t,
		unmarshal("Point", x(1), &p),
		fmt.Sprintf(wrong, "*tableimpl.point", "tableimpl.point"),
	)
	pointer.directives = returning(point{}, nil)
	require.EqualError(
		t,
		unmarshal("PointPointer", x(1), &p),
		fmt.Sprintf(wrong, "tableimpl.point", "*tableimpl.point"),
	)
}

// InputIn unmarshals an input by value as UnmarshalInput does, and Link completes the
// rest of the In from the Go type of the input.
func TestInputIn(t *testing.T) {
	ctx := context.Background()
	s := NewSchema[*testEC](nil)
	in := pointInput()
	res := InputIn(s, in)
	s.Link()

	require.Equal(t, point{}, res.zero)
	require.Equal(t, "github.com/99designs/gqlgen/graphql/tableimpl.point", typeString(res.goType))
	require.False(t, res.nilable)
	require.True(t, res.accept(point{}))
	require.False(t, res.accept(&point{}))
	require.False(t, res.accept(nil))

	v, err := res.unmarshal(ctx, nil, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, point{X: 1, Y: 7}, v)
	_, err = res.unmarshal(ctx, nil, map[string]any{"x": "one"})
	require.EqualError(t, err, "input: not an int")

	in.directives = returning(point{X: 9}, nil)
	v, err = res.unmarshal(ctx, nil, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, point{X: 9}, v)
}

func TestInputFieldDirectives(t *testing.T) {
	ctx := graphql.WithPathContext(context.Background(), graphql.NewPathWithField("arg"))
	in := pointInput()

	in.fields[2].directives = returning(nil, nil)
	in.fields[2].nilOK = true
	p, err := InputValue[*testEC, point](ctx, nil, in, map[string]any{"note": "dropped"})
	require.NoError(t, err)
	require.Nil(t, p.Note)

	in.fields[0].directives = returning(nil, nil)
	_, err = InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.EqualError(t, err, "input: arg.x unexpected type <nil> from directive, should be int")

	in.fields[0].directives = returning("one", nil)
	_, err = InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.EqualError(t, err, "input: arg.x unexpected type string from directive, should be int")
	// The tables may give the Go type that errors name, as the generated package writes it.
	in.fields[0].GoType = "github.com/x/app.Count"
	_, err = InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.EqualError(t, err,
		"input: arg.x unexpected type string from directive, should be github.com/x/app.Count")
	in.fields[0].GoType = ""

	in.fields[0].directives = returning(5, nil)
	p, err = InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, 5, p.X)
}

func TestInputObjectDirectives(t *testing.T) {
	ctx := context.Background()
	in := pointInput()
	replace := func(v any) []directive[*testEC] {
		def := &DirectiveDef[*testEC]{
			Name: "replace",
			Call: func(ctx context.Context, ec *testEC, obj any, next graphql.Resolver, args []any) (any, error) {
				require.IsType(t, map[string]any{}, obj)
				got, err := next(ctx)
				if err != nil || v == nil {
					return got, err
				}
				return v, nil
			},
		}
		return []directive[*testEC]{{def: def}}
	}

	in.directives = replace(nil)
	p, err := InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, point{X: 1, Y: 7}, p)
	pp, err := InputPointer[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, &point{X: 1, Y: 7}, pp)

	in.directives = replace(point{X: 9})
	p, err = InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Equal(t, point{X: 9}, p)

	// With pointers a directive may replace the input with nil.
	in.directives = replace((*point)(nil))
	pp, err = InputPointer[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.NoError(t, err)
	require.Nil(t, pp)

	in.directives = replace("wrong")
	_, err = InputValue[*testEC, point](ctx, nil, in, map[string]any{"x": 1})
	require.EqualError(
		t,
		err,
		"input: unexpected type string from INPUT_OBJECT directive, should be tableimpl.point",
	)
}

func TestInputMap(t *testing.T) {
	in := &Input[*testEC]{
		Name:  "Map",
		Type:  reflect.TypeFor[map[string]any](),
		IsMap: true,
		Set:   func(it any, _ string, v any) error { x, _ := v.(int); (*it.(*map[string]any))["x"] = x; return nil },
		fields: []inputField[*testEC]{
			{InputField: InputField[*testEC]{Name: "x", In: inInt.In}},
		},
	}
	m, err := InputValue[*testEC, map[string]any](
		context.Background(),
		nil,
		in,
		map[string]any{"x": 1, "ignored": true},
	)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"x": 1}, m)
}

func TestInputFieldSetByResolver(t *testing.T) {
	in := &Input[*testEC]{
		Name: "Point",
		Type: reflect.TypeFor[point](),
		fields: []inputField[*testEC]{
			{InputField: InputField[*testEC]{
				Name: "x",
				In:   inInt.In,
				SetWith: func(ctx context.Context, ec *testEC, it, v any) error {
					x, _ := v.(int)
					if x < 0 {
						return errors.New("negative")
					}
					it.(*point).X = x * 10
					return nil
				},
			}},
		},
	}
	p, err := InputValue[*testEC, point](context.Background(), nil, in, map[string]any{"x": 2})
	require.NoError(t, err)
	require.Equal(t, 20, p.X)

	_, err = InputValue[*testEC, point](context.Background(), nil, in, map[string]any{"x": -1})
	// The error is on the path of the field, as in the functions mode.
	require.EqualError(t, err, "input: x negative")
}

// The pointer to an input is the value that was unmarshaled, but when a directive replaced
// it, or a resolver that sets a field received it, whose pointer it must not be, as in the
// functions mode.
func TestInputPointerTo(t *testing.T) {
	in := pointInput()
	it := &point{X: 1}
	require.Same(t, it, in.pointerTo(it, nil))
	require.Equal(t, &point{X: 2}, in.pointerTo(it, point{X: 2}))

	in.setWith = true
	got := in.pointerTo(it, nil)
	require.NotSame(t, it, got)
	require.Equal(t, it, got)
}

// returning returns directives that call next and then return v instead of its result.
// onCall, when set, is called with the object the directive receives.
func returning(v any, onCall func(obj any)) []directive[*testEC] {
	def := &DirectiveDef[*testEC]{
		Name: "returning",
		Call: func(ctx context.Context, ec *testEC, obj any, next graphql.Resolver, args []any) (any, error) {
			if onCall != nil {
				onCall(obj)
			}
			if _, err := next(ctx); err != nil {
				return nil, err
			}
			return v, nil
		},
	}
	return []directive[*testEC]{{def: def}}
}

func TestTypeString(t *testing.T) {
	require.Equal(t, "int", typeString(reflect.TypeFor[int]()))
	require.Equal(t, "*string", typeString(reflect.TypeFor[*string]()))
	require.Equal(
		t,
		"[]*github.com/99designs/gqlgen/graphql/tableimpl.point",
		typeString(reflect.TypeFor[[]*point]()),
	)
	require.Equal(t, "map[string]any", typeString(reflect.TypeFor[map[string]any]()))
	require.Equal(
		t,
		"github.com/99designs/gqlgen/graphql.Marshaler",
		typeString(reflect.TypeFor[graphql.Marshaler]()),
	)
}

func TestInputSparseAndReflectStore(t *testing.T) {
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
directive @nilout on INPUT_FIELD_DEFINITION
type Query { ok: Boolean }
input A {
	id: ID!
	name: String @nilout
	tags: [String!]
}
input B {
	count: Int!
}
`}))
	type aModel struct {
		ID   string
		Name *string
		Tags []string
	}
	type bModel struct {
		Count int
	}
	var dir DirectiveDef[*testEC]
	dir.Init(
		s,
		"nilout",
		nil,
		func(context.Context, *testEC, any, graphql.Resolver, []any) (any, error) {
			return nil, nil
		},
		nil,
	)
	var query Object[*testEC]
	query.InitSparse(s, "Query", nil, nil, nil)
	var ins [2]Input[*testEC]
	ins[0].Init(s, Input[*testEC]{Name: "A", Zero: (*aModel)(nil), Sparse: true}, nil)
	ins[1].Init(s, Input[*testEC]{Name: "B", Zero: (*bModel)(nil), Sparse: true}, nil)
	s.Link()

	ctx := context.Background()
	gotA, err := InputValue[*testEC, aModel](ctx, nil, &ins[0], map[string]any{
		"id":   "1",
		"name": "ignored",
		"tags": []any{"x", "y"},
	})
	require.NoError(t, err)
	require.Equal(t, aModel{ID: "1", Name: nil, Tags: []string{"x", "y"}}, gotA)

	gotB, err := InputValue[*testEC, bModel](ctx, nil, &ins[1], map[string]any{"count": 7})
	require.NoError(t, err)
	require.Equal(t, bModel{Count: 7}, gotB)
}

func TestStoreRejectsWrongType(t *testing.T) {
	in := pointInput()
	in.Set = nil
	p := point{X: 7}
	set := func(v any) error { return in.store(t.Context(), nil, &in.fields[0], &p, reflect.ValueOf(&p).Elem(), v) }
	require.EqualError(t, set("bad"), "unexpected type string for Point.x")
	require.Equal(t, 7, p.X)
	require.NoError(t, set(nil))
	require.Zero(t, p.X)
}

func TestDirectInt64Input(t *testing.T) {
	type erpInput struct {
		Amount int64
		IDs    []int64
	}
	s := NewSchema[*testEC](gqlparser.MustLoadSchema(&ast.Source{Input: `
		type Query { ok: Boolean }
		input ErpInput { amount: Int! ids: [Int!] }
	`}))
	s.RegisterIn("Int!", s.Scalars.Int64.InValue.In)
	s.RegisterIn("[Int!]", ListIn(true, s.Scalars.Int64.InValue.Unmarshal))
	var query Object[*testEC]
	query.InitSparse(s, "Query", nil, nil, nil)
	var in Input[*testEC]
	in.Init(s, Input[*testEC]{Name: "ErpInput", Zero: (*erpInput)(nil), Sparse: true}, nil)
	s.Link()

	require.NotNil(t, in.fields[0].setDirect)
	require.NotNil(t, in.fields[1].setDirect)

	got, err := InputValue[*testEC, erpInput](t.Context(), nil, &in, map[string]any{
		"amount": int64(1_000_000_000_000),
		"ids":    []any{int64(100001), int64(100002)},
	})
	require.NoError(t, err)
	require.Equal(t, erpInput{Amount: 1_000_000_000_000, IDs: []int64{100001, 100002}}, got)

	_, err = InputValue[*testEC, erpInput](t.Context(), nil, &in, map[string]any{
		"amount": "bad",
	})
	require.Error(t, err)
}

func TestDirectInputSetterPaths(t *testing.T) {
	ctx := graphql.WithPathContext(context.Background(), graphql.NewPathWithField("outer"))
	s := &Schema[*testEC]{Scalars: newScalars[*testEC]()}
	var obj struct {
		Count   *int
		Note    *string
		Numbers []int
		ID      string
	}
	v := reflect.ValueOf(&obj).Elem()
	for i, c := range []struct {
		name    string
		gqlType *ast.Type
		typ     *In[*testEC]
		raw     any
		bad     any
		path    string
	}{
		{"count", ast.NamedType("Int", nil), s.Scalars.Int.InPtr.In, 3, "bad", "outer.count"},
		{"note", ast.NamedType("String", nil), s.Scalars.String.InPtr.In, "ok", []any{}, "outer.note"},
		{"numbers", ast.ListType(ast.NonNullNamedType("Int", nil), nil), &In[*testEC]{}, []any{1, 2}, []any{1, "bad"}, "outer.numbers[1]"},
		{"id", ast.NonNullNamedType("ID", nil), s.Scalars.ID.InValue.In, "x", []any{}, "outer.id"},
	} {
		set := s.linkDirectInputSetter(c.name, c.gqlType, c.typ, i, v.Field(i).Type(), false)
		require.NotNil(t, set)
		require.NoError(t, set(ctx, v, c.raw))
		err := set(ctx, v, c.bad)
		require.ErrorContains(t, err, c.path)
		if v.Field(i).Kind() == reflect.Pointer {
			require.NotNil(t, v.Field(i).Interface())
			require.NoError(t, set(ctx, v, nil))
			require.Nil(t, v.Field(i).Interface())
		}
	}
}
