package codegen

import (
	"errors"
	"fmt"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

// Data is a unified model of the code to be generated. Plugins may modify this structure to do
// things like implement
// resolvers or directives automatically (eg grpc, validation)
type Data struct {
	Config *config.Config
	Schema *ast.Schema
	// If a schema is broken up into multiple Data instance, each representing part of the schema,
	// AllDirectives should contain the directives for the entire schema. Directives() can
	// then be used to get the directives that were defined in this Data instance's sources.
	// If a single Data instance is used for the entire schema, AllDirectives and Directives()
	// will be identical.
	// AllDirectives should rarely be used directly.
	AllDirectives   DirectiveList
	Objects         Objects
	Inputs          Objects
	Interfaces      map[string]*Interface
	ReferencedTypes map[string]*config.TypeReference
	ComplexityRoots map[string]*Object

	QueryRoot        *Object
	MutationRoot     *Object
	SubscriptionRoot *Object
	AugmentedSources []AugmentedSource
	Plugins          []any

	// allBatchFieldTypes is the schema-wide result of collectBatchFieldTypes. Like
	// AllDirectives it is set when a schema is split into one Data instance per schema
	// file, because each instance then holds only the objects declared in its own file
	// and cannot see whether a type declared elsewhere has batch fields.
	allBatchFieldTypes map[string]bool

	// cachedBatchFieldTypes is populated on first use by batchFieldTypes.
	cachedBatchFieldTypes map[string]bool
}

// SortedReferencedTypes returns ReferencedTypes in uniqueness-key order so
// generated switches and helpers stay stable across runs.
func (d *Data) SortedReferencedTypes() []*config.TypeReference {
	keys := slices.Sorted(maps.Keys(d.ReferencedTypes))
	out := make([]*config.TypeReference, 0, len(keys))
	for _, key := range keys {
		out = append(out, d.ReferencedTypes[key])
	}
	return out
}

// SortedDirectivesForCoercion returns directives that have arguments, in name
// order, for the generated variable-coercion walk.
func (d *Data) SortedDirectivesForCoercion() []*Directive {
	src := d.AllDirectives
	if len(src) == 0 {
		src = d.Directives()
	}
	names := slices.Sorted(maps.Keys(src))
	out := make([]*Directive, 0, len(names))
	for _, name := range names {
		dir := src[name]
		if dir != nil && len(dir.Args) > 0 {
			out = append(out, dir)
		}
	}
	return out
}

func (d *Data) HasEmbeddableSources() bool {
	hasEmbeddableSources := false
	for _, s := range d.AugmentedSources {
		if s.Embeddable {
			hasEmbeddableSources = true
		}
	}
	return hasEmbeddableSources
}

// collectBatchFieldTypes returns the names of the objects that resolve at least one field
// through a batch resolver.
//
// Root objects are excluded: a batch resolver groups sibling parents, and the root has no
// parent to group — ShortBatchResolverDeclaration returns "" for root fields.
func collectBatchFieldTypes(objects Objects) map[string]bool {
	names := make(map[string]bool)
	for _, obj := range objects {
		if obj.Root {
			continue
		}
		for _, field := range obj.Fields {
			if field.IsBatch() {
				names[obj.Name] = true
				break
			}
		}
	}
	return names
}

// batchFieldTypes returns the set of type names that have batch resolver fields, computing
// it on first use. Plugins may add fields to Data after it is built, so the set is derived
// when a template first asks for it rather than during BuildData.
//
// The cache is not synchronised; it relies on a Data being rendered by one goroutine.
func (d *Data) batchFieldTypes() map[string]bool {
	if d.allBatchFieldTypes != nil {
		return d.allBatchFieldTypes
	}
	if d.cachedBatchFieldTypes == nil {
		d.cachedBatchFieldTypes = collectBatchFieldTypes(d.Objects)
	}
	return d.cachedBatchFieldTypes
}

// HasBatchFields reports whether the named type resolves any field through a batch
// resolver, and so needs batch parents registered when it is marshaled as a list.
func (d *Data) HasBatchFields(typeName string) bool {
	return d.batchFieldTypes()[typeName]
}

// HasBatchResolverFields reports whether any type in the schema uses a batch resolver.
func (d *Data) HasBatchResolverFields() bool {
	return len(d.batchFieldTypes()) > 0
}

// BatchImplementors returns the implementors of the named interface or union whose concrete
// type has batch fields, in declaration order.
//
// Batch parents are grouped by concrete type, so only implementors that resolve a field
// through a batch resolver need collecting. An empty result means the list needs no
// grouping at all.
func (d *Data) BatchImplementors(name string) []InterfaceImplementor {
	iface := d.Interfaces[name]
	if iface == nil {
		return nil
	}
	var impls []InterfaceImplementor
	for _, impl := range iface.Implementors {
		if d.HasBatchFields(impl.Name) {
			impls = append(impls, impl)
		}
	}
	return impls
}

// ChildFieldType represents a unique type referenced as a return type from fields across
// all objects. Each one gets a shared childFields_* function that serves as the
// FieldContext.Child dispatcher of every field returning that type.
type ChildFieldType struct {
	TypeName   string
	Definition *ast.Definition
	// Object is the generated object of an OBJECT type; nil for other kinds.
	Object *Object
}

// ChildFieldTypes collects all unique types that appear as return types from fields,
// sorted by name.
func (d *Data) ChildFieldTypes() []*ChildFieldType {
	objects := make(map[string]*Object, len(d.Objects))
	for _, obj := range d.Objects {
		objects[obj.Name] = obj
	}
	seen := map[string]bool{}
	var result []*ChildFieldType
	for _, obj := range d.Objects {
		for _, field := range obj.Fields {
			if field.TypeReference == nil || field.TypeReference.Definition == nil {
				continue
			}
			def := field.TypeReference.Definition
			if seen[def.Name] {
				continue
			}
			seen[def.Name] = true
			result = append(result, &ChildFieldType{
				TypeName:   def.Name,
				Definition: def,
				Object:     objects[def.Name],
			})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].TypeName < result[j].TypeName
	})
	return result
}

