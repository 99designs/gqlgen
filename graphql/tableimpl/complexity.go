package tableimpl

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The complexity of a field is computed with the function that the ComplexityRoot of the
// executable schema holds for it. Those of the fields without arguments all take the
// complexity of the children alone, so ComplexitiesOf reads them from the ComplexityRoot
// once for each executable schema, by the names that SetComplexity gives, rather than
// generated code reading each of them in a case of its own: what the compiler spends on
// the package grows with the code generated for every field of the schema. Generated code
// keeps a function per object type for the fields with arguments, whose functions take
// them unmarshaled into their Go types.

// ComplexityOf computes the complexity of the field of an object type called field, one with
// arguments or whose function ComplexitiesOf cannot read, given the complexity of its
// children, with the function of the ComplexityRoot set for the field.
// It reports false when no function is set, or when the arguments that the function takes
// do not unmarshal. Generated code declares one per object type that has such fields, a
// function that switches on the name, and sets it with Object.SetComplexity.
type ComplexityOf[EC Context] func(ec EC, field string, childComplexity int, args FieldArgs[EC]) (int, bool)

// FieldArgs unmarshals the arguments of a field whose complexity is computed, with ParseIf.
type FieldArgs[EC Context] struct {
	ctx     context.Context
	ec      EC
	field   *field[EC]
	rawArgs map[string]any
}

// ParseIf unmarshals the arguments into a map that holds a value of the argument's Go type
// for every argument of the field, absent ones included, when set, which tells whether the
// function of the field in the ComplexityRoot is set. It reports false when set is false,
// without unmarshaling the arguments, as the functions mode leaves alone those of the
// fields that have no function, and when the arguments do not unmarshal.
func (a FieldArgs[EC]) ParseIf(set bool) (map[string]any, bool) {
	if !set {
		return nil, false
	}
	args, err := parseArgs(a.ctx, a.ec, a.field.args, a.rawArgs, true)
	return args, err == nil
}

// Complexity returns what f computes from the complexity of the children of a field
// without arguments, and false when f, the function of the ComplexityRoot set for the
// field, is nil. A ComplexityOf computes it so for the fields without arguments whose
// functions ComplexitiesOf cannot read, as the fields of the ComplexityRoot that hold them
// are not exported.
func Complexity(f func(childComplexity int) int, childComplexity int) (int, bool) {
	if f == nil {
		return 0, false
	}
	return f(childComplexity), true
}

// ComplexityName names the field of the ComplexityRoot that holds the function of a field.
type ComplexityName struct {
	Field, Func string
}

// SetComplexity sets how the complexity of the fields of the object is computed. root
// names the field of the ComplexityRoot that holds the functions of the fields of the
// object, and names name those of the fields that LinkComplexity does not find by their
// names. c computes the complexity of the fields that it cannot call the functions of, and is
// nil when the object has none. Generated code calls it
// after Init and before Link, which registers the objects that have it, for the object
// types whose fields have functions in the ComplexityRoot.
func (o *Object[EC]) SetComplexity(root string, names []ComplexityName, c ComplexityOf[EC]) {
	o.complexityRoot, o.complexityNames, o.complexity = root, names, c
}

type complexityEntry struct {
	fn    func(childComplexity int) int
	argFn reflect.Value
}

type complexityType struct {
	hasCustom  bool
	singleName string
	single     complexityEntry
	fields     map[string]complexityEntry
}

// Complexities holds the non-nil functions that a ComplexityRoot holds for the fields
// without arguments (and any non-nil functions for fields with arguments handled via
// reflection), indexed by type name so types without configured complexity functions
// miss on a single string map lookup.
type Complexities struct {
	init   bool
	byType map[string]complexityType
}

// complexityFields locates the functions that ComplexitiesOf reads in a ComplexityRoot of
// type typ: the index of the field that holds those of each object of complexityObjects,
// and the indexes of the functions in it by the index of the field in the table, with -1
// for the fields whose functions are not read. count is the number of no-arg indexes.
type complexityFields struct {
	typ       reflect.Type
	objects   []int
	fields    [][]int
	argFields [][]int
	count     int
}

func ucFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func newNegSlice(n int) []int {
	res := make([]int, n)
	for i := range res {
		res[i] = -1
	}
	return res
}

