package tablecodegen

import (
	"go/types"
	"maps"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
)

// The runtime builds the tables of the types of introspection, which are the same in
// every schema bound as gqlgen binds them by default: see graphql/tableimpl/introspection.go.
// The generator leaves them out then, with the marshalers and unmarshalers that only they
// use. A schema that binds them otherwise, such as one that binds String to other
// marshalers, which the functions mode passes the values of introspection through, keeps
// them generated.

// introspectionPkg is the package of the Go types of introspection.
const introspectionPkg = "github.com/99designs/gqlgen/graphql/introspection"

// tableIntrospectionFields are the fields of the types of introspection, as the runtime
// builds their tables.
var tableIntrospectionFields = map[string][]string{
	"__Schema": {
		"description", "types", "queryType", "mutationType", "subscriptionType", "directives",
	},
	"__Type": {
		"kind", "name", "description", "specifiedByURL", "fields", "interfaces",
		"possibleTypes", "enumValues", "inputFields", "ofType", "isOneOf",
	},
	"__Field": {
		"name", "description", "args", "type", "isDeprecated", "deprecationReason",
	},
	"__InputValue": {
		"name", "description", "type", "defaultValue", "isDeprecated", "deprecationReason",
	},
	"__EnumValue": {"name", "description", "isDeprecated", "deprecationReason"},
	"__Directive": {"name", "description", "isRepeatable", "locations", "args"},
}

// tableRuntimeIntrospection reports whether the runtime builds the tables of the types of
// introspection of objects: whether each is bound to its Go type of the introspection
// package, has the fields that the runtime builds, and passes their values and arguments
// through the marshalers and unmarshalers of the graphql package, as the runtime does.
func tableRuntimeIntrospection(objects codegen.Objects) bool {
	n := 0
	for _, o := range objects {
		fields, ok := tableIntrospectionFields[o.Name]
		if !ok {
			continue
		}
		if !tableNamed(o.Type, introspectionPkg, strings.TrimPrefix(o.Name, "__")) ||
			len(o.Fields) != len(fields) {
			return false
		}
		for _, f := range o.Fields {
			if !slices.Contains(fields, f.Name) || !tableDefaultBinding(f.TypeReference) {
				return false
			}
			for _, a := range f.Args {
				if !tableDefaultBinding(a.TypeReference) {
					return false
				}
			}
		}
		n++
	}
	return n == len(tableIntrospectionFields)
}

// tableDefaultBinding reports whether t, the type of a field or an argument of a type of
// introspection, is bound as the runtime binds it: a type of introspection, whose own
// binding tableRuntimeIntrospection checks, or a scalar or enum bound to the functions of
// the graphql package, such as graphql.MarshalString, or a list of those.
func tableDefaultBinding(t *config.TypeReference) bool {
	if t == nil {
		return false
	}
	if t.IsSlice() {
		return tableDefaultBinding(t.Elem())
	}
	switch t.Definition.Kind {
	case ast.Object:
		_, ok := tableIntrospectionFields[t.Definition.Name]
		return ok
	case ast.Scalar, ast.Enum:
		return !t.IsMarshaler && !t.IsContext && t.CastType == nil &&
			(tableGraphqlFunc(t.Marshaler, "MarshalString") ||
				tableGraphqlFunc(t.Marshaler, "MarshalBoolean")) &&
			(tableGraphqlFunc(t.Unmarshaler, "UnmarshalString") ||
				tableGraphqlFunc(t.Unmarshaler, "UnmarshalBoolean"))
	}
	return false
}

// tableGraphqlFunc reports whether fn is the function of the graphql package called name.
func tableGraphqlFunc(fn *types.Func, name string) bool {
	const graphqlPkg = "github.com/99designs/gqlgen/graphql"
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == graphqlPkg && fn.Name() == name
}

// tableDropIntrospection leaves out of d the types of introspection, whose tables the
// runtime builds, and the type references that only their fields and arguments refer to,
// but those that the code of plugins calls. d keeps the Go types of the types of
// introspection, which the fields that return them, such as __type of the query type,
// are marshaled by.
func (d *Data) tableDropIntrospection() {
	var kept codegen.Objects
	for _, o := range d.Objects {
		if _, ok := tableIntrospectionFields[o.Name]; ok {
			d.runtimeObjects = append(d.runtimeObjects, o)
		} else {
			kept = append(kept, o)
		}
	}
	used, dropped := map[string]bool{}, map[string]bool{}
	refer := func(objects codegen.Objects, keys map[string]bool) {
		for _, o := range objects {
			for _, f := range o.Fields {
				tableReferTo(keys, f.TypeReference)
				for _, a := range f.Args {
					tableReferTo(keys, a.TypeReference)
				}
			}
		}
	}
	refer(slices.Concat(kept, d.Inputs), used)
	for _, dir := range d.AllDirectives {
		for _, a := range dir.Args {
			tableReferTo(used, a.TypeReference)
		}
	}
	refer(d.runtimeObjects, dropped)
	refs := maps.Clone(d.ReferencedTypes)
	for key, t := range refs {
		if dropped[key] && !used[key] &&
			!d.calledByPlugins(t.MarshalFunc()) && !d.calledByPlugins(t.UnmarshalFunc()) {
			delete(refs, key)
		}
	}
	d.Objects = kept
	d.ReferencedTypes = refs
}

// tableReferTo adds to keys the key of t in codegen.Data.ReferencedTypes, and those of the
// types that it holds there, as codegen adds them.
func tableReferTo(keys map[string]bool, t *config.TypeReference) {
	if t == nil || keys[t.UniquenessKey()] {
		return
	}
	keys[t.UniquenessKey()] = true
	if t.IsSlice() || t.IsPtrToSlice() || t.IsPtrToPtr() || t.IsPtrToIntf() {
		tableReferTo(keys, t.Elem())
	}
}
