package tablecodegen

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/templates"
)

// TableCallArgs is CallArgs for the Call function of an tableimpl.DirectiveDef of the directive
// dir, which receives the object as directiveObj and the arguments as directiveArgs: names
// that a package of the Go types of the arguments is unlikely to have, which they would
// hide. An argument of the empty interface type is passed as it is, since it is nil when
// it is absent or null. An argument of another interface type is nil in the map when it is
// absent, as the functions mode passes nil then, so it is read without a type assertion
// that would panic on nil.
func (d *Data) TableCallArgs(dir *codegen.Directive) string {
	args := []string{"ctx", "directiveObj", "n"}
	for _, arg := range dir.Args {
		goType := templates.CurrentImports.LookupType(arg.TypeReference.GO)
		switch iface, ok := types.Unalias(arg.TypeReference.GO).(*types.Interface); {
		case ok && iface.Empty():
			args = append(args, fmt.Sprintf("directiveArgs[%q]", arg.Name))
		case types.IsInterface(arg.TypeReference.GO):
			args = append(args, fmt.Sprintf(
				"func() (v %s) { v, _ = directiveArgs[%q].(%s); return v }()",
				goType, arg.Name, goType,
			))
		default:
			args = append(args, fmt.Sprintf("directiveArgs[%q].(%s)", arg.Name, goType))
		}
	}
	return strings.Join(args, ", ")
}

// TableDirectiveVar returns the name of the field of the tables that holds the
// tableimpl.DirectiveDef generated for the directive dir.
func (d *Data) TableDirectiveVar(dir *codegen.Directive) string {
	return "directive" + dir.CallName()
}

// TableImplemented returns the implemented function of the tableimpl.DirectiveDef generated for
// the directive dir: nil for a built-in directive, which always has an implementation.
func (d *Data) TableImplemented(dir *codegen.Directive) string {
	if dir.IsBuiltIn() {
		return "nil"
	}
	return "func(ec *executionContext) bool { return " + dir.CallPath() + " != nil }"
}

// TableBatch reports whether the field f is resolved by the function of its batch
// resolver, which the functions mode generates for the fields of the objects that are not
// roots. The table of the object calls it in place of the Resolve of the object, with the
// field as the request selects it. A field that returns a root operation type resolves to
// an empty value of the type instead, as in the functions mode.
func (d *Data) TableBatch(f *codegen.Field) bool {
	return f.IsBatch() && !f.Object.Root && !f.TypeReference.IsRoot
}

// tableObj is the expression of the object of a field: obj, which the tableimpl.Resolve of the
// object asserts to its Go type once, before it switches on the field.
const tableObj = "obj"

// tableGetExpr returns the expression that reads the field f from obj, the object with its
// Go type, for fields bound to a struct field, or to a method that takes no context or
// arguments and returns no error. It returns "" for other fields, and for those whose Go
// type the marshaler of the field does not take, such as an Omittable that marshals
// itself: the functions mode returns the value as any, and the field checks its type when
// it resolves.
func (d *Data) tableGetExpr(f *codegen.Field) string {
	if f.IsBatch() || f.HasHaser || f.VOkFunc || f.IsResolver || f.GoReceiverName != "obj" {
		return ""
	}
	if goType := d.shared.goTypes[f]; goType != nil && f.TypeReference != nil &&
		!types.AssignableTo(goType, f.TypeReference.GO) {
		return ""
	}
	switch {
	case f.IsVariable():
		return tableObj + "." + f.GoFieldName
	case f.IsMethod() && f.NoErr && !f.MethodHasContext && len(f.Args) == 0:
		return tableObj + "." + f.GoFieldName + "()"
	}
	return ""
}

// tableResolveBody returns the body of the case of the field f in the tableimpl.Resolve of its
// object, written as a single statement that reads the object from obj and the arguments
// from fieldArgs. It returns "" when the field needs more than one statement; the template
// then writes the body the functions mode uses, which reads the arguments from the field
// context: the runtime passes fieldArgs from the field context, so they are the same.
func tableResolveBody(f *codegen.Field) string {
	if f.IsBatch() || f.HasHaser || f.VOkFunc {
		return ""
	}
	// The receiver is obj, which is tableObj, or an expression of it, or ec for the fields
	// that the generated code resolves on the execution context, such as _entities and
	// __schema.
	recv := f.GoReceiverName
	var body string
	switch {
	case f.IsResolver:
		// callArgs passes the object as obj, which is tableObj.
		caser := cases.Title(language.English, cases.NoLower)
		body = "return ec.Resolvers." + caser.String(
			f.Object.Name,
		) + "()." + f.GoFieldName + "(" + callArgs(f, "fieldArgs") + ")"
	case f.IsMethod():
		call := recv + "." + f.GoFieldName + "(" + callArgs(f, "fieldArgs") + ")"
		if f.NoErr {
			body = "return " + call + ", nil"
		} else {
			body = "return " + call
		}
	case f.IsVariable():
		body = "return " + recv + "." + f.GoFieldName + ", nil"
	default:
		return ""
	}
	if strings.Contains(body, "\n") {
		return ""
	}
	return body
}

