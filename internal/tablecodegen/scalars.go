package tablecodegen

import (
	"go/types"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

// The runtime holds the marshalers and unmarshalers of the built-in scalars bound as
// gqlgen binds them by default, in tableimpl.Scalars: see graphql/tableimpl/scalars.go.
// The tables refer to them there instead of declaring them. Those of the type references
// bound otherwise, such as a String bound to other marshalers or an Int bound to int64,
// stay declared.

// tableScalar is how gqlgen binds a built-in scalar by default: to a Go type, and to the
// functions of the graphql package that marshal and unmarshal it.
type tableScalar struct {
	goType             types.BasicKind
	marshal, unmarshal string
	// context is set when the functions take the context.
	context bool
}

// tableScalars are the built-in scalars that tableimpl.Scalars holds, by name.
var tableScalars = map[string]tableScalar{
	"String":  {types.String, "MarshalString", "UnmarshalString", false},
	"ID":      {types.String, "MarshalID", "UnmarshalID", false},
	"Int":     {types.Int, "MarshalInt", "UnmarshalInt", false},
	"Float":   {types.Float64, "MarshalFloatContext", "UnmarshalFloatContext", true},
	"Boolean": {types.Bool, "MarshalBoolean", "UnmarshalBoolean", false},
}

// tableBuiltins returns the fields of the tables, as tableName names them, of the
// marshalers and unmarshalers of d that tableimpl.Scalars holds, by the names of the
// marshalers and unmarshalers: those that table mode would build with the same
// combinator, of a built-in scalar bound by default, a value of its Go type or a
// pointer to one.
func (d *Data) tableBuiltins() map[string]string {
	builtins := map[string]string{}
	for _, t := range d.ReferencedTypes {
		if field := d.tableBuiltin(t, true); field != "" {
			builtins[t.MarshalFunc()] = field
		}
		if field := d.tableBuiltin(t, false); field != "" {
			builtins[t.UnmarshalFunc()] = field
		}
	}
	return builtins
}

// tableBuiltin returns the field of the tables that holds the marshaler of t, or its
// unmarshaler when marshal is unset, in tableimpl.Scalars, or "" when the tables declare it.
func (d *Data) tableBuiltin(t *config.TypeReference, marshal bool) string {
	if t.IsSlice() || t.IsMarshaler || t.CastType != nil || t.Definition == nil ||
		t.Definition.Kind != ast.Scalar {
		return ""
	}
	goType, isPtr := t.GO, false
	if ptr, ok := goType.(*types.Pointer); ok {
		goType, isPtr = ptr.Elem(), true
	}
	scalarName := t.Definition.Name
	s, ok := tableScalars[scalarName]
	if ok && types.Identical(goType, types.Typ[types.Int64]) && scalarName == "Int" &&
		!t.IsContext {
		scalarName = "Int64"
		s = tableScalar{types.Int64, "MarshalInt64", "UnmarshalInt64", false}
	} else if !ok && !marshal && types.Identical(goType, types.Typ[types.Int64]) &&
		!t.IsContext {
		scalarName = "Int64"
		s = tableScalar{types.Int64, "MarshalInt64", "UnmarshalInt64", false}
		ok = true
	}
	if !ok || t.IsContext != s.context {
		return ""
	}
	if !types.Identical(goType, types.Typ[s.goType]) {
		return ""
	}
	var field string
	if marshal {
		if d.tableMarshalKind(t) != tableKindTyped || !tableGraphqlFunc(t.Marshaler, s.marshal) {
			return ""
		}
		field = "Nullable"
		if t.GQL.NonNull {
			field = "NonNull"
		}
		if isPtr {
			field += "Ptr"
		}
	} else {
		if d.tableUnmarshalKind(t) != tableKindTyped ||
			!tableGraphqlFunc(t.Unmarshaler, s.unmarshal) {
			return ""
		}
		switch {
		case !isPtr:
			field = "InValue"
		case tableNullable(t):
			field = "InPtr"
		default:
			field = "InNonNullPtr"
		}
	}
	return "schema.Scalars." + scalarName + "." + field
}

// tableDefaultBuiltin reports whether t is a built-in scalar (or a 1D slice of one)
// bound to its default Go type (value for non-null, pointer for nullable) and default
// graphql marshaler/unmarshaler, so that tableimpl.Schema.Link fills in its Out or In
// automatically when both Out/In and Type are omitted.
func (d *Data) tableDefaultBuiltin(t *config.TypeReference, marshal bool) bool {
	if t.IsMarshaler || t.CastType != nil {
		return false
	}
	if t.IsSlice() {
		if _, ok := t.GO.(*types.Slice); !ok {
			return false
		}
		elem := t.Elem()
		if elem.IsSlice() {
			return false
		}
		if marshal && d.tableMarshalKind(t) == tableKindFunc {
			return false
		}
		if !marshal && d.tableUnmarshalKind(t) == tableKindFunc {
			return false
		}
		return d.tableDefaultBuiltin(elem, marshal)
	}
	builtin := d.tableBuiltin(t, marshal)
	if builtin == "" || strings.HasPrefix(builtin, "schema.Scalars.Int64.") {
		return false
	}
	_, isPtr := t.GO.(*types.Pointer)
	return isPtr == !t.GQL.NonNull
}
