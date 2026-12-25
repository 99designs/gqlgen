package tableimpl

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"strconv"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

// Unmarshal converts a raw input value into V. Generated code passes its unmarshal
// functions.
type Unmarshal[EC, V any] func(ctx context.Context, ec EC, v any) (V, error)

// In unmarshals raw input values into one Go type, returned as any. There is one per type
// that arguments and input fields take: generated code builds it with InOf or a
// constructor such as GQLIn or InputIn, or leaves it to Link to derive (see derive.go).
type In[EC any] struct {
	unmarshal func(ctx context.Context, ec EC, v any) (any, error)
	accept    func(v any) bool
	zero      any
	goType    reflect.Type
	// nilable is set when the Go type can be nil, so that a directive may return nil
	// for a value of it.
	nilable bool
}

// InFor is the In of the values of type V, with the Unmarshal of the type, which the
// generated code calls where it unmarshals values of the type itself: for the elements of
// lists, the arguments of the directives of queries, and in the functions it generates
// for the type references the combinators do not cover.
type InFor[EC, V any] struct {
	*In[EC]
	Unmarshal Unmarshal[EC, V]
}

// InOf returns the In of the values that u unmarshals.
//
//go:noinline
func InOf[EC, V any](u Unmarshal[EC, V]) InFor[EC, V] {
	var zero V
	typ := reflect.TypeFor[V]()
	return InFor[EC, V]{In: &In[EC]{
		unmarshal: func(ctx context.Context, ec EC, v any) (any, error) {
			return u(ctx, ec, v)
		},
		accept: func(v any) bool {
			_, ok := v.(V)
			return ok
		},
		zero:    zero,
		goType:  typ,
		nilable: nilable(typ),
	}, Unmarshal: u}
}

// InputIn returns the In of an input object that is unmarshaled by value into the Go
// type of in, for the arguments and input fields of that type. Unlike InOf, it is not
// generic in the Go type, so that the inputs of a schema share it rather than each
// instantiating it: Schema.Link completes the In from the Go type that the table of in
// records, which is why the In is empty until then. Generated code uses it for the inputs
// whose unmarshaler it does not call itself, when a list of its tables refers to the In;
// Link derives the same In for the others. Those it calls use UnmarshalInput.
//
//go:noinline
func InputIn[EC Context](s *Schema[EC], in *Input[EC]) *In[EC] {
	res := &In[EC]{}
	s.inputIns = append(s.inputIns, inputIn[EC]{in: res, input: in})
	return res
}

// InputPtrIn is InputIn for a pointer to the Go type of in, which unmarshals as
// UnmarshalInputPtr does. Nullable references unmarshal null as nil.
//
//go:noinline
func InputPtrIn[EC Context](s *Schema[EC], nullable bool, in *Input[EC]) *In[EC] {
	res := &In[EC]{}
	s.inputIns = append(s.inputIns, inputIn[EC]{
		in:       res,
		input:    in,
		pointer:  true,
		nullable: nullable,
	})
	return res
}

// inputIn is an In that InputIn or InputPtrIn returned, with its input.
type inputIn[EC Context] struct {
	in    *In[EC]
	input *Input[EC]
	// pointer is set for the In of a pointer to the input, and nullable when a null
	// unmarshals to nil.
	pointer, nullable bool
}

// link completes the In from the Go type of the input, as InOf does from the type
// parameter.
func (x inputIn[EC]) link() {
	in, res := x.input, x.in
	t := in.Type
	if !x.pointer {
		res.unmarshal = func(ctx context.Context, ec EC, v any) (any, error) {
			it, replacement, err := in.newValue(ctx, ec, v, false)
			if replacement != nil {
				return replacement, nil
			}
			return reflect.ValueOf(it).Elem().Interface(), graphql.ErrorOnPath(ctx, err)
		}
		res.accept = func(v any) bool { return reflect.TypeOf(v) == t }
		res.zero = reflect.Zero(t).Interface()
		res.goType = t
		res.nilable = nilable(t)
		return
	}
	pt := reflect.PointerTo(t)
	zero := reflect.Zero(pt).Interface()
	nullable := x.nullable
	res.unmarshal = func(ctx context.Context, ec EC, v any) (any, error) {
		if nullable && v == nil {
			return zero, nil
		}
		it, replacement, err := in.newValue(ctx, ec, v, false)
		return in.pointerTo(it, replacement), graphql.ErrorOnPath(ctx, err)
	}
	res.accept = func(v any) bool { return reflect.TypeOf(v) == pt }
	res.zero = zero
	res.goType = pt
	res.nilable = true
}