// UniqueChildFieldTypes collects all unique OBJECT types with fields that appear as return
// types from fields, sorted by name.
//
// Deprecated: the templates no longer use it; ChildFieldTypes returns every child type.
func (d *Data) UniqueChildFieldTypes() []*ChildFieldType {
	var result []*ChildFieldType
	for _, ct := range d.ChildFieldTypes() {
		if ct.Definition.Kind == ast.Object && len(ct.Definition.Fields) > 0 {
			result = append(result, ct)
		}
	}
	return result
}

// AugmentedSource contains extra information about graphql schema files which is not known directly
// from the Config.Sources data
type AugmentedSource struct {
	// path relative to Config.Exec.Filename
	RelativePath string
	Embeddable   bool
	BuiltIn      bool
	Source       string
}

type builder struct {
	Config     *config.Config
	Schema     *ast.Schema
	Binder     *config.Binder
	Directives map[string]*Directive
}

// Get only the directives which should have a user provided definition on server instantiation
func (d *Data) UserDirectives() DirectiveList {
	res := DirectiveList{}
	directives := d.Directives()
	for k, directive := range directives {
		if directive.Implementation == nil {
			res[k] = directive
		}
	}
	return res
}

// Get only the directives which should have a statically provided definition
func (d *Data) BuiltInDirectives() DirectiveList {
	res := DirectiveList{}
	directives := d.Directives()
	for k, directive := range directives {
		if directive.Implementation != nil {
			res[k] = directive
		}
	}
	return res
}

// Get only the directives which are defined in the config's sources.
func (d *Data) Directives() DirectiveList {
	res := DirectiveList{}
	for k, directive := range d.AllDirectives {
		for _, s := range d.Config.Sources {
			if directive.Position.Src.Name == s.Name {
				res[k] = directive
				break
			}
		}
	}
	return res
}

// FuncReceiver returns the receiver clause for a generated function declaration.
//
//	function syntax:  ""
//	receiver syntax:  "(ec *executionContext) "
func (d *Data) FuncReceiver() string {
	if d.Config.UseFunctionSyntaxForExecutionContext {
		return ""
	}
	return "(ec *executionContext) "
}

