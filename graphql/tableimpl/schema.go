package tableimpl

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

// Schema links the tables of an executable schema to the schema they execute. The tables
// declare what ties the schema to Go: the getter or resolver of a field, the marshaler
// or unmarshaler of a value, the implementation of a directive. What the schema says
// itself, such as the type of a field, the directives applied to it or the default of
// an argument, Link reads from the schema, so that the generated code does not repeat
// it.
//
// Generated code creates one Schema for its package, when the first executable schema is
// created, registers its tables with Init and calls Link once. The executable schemas of
// the package share it.
type Schema[EC Context] struct {
	schema     *ast.Schema
	objects    map[string]*Object[EC]
	inputs     map[string]*Input[EC]
	directives map[string]*DirectiveDef[EC]
	// parts holds what ExtendObject registered, by the name of the object.
	parts map[string][]objectPart[EC]
	// inputIns are the Ins that InputIn returned, which Link completes from the Go types
	// of their inputs.
	inputIns []inputIn[EC]
	// outs and ins hold the Outs and Ins that Link derives, which the type references of
	// the same GraphQL type and Go type share.
	outs map[typeKey]*Out[EC]
	ins  map[typeKey]*In[EC]
	// defaultTypes, defaultOuts, defaultIns and interfaces hold per-type defaults
	// registered before Link so that fields whose Go type matches the schema default do
	// not need to repeat Out, In or Type in every table entry. All are cleared after Link.
	defaultTypes map[string]reflect.Type
	defaultOuts  map[string]*Out[EC]
	defaultIns   map[string]*In[EC]
	interfaces   map[string]func(ctx context.Context, ec EC, sel ast.SelectionSet, v any) graphql.Marshaler
	noChildren   map[string]childFunc
	// complexityObjects are the objects that have functions in the ComplexityRoot, by
	// their index in the Complexities, which Link sets.
	complexityObjects []*Object[EC]
	// complexityFields locates in the ComplexityRoot the functions that ComplexitiesOf
	// reads, which it finds by their names when it is first called.
	complexityFields     complexityFields
	complexityFieldsOnce sync.Once
	linkErrors           []error

	// OmitPanicHandler is set when the generated code was configured not to recover
	// panics in resolvers.
	OmitPanicHandler bool
	// WorkerLimit is passed to graphql.MarshalSliceConcurrently by the Outs of lists
	// that Link derives.
	WorkerLimit int64
	// ArgumentDirectivesWithNull runs the directives of an argument even when the
	// argument is absent, as call_argument_directives_with_null does.
	ArgumentDirectivesWithNull bool
	// Scalars are the marshalers and unmarshalers of the built-in scalars, which the
	// tables refer to.
	Scalars Scalars[EC]
}

// NewSchema returns the Schema that the tables of an executable schema of s register
// with.
func NewSchema[EC Context](s *ast.Schema) *Schema[EC] {
	return &Schema[EC]{
		Scalars:      newScalars[EC](),
		schema:       s,
		objects:      map[string]*Object[EC]{},
		inputs:       map[string]*Input[EC]{},
		directives:   map[string]*DirectiveDef[EC]{},
		parts:        map[string][]objectPart[EC]{},
		outs:         map[typeKey]*Out[EC]{},
		ins:          map[typeKey]*In[EC]{},
		defaultTypes: map[string]reflect.Type{},
		defaultOuts:  map[string]*Out[EC]{},
		defaultIns:   map[string]*In[EC]{},
		interfaces:   map[string]func(ctx context.Context, ec EC, sel ast.SelectionSet, v any) graphql.Marshaler{},
	}
}

// RegisterType registers the default Go type (given as a nil pointer (*T)(nil)) for the
// GraphQL type named name, so that Link can derive Outs and Ins for fields of that type
// without each field repeating Type.
func (s *Schema[EC]) RegisterType(name string, zero any) {
	t, ok := goType(zero)
	if !ok {
		panic(notGoType("type "+name, zero))
	}
	s.defaultTypes[name] = t
}

// RegisterOut registers the default Out for fields whose GraphQL type string is gqlType.
func (s *Schema[EC]) RegisterOut(gqlType string, out *Out[EC]) {
	s.defaultOuts[gqlType] = out
}

// RegisterIn registers the default In for input fields or arguments whose GraphQL type
// string is gqlType.
func (s *Schema[EC]) RegisterIn(gqlType string, in *In[EC]) {
	s.defaultIns[gqlType] = in
}

// RegisterInterface registers the marshaler and default Go type (given as (*I)(nil)) of
// the GraphQL interface or union named name, so that Link can derive Outs for it and its
// lists without generic instantiations per interface type.
func (s *Schema[EC]) RegisterInterface(
	name string,
	zero any,
	m func(ctx context.Context, ec EC, sel ast.SelectionSet, v any) graphql.Marshaler,
) {
	t, ok := goType(zero)
	if !ok {
		panic(notGoType("interface "+name, zero))
	}
	s.interfaces[name] = m
	s.defaultTypes[name] = t
}