// locateComplexityFields returns the complexityFields of the ComplexityRoot type typ,
// finding the fields that SetComplexity names, and the others by their names, regardless of
// case when no field has the exact name. It panics when typ
// does not have the fields that SetComplexity explicitly names, which means that the code
// was generated wrong.
func (s *Schema[EC]) locateComplexityFields(typ reflect.Type) complexityFields {
	complexityFuncType := reflect.TypeFor[func(int) int]()
	intType := reflect.TypeFor[int]()
	isArgFunc := func(ft reflect.Type, f *field[EC], root string) bool {
		nArgs := len(f.args)
		valid := ft.Kind() == reflect.Func &&
			ft.NumIn() == 1+nArgs &&
			ft.NumOut() == 1 &&
			ft.In(0) == intType &&
			ft.Out(0) == intType
		if !valid {
			return false
		}
		for k, a := range f.args {
			if t := a.typ.goType; !t.AssignableTo(ft.In(k + 1)) {
				panic(
					fmt.Sprintf(
						"tableimpl:unexpected type %s for %s.%s argument %s (want %s)",
						t,
						root,
						f.Name,
						a.name,
						ft.In(k+1),
					),
				)
			}
		}
		return true
	}
	index := func(t reflect.Type, name, path string) int {
		f, ok := t.FieldByName(name)
		if !ok || len(f.Index) != 1 {
			panic("tableimpl:the ComplexityRoot has no field " + strconv.Quote(path))
		}
		return f.Index[0]
	}
	l := complexityFields{
		typ:       typ,
		objects:   make([]int, len(s.complexityObjects)),
		fields:    make([][]int, len(s.complexityObjects)),
		argFields: make([][]int, len(s.complexityObjects)),
	}
	for i, o := range s.complexityObjects {
		rootName := o.complexityRoot
		explicit := rootName != ""
		if !explicit {
			rootName = ucFirst(o.Name)
		}
		of, ok := typ.FieldByName(rootName)
		if !ok || len(of.Index) != 1 {
			if explicit {
				panic("tableimpl:the ComplexityRoot has no field " + strconv.Quote(rootName))
			}
			// Generated roots may omit objects without complexity functions.
			l.objects[i] = -1
			continue
		}
		l.objects[i] = of.Index[0]
		ot := typ.Field(l.objects[i]).Type
		if !of.IsExported() || ot.Kind() != reflect.Struct {
			if explicit && len(o.complexityNames) > 0 {
				panic("tableimpl:the ComplexityRoot has no struct " + strconv.Quote(rootName))
			}
			l.objects[i] = -1
			continue
		}
		named := make(map[string]int, len(o.complexityNames))
		for _, name := range o.complexityNames {
			if o.index[name.Field] == nil {
				panic("tableimpl:type " + o.Name + " has no field " + name.Field)
			}
			named[name.Field] = index(ot, name.Func, rootName+"."+name.Func)
		}
		byName, byLower := map[string]int{}, map[string]int{}
		for k := range ot.NumField() {
			sf := ot.Field(k)
			if sf.IsExported() && sf.Type.Kind() == reflect.Func {
				byName[sf.Name] = k
				byLower[strings.ToLower(sf.Name)] = k
			}
		}
		fields := newNegSlice(len(o.fields))
		var argFields []int
		for j := range o.fields {
			f := &o.fields[j]
			idx, ok := named[f.Name]
			if !ok {
				idx, ok = byName[ucFirst(f.Name)]
			}
			if !ok {
				idx, ok = byLower[strings.ToLower(f.Name)]
			}
			if !ok || repeatsArg(f.args) {
				continue
			}
			ft := ot.Field(idx).Type
			if len(f.args) == 0 && ft == complexityFuncType {
				fields[j] = idx
			} else if len(f.args) > 0 && isArgFunc(ft, f, rootName) {
				if argFields == nil {
					argFields = newNegSlice(len(o.fields))
				}
				argFields[j] = idx
			}
		}
		l.fields[i] = fields
		l.argFields[i] = argFields
		l.count += len(fields)
	}
	return l
}

// repeatsArg reports whether an argument comes twice, as one that a method takes in two
// parameters does. The ComplexityOf of the object unmarshals those of such a field.
func repeatsArg[EC Context](args []arg[EC]) bool {
	for i, a := range args {
		if slices.ContainsFunc(args[:i], func(b arg[EC]) bool { return a.name == b.name }) {
			return true
		}
	}
	return false
}