// ECFuncParam returns the ec parameter in a generated function declaration.
//
//	function syntax:  "ec *executionContext, "
//	receiver syntax:  ""
func (d *Data) ECFuncParam() string {
	if d.Config.UseFunctionSyntaxForExecutionContext {
		return "ec *executionContext, "
	}
	return ""
}

// ECDot returns the call-site prefix for a generated function call.
//
//	function syntax:  ""
//	receiver syntax:  "ec."
func (d *Data) ECDot() string {
	if d.Config.UseFunctionSyntaxForExecutionContext {
		return ""
	}
	return "ec."
}

// ECArg returns the ec argument at a generated call site.
//
//	function syntax:  "ec, "
//	receiver syntax:  ""
func (d *Data) ECArg() string {
	if d.Config.UseFunctionSyntaxForExecutionContext {
		return "ec, "
	}
	return ""
}

// FieldContextCall returns the call that builds f's graphql.FieldContext and returns it
// with an error. A field without arguments calls graphql.NewFieldContext, or with child set
// graphql.NewChildFieldContext, the non-inlined form for the FieldContext.Child
// dispatchers. A field with arguments calls graphql.NewFieldContextWithArgs, which also
// parses them.
func (d *Data) FieldContextCall(f *Field, child bool) string {
	common := strconv.Quote(f.Object.Name) + ", " + d.childFieldsValue(f) + ", " +
		strconv.FormatBool(f.IsMethod() || f.IsResolver) + ", " + strconv.FormatBool(f.IsResolver)
	if len(f.Args) == 0 {
		if child {
			return "graphql.NewChildFieldContext(field, " + common + ")"
		}
		return "graphql.NewFieldContext(field, " + common + ")"
	}
	recoverFromPanic := strconv.FormatBool(!d.Config.OmitPanicHandler)
	return "graphql.NewFieldContextWithArgs(ctx, ec.OperationContext, ec, field, " +
		d.fieldArgsValue(f) + ", " + common + ", " + recoverFromPanic + ")"
}

// fieldArgsValue returns f's generated args function as a value taking the execution
// context first, which is what graphql.NewFieldContextWithArgs calls. With the method
// syntax that is the method expression; with the function syntax the generated function
// takes ctx first, so it is wrapped in a literal that captures nothing.
func (d *Data) fieldArgsValue(f *Field) string {
	if d.Config.UseFunctionSyntaxForExecutionContext {
		return "func(ec *executionContext, ctx context.Context, rawArgs map[string]any) (map[string]any, error) { return " +
			f.ArgsFunc() + "(ctx, ec, rawArgs) }"
	}
	return "(*executionContext)." + f.ArgsFunc()
}

// childFieldsValue returns the expression for the graphql.FieldContext.Child of f. Fields
// returning an object get its childFields_* dispatcher bound to ec; every other kind gets
// the shared package-level value, so building their FieldContext allocates no closure.
func (d *Data) childFieldsValue(f *Field) string {
	name := "childFields_" + f.ChildFieldContextTypeName()
	if f.TypeReference == nil || f.TypeReference.Definition == nil ||
		f.TypeReference.Definition.Kind != ast.Object {
		return name
	}
	if d.Config.UseFunctionSyntaxForExecutionContext {
		return "func(ctx context.Context, field graphql.CollectedField) (*graphql.FieldContext, error) { return " + name + "(ctx, ec, field) }"
	}
	return "ec." + name
}

// ImplDirectivesField is the subset of Field and FieldArgument needed by the
// implDirectives template.
type ImplDirectivesField interface {
	DirectiveObjName() string
	ImplDirectives() []*Directive
	ZeroVal() string
}

// ImplDirectivesContext is the typed context passed to the implDirectives template.
// ErrVal is the Go variable name to return on error ("zeroVal" for the standard
// case, or the partially-built struct variable for INPUT_OBJECT directives).
// ErrWrap controls whether the error is wrapped in graphql.ErrorOnPath(ctx, err).
type ImplDirectivesContext struct {
	Field   ImplDirectivesField
	Data    *Data
	ErrVal  string
	ErrWrap bool
}