// Link reads from the schema what the registered tables leave to it. Generated code
// calls it once every table is registered, as fields refer to the tables of the types
// they return. It panics when a table does not match the schema, which means that the
// code was generated for another schema.
func (s *Schema[EC]) Link() {
	s.linkErrors = []error{}
	s.initIntrospection()
	// The Ins of input objects come first: the arguments and input fields of the others
	// read them.
	for _, x := range s.inputIns {
		x.link()
	}
	// The directives come next: the others need their locations.
	for name, d := range s.directives {
		s.linkPart(func() { d.link(s, name) })
	}
	for name, o := range s.objects {
		s.linkPart(func() { o.link(s, name) })
		if o.complexityRoot != "" || (!strings.HasPrefix(name, "__") && len(o.fields) > 0) {
			o.complexityIndex = len(s.complexityObjects)
			s.complexityObjects = append(s.complexityObjects, o)
		} else {
			o.complexityIndex = -1
		}
	}
	for name := range s.parts {
		if s.objects[name] == nil {
			s.mismatch("tableimpl:ExtendObject of unknown object " + strconv.Quote(name))
		}
	}
	for name, in := range s.inputs {
		s.linkPart(func() { in.link(s, name) })
	}
	if len(s.linkErrors) > 0 {
		slices.SortFunc(
			s.linkErrors,
			func(a, b error) int { return strings.Compare(a.Error(), b.Error()) },
		)
		panic(errors.Join(s.linkErrors...))
	}
	s.linkErrors = nil
	// The fields hold what Link derived, which nothing looks up any more, and nothing
	// reads the schema after Link, which may be one loaded only to link the tables.
	s.outs, s.ins, s.schema, s.parts = nil, nil, nil, nil
	s.defaultTypes, s.defaultOuts, s.defaultIns, s.interfaces, s.noChildren = nil, nil, nil, nil, nil
}

// linkPart isolates independent entries. Only recover explicit table mismatches,
// never runtime faults or panics from user code.
func (s *Schema[EC]) linkPart(link func()) {
	defer func() {
		if v := recover(); v != nil {
			msg, ok := v.(string)
			if !ok || !strings.HasPrefix(msg, "tableimpl:") {
				panic(v)
			}
			s.mismatch(msg)
		}
	}()
	link()
}

func (s *Schema[EC]) mismatch(msg string) {
	if s.linkErrors == nil {
		panic(msg)
	}
	s.linkErrors = append(s.linkErrors, errors.New(msg))
}

func (s *Schema[EC]) definition(name string) *ast.Definition {
	def := s.schema.Types[name]
	if def == nil {
		panic("tableimpl:the schema has no type " + strconv.Quote(name))
	}
	return def
}

func (s *Schema[EC]) noChildFor(typ *ast.Definition) childFunc {
	if fn := s.noChildren[typ.Name]; fn != nil {
		return fn
	}
	var msg string
	if len(typ.Fields) > 0 {
		msg = "FieldContext.Child cannot be called on type " + string(typ.Kind)
	} else {
		msg = "field of type " + typ.Name + " does not have child fields"
	}
	fn := func(context.Context, graphql.CollectedField) (*graphql.FieldContext, error) {
		return nil, errors.New(msg)
	}
	if s.noChildren == nil {
		s.noChildren = make(map[string]childFunc)
	}
	s.noChildren[typ.Name] = fn
	return fn
}

// isRoot reports whether def is a root operation type.
func (s *Schema[EC]) isRoot(def *ast.Definition) bool {
	return def == s.schema.Query || def == s.schema.Mutation || def == s.schema.Subscription
}

// applied returns the directives in dirs that the tables implement, with the argument
// values written in the schema or their defaults. The others are left to the
// generator by skip_runtime, or apply to a place the tables run no directives at.
// For the directives of a type definition, which run around the fields that return the
// type or the input fields of the type, field is the location of those fields,
// FIELD_DEFINITION or INPUT_FIELD_DEFINITION: only those declared on that location, on
// OBJECT or on INPUT_OBJECT run there, as Field.ImplDirectives of the functions mode
// selects them. The caller leaves out the directives of an input object, which run on
// the input object itself. field is empty for the directives applied to the element
// itself.
func (s *Schema[EC]) applied(dirs ast.DirectiveList, field ast.DirectiveLocation) []directive[EC] {
	var res []directive[EC]
	for _, d := range dirs {
		def := s.directives[d.Name]
		if def == nil {
			continue
		}
		if field != "" && !def.declares(field, ast.LocationObject, ast.LocationInputObject) {
			continue
		}
		args := s.literalArgs(def, d)
		res = append(res, directive[EC]{
			def:       def,
			args:      args,
			cloneArgs: cloneArgs(args, s.schema.Directives[def.Name].Arguments),
		})
	}
	return res
}