// nilable reports whether a value of t can be nil, as the generator's IsNilable does.
func nilable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Interface, reflect.Slice, reflect.Chan:
		return true
	}
	return false
}

// Input describes how a GraphQL input object is unmarshaled into its Go type.
//
// Generated code builds one Input per input object when it builds its tables, with
// Init; the fields refer to the unmarshalers of the tables, which may refer back to the
// input. What the schema says about the input, such as the defaults and directives of
// its fields, Schema.Link reads from the schema. Every unmarshaler of the input creates
// the Go value from Type and passes it to the fields as a pointer in an any, so that one
// instantiation of the runtime serves every input.
type Input[EC Context] struct {
	Name string
	// GoType is the Go type of the input as the generated package writes it. Errors
	// name it.
	GoType string
	// Type is the Go type of the input, from which its values are created, so that the
	// generated code does not instantiate a function per input.
	Type reflect.Type
	// Zero may be set instead of Type to a nil pointer to the Go type of the input,
	// (*T)(nil), so that generated code does not call reflect.TypeOf.
	Zero any
	// Pointer is set for inputs generated with return_pointers_in_unmarshalinput: the
	// index of input unmarshalers unmarshals them to a pointer, as InputPointer does.
	Pointer bool
	// IsMap is set when the Go type is map[string]any. The map is made before the
	// fields are set.
	IsMap bool
	// Sparse is set when fields passed to Init only list non-default overrides and Link
	// populates all fields in schema order.
	Sparse bool
	// Set stores v, a value of the Go type of the field called field or nil for its zero
	// value, in it, a pointer to the input's Go type. When Set is nil on a struct input,
	// store writes directly into the matching exported struct field via reflect.
	Set func(it any, field string, v any) error

	// fields are processed in this order, which is the order of the schema definition.
	fields []inputField[EC]
	// directives are the INPUT_OBJECT directives, run after all fields are set. They
	// receive the input object as a map, with the defaults of absent fields applied.
	directives []directive[EC]
	// setWith is set when a field has a SetWith, whose resolver receives the value that
	// the field is set on.
	setWith bool
}

// InputField describes how one field of an input object is stored in Go. Generated
// code sets its name and what ties it to Go; Schema.Link reads the rest from the schema
// into inputField.
type InputField[EC Context] struct {
	Name string
	// Decl is the type of the field in the schema when the code was generated, for a field
	// with a SetWith. See Field.Decl.
	Decl string
	// In unmarshals the field.
	In *In[EC]
	// Type is set instead of In when Link derives the In from the type of the field and
	// its Go type, which Type gives as a nil pointer to it.
	Type any
	// SetWith is set for fields that a resolver sets, which the Set of the input does
	// not store.
	SetWith func(ctx context.Context, ec EC, it, v any) error
	// GoType is the Go type of the field that errors name, as the generated package
	// writes it, where the runtime would write it otherwise. See Arg.GoType.
	GoType string
}

type inputField[EC Context] struct {
	InputField[EC]

	// structField is the index of the Go struct field in Input.Type when Set is nil.
	structField int
	// setDirect unmarshals and stores common built-in scalar/slice fields directly into
	// elem without boxing the unmarshaled value into any.
	setDirect func(ctx context.Context, elem reflect.Value, raw any) error
	// defaultValue is the default value from the schema, applied when the field is
	// absent. A nil defaultValue means the field has no default.
	defaultValue any
	// directives are the directives declared on the field. They receive the raw input
	// object.
	directives []directive[EC]
	// nilOK is set when a directive may return nil for the field, which is when the
	// field's Go type can be nil: the nil then sets the field to its zero value, or is
	// passed as a nil of that type to the resolver that sets the field, as the functions
	// mode does.
	nilOK bool
}