// QueryDirectivesContext is the typed context passed to the queryDirectives template.
type QueryDirectivesContext struct {
	DirectiveList DirectiveList
	Data          *Data
}

// ImplDirectivesCtx returns a context for the implDirectives template suitable
// for field and argument directive processing (ErrVal="zeroVal", ErrWrap=false).
func (d *Data) ImplDirectivesCtx(f ImplDirectivesField) ImplDirectivesContext {
	return ImplDirectivesContext{Field: f, Data: d, ErrVal: "zeroVal", ErrWrap: false}
}

// QueryDirectivesCtx returns a context for the queryDirectives template.
func (d *Data) QueryDirectivesCtx(dl DirectiveList) QueryDirectivesContext {
	return QueryDirectivesContext{DirectiveList: dl, Data: d}
}

// ObjectMarshalerContext is the typed context passed to the objectMarshaler
// template. AtOperationRoot adds the work that belongs only to the top of an
// operation: a placeholder FieldContext, a RootFieldContext per field, and
// RootResolverMiddleware.
//
// A root object that is also a field's type (a payload's query: Query) gets a
// second marshaler without that work, because its selection set then runs
// below the top of the operation: its fields must keep the parent's field and
// root field contexts and run like any other object's. Keying that work on
// Object.Root alone made nested fields rerun root middleware, report the
// wrong root field, and hide their parent field from tracers.
type ObjectMarshalerContext struct {
	Data            *Data
	Object          *Object
	FuncName        string
	AtOperationRoot bool
}

// ObjectMarshalerCtx returns the context for o's _<Name> marshaler. For a
// root object it is the operation's entry point, so it does the root work.
func (d *Data) ObjectMarshalerCtx(o *Object) ObjectMarshalerContext {
	return ObjectMarshalerContext{
		Data:            d,
		Object:          o,
		FuncName:        "_" + o.Name,
		AtOperationRoot: o.Root,
	}
}

// NestedRootMarshalerCtx returns the context for the marshaler of root object
// o when it is a field's type, which runs below the top of the operation.
func (d *Data) NestedRootMarshalerCtx(o *Object) ObjectMarshalerContext {
	return ObjectMarshalerContext{Data: d, Object: o, FuncName: d.NestedRootMarshalerName(o.Name)}
}

// NestedRootMarshalerName names the marshaler NestedRootMarshalerCtx renders.
// The prefix keeps it apart from the _<Object>_<field> field functions, which
// a field named "nested" would otherwise collide with. It is a method so that
// both object.gotpl and type.gotpl can call it as $.NestedRootMarshalerName.
func (d *Data) NestedRootMarshalerName(objectName string) string {
	return "nestedRoot_" + objectName
}

// inputObjectImplDirectivesField adapts an *Object for use as an ImplDirectivesField
// in INPUT_OBJECT-level directive processing, where the directive receiver is the
// map representation of the input rather than a typed struct field.
type inputObjectImplDirectivesField struct {
	object *Object
}

func (f *inputObjectImplDirectivesField) DirectiveObjName() string { return "asMap" }
func (f *inputObjectImplDirectivesField) ImplDirectives() []*Directive {
	return f.object.InputObjectDirectives()
}
func (f *inputObjectImplDirectivesField) ZeroVal() string { return "" } // unused when ErrWrap=true

// InputObjectImplDirectivesCtx returns a context for the implDirectives template
// for INPUT_OBJECT-level directive processing. errVal is the Go variable name to
// return on error (e.g., "it" or "&it").
func (d *Data) InputObjectImplDirectivesCtx(obj *Object, errVal string) ImplDirectivesContext {
	return ImplDirectivesContext{
		Field:   &inputObjectImplDirectivesField{object: obj},
		Data:    d,
		ErrVal:  errVal,
		ErrWrap: true,
	}
}

// ErrReturn returns the Go statements for the error path inside a directive
// closure. When ErrWrap is true the error is wrapped in
// graphql.ErrorOnPath; when false the typed zero value is declared before
// the plain error return. errExpr is the Go error expression to return
// (e.g. "err" or `errors.New("not implemented")`).
func (c ImplDirectivesContext) ErrReturn(errExpr string) string {
	if c.ErrWrap {
		return fmt.Sprintf("return %s, graphql.ErrorOnPath(ctx, %s)", c.ErrVal, errExpr)
	}
	return c.Field.ZeroVal() + "\nreturn " + c.ErrVal + ", " + errExpr
}

