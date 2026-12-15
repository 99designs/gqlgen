package code

import (
	"go/types"
	"strconv"
	"strings"
)

// TypeKey returns the identity of t as a string. It is the single definition
// of "the same Go type" for code generation: CompatibleTypes uses it for
// generic type arguments, and templates.TypeIdentifier and the codegen
// type-reference dedupe are built on it.
//
// Ensures:
//   - every type has a key; TypeKey never panics.
//   - two types share a key exactly when they are identical, once aliases
//     are resolved with Unalias at every level.
//   - the key depends on package paths, not on type-checker objects, so a
//     type seen through two package loads, or through a vendor directory,
//     has one key.
//
// The format resembles types.TypeString, but is not guaranteed to stay
// stable. Compare keys, do not parse them.
func TypeKey(t types.Type) string {
	var b strings.Builder
	writeTypeKey(&b, t)
	return b.String()
}

func writeTypeKey(b *strings.Builder, t types.Type) {
	switch t := Unalias(t).(type) {
	case *types.Named:
		if pkg := t.Obj().Pkg(); pkg != nil {
			b.WriteString(NormalizeVendor(pkg.Path()))
			b.WriteByte('.')
		}
		b.WriteString(t.Obj().Name())
		if args := t.TypeArgs(); args.Len() > 0 {
			b.WriteByte('[')
			for i := range args.Len() {
				if i > 0 {
					b.WriteByte(',')
				}
				writeTypeKey(b, args.At(i))
			}
			b.WriteByte(']')
		}
	case *types.Basic:
		// byte and rune are separate *types.Basic values with the kinds of
		// uint8 and int32; the canonical value per kind unifies them.
		b.WriteString(types.Typ[t.Kind()].Name())
	case *types.Pointer:
		b.WriteByte('*')
		writeTypeKey(b, t.Elem())
	case *types.Slice:
		b.WriteString("[]")
		writeTypeKey(b, t.Elem())
	case *types.Array:
		b.WriteString("[" + strconv.FormatInt(t.Len(), 10) + "]")
		writeTypeKey(b, t.Elem())
	case *types.Map:
		b.WriteString("map[")
		writeTypeKey(b, t.Key())
		b.WriteByte(']')
		writeTypeKey(b, t.Elem())
	case *types.Chan:
		switch t.Dir() {
		case types.SendRecv:
			b.WriteString("chan ")
		case types.SendOnly:
			b.WriteString("chan<- ")
		case types.RecvOnly:
			b.WriteString("<-chan ")
		}
		writeTypeKey(b, t.Elem())
	case *types.Struct:
		b.WriteString("struct{")
		for i := range t.NumFields() {
			if i > 0 {
				b.WriteByte(';')
			}
			f := t.Field(i)
			if !f.Embedded() {
				writeObjName(b, f)
				b.WriteByte(' ')
			}
			writeTypeKey(b, f.Type())
			if tag := t.Tag(i); tag != "" {
				b.WriteString(" " + strconv.Quote(tag))
			}
		}
		b.WriteByte('}')
	case *types.Signature:
		b.WriteString("func")
		writeTupleKey(b, t.Params(), t.Variadic())
		writeTupleKey(b, t.Results(), false)
	case *types.Interface:
		if !t.IsMethodSet() {
			// A constraint such as ~int | string: never the type of a value.
			writeTypeString(b, t)
			return
		}
		// The complete method set is sorted and flattens embedded
		// interfaces, so equivalent spellings get one key.
		b.WriteString("interface{")
		for m := range t.Methods() {
			writeObjName(b, m)
			sig := m.Signature()
			writeTupleKey(b, sig.Params(), sig.Variadic())
			writeTupleKey(b, sig.Results(), false)
			b.WriteByte(';')
		}
		b.WriteByte('}')
	default:
		// Type parameters, unions and any kind added to go/types later.
		writeTypeString(b, t)
	}
}

// writeObjName writes the name of a struct field or interface method.
// Unexported names are qualified by package, because struct{x int} declared
// in two packages are two different types.
func writeObjName(b *strings.Builder, obj types.Object) {
	if !obj.Exported() && obj.Pkg() != nil {
		b.WriteString(NormalizeVendor(obj.Pkg().Path()) + ".")
	}
	b.WriteString(obj.Name())
}

func writeTypeString(b *strings.Builder, t types.Type) {
	b.WriteString(types.TypeString(t, func(p *types.Package) string {
		return NormalizeVendor(p.Path())
	}))
}

func writeTupleKey(b *strings.Builder, tuple *types.Tuple, variadic bool) {
	b.WriteByte('(')
	for i := range tuple.Len() {
		if i > 0 {
			b.WriteByte(',')
		}
		if variadic && i == tuple.Len()-1 {
			b.WriteString("...")
		}
		writeTypeKey(b, tuple.At(i).Type())
	}
	b.WriteByte(')')
}