// TableCaseBody returns the body of the case of the field f in the tableimpl.Resolve of its
// object. A field of a root operation type resolves to a fresh value of the type. A field
// read from its object returns it as any, with the Go type of the field's marshaler: one
// whose Go type is another, but assignable to it, is declared with that type first, so
// that the compiler checks that the field has the type the marshaler marshals, as the typed
// call of the functions mode does. It returns "" when the field needs the body that the
// functions mode uses, which the template then writes.
func (d *Data) TableCaseBody(f *codegen.Field) string {
	if f.TypeReference.IsRoot {
		if f.TypeReference.IsPtr() {
			return "return &" + tableType(f.TypeReference.Elem().GO) + "{}, nil"
		}
		return "return " + tableType(f.TypeReference.GO) + "{}, nil"
	}
	if get := d.tableGetExpr(f); get != "" {
		if goType := d.shared.goTypes[f]; goType != nil &&
			types.Identical(goType, f.TypeReference.GO) {
			return "return " + get + ", nil"
		}
		return "var v " + tableType(f.TypeReference.GO) + " = " + get + "\nreturn v, nil"
	}
	return tableResolveBody(f)
}

// TableSetStmt returns the statement of the case of the input field f in the Set of its
// input, which stores v into the input: m, its map, or p, the pointer to its Go type. It
// asserts v, which the runtime passes as any, to the Go type of the field's unmarshaler, so
// that the compiler checks that the field has the type the unmarshaler unmarshals, as the
// typed call of the functions mode does. A nil stores the zero value.
func (d *Data) TableSetStmt(f *codegen.Field) string {
	goType := tableType(f.TypeReference.GO)
	check := fmt.Sprintf(
		"x, ok := v.(%s)\nif !ok && v != nil { return fmt.Errorf(%q, v) }\n",
		goType,
		"unexpected type %T for "+f.Object.Name+"."+f.Name,
	)
	switch {
	case f.Object.IsMap():
		return check + fmt.Sprintf("m[%q] = x", f.Name)
	case f.TypeReference.IsOmittable:
		return check + fmt.Sprintf("p.%s = graphql.OmittableOf(x)", f.GoFieldName)
	default:
		return check + fmt.Sprintf("p.%s = x", f.GoFieldName)
	}
}

// TableInputInvocation returns the resolver call that sets the input field f from
// fieldValue, where the input being unmarshaled is the pointer inputValue, of type any.
// The functions mode calls it with data, which table mode does not name its variable, as
// it refers to the Go type of the input afterwards, which a package called data would hide.
func (d *Data) TableInputInvocation(f *codegen.Field) string {
	caser := cases.Title(language.English, cases.NoLower)
	return fmt.Sprintf(
		"%s().%s(ctx, inputValue.(*%s), fieldValue)",
		caser.String(f.Object.Name),
		f.GoFieldName,
		templates.CurrentImports.LookupType(f.Object.Type),
	)
}

// TableObjectVar returns the name of the field of the tables that holds the table
// generated for the object or input o.
func (d *Data) TableObjectVar(o *codegen.Object) string {
	if o.Kind == ast.InputObject {
		return "input" + o.Name
	}
	return "object" + o.Name
}

// TableFunc returns the name of the function that table mode generates for the object or
// input o: the tableimpl.Resolve that resolves the fields of an object by their index, or the
// Set that stores the fields of an input.
func (d *Data) TableFunc(o *codegen.Object) string {
	if name := d.shared.funcs[o]; name != "" {
		return name
	}
	return "_" + tableFuncName(o)
}

// tableFuncName is the name of the function of TableFunc without its leading underscore.
func tableFuncName(o *codegen.Object) string {
	if o.Kind == ast.InputObject {
		return o.Name + "_set"
	}
	return o.Name + "_resolve"
}

// TableComplexityFunc returns the name of the tableimpl.ComplexityOf that table mode
// generates for the object o, which computes the complexity of its fields by their index.
func (d *Data) TableComplexityFunc(o *codegen.Object) string {
	if name := d.shared.complexityFuncs[o]; name != "" {
		return name
	}
	return "_" + tableComplexityFuncName(o)
}

// tableComplexityFuncName is the name of the function of TableComplexityFunc without its
// leading underscore.
func tableComplexityFuncName(o *codegen.Object) string {
	return o.Name + "_complexity"
}