func BuildData(cfg *config.Config, plugins ...any) (*Data, error) {
	cfg.ReloadAllPackages()

	b := builder{
		Config: cfg,
		Schema: cfg.Schema,
	}

	b.Binder = b.Config.NewBinder()

	var err error
	b.Directives, err = b.buildDirectives()
	if err != nil {
		return nil, err
	}

	dataDirectives := make(map[string]*Directive)
	for name, d := range b.Directives {
		if !d.SkipRuntime {
			dataDirectives[name] = d
		}
	}

	s := Data{
		Config:        cfg,
		AllDirectives: dataDirectives,
		Schema:        b.Schema,
		Interfaces:    map[string]*Interface{},
		Plugins:       plugins,
	}

	// Walk the types in name order: references that share a uniqueness key (such as a
	// type alias and its target) are resolved last-wins in buildTypes, so map order
	// would make the generated code differ between runs.
	for _, typeName := range slices.Sorted(maps.Keys(b.Schema.Types)) {
		schemaType := b.Schema.Types[typeName]
		switch schemaType.Kind {
		case ast.Object:
			obj, err := b.buildObject(schemaType)
			if err != nil {
				return nil, fmt.Errorf("unable to build object definition: %w", err)
			}

			s.Objects = append(s.Objects, obj)
		case ast.InputObject:
			input, err := b.buildObject(schemaType)
			if err != nil {
				return nil, fmt.Errorf("unable to build input definition: %w", err)
			}

			s.Inputs = append(s.Inputs, input)

		case ast.Union, ast.Interface:
			s.Interfaces[schemaType.Name], err = b.buildInterface(schemaType)
			if err != nil {
				return nil, fmt.Errorf("unable to bind to interface: %w", err)
			}
		}
	}

	if s.Schema.Query != nil {
		s.QueryRoot = s.Objects.ByName(s.Schema.Query.Name)
	} else {
		return nil, errors.New("query entry point missing")
	}

	if s.Schema.Mutation != nil {
		s.MutationRoot = s.Objects.ByName(s.Schema.Mutation.Name)
	}

	if s.Schema.Subscription != nil {
		s.SubscriptionRoot = s.Objects.ByName(s.Schema.Subscription.Name)
	}

	if err := b.injectIntrospectionRoots(&s); err != nil {
		return nil, err
	}

	s.ReferencedTypes, err = b.buildTypes()
	if err != nil {
		return nil, fmt.Errorf("unable to build type references: %w", err)
	}
	markRootsUsedAsFieldType(s.Objects, s.ReferencedTypes)

	sort.Slice(s.Objects, func(i, j int) bool {
		return s.Objects[i].Name < s.Objects[j].Name
	})

	sort.Slice(s.Inputs, func(i, j int) bool {
		return s.Inputs[i].Name < s.Inputs[j].Name
	})

	if b.Binder.SawInvalid {
		// if we have a syntax error, show it
		err := cfg.Packages.Errors()
		if len(err) > 0 {
			return nil, err
		}

		// otherwise show a generic error message
		return nil, errors.New(
			"invalid types were encountered while traversing the go source code, this probably means the invalid code generated isnt correct. add try adding -v to debug",
		)
	}
	var sources []*ast.Source
	sources, err = SerializeTransformedSchema(cfg.Schema, cfg.Sources)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize transformed schema: %w", err)
	}

	wd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("failed to get working directory: %w", err)
	}
	s.AugmentedSources, err = augmentSources(sources, cfg.Sources, wd, cfg.Exec.Dir())
	if err != nil {
		return nil, err
	}

	return &s, nil
}