// Init sets the input to def, with fields, and registers it with s. Generated code
// calls it once, when it builds the tables of its package.
//
//go:noinline
func (in *Input[EC]) Init(s *Schema[EC], def Input[EC], fields []InputField[EC]) {
	if def.Type == nil && def.Zero != nil {
		t, ok := goType(def.Zero)
		if !ok {
			panic(notGoType("input "+def.Name, def.Zero))
		}
		def.Type = t
	}
	if def.GoType == "" && def.Type != nil {
		def.GoType = def.Type.String()
	}
	*in = def
	if !def.Pointer && !def.IsMap && def.Type != nil {
		s.defaultTypes[def.Name] = def.Type
	}
	var fs []inputField[EC]
	if len(fields) > 0 {
		fs = make([]inputField[EC], len(fields))
		for i := range fields {
			fs[i] = inputField[EC]{InputField: fields[i]}
		}
	}
	in.fields = fs
	if _, ok := s.inputs[def.Name]; ok {
		panic("tableimpl:input " + strconv.Quote(def.Name) + " registered twice")
	}
	s.inputs[def.Name] = in
}

// link reads what the tables leave to the schema: see Schema.Link.
func (in *Input[EC]) link(s *Schema[EC], name string) {
	def := s.definition(name)
	if in.Sparse {
		byName := make(map[string]InputField[EC], len(in.fields))
		for i := range in.fields {
			byName[in.fields[i].Name] = in.fields[i].InputField
		}
		fs := make([]inputField[EC], len(def.Fields))
		for i, fd := range def.Fields {
			f := InputField[EC]{Name: fd.Name}
			if ov, ok := byName[fd.Name]; ok {
				f = ov
				delete(byName, fd.Name)
			}
			fs[i] = inputField[EC]{InputField: f}
		}
		for extra := range byName {
			s.mismatch(fmt.Sprintf("tableimpl:input %s has no field %s", name, extra))
		}
		in.fields = fs
	}
	in.directives = s.applied(def.Directives, "")
	var byLower map[string]int
	if in.Set == nil && !in.IsMap && in.Type != nil && in.Type.Kind() == reflect.Struct {
		byLower = make(map[string]int, in.Type.NumField())
		for k := range in.Type.NumField() {
			sf := in.Type.Field(k)
			if sf.IsExported() {
				key := strings.ToLower(sf.Name)
				if _, exists := byLower[key]; exists {
					byLower[key] = -1
				} else {
					byLower[key] = k
				}
			}
		}
	}
	for i := range in.fields {
		s.linkPart(func() {
			f := &in.fields[i]
			fd := def.Fields.ForName(f.Name)
			if fd == nil {
				panic(fmt.Sprintf("tableimpl:input %s has no field %s", name, f.Name))
			}
			s.checkDecl(name+"."+f.Name, f.Decl, fd)
			if fd.DefaultValue != nil {
				f.defaultValue = literal(fd.DefaultValue, "the default of "+name+"."+f.Name)
			}
			// The directives of the field's type, such as a scalar, run around the field before
			// its own, as in the functions mode, except those of an input object, which run on
			// the input object itself when it is unmarshaled.
			if typ := s.definition(fd.Type.Name()); typ.Kind != ast.InputObject {
				f.directives = s.applied(typ.Directives, ast.LocationInputFieldDefinition)
			}
			f.directives = append(f.directives, s.applied(fd.Directives, "")...)
			customIn := f.In != nil || f.Type != nil
			if f.In == nil {
				if f.Type != nil {
					t, ok := goType(f.Type)
					if !ok {
						panic(notGoType("input field "+name+"."+f.Name, f.Type))
					}
					f.In = s.derivedIn(fd.Type, t)
				} else if dv := s.defaultIn(fd.Type); dv != nil {
					f.In = dv
				} else {
					panic(notGoType("input field "+name+"."+f.Name, f.Type))
				}
			}
			f.nilOK = f.In.nilable
			in.setWith = in.setWith || f.SetWith != nil
			if f.SetWith == nil && in.Set != nil {
				in.checkSet(f.Name, f.In)
			}
			if f.SetWith == nil && byLower != nil {
				idx, ok := byLower[strings.ToLower(f.Name)]
				if !ok {
					panic(
						fmt.Sprintf("tableimpl:input %s has no struct field for %s", name, f.Name),
					)
				}
				if idx < 0 {
					panic(fmt.Sprintf("tableimpl:ambiguous struct field for %s.%s", name, f.Name))
				}
				fieldType := in.Type.Field(idx).Type
				if t := f.In.goType; !t.AssignableTo(fieldType) {
					panic(fmt.Sprintf("tableimpl:unexpected type %s for %s.%s", t, name, f.Name))
				}
				f.structField = idx
				if len(f.directives) == 0 {
					f.setDirect = s.linkDirectInputSetter(
						f.Name,
						fd.Type,
						f.In,
						idx,
						fieldType,
						customIn,
					)
				}
			}
		})
	}
}

