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
// dir, which receives the object as directiveObj and the arguments as directiveArgs, in
// the order of TableDirectiveArgs: names that a package of the Go types of the arguments
// is unlikely to have, which they would hide. An argument of the empty interface type is
// passed as it is, since it is nil when it is absent or null. An argument of another
// interface type is nil in the slice when it is absent, as the functions mode passes nil
// then, so it is read without a type assertion that would panic on nil.
func (d *Data) TableCallArgs(dir *codegen.Directive) string {
	args := []string{"ctx", "directiveObj", "n"}
	for i, arg := range dir.Args {
		goType := templates.CurrentImports.LookupType(arg.TypeReference.GO)
		switch iface, ok := types.Unalias(arg.TypeReference.GO).(*types.Interface); {
		case ok && iface.Empty():
			args = append(args, fmt.Sprintf("directiveArgs[%d]", i))
		case types.IsInterface(arg.TypeReference.GO):
			args = append(args, fmt.Sprintf(
				"func() (v %s) { v, _ = directiveArgs[%d].(%s); return v }()",
				goType, i, goType,
			))
		default:
			args = append(args, fmt.Sprintf("directiveArgs[%d].(%s)", i, goType))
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
		"x, ok := v.(%s)\nif !ok && v != nil { return tableimpl.UnexpectedType(v, %q) }\n",
		goType,
		f.Object.Name+"."+f.Name,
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

// TableObjectVar returns the name of the object or input o in the name of the function that
// builds its group of tables.
func (d *Data) TableObjectVar(o *codegen.Object) string {
	if o.Kind == ast.InputObject {
		return "input" + o.Name
	}
	return "object" + o.Name
}

// tableStruct returns the struct that the object o is bound to a pointer to, whose fields
// Link can read, or nil.
func (d *Data) tableStruct(o *codegen.Object) *types.Struct {
	if !d.TableObjectSparse(o) || o.Root {
		return nil
	}
	p, ok := d.info.defaultTypes[o.Name].(*types.Pointer)
	if !ok {
		return nil
	}
	st, _ := p.Elem().Underlying().(*types.Struct)
	return st
}

// TableLinkField reports whether Link reads the field f from the struct of its object by its
// name. The generated switch resolves the others: resolvers, methods, conversions, and
// embedded and ambiguous fields. What Link reads does not depend on the other fields of
// the type, so that a change to one field leaves the code of the others as it is.
func (d *Data) TableLinkField(f *codegen.Field) bool {
	if tableIsPlace(f) {
		return false
	}
	st := d.tableStruct(f.Object)
	if st == nil || !f.IsVariable() || f.TypeReference.IsRoot ||
		!strings.EqualFold(f.Name, f.GoFieldName) || d.tableGetExpr(f) == "" {
		return false
	}
	n := 0
	for sf := range st.Fields() {
		if sf.Exported() && strings.EqualFold(sf.Name(), f.Name) {
			if sf.Name() != f.GoFieldName || !types.Identical(sf.Type(), f.TypeReference.GO) {
				return false
			}
			n++
		}
	}
	return n == 1
}

// TableFunc returns the name of the function that table mode generates for the object or
// input o: the tableimpl.Resolve that resolves the fields of an object, or the Set that
// stores the fields of an input.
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
// generates for the object o, which computes the complexity of its fields by their names.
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
	return !tableIsPlace(f) && !f.IsReserved() && !tableRuntimeComplexity(o, f)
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

// tableComplexityNames returns the fields of o whose functions the runtime does not find in
// the ComplexityRoot by the names of the fields. Which fields these are does not depend on
// the other fields of o, except on those whose names differ from theirs in case only.
func tableComplexityNames(o *codegen.Object) []*codegen.Field {
	count := map[string]int{}
	for _, f := range o.Fields {
		count[strings.ToLower(f.GoFieldName)]++
	}
	return slices.DeleteFunc(slices.Clone(o.Fields), func(f *codegen.Field) bool {
		return f.IsReserved() || !tableRuntimeComplexity(o, f) ||
			f.GoFieldName == templates.UcFirst(f.Name) ||
			strings.EqualFold(f.GoFieldName, f.Name) &&
				count[strings.ToLower(f.GoFieldName)] == 1
	})
}

// TableComplexityFields returns the first field of o of each name that the ComplexityRoot has,
// as codegen.Object.UniqueFields does, in the order of the schema, with the places of
// withPlaces.
func (d *Data) TableComplexityFields(o *codegen.Object) []*codegen.Field {
	seen := map[string]bool{}
	return slices.DeleteFunc(d.withPlaces(o, o.Fields), func(f *codegen.Field) bool {
		if tableIsPlace(f) {
			return false
		}
		duplicate := seen[f.GoFieldName]
		seen[f.GoFieldName] = true
		return duplicate || f.IsReserved()
	})
}

// TableNeedSetComplexity reports whether generated code must emit a SetComplexity call
// for o. Objects whose functions the runtime finds by the names of the
// fields and can call need none.
func (d *Data) TableNeedSetComplexity(o *codegen.Object) bool {
	if !d.TableHasComplexity(o) {
		return false
	}
	return d.TableHasArgsComplexity(o) || len(tableComplexityNames(o)) > 0
}

// TableSetComplexity returns the fields of the tableimpl.Table of the object o that set how the
// complexity of its fields is computed: the name of the field of the ComplexityRoot that holds
// the functions of its fields, those of tableComplexityNames with the names of their fields,
// and its tableimpl.ComplexityOf, if any.
func (d *Data) TableSetComplexity(o *codegen.Object) string {
	var b strings.Builder
	fmt.Fprintf(&b, "ComplexityRoot: %q,", templates.UcFirst(o.Name))
	if fields := tableComplexityNames(o); len(fields) > 0 {
		b.WriteString("\nComplexityNames: []tableimpl.ComplexityName{\n")
		for _, f := range d.withPlaces(o, o.Fields) {
			if !slices.Contains(fields, f) {
				b.WriteString("// " + f.Name + "\n")
				continue
			}
			fmt.Fprintf(&b, "{Field: %q, Func: %q},\n", f.Name, f.GoFieldName)
		}
		b.WriteString("},")
	}
	if d.TableHasArgsComplexity(o) {
		b.WriteString("\nComplexity: " + d.TableComplexityFunc(o) + ",")
	}
	return b.String()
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

// TableReadsObject reports whether a case of the tableimpl.Resolve of p reads the object:
// that of every field but those that return a root operation type, which resolve to an
// empty value of the type, and those of batch resolvers, which have no case. A Resolve
// that has no other fields does not assert the object to its Go type.
func (d *Data) TableReadsObject(p *TablePart) bool {
	if p.Object.Root {
		return false
	}
	for _, f := range d.TableSwitchFields(p) {
		if !f.TypeReference.IsRoot {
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

// TableChecksInput reports whether the generated code checks the Go names and types of the
// fields of the input o, which it does unless a generated _<Name>_set function sets them. The
// checks are in a func _, which the compiler checks without generating code for it. It stays
// when the last field that it checks goes, as that of an object does.
func (d *Data) TableChecksInput(o *codegen.Object) bool {
	if o.IsMap() || o.Type == nil || d.TableInputNeedsSet(o) {
		return false
	}
	_, ok := o.Type.Underlying().(*types.Struct)
	return ok
}

// TableInputTypeCheck returns the assignment that checks the field f of an input, or "" when
// its resolver sets it.
func (d *Data) TableInputTypeCheck(f *codegen.Field) string {
	if f.IsResolver || tableIsPlace(f) {
		return ""
	}
	return fmt.Sprintf("inputValue.%s = %s", f.GoFieldName, tableTypedZero(f.TypeReference.GO))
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