// cloneArgs reports whether a call of a directive must copy args, the values of its
// arguments declared by decls: see directive.cloneArgs.
func cloneArgs(args map[string]any, decls ast.ArgumentDefinitionList) bool {
	for _, decl := range decls {
		if v, ok := args[decl.Name]; ok && mayAlias(v, decl.Type) {
			return true
		}
	}
	return false
}

// mayAlias reports whether unmarshaling v, a value of type t written in the schema, may
// hand a part of v to the implementation or change it. An input object stores the
// defaults of its absent fields into the map it is given, and a scalar such as Map or
// Any passes a map or a list on as it is. A list of type t is copied element by element
// into a new slice, so a list only aliases when one of its elements does: a list of
// enums or strings, as most directives take, is never copied.
func mayAlias(v any, t *ast.Type) bool {
	switch v := v.(type) {
	case map[string]any:
		return true
	case []any:
		if t.Elem == nil {
			return true
		}
		for _, e := range v {
			if mayAlias(e, t.Elem) {
				return true
			}
		}
	}
	return false
}

// literalArgs returns the argument values of the directive application d, written in
// the schema or defaulted by the declaration of the directive. Arguments with neither
// are absent, and so are those that are null: the functions mode passes nil for them
// without unmarshaling null, which an argument of a non-null type would fail or turn into
// an empty value. An argument written twice, which the validation of the schema lets
// through, takes the last value, as in the functions mode.
func (s *Schema[EC]) literalArgs(def *DirectiveDef[EC], d *ast.Directive) map[string]any {
	var args map[string]any
	for _, decl := range s.schema.Directives[def.Name].Arguments {
		v := decl.DefaultValue
		for _, a := range d.Arguments {
			if a.Name == decl.Name {
				v = a.Value
			}
		}
		if v == nil || v.Kind == ast.NullValue {
			continue
		}
		if args == nil {
			args = map[string]any{}
		}
		args[decl.Name] = literal(v, "argument "+decl.Name+" of @"+def.Name)
	}
	return args
}

// args returns the arguments of the tables, in their order, with what decls, the
// arguments the schema declares, says about them. The tables match the arguments with
// decls by name, as the generated code reads them by name: they may list them in another
// order, but name every argument that decls declares, and no other. One may come twice,
// for a method that takes one argument in two parameters whose names differ in case
// only, which the functions mode unmarshals twice. An argument that is not bound to Go is
// left out.
func (s *Schema[EC]) args(decls ast.ArgumentDefinitionList, table []Arg[EC], of string) []arg[EC] {
	for _, decl := range decls {
		if !slices.ContainsFunc(table, func(a Arg[EC]) bool { return a.Name == decl.Name }) {
			s.mismatch(fmt.Sprintf("tableimpl:the tables have no argument %s of %s", decl.Name, of))
		}
	}
	res := make([]arg[EC], 0, len(table))
	for i, a := range table {
		decl := decls.ForName(a.Name)
		if decl == nil {
			s.mismatch(fmt.Sprintf("tableimpl:%s has no argument %s", of, a.Name))
			continue
		}
		in := a.In
		if a.Default {
			if in = s.defaultIn(decl.Type); in == nil {
				s.mismatch(fmt.Sprintf(
					"tableimpl:no default In for argument %s of %s", decl.Name, of,
				))
				continue
			}
		}
		if in == nil {
			if a.Type == nil {
				continue
			}
			goType, ok := goType(a.Type)
			if !ok {
				s.mismatch(notGoType("argument "+decl.Name+" of "+of, a.Type))
				continue
			}
			in = s.derivedIn(decl.Type, goType)
		}
		res = append(res, arg[EC]{
			name:       decl.Name,
			index:      i,
			typ:        in,
			directives: s.applied(decl.Directives, ""),
			nilOK:      in.nilable,
			withNull:   s.ArgumentDirectivesWithNull,
			goType:     a.GoType,
		})
	}
	return res
}

// literal returns the Go value of a value written in the schema, as the functions mode
// writes it into its generated code: see asGenerated.
func literal(v *ast.Value, of string) any {
	val, err := v.Value(nil)
	if err != nil {
		panic("tableimpl:invalid value of " + of + ": " + err.Error())
	}
	return asGenerated(val)
}

// asGenerated returns v, a value that the parser produced, as the functions mode writes
// the same literal into its generated code: integers are int, not the int64 of the parser,
// and floats keep six decimals, as the generator formats them with %f. -0 is 0, as the
// generated code writes it as a Go constant, which has no negative zero. An integer that
// int cannot hold, on a 32-bit platform, panics, where the functions mode does not compile.
func asGenerated(v any) any {
	switch v := v.(type) {
	case int64:
		if int64(int(v)) != v {
			panic(fmt.Sprintf("tableimpl:the schema holds the integer %d, which overflows int", v))
		}
		return int(v)
	case float64:
		f, err := strconv.ParseFloat(fmt.Sprintf("%f", v), 64)
		if err != nil {
			return v
		}
		if f == 0 {
			return 0.0
		}
		return f
	case []any:
		for i := range v {
			v[i] = asGenerated(v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = asGenerated(v[k])
		}
	}
	return v
}