// checkSet panics when the Set of in does not store the values of from in the field called
// name, as when the schema has changed since the code was generated.
func (in *Input[EC]) checkSet(name string, from *In[EC]) {
	it := reflect.New(in.Type)
	if in.IsMap {
		it.Elem().Set(reflect.MakeMap(in.Type))
	}
	set := func() (err error) {
		// A field of an embedded pointer, which is nil here, has no place to store it.
		defer func() { _ = recover() }()
		return in.Set(it.Interface(), name, from.zero)
	}
	if err := set(); err != nil {
		panic(fmt.Sprintf("tableimpl:input %s: %v", in.Name, err))
	}
}

// pointerTo returns a pointer to the value that newValue unmarshaled into it, or to its
// replacement, for an unmarshaler of a pointer to the input. When an INPUT_OBJECT
// directive replaced the value, or a resolver that sets a field received it, the pointer
// points to a copy, as in the functions mode, so that it is not the pointer that the
// resolver holds. Otherwise nothing else holds it, and it is returned as it is.
func (in *Input[EC]) pointerTo(it, replacement any) any {
	if !in.setWith {
		if replacement != nil {
			reflect.ValueOf(it).Elem().Set(reflect.ValueOf(replacement))
		}
		return it
	}
	value := reflect.ValueOf(it).Elem()
	if replacement != nil {
		value = reflect.ValueOf(replacement)
	}
	p := reflect.New(in.Type)
	p.Elem().Set(value)
	return p.Interface()
}

// InputValue unmarshals the raw input object obj into T, the Go type of in.
func InputValue[EC Context, T any](ctx context.Context, ec EC, in *Input[EC], obj any) (T, error) {
	it, replacement, err := in.newValue(ctx, ec, obj, false)
	if replacement != nil {
		return replacement.(T), nil
	}
	return *it.(*T), err
}

// InputPointer is InputValue for inputs generated with
// return_pointers_in_unmarshalinput. An INPUT_OBJECT directive may replace the result
// with another pointer, including a nil one.
func InputPointer[EC Context, T any](
	ctx context.Context,
	ec EC,
	in *Input[EC],
	obj any,
) (*T, error) {
	it, replacement, err := in.newValue(ctx, ec, obj, true)
	if replacement != nil {
		return replacement.(*T), nil
	}
	return it.(*T), err
}

// InputUnmarshalers returns the unmarshalers of the inputs of the tables, bound to ec, for
// the index of input unmarshalers of a request.
func (s *Schema[EC]) InputUnmarshalers(ec EC) []graphql.InputUnmarshaler {
	res := make([]graphql.InputUnmarshaler, 0, len(s.inputs))
	for _, in := range s.inputs {
		goType := in.Type
		if in.Pointer {
			goType = reflect.PointerTo(in.Type)
		}
		res = append(res, graphql.NewUntypedInputUnmarshaler(
			in.Name,
			goType,
			func(ctx context.Context, obj any) (any, error) {
				it, replacement, err := in.newValue(ctx, ec, obj, in.Pointer)
				if replacement != nil {
					return replacement, nil
				}
				if in.Pointer {
					return it, err
				}
				return reflect.ValueOf(it).Elem().Interface(), err
			},
		))
	}
	return res
}

