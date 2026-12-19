package tableimpl

import (
	"context"
	"fmt"
	"reflect"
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

// ComplexityOf computes the complexity of the field at index field of the table of an
// object type, one with arguments or whose function ComplexitiesOf cannot read, given the
// complexity of its children, with the function of the ComplexityRoot set for the field.
// It reports false when no function is set, or when the arguments that the function takes
// do not unmarshal. Generated code declares one per object type that has such fields, a
// function that switches on the index, as a Resolve does, and sets it with
// Object.SetComplexity.
type ComplexityOf[EC Context] func(ec EC, field, childComplexity int, args FieldArgs[EC]) (int, bool)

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

// SetComplexity sets how the complexity of the fields of the object is computed. root
// names the field of the ComplexityRoot that holds the functions of the fields of the
// object, and names name those of the fields without arguments, by the index of the
// field in the table, with "" for the other fields. c computes the complexity of the
// fields with arguments, and is nil when the object has none. Generated code calls it
// after Init and before Link, which registers the objects that have it, for the object
// types whose fields have functions in the ComplexityRoot.
func (o *Object[EC]) SetComplexity(root string, names []string, c ComplexityOf[EC]) {
	if !o.sparse && len(names) > len(o.fields) {
		panic("tableimpl:object " + strconv.Quote(o.Name) + " has complexity names for " +
			strconv.Itoa(len(names)) + " fields but " + strconv.Itoa(len(o.fields)))
	}
	o.complexityRoot, o.complexityNames, o.complexity = root, names, c
}

// Complexities holds the functions that a ComplexityRoot holds for the fields without
// arguments (and any non-nil functions for fields with arguments handled via reflection),
// by the index of the object type among those that have functions and the index of the
// field in its table. A nil function is one that is not set.
type Complexities struct {
	funcs    [][]func(childComplexity int) int
	argFuncs [][]reflect.Value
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
// finding the fields that SetComplexity names, or matching exported fields by
// case-insensitive name when SetComplexity or its names were omitted. It panics when typ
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
		if o.complexityNames != nil {
			fields := newNegSlice(len(o.complexityNames))
			var argFields []int
			for j, name := range o.complexityNames {
				if name == "" {
					continue
				}
				fi := index(ot, name, rootName+"."+name)
				if o.complexity != nil {
					fields[j] = fi
					continue
				}
				ft := ot.Field(fi).Type
				if len(o.fields[j].args) == 0 && ft == complexityFuncType {
					fields[j] = fi
				} else if len(o.fields[j].args) > 0 && isArgFunc(ft, &o.fields[j], rootName) {
					if argFields == nil {
						argFields = newNegSlice(len(o.complexityNames))
					}
					argFields[j] = fi
				}
			}
			l.fields[i] = fields
			l.argFields[i] = argFields
			l.count += len(fields)
			continue
		}
		if !of.IsExported() || ot.Kind() != reflect.Struct {
			l.objects[i] = -1
			continue
		}
		byLower := make(map[string]int, ot.NumField())
		for k := range ot.NumField() {
			sf := ot.Field(k)
			if sf.IsExported() && sf.Type.Kind() == reflect.Func {
				byLower[strings.ToLower(sf.Name)] = k
			}
		}
		fields := newNegSlice(len(o.fields))
		var argFields []int
		for j := range o.fields {
			idx, ok := byLower[strings.ToLower(o.fields[j].Name)]
			if !ok {
				continue
			}
			ft := ot.Field(idx).Type
			if len(o.fields[j].args) == 0 && ft == complexityFuncType {
				fields[j] = idx
			} else if o.complexity == nil && len(o.fields[j].args) > 0 &&
				isArgFunc(ft, &o.fields[j], rootName) {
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
	// The functions of all the objects share one slice.
	all := make([]func(int) int, l.count)
	c := Complexities{funcs: make([][]func(int) int, len(l.objects))}
	for i, oi := range l.objects {
		if oi < 0 {
			continue
		}
		of := r.Field(oi)
		funcs := all[:len(l.fields[i]):len(l.fields[i])]
		all = all[len(funcs):]
		for j, fi := range l.fields[i] {
			if fi >= 0 {
				funcs[j] = of.Field(fi).Interface().(func(int) int)
			}
		}
		c.funcs[i] = funcs
		if af := l.argFields[i]; len(af) > 0 {
			var vals []reflect.Value
			for j, fi := range af {
				if fi >= 0 {
					if fv := of.Field(fi); !fv.IsNil() {
						if vals == nil {
							vals = make([]reflect.Value, len(af))
						}
						vals[j] = fv
					}
				}
			}
			if vals != nil {
				if c.argFuncs == nil {
					c.argFuncs = make([][]reflect.Value, len(l.objects))
				}
				c.argFuncs[i] = vals
			}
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
	o := s.objects[typeName]
	if o == nil {
		return 0, false
	}
	f := o.index[field]
	if f == nil {
		return 0, false
	}
	if o.complexityIndex >= 0 && o.complexityIndex < len(c.funcs) {
		if funcs := c.funcs[o.complexityIndex]; f.index < len(funcs) && funcs[f.index] != nil {
			return funcs[f.index](childComplexity), true
		}
	}
	if o.complexity != nil {
		return o.complexity(ec, f.index, childComplexity, FieldArgs[EC]{ctx, ec, f, rawArgs})
	}
	if o.complexityIndex >= 0 && o.complexityIndex < len(c.argFuncs) {
		if afs := c.argFuncs[o.complexityIndex]; f.index < len(afs) && afs[f.index].IsValid() {
			args, err := parseArgs(ctx, ec, f.args, rawArgs, true)
			if err != nil {
				return 0, false
			}
			fv := afs[f.index]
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
	}
	return 0, false
}

// LinkComplexity checks the generated root once, without reading per-schema functions.
func (s *Schema[EC]) LinkComplexity(typ reflect.Type) {
	s.complexityFieldsOnce.Do(func() { s.complexityFields = s.locateComplexityFields(typ) })
}
