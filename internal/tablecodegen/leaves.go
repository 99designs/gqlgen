package tablecodegen

import (
	"go/types"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
)

// tableLeaves returns the Go types that the enums and scalars of the sources are bound to and
// that marshal and unmarshal themselves, by the names of the enums and scalars. The generated
// code registers and checks them whether or not a field uses them. If the first use of a type
// added that code, it would be lost when Git merges a change that removes the only use with
// one that adds another.
//
// Types whose methods have other signatures are left out: an unused one compiles in the
// functions mode.
func tableLeaves(data *codegen.Data) map[string]*config.TypeReference {
	leaves := map[string]*config.TypeReference{}
	if data.Config.Schema == nil {
		return leaves
	}
	binder := data.Config.NewBinder()
	for name, def := range data.Config.Schema.Types {
		if !def.IsLeafType() || def.Position == nil || def.Position.Src == nil ||
			def.Position.Src.BuiltIn || len(data.Config.Models[name].Model) == 0 {
			continue
		}
		ref, err := binder.TypeReference(ast.NonNullNamedType(name, nil), nil)
		if err != nil || !ref.IsMarshaler || !tableMarshalsItself(ref.GO, ref.IsContext) {
			// An unused type may be bound to a Go type that does not exist.
			continue
		}
		leaves[name] = ref
	}
	// The types of the references are those that the fields are compared with, where a
	// package was loaded again since.
	for _, t := range data.ReferencedTypes {
		if leaf := leaves[t.Definition.Name]; leaf != nil && !t.IsSlice() {
			if base := tableBase(t.GO); tableSameType(base, leaf.GO) {
				leaf.GO = base
			}
		}
	}
	return leaves
}

// tableBase returns the type that t points to, or t.
func tableBase(t types.Type) types.Type {
	if p, ok := t.(*types.Pointer); ok {
		return p.Elem()
	}
	return t
}

// tableMarshalsItself reports whether t is a type whose values implement graphql.Marshaler and
// whose pointers implement graphql.Unmarshaler, or the interfaces that take a context.
func tableMarshalsItself(t types.Type, context bool) bool {
	if _, ok := types.Unalias(t).(*types.Named); !ok || types.IsInterface(t) {
		return false
	}
	method := func(t types.Type, name, signature string) bool {
		m := types.NewMethodSet(t).Lookup(nil, name)
		if m == nil {
			return false
		}
		sig := m.Type().(*types.Signature)
		// The names of the parameters are not a part of the type.
		var got strings.Builder
		for v := range sig.Params().Variables() {
			got.WriteString(types.TypeString(types.Unalias(v.Type()), nil) + ",")
		}
		for v := range sig.Results().Variables() {
			got.WriteString(":" + types.TypeString(types.Unalias(v.Type()), nil))
		}
		return got.String() == signature && !sig.Variadic()
	}
	p := types.NewPointer(t)
	if context {
		return method(t, "MarshalGQLContext", "context.Context,io.Writer,:error") &&
			(method(p, "UnmarshalGQLContext", "context.Context,any,:error") ||
				method(p, "UnmarshalGQLContext", "context.Context,interface{},:error"))
	}
	return method(t, "MarshalGQL", "io.Writer,") &&
		(method(p, "UnmarshalGQL", "any,:error") || method(p, "UnmarshalGQL", "interface{},:error"))
}

// isLeaf reports whether t is a reference to the Go type of its enum or scalar in leaves.
func (d *Data) isLeaf(t *config.TypeReference) bool {
	leaf := d.shared.leaves[t.Definition.Name]
	return leaf != nil && types.Identical(tableBase(t.GO), leaf.GO)
}