// newValue unmarshals the raw input object obj into a new value of Type, and returns a
// pointer to the value as it. When an INPUT_OBJECT directive replaces the value, it
// returns the replacement, of the Go type of the input, or of a pointer to it when
// pointer is set. A replacement is never nil, but may hold a nil pointer.
//
// It is not generic, so that the unmarshalers of the inputs of a schema share it, and
// the generic functions that call it only convert its results.
func (in *Input[EC]) newValue(
	ctx context.Context,
	ec EC,
	obj any,
	pointer bool,
) (it, replacement any, err error) {
	p := reflect.New(in.Type)
	it = p.Interface()
	want := in.Type
	if pointer {
		want = p.Type()
	}
	res, replaced, err := in.unmarshal(ctx, ec, obj, it, p.Elem(), pointer)
	if err != nil || !replaced {
		return it, nil, err
	}
	if reflect.TypeOf(res) == want {
		return it, res, nil
	}
	should := in.goType(in.Type)
	if pointer {
		should = "*" + should
	}
	return it, nil, graphql.ErrorOnPath(ctx, fmt.Errorf(
		"unexpected type %T from INPUT_OBJECT directive, should be %s",
		res,
		should,
	))
}

// unmarshal sets the fields of it, a pointer to the Go type of in, from the raw input
// object obj. When in has INPUT_OBJECT directives it returns their result, which
// replaces the input, and replaced is true; the directives receive current().
func (in *Input[EC]) unmarshal(
	ctx context.Context,
	ec EC,
	obj, it any,
	elem reflect.Value,
	pointer bool,
) (res any, replaced bool, err error) {
	if obj == nil {
		return nil, false, nil
	}

	src := obj.(map[string]any)
	// The directives receive the raw object with the defaults filled in. It goes to them
	// through calls that make it escape, so it is only made for an input that has them;
	// otherwise each field reads its raw value or default directly.
	var asMap map[string]any
	if len(in.directives) > 0 {
		asMap = make(map[string]any, len(src))
		maps.Copy(asMap, src)
		for i := range in.fields {
			f := &in.fields[i]
			if f.defaultValue == nil {
				continue
			}
			if _, present := asMap[f.Name]; !present {
				asMap[f.Name] = cloneValue(f.defaultValue)
			}
		}
	}

	if in.IsMap {
		*it.(*map[string]any) = make(map[string]any, len(src))
	}

	for i := range in.fields {
		f := &in.fields[i]
		var v any
		var ok bool
		if asMap != nil {
			v, ok = asMap[f.Name]
		} else if v, ok = src[f.Name]; !ok && f.defaultValue != nil {
			v, ok = cloneValue(f.defaultValue), true
		}
		if !ok {
			continue
		}
		if err := in.unmarshalField(ctx, ec, f, obj, it, elem, v); err != nil {
			return nil, false, err
		}
	}

	if len(in.directives) == 0 {
		return nil, false, nil
	}

	var next graphql.Resolver
	var failed failure
	if pointer {
		next = func(context.Context) (any, error) { return it, nil }
		failed = failure{zero: it, onPath: true}
	} else {
		next = func(context.Context) (any, error) { return elem.Interface(), nil }
		failed = failure{zeroNext: next, onPath: true}
	}
	// A directive that cannot run returns the input as it is, as in the functions mode.
	res, err = run(ctx, ec, asMap, in.directives, next, failed)
	if err != nil {
		return nil, false, graphql.ErrorOnPath(ctx, err)
	}
	return res, true, nil
}

// unmarshalField unmarshals the raw value of the field f into it.
func (in *Input[EC]) unmarshalField(
	ctx context.Context,
	ec EC,
	f *inputField[EC],
	obj, it any,
	elem reflect.Value,
	raw any,
) error {
	if f.setDirect != nil {
		return f.setDirect(ctx, elem, raw)
	}
	ctx = graphql.WithPathContext(ctx, graphql.NewPathWithField(f.Name))
	if len(f.directives) == 0 {
		data, err := f.In.unmarshal(ctx, ec, raw)
		if err != nil {
			return err
		}
		return in.store(ctx, ec, f, it, elem, data)
	}

	next := func(ctx context.Context) (any, error) { return f.In.unmarshal(ctx, ec, raw) }
	tmp, err := run(ctx, ec, obj, f.directives, next, failure{zero: f.In.zero})
	if err != nil {
		return graphql.ErrorOnPath(ctx, err)
	}
	if f.In.accept(tmp) || (tmp == nil && f.nilOK) {
		return in.store(ctx, ec, f, it, elem, tmp)
	}
	goType := typeString(f.In.goType)
	if f.GoType != "" {
		goType = f.GoType
	}
	return graphql.ErrorOnPath(ctx, fmt.Errorf(
		"unexpected type %T from directive, should be %s", tmp, goType))
}

