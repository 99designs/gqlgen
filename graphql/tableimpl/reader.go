package tableimpl

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/99designs/gqlgen/graphql"
)

// linkReader uses typed accessors to avoid copying addressable fields into
// new allocations for values such as booleans and small integers. Match the
// exact type so a named scalar keeps its methods and dynamic type.
func linkReader(t reflect.Type) func(reflect.Value) any {
	switch t {
	case reflect.TypeFor[bool]():
		return func(v reflect.Value) any { return v.Bool() }
	case reflect.TypeFor[int]():
		return func(v reflect.Value) any { return int(v.Int()) }
	case reflect.TypeFor[int8]():
		return func(v reflect.Value) any { return int8(v.Int()) }
	case reflect.TypeFor[int16]():
		return func(v reflect.Value) any { return int16(v.Int()) }
	case reflect.TypeFor[int32]():
		return func(v reflect.Value) any { return int32(v.Int()) }
	case reflect.TypeFor[int64]():
		return func(v reflect.Value) any { return v.Int() }
	case reflect.TypeFor[uint]():
		return func(v reflect.Value) any { return uint(v.Uint()) }
	case reflect.TypeFor[uint8]():
		return func(v reflect.Value) any { return uint8(v.Uint()) }
	case reflect.TypeFor[uint16]():
		return func(v reflect.Value) any { return uint16(v.Uint()) }
	case reflect.TypeFor[uint32]():
		return func(v reflect.Value) any { return uint32(v.Uint()) }
	case reflect.TypeFor[uint64]():
		return func(v reflect.Value) any { return v.Uint() }
	case reflect.TypeFor[uintptr]():
		return func(v reflect.Value) any { return uintptr(v.Uint()) }
	case reflect.TypeFor[float32]():
		return func(v reflect.Value) any { return float32(v.Float()) }
	case reflect.TypeFor[float64]():
		return func(v reflect.Value) any { return v.Float() }
	case reflect.TypeFor[complex64]():
		return func(v reflect.Value) any { return complex64(v.Complex()) }
	case reflect.TypeFor[complex128]():
		return func(v reflect.Value) any { return v.Complex() }
	case reflect.TypeFor[string]():
		return func(v reflect.Value) any { return v.String() }
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Chan, reflect.Func, reflect.Interface,
		reflect.UnsafePointer, reflect.Struct, reflect.Array:
		return reflect.Value.Interface
	}
	// Interface allocates a copy of the value, which the conversion of the generated code
	// does not for the zero value, such as a nil slice.
	zero := reflect.Zero(t).Interface()
	return func(v reflect.Value) any {
		if v.IsZero() {
			return zero
		}
		return v.Interface()
	}
}

// structSlots holds the positions of the exported fields of a struct by their names in lower
// case, by which Link finds the fields of an object once, before serving requests. The
// position is -1 for a name that several fields have.
type structSlots struct {
	typ    reflect.Type
	byName map[string]int
}

func newStructSlots(t reflect.Type) *structSlots {
	s := &structSlots{t, make(map[string]int, t.NumField())}
	for i := range t.NumField() {
		if sf := t.Field(i); sf.IsExported() {
			name := strings.ToLower(sf.Name)
			if _, ok := s.byName[name]; ok {
				i = -1
			}
			s.byName[name] = i
		}
	}
	return s
}

// reader returns the reader of the field called name of the object called object.
func (s *structSlots) reader(object, name string) structReader {
	slot, ok := s.byName[strings.ToLower(name)]
	if !ok {
		panic(fmt.Sprintf("tableimpl:missing Go field for %s.%s in %s", object, name, s.typ))
	}
	if slot < 0 {
		panic(fmt.Sprintf("tableimpl:ambiguous Go field for %s.%s in %s", object, name, s.typ))
	}
	return structReader{slot: slot, read: linkReader(s.typ.Field(slot).Type)}
}

type structReader struct {
	slot int
	read func(reflect.Value) any
}

func (r *structReader) value(obj any) any {
	return r.read(reflect.ValueOf(obj).Elem().Field(r.slot))
}

// A linked field needs neither the execution context nor arguments. Keep
// both out of the closure passed to middleware for every list element.
func (r *structReader) resolver(ctx *context.Context, obj any) graphql.Resolver {
	return func(rctx context.Context) (any, error) {
		*ctx = rctx
		return r.value(obj), nil
	}
}