// augmentSources locates each of sources relative to outputDir, where wd is the directory
// source names are relative to. A source can be embedded only if it is one of verbatim, the
// sources generation started from, and is neither built-in nor outside outputDir. A source
// made up during generation, such as the schema with inlined arguments, has no file to embed,
// and its name may even be that of a file with other content.
func augmentSources(
	sources, verbatim []*ast.Source,
	wd, outputDir string,
) ([]AugmentedSource, error) {
	aSources := make([]AugmentedSource, 0, len(sources))
	for _, s := range sources {
		sourcePath := filepath.Join(wd, s.Name)
		relative, err := filepath.Rel(outputDir, sourcePath)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to compute path of %s relative to %s: %w",
				sourcePath,
				outputDir,
				err,
			)
		}
		relative = filepath.ToSlash(relative)
		aSources = append(aSources, AugmentedSource{
			RelativePath: relative,
			Embeddable: !strings.HasPrefix(relative, "..") && !s.BuiltIn &&
				slices.Contains(verbatim, s),
			BuiltIn: s.BuiltIn,
			Source:  s.Input,
		})
	}
	return aSources, nil
}

// injectIntrospectionRoots adds __type and __schema to the query object. The query
// type carries gqlparser's definitions of them (see Config.LoadSchema), and
// buildObject skips every field starting with "__", so they are built here from
// those definitions rather than from a copy that could drift from gqlparser's.
func (b *builder) injectIntrospectionRoots(s *Data) error {
	obj := s.Objects.ByName(b.Schema.Query.Name)
	if obj == nil {
		return errors.New("root query type must be defined")
	}

	for _, name := range []string{"__type", "__schema"} {
		def := b.Schema.Query.Fields.ForName(name)
		if def == nil {
			return fmt.Errorf("gqlparser did not add %s to the query type", name)
		}

		field, err := b.buildField(obj, def)
		if err != nil {
			return err
		}
		obj.Fields = append(obj.Fields, field)
	}

	return nil
}

// NeedsVariableCoercion reports whether generated CoerceVariables must walk the
// operation. gqlparser already coerces the default bindings of Int, Float,
// String, Boolean and ID; the walk is required when the schema can reject a
// value the parser accepted.
func (d *Data) NeedsVariableCoercion() bool {
	if d == nil || d.Schema == nil {
		return false
	}
	for _, schemaType := range d.Schema.Types {
		if schemaType.Kind == ast.Scalar && !isGraphQLBuiltinScalar(schemaType.Name) {
			return true
		}
	}
	if slices.ContainsFunc(d.Inputs, objectHasGQLUnmarshaler) {
		return true
	}
	for _, ref := range d.ReferencedTypes {
		if d.typeRefNeedsVariableCoercion(ref) {
			return true
		}
	}
	return false
}

func isGraphQLBuiltinScalar(name string) bool {
	switch name {
	case "Int", "Float", "String", "Boolean", "ID":
		return true
	default:
		return false
	}
}

func objectHasGQLUnmarshaler(obj *Object) bool {
	if obj == nil {
		return false
	}
	return typeHasGQLUnmarshaler(obj.Type)
}

func typeHasGQLUnmarshaler(t types.Type) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	named, ok := t.(*types.Named)
	if !ok {
		return false
	}
	for method := range types.NewMethodSet(types.NewPointer(named)).Methods() {
		name := method.Obj().Name()
		if name == "UnmarshalGQL" || name == "UnmarshalGQLContext" {
			return true
		}
	}
	return false
}

func (d *Data) typeRefNeedsVariableCoercion(ref *config.TypeReference) bool {
	if ref == nil || ref.Definition == nil {
		return false
	}
	switch ref.Definition.Kind {
	case ast.Scalar:
		if !isGraphQLBuiltinScalar(ref.Definition.Name) {
			return true
		}
		if ref.IsMarshaler || typeHasGQLUnmarshaler(ref.GO) {
			return true
		}
		if ref.Unmarshaler != nil && !isDefaultGraphQLUnmarshaler(ref.Unmarshaler) {
			return true
		}
		return builtinScalarBindingNeedsCoercion(ref)
	case ast.InputObject:
		return ref.IsMarshaler || ref.Unmarshaler != nil || typeHasGQLUnmarshaler(ref.GO)
	case ast.Enum:
		return d.enumBindingNeedsVariableCoercion(ref)
	default:
		return false
	}
}