// store stores v, the value of the field f, in it (and elem, its dereferenced reflect.Value).
func (in *Input[EC]) store(
	ctx context.Context,
	ec EC,
	f *inputField[EC],
	it any,
	elem reflect.Value,
	v any,
) error {
	if f.SetWith != nil {
		return graphql.ErrorOnPath(ctx, f.SetWith(ctx, ec, it, v))
	}
	if in.Set != nil {
		// In an input bound to a map, the nil that a directive returns is stored as it is,
		// as the functions mode does, not as a nil of the field's Go type.
		if m, ok := it.(*map[string]any); ok && v == nil {
			(*m)[f.Name] = nil
			return nil
		}
		return in.Set(it, f.Name, v)
	}
	fv := elem.Field(f.structField)
	if v == nil {
		fv.SetZero()
	} else if rv := reflect.ValueOf(v); rv.Type() == fv.Type() || rv.Type().AssignableTo(fv.Type()) {
		fv.Set(rv)
	} else {
		return fmt.Errorf("unexpected type %T for %s.%s", v, in.Name, f.Name)
	}
	return nil
}

// goType returns the name of the input's Go type t for errors.
func (in *Input[EC]) goType(t reflect.Type) string {
	if in.GoType != "" {
		return in.GoType
	}
	return t.String()
}

// typeString returns t as go/types writes it, with the full import path of named types,
// which is how the functions mode names types in errors.
func typeString(t reflect.Type) string {
	if t.Name() != "" {
		if t.PkgPath() == "" {
			return t.Name()
		}
		return t.PkgPath() + "." + t.Name()
	}
	switch t.Kind() {
	case reflect.Pointer:
		return "*" + typeString(t.Elem())
	case reflect.Slice:
		return "[]" + typeString(t.Elem())
	case reflect.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), typeString(t.Elem()))
	case reflect.Map:
		return "map[" + typeString(t.Key()) + "]" + typeString(t.Elem())
	case reflect.Interface:
		if t.NumMethod() == 0 {
			return "any"
		}
	}
	return t.String()
}

func inputFieldError(ctx context.Context, name string, err error) error {
	return graphql.ErrorOnPath(graphql.WithPathContext(ctx, graphql.NewPathWithField(name)), err)
}

func nullableInputSetter[T any](
	name string, idx int, decode func(any) (T, error),
) func(context.Context, reflect.Value, any) error {
	return func(ctx context.Context, elem reflect.Value, raw any) error {
		dst := elem.Field(idx).Addr().Interface().(**T)
		if raw == nil {
			*dst = nil
			return nil
		}
		v, err := decode(raw)
		if err != nil {
			return inputFieldError(ctx, name, err)
		}
		*dst = &v
		return nil
	}
}

func scalarInputSetter[T any](
	name string, idx int, decode func(any) (T, error), set func(reflect.Value, T),
) func(context.Context, reflect.Value, any) error {
	return func(ctx context.Context, elem reflect.Value, raw any) error {
		v, err := decode(raw)
		if err != nil {
			return inputFieldError(ctx, name, err)
		}
		set(elem.Field(idx), v)
		return nil
	}
}

func listInputSetter[T any](
	name string, idx int, nullable bool, decode func(any) (T, error),
) func(context.Context, reflect.Value, any) error {
	return func(ctx context.Context, elem reflect.Value, raw any) error {
		dst := elem.Field(idx).Addr().Interface().(*[]T)
		if nullable && raw == nil {
			*dst = nil
			return nil
		}
		values := graphql.CoerceList(raw)
		res := make([]T, len(values))
		for i, value := range values {
			v, err := decode(value)
			if err != nil {
				ctx = graphql.WithPathContext(ctx, graphql.NewPathWithField(name))
				ctx = graphql.WithPathContext(ctx, graphql.NewPathWithIndex(i))
				return graphql.ErrorOnPath(ctx, err)
			}
			res[i] = v
		}
		*dst = res
		return nil
	}
}