// tableFuncNames sets in funcs the names that name gives to the functions that table mode
// generates for objects, such as _User_resolve and _Pair_set, with underscores added while
// a type of schema has the name, whose function would take it, as the function of a union
// called User_resolve does.
func tableFuncNames(
	schema *ast.Schema,
	objects codegen.Objects,
	funcs map[*codegen.Object]string,
	name func(*codegen.Object) string,
) {
	for _, o := range objects {
		n := name(o)
		for schema.Types[n] != nil {
			n += "_"
		}
		funcs[o] = "_" + n
	}
}

// TableHasComplexity reports whether the tables compute the complexity of the fields of the
// object o with the functions of the ComplexityRoot: whether o is not an introspection
// type, has a field that is not, and its fields have functions in the ComplexityRoot.
func (d *Data) TableHasComplexity(o *codegen.Object) bool {
	if d.Config.OmitComplexity || o.IsReserved() {
		return false
	}
	return slices.ContainsFunc(o.Fields, func(f *codegen.Field) bool { return !f.IsReserved() })
}

// tableRuntimeComplexity reports whether the runtime reads the function of the field f of
// the object o from the ComplexityRoot, by its name: whether the field of the
// ComplexityRoot that holds the functions of o and that of f are exported, which
// reflection reads, and no two bound arguments share a GraphQL name. The generated
// tableimpl.ComplexityOf of o reads the functions of the other fields, such as those of
// _Service of federation.
func tableRuntimeComplexity(o *codegen.Object, f *codegen.Field) bool {
	if !token.IsExported(templates.UcFirst(o.Name)) || !token.IsExported(f.GoFieldName) {
		return false
	}
	if len(f.Args) > 1 {
		seen := make(map[string]bool, len(f.Args))
		for _, a := range f.Args {
			if seen[a.Name] {
				return false
			}
			seen[a.Name] = true
		}
	}
	return true
}

// TableGeneratedComplexity reports whether the generated tableimpl.ComplexityOf of the
// object o has a case for its field f: one that is not an introspection field and whose
// function the runtime does not read itself.
func (d *Data) TableGeneratedComplexity(o *codegen.Object, f *codegen.Field) bool {
	return !f.IsReserved() && !tableRuntimeComplexity(o, f)
}

// TableHasArgsComplexity reports whether table mode generates a tableimpl.ComplexityOf for
// the object o, which computes the complexity of its fields with arguments, and of those
// whose functions the runtime cannot read: it reads those of the others from the
// ComplexityRoot itself.
func (d *Data) TableHasArgsComplexity(o *codegen.Object) bool {
	return d.TableHasComplexity(o) &&
		slices.ContainsFunc(o.Fields, func(f *codegen.Field) bool {
			return d.TableGeneratedComplexity(o, f)
		})
}

// tableAutoComplexityNames reports whether tableimpl can match all of o's non-arg
// complexity fields by case-insensitive name in ComplexityRoot.<ucFirst(o.Name)>,
// avoiding an explicit []string slice in generated code.
func tableAutoComplexityNames(o *codegen.Object) bool {
	if !token.IsExported(templates.UcFirst(o.Name)) {
		return false
	}
	seen := make(map[string]bool, len(o.Fields))
	for _, f := range o.Fields {
		if f.IsReserved() {
			continue
		}
		lower := strings.ToLower(f.GoFieldName)
		if seen[lower] {
			return false
		}
		seen[lower] = true
		if tableRuntimeComplexity(o, f) && !strings.EqualFold(f.GoFieldName, f.Name) {
			return false
		}
	}
	return true
}

// TableNeedSetComplexity reports whether generated code must emit a SetComplexity call
// for o. Objects without argument complexity whose fields match ComplexityRoot by
// case-insensitive name need no SetComplexity call.
func (d *Data) TableNeedSetComplexity(o *codegen.Object) bool {
	if !d.TableHasComplexity(o) {
		return false
	}
	return d.TableHasArgsComplexity(o) || !tableAutoComplexityNames(o)
}

// TableSetComplexity returns the arguments of the tableimpl.Object.SetComplexity of the
// object o: the name of the field of the ComplexityRoot that holds the functions of its
// fields, the names of those that the runtime reads by the index of their fields, without
// the trailing empty ones, and its tableimpl.ComplexityOf, or nil.
func (d *Data) TableSetComplexity(o *codegen.Object) string {
	list := "nil"
	if !tableAutoComplexityNames(o) {
		var names []string
		for i, f := range o.Fields {
			if !f.IsReserved() && tableRuntimeComplexity(o, f) {
				names = append(names, make([]string, i-len(names))...)
				names = append(names, f.GoFieldName)
			}
		}
		if len(names) > 0 {
			quoted := make([]string, len(names))
			for i, name := range names {
				quoted[i] = fmt.Sprintf("%q", name)
			}
			list = "[]string{" + strings.Join(quoted, ", ") + "}"
		}
	}
	c := "nil"
	if d.TableHasArgsComplexity(o) {
		c = d.TableComplexityFunc(o)
	}
	return fmt.Sprintf("%q, %s, %s", templates.UcFirst(o.Name), list, c)
}