func (d *Data) enumBindingNeedsVariableCoercion(ref *config.TypeReference) bool {
	if ref.HasEnumValues() {
		return false
	}
	if !ref.IsMarshaler && !typeHasGQLUnmarshaler(ref.GO) {
		return false
	}
	return !d.isGeneratedEnumModel(ref)
}

func (d *Data) isGeneratedEnumModel(ref *config.TypeReference) bool {
	if d == nil || d.Config == nil || ref == nil || ref.Definition == nil {
		return false
	}
	named := namedVariableCoercionType(ref.GO)
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return false
	}
	if named.Obj().Name() != ref.Definition.Name {
		return false
	}
	if named.Obj().Pkg().Path() != d.Config.Model.ImportPath() {
		return false
	}
	return d.enumUnmarshalerDefinedInModelFile(named)
}

func (d *Data) enumUnmarshalerDefinedInModelFile(named *types.Named) bool {
	if d.Config.Packages == nil || !d.Config.Model.IsDefined() {
		return false
	}
	pkg := d.Config.Packages.Load(d.Config.Model.ImportPath())
	if pkg == nil || pkg.Fset == nil {
		return false
	}
	modelFile := filepath.Base(d.Config.Model.Filename)
	found := false
	for method := range types.NewMethodSet(types.NewPointer(named)).Methods() {
		name := method.Obj().Name()
		if name != "UnmarshalGQL" && name != "UnmarshalGQLContext" {
			continue
		}
		found = true
		if filepath.Base(pkg.Fset.Position(method.Obj().Pos()).Filename) != modelFile {
			return false
		}
	}
	return found
}

func namedVariableCoercionType(t types.Type) *types.Named {
	t = unwrapVariableCoercionType(t)
	named, _ := t.(*types.Named)
	return named
}

func isDefaultGraphQLUnmarshaler(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil {
		return false
	}
	if fn.Pkg().Path() != "github.com/99designs/gqlgen/graphql" {
		return false
	}
	switch fn.Name() {
	case "UnmarshalInt", "UnmarshalInt32", "UnmarshalInt64",
		"UnmarshalFloat", "UnmarshalFloatContext",
		"UnmarshalString", "UnmarshalBoolean", "UnmarshalID":
		return true
	default:
		return false
	}
}

func builtinScalarBindingNeedsCoercion(ref *config.TypeReference) bool {
	goType := unwrapVariableCoercionType(ref.GO)
	if goType == nil {
		return true
	}
	switch ref.Definition.Name {
	case "Int":
		return intBindingNeedsCoercion(goType)
	case "Float":
		return !goTypeHasBasicKind(goType, types.Float64)
	case "String", "ID":
		return !goTypeHasBasicKind(goType, types.String)
	case "Boolean":
		return !goTypeHasBasicKind(goType, types.Bool)
	default:
		return true
	}
}

func intBindingNeedsCoercion(goType types.Type) bool {
	basic := goBasicType(goType)
	if basic == nil || basic.Info()&types.IsInteger == 0 {
		return true
	}
	if basic.Info()&types.IsUnsigned != 0 {
		return true
	}
	switch basic.Kind() {
	case types.Int64:
		return false
	case types.Int:
		return strconv.IntSize < 64
	default:
		return true
	}
}

func unwrapVariableCoercionType(t types.Type) types.Type {
	for t != nil {
		t = types.Unalias(t)
		switch u := t.(type) {
		case *types.Pointer:
			t = u.Elem()
		case *types.Slice:
			t = u.Elem()
		case *types.Array:
			t = u.Elem()
		case *types.Named:
			if u.Origin().String() == "github.com/99designs/gqlgen/graphql.Omittable[T any]" {
				t = u.TypeArgs().At(0)
				continue
			}
			return t
		default:
			return t
		}
	}
	return nil
}

func goBasicType(t types.Type) *types.Basic {
	t = unwrapVariableCoercionType(t)
	if t == nil {
		return nil
	}
	if named, ok := t.(*types.Named); ok {
		t = named.Underlying()
	}
	basic, _ := t.(*types.Basic)
	return basic
}

func goTypeHasBasicKind(t types.Type, kind types.BasicKind) bool {
	basic := goBasicType(t)
	return basic != nil && basic.Kind() == kind
}