// linkDirectInputSetter returns a setter that unmarshals and stores common built-in
// scalar and slice fields directly into elem without boxing the value into any.
func (s *Schema[EC]) linkDirectInputSetter(
	name string,
	gqlType *ast.Type,
	in *In[EC],
	idx int,
	fieldType reflect.Type,
	customIn bool,
) func(ctx context.Context, elem reflect.Value, raw any) error {
	switch {
	case in == s.Scalars.String.InValue.In && fieldType == reflect.TypeFor[string]():
		return scalarInputSetter(name, idx, graphql.UnmarshalString, reflect.Value.SetString)
	case in == s.Scalars.Int.InValue.In && fieldType == reflect.TypeFor[int]():
		return scalarInputSetter(name, idx, graphql.UnmarshalInt, func(dst reflect.Value, v int) {
			dst.SetInt(int64(v))
		})
	case in == s.Scalars.Int64.InValue.In && fieldType == reflect.TypeFor[int64]():
		return scalarInputSetter(name, idx, graphql.UnmarshalInt64, reflect.Value.SetInt)
	case in == s.Scalars.Boolean.InValue.In && fieldType == reflect.TypeFor[bool]():
		return scalarInputSetter(name, idx, graphql.UnmarshalBoolean, reflect.Value.SetBool)
	case in == s.Scalars.ID.InValue.In && fieldType == reflect.TypeFor[string]():
		return scalarInputSetter(name, idx, graphql.UnmarshalID, reflect.Value.SetString)
	case in == s.Scalars.String.InPtr.In && fieldType == reflect.TypeFor[*string]():
		return nullableInputSetter(name, idx, graphql.UnmarshalString)
	case in == s.Scalars.Int.InPtr.In && fieldType == reflect.TypeFor[*int]():
		return nullableInputSetter(name, idx, graphql.UnmarshalInt)
	case in == s.Scalars.Float.InValue.In && fieldType == reflect.TypeFor[float64]():
		return func(ctx context.Context, elem reflect.Value, raw any) error {
			ctx = graphql.WithPathContext(ctx, graphql.NewPathWithField(name))
			v, err := graphql.UnmarshalFloatContext(ctx, raw)
			if err != nil {
				return graphql.ErrorOnPath(ctx, err)
			}
			elem.Field(idx).SetFloat(v)
			return nil
		}
	}

	if customIn || gqlType.Elem == nil || gqlType.Elem.Elem != nil || !gqlType.Elem.NonNull {
		return nil
	}
	switch fieldType {
	case reflect.TypeFor[[]string]():
		if s.defaultIn(gqlType.Elem) == s.Scalars.String.InValue.In {
			return listInputSetter(name, idx, !gqlType.NonNull, graphql.UnmarshalString)
		}
	case reflect.TypeFor[[]int]():
		if s.defaultIn(gqlType.Elem) == s.Scalars.Int.InValue.In {
			return listInputSetter(name, idx, !gqlType.NonNull, graphql.UnmarshalInt)
		}
	case reflect.TypeFor[[]int64]():
		if s.defaultIn(gqlType.Elem) == s.Scalars.Int64.InValue.In {
			return listInputSetter(name, idx, !gqlType.NonNull, graphql.UnmarshalInt64)
		}
	}
	return nil
}

// cloneValue returns a copy of v, a value written in the schema, for one request. The
// unmarshalers of scalars such as Map pass a map or a slice on as it is, so a resolver
// that changes the copy would otherwise change the value for every later request.
func cloneValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		c := make(map[string]any, len(v))
		for k, e := range v {
			c[k] = cloneValue(e)
		}
		return c
	case []any:
		c := make([]any, len(v))
		for i, e := range v {
			c[i] = cloneValue(e)
		}
		return c
	}
	return v
}