// TableInputOmitGoType reports whether reflect.Type.String() for in.Type produces goType,
// so that generated code can omit GoType in tableimpl.Input.
func (d *Data) TableInputOmitGoType(in *codegen.Object, goType string) bool {
	named, ok := in.Type.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}
	return goType == named.Obj().Pkg().Name()+"."+named.Obj().Name()
}

// TableInputUseInitSparse reports whether in can be initialized via Input.InitSparse
// instead of passing a full tableimpl.Input struct literal by value.
func (d *Data) TableInputUseInitSparse(in *codegen.Object, goType string) bool {
	return d.TableInputSparse(in) &&
		!in.PointersInUnmarshalInput &&
		!in.IsMap() &&
		!d.TableInputNeedsSet(in) &&
		d.TableInputOmitGoType(in, goType)
}

// TableReadsObject reports whether a case of the tableimpl.Resolve of the object o reads the
// object: that of every field but those that return a root operation type, which resolve
// to an empty value of the type, and those of batch resolvers, which have no case. The
// Resolve of an object that has no other fields does not assert the object to its Go type.
func (d *Data) TableReadsObject(o *codegen.Object) bool {
	if o.Root {
		return false
	}
	for _, f := range o.Fields {
		if !f.TypeReference.IsRoot && !d.TableBatch(f) {
			return true
		}
	}
	return false
}

// TableSetsFields reports whether the Set of the input o stores any field: those that a
// resolver sets are stored by the resolver instead.
func (d *Data) TableSetsFields(o *codegen.Object) bool {
	for _, f := range o.Fields {
		if !f.IsResolver {
			return true
		}
	}
	return false
}

// TableInputNeedsSet reports whether the input o needs a generated _<Name>_set function
// instead of letting tableimpl.Input.store write directly to its exported struct fields
// via reflect.
func (d *Data) TableInputNeedsSet(o *codegen.Object) bool {
	if !d.TableSetsFields(o) {
		return false
	}
	if o.IsMap() || o.Type == nil {
		return true
	}
	st, ok := o.Type.Underlying().(*types.Struct)
	if !ok {
		return true
	}
	direct := make(map[string]types.Type, st.NumFields())
	lowerCount := make(map[string]int, st.NumFields())
	for sf := range st.Fields() {
		if sf.Exported() {
			direct[sf.Name()] = sf.Type()
			lowerCount[strings.ToLower(sf.Name())]++
		}
	}
	for _, f := range o.Fields {
		if f.IsResolver {
			continue
		}
		if f.TypeReference.IsOmittable || !token.IsExported(f.GoFieldName) ||
			!strings.EqualFold(f.GoFieldName, f.Name) ||
			lowerCount[strings.ToLower(f.Name)] != 1 {
			return true
		}
		ft, ok := direct[f.GoFieldName]
		if !ok || !types.Identical(ft, f.TypeReference.GO) {
			return true
		}
	}
	return false
}

// TableInputTypeChecks returns compile-time struct literal check statements for the
// inputs in group that omit a generated _<Name>_set function, so that every field name
// and Go type is still strictly type-checked by the compiler inside func _() with zero
// compiled backend functions.
func (d *Data) TableInputTypeChecks(group []*codegen.Object) []string {
	var checks []string
	for _, o := range group {
		if o.Kind != ast.InputObject || !d.TableSetsFields(o) || d.TableInputNeedsSet(o) {
			continue
		}
		var parts []string
		for _, f := range o.Fields {
			if f.IsResolver {
				continue
			}
			parts = append(parts, f.GoFieldName+": "+tableTypedZero(f.TypeReference.GO))
		}
		if len(parts) > 0 {
			checks = append(checks, fmt.Sprintf(
				"_ = %s{%s}",
				templates.CurrentImports.LookupType(o.Type),
				strings.Join(parts, ", "),
			))
		}
	}
	return checks
}

// tableTypedZero returns a strictly-typed zero-value Go expression of type t (never an
// untyped constant) for compile-time struct literal checks inside func _().
func tableTypedZero(t types.Type) string {
	u := types.Unalias(t)
	switch b := u.(type) {
	case *types.Pointer, *types.Slice, *types.Map, *types.Chan, *types.Signature, *types.Interface:
		return "(" + tableType(t) + ")(nil)"
	case *types.Basic:
		if t == u {
			switch b.Kind() {
			case types.String:
				return `string("")`
			case types.Bool:
				return "bool(false)"
			default:
				return tableType(t) + "(0)"
			}
		}
	}
	return "*new(" + tableType(t) + ")"
}