// ComplexitiesOf reads the configured functions once per executable schema,
// when it first computes complexity. All executable schemas share the field
// indices that LinkComplexity checked at startup.
func (s *Schema[EC]) ComplexitiesOf(root any) Complexities {
	r := reflect.ValueOf(root).Elem()
	s.LinkComplexity(r.Type())
	l := &s.complexityFields
	if r.Type() != l.typ {
		panic("tableimpl:ComplexitiesOf was called with a " + r.Type().String() +
			" after a " + l.typ.String())
	}
	c := Complexities{init: true}
	addEntry := func(ct *complexityType, name string, entry complexityEntry) {
		if ct.singleName == "" && ct.fields == nil {
			ct.singleName = name
			ct.single = entry
			return
		}
		if ct.fields == nil {
			ct.fields = map[string]complexityEntry{ct.singleName: ct.single}
			ct.singleName = ""
			ct.single = complexityEntry{}
		}
		ct.fields[name] = entry
	}
	for i, oi := range l.objects {
		o := s.complexityObjects[i]
		var ct complexityType
		hasAny := false
		if o.complexity != nil {
			ct.hasCustom = true
			hasAny = true
		}
		if oi >= 0 {
			of := r.Field(oi)
			for j, fi := range l.fields[i] {
				if fi >= 0 {
					if fn := of.Field(fi).Interface().(func(int) int); fn != nil {
						addEntry(&ct, o.fields[j].Name, complexityEntry{fn: fn})
						hasAny = true
					}
				}
			}
			if af := l.argFields[i]; len(af) > 0 {
				for j, fi := range af {
					if fi >= 0 {
						if fv := of.Field(fi); !fv.IsNil() {
							addEntry(&ct, o.fields[j].Name, complexityEntry{argFn: fv})
							hasAny = true
						}
					}
				}
			}
		}
		if hasAny {
			if c.byType == nil {
				c.byType = make(map[string]complexityType)
			}
			c.byType[o.Name] = ct
		}
	}
	return c
}

// Complexity computes the complexity of the field called field of the object type called
// typeName, as the Complexity of a graphql.ExecutableSchema does, with the functions of
// the ComplexityRoot that c holds and those that the function set with SetComplexity
// reads: it reports false when the type has no such field or the ComplexityRoot has no
// function set for it.
func (s *Schema[EC]) Complexity(
	ctx context.Context,
	ec EC,
	c Complexities,
	typeName, field string,
	childComplexity int,
	rawArgs map[string]any,
) (int, bool) {
	if c.init {
		if len(c.byType) == 0 {
			return 0, false
		}
		ct, ok := c.byType[typeName]
		if !ok {
			return 0, false
		}
		var entry complexityEntry
		if ct.fields != nil {
			entry = ct.fields[field]
		} else if field == ct.singleName {
			entry = ct.single
		}
		if entry.fn != nil {
			return entry.fn(childComplexity), true
		}
		if entry.argFn.IsValid() {
			return s.callArgComplexity(
				ctx,
				ec,
				typeName,
				field,
				childComplexity,
				rawArgs,
				entry.argFn,
			)
		}
		if !ct.hasCustom {
			return 0, false
		}
	}
	o := s.objects[typeName]
	if o == nil || o.complexity == nil {
		return 0, false
	}
	f := o.index[field]
	if f == nil {
		return 0, false
	}
	return o.complexity(ec, f.Name, childComplexity, FieldArgs[EC]{ctx, ec, f, rawArgs})
}

func (s *Schema[EC]) callArgComplexity(
	ctx context.Context,
	ec EC,
	typeName, field string,
	childComplexity int,
	rawArgs map[string]any,
	fv reflect.Value,
) (int, bool) {
	o := s.objects[typeName]
	if o == nil {
		return 0, false
	}
	f := o.index[field]
	if f == nil {
		return 0, false
	}
	args, err := parseArgs(ctx, ec, f.args, rawArgs, true)
	if err != nil {
		return 0, false
	}
	ft := fv.Type()
	var stack [8]reflect.Value
	var in []reflect.Value
	if n := 1 + len(f.args); n <= len(stack) {
		in = stack[:n]
	} else {
		in = make([]reflect.Value, n)
	}
	in[0] = reflect.ValueOf(childComplexity)
	for k, a := range f.args {
		v := args[a.name]
		if v == nil {
			in[k+1] = reflect.Zero(ft.In(k + 1))
		} else {
			in[k+1] = reflect.ValueOf(v)
		}
	}
	return int(fv.Call(in)[0].Int()), true
}

// LinkComplexity checks the generated root once, without reading per-schema functions.
func (s *Schema[EC]) LinkComplexity(typ reflect.Type) {
	s.complexityFieldsOnce.Do(func() { s.complexityFields = s.locateComplexityFields(typ) })
}
