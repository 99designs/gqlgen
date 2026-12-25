package tableimpl

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

// Marshal converts V into a response value. Generated code passes its marshal
// functions.
type Marshal[EC, V any] func(ctx context.Context, ec EC, sel ast.SelectionSet, v V) graphql.Marshaler

// Resolve resolves the field of an object type whose Case is field on obj, with the
// arguments unmarshaled into the field context. It returns any, so that directives and
// middleware can replace the value. Generated code switches on the Case, and leaves out the
// fields that Link reads from the struct.
type Resolve[EC any] func(ctx context.Context, ec EC, obj any, field int, args map[string]any) (any, error)

// NoCase is the error of a Resolve for a Case that it does not have, which means that the
// code was generated wrong.
func NoCase(field int) error {
	return fmt.Errorf("tableimpl:the generated code has no field %d", field)
}

// NoField is the error of the Set of an Input for a field that it does not have, which means
// that the code was generated wrong.
func NoField(field string) error {
	return fmt.Errorf("tableimpl:the generated code has no field %s", field)
}

// Context is implemented by the generated executionContext: table mode generates OpCtx and
// AddDeferred, and ProcessDeferredGroup and FilterDeferredUnder come from the
// graphql.ExecutionContextState it embeds.
type Context interface {
	OpCtx() *graphql.OperationContext
	AddDeferred(n int32)
	ProcessDeferredGroup(dg graphql.DeferredGroup)
	deferredFilter
}

// deferredFilter drops the deferred groups under a location that resolved to null.
type deferredFilter interface {
	FilterDeferredUnder(ctx context.Context)
}

// fieldMiddleware is implemented by the generated executionContext when the schema
// declares directives that queries may put on fields. FieldMiddleware applies them.
type fieldMiddleware interface {
	FieldMiddleware(ctx context.Context, obj any, next graphql.Resolver) graphql.Resolver
}

// Object describes how a GraphQL object type is resolved from its Go value.
//
// Generated code declares one Object per object type in the tables of the executable
// schema, and calls Init with the Resolve of the type and its fields. What the schema
// says about the type, such as
// its interfaces and the types of its fields, Schema.Link reads from the schema. The
// object is passed around as any, so that one instantiation of the runtime serves every
// object type; the root operation types have no value and pass nil.
type Object[EC Context] struct {
	Name string

	implementors []string
	// omitPanicHandler is set when the generated code was configured not to recover
	// panics in resolvers.
	omitPanicHandler bool
	// fieldMiddleware is set when the execution context implements fieldMiddleware,
	// which EC decides, so that Link asserts it once rather than every field.
	fieldMiddleware bool
	// directives are the directives the schema declares on the object type. They run
	// around the resolver of every field that returns the type, inside the field's
	// own directives, as in the functions mode.
	directives []directive[EC]

	// resolver resolves the fields of the object by their Case.
	resolver Resolve[EC]
	// complexityRoot and complexityNames name the field of the ComplexityRoot that holds
	// the functions of the fields, and those of the fields without arguments, which
	// Schema.ComplexitiesOf reads. complexity computes the complexity of the fields with
	// arguments by their name. complexityRoot is empty when the ComplexityRoot has no
	// functions for the fields. See SetComplexity.
	complexityRoot  string
	complexityNames []ComplexityName
	complexity      ComplexityOf[EC]
	// complexityIndex is the index of the object in the Complexities, which Link sets.
	complexityIndex int
	// sparse is set when InitSparse registered only field overrides, leaving Link to
	// populate all fields in schema order.
	sparse bool
	fields []field[EC]
	index  map[string]*field[EC]
}

// Field describes how one field of an object is resolved from Go. Generated code sets
// its name and what ties it to Go; Schema.Link reads the rest from the schema into field.
type Field[EC Context] struct {
	Name string
	// Decl is what the schema declared for the field when the code was generated, as Decl
	// writes it, for the fields that generated code resolves or whose arguments it reads. It
	// asserts the types that these had, so that Link panics when the schema has changed.
	Decl string
	// Concurrent is set for fields that are resolved in their own goroutine, and may
	// be deferred, besides the resolvers, which Link marks itself.
	Concurrent bool
	// IsMethod is set for fields read by calling a method, besides the resolvers.
	IsMethod   bool
	IsResolver bool
	// Case is what the Resolve of the object knows the field by, from 1. Generated code
	// names it with a constant, so that a merge cannot tie a field to the case of another.
	// It is 0 for the fields that Link reads from the struct of the object, and for those
	// with a ResolveBatch.
	Case int
	// Args unmarshal the field's arguments, every one that the schema declares, in the
	// order the functions mode unmarshals them: the order the schema declares them, or
	// for a field bound to a method, the order of its parameters. Link matches them with
	// the schema by name.
	Args []Arg[EC]
	// Out marshals the value of the field's Go type. A value of another type that
	// implements graphql.Marshaler is used as it is.
	Out *Out[EC]
	// Type is set instead of Out when Link derives the Out from the type of the field
	// and its Go type, which Type gives as a nil pointer to it.
	Type any
	// Stream is set for the fields of the subscription type. It receives the events
	// from the channel the resolver returns, and Out marshals each of them.
	Stream *Stream
	// ResolveBatch is set for the fields that a batch resolver resolves, in place of the
	// Resolve of the object. It takes the field as the request selects it, by whose
	// response name the batch resolver shares its results between the parents, and reads
	// the arguments from the field context, as in the functions mode.
	ResolveBatch func(ctx context.Context, ec EC, obj any, field graphql.CollectedField) (any, error)
}

type field[EC Context] struct {
	Field[EC]

	// index is the position of the field in the table.
	index int
	// resolver is copied from the owning Object, or from the ExtendObject that names the
	// field, so that resolve closures do not need to capture both the Object and the
	// field.
	resolver Resolve[EC]
	// reader reads the field from the struct that the object is bound to, in place of
	// resolver.
	reader structReader
	// nonNull is set when the schema declares the field non-null.
	nonNull   bool
	takesArgs bool
	// rootValue is set for fields that return a root operation type, which are
	// marshaled without middleware or null checks.
	rootValue bool

	// Exactly one of children and noChild describes the field's type. They decide what
	// FieldContext.Child does.
	//
	// children is the object the field returns.
	children *Object[EC]
	// noChild is the FieldContext.Child of a field whose type is not an object, which
	// fails. It depends on the type alone, so Link builds it once rather than every
	// field context its own.
	noChild childFunc

	args []arg[EC]
	// directives are the directives the schema declares on the field, after those of
	// its type when the type is not an object. Those of an object type the field
	// returns are on children. The FIELD directives of the query are applied around
	// them by the executionContext's FieldMiddleware.
	directives []directive[EC]
}

// Out marshals the values of one Go type, given as any. There is one per type that fields
// return: generated code builds it with OutOf or a constructor such as ListOut or
// SelfOut, or leaves it to Link to derive (see derive.go).
type Out[EC any] struct {
	accept  func(v any) bool
	marshal func(ctx context.Context, ec EC, sel ast.SelectionSet, v any) graphql.Marshaler
	name    string
	// zero is the zero value of the Go type, which a directive that cannot run returns.
	zero any
}

// OutFor is the Out of the values of type V, with the Marshal of the type, which the
// generated code calls where it marshals values of the type itself: for the elements of
// lists, and in the functions it generates for the type references the combinators do not
// cover.
type OutFor[EC, V any] struct {
	*Out[EC]
	Marshal Marshal[EC, V]
}

// OutOf returns the Out of the values that m marshals.
//
//go:noinline
func OutOf[EC, V any](m Marshal[EC, V]) OutFor[EC, V] {
	var zero V
	return OutFor[EC, V]{Out: &Out[EC]{
		accept: func(v any) bool {
			_, ok := v.(V)
			return ok
		},
		marshal: func(ctx context.Context, ec EC, sel ast.SelectionSet, v any) graphql.Marshaler {
			// A nil of an interface type V reaches here as a nil any, from a
			// subscription event.
			x, _ := v.(V)
			return m(ctx, ec, sel, x)
		},
		name: fmt.Sprintf("%T", zero),
		zero: zero,
	}, Marshal: m}
}

// Init sets the object to the type called name, whose fields resolve resolves by their
// name, and registers it with s. Generated code calls it once, when it builds
// the tables of its package.
//
//go:noinline
func (o *Object[EC]) Init(s *Schema[EC], name string, resolve Resolve[EC], fields []Field[EC]) {
	fs := make([]field[EC], len(fields))
	*o = Object[EC]{
		Name:     name,
		resolver: resolve,
		fields:   fs,
		index:    make(map[string]*field[EC], len(fields)),
	}
	for i := range fields {
		fs[i] = field[EC]{Field: fields[i], index: i}
		o.index[fs[i].Name] = &fs[i]
	}
	if _, ok := s.objects[name]; ok {
		panic("tableimpl:object " + strconv.Quote(name) + " registered twice")
	}
	s.objects[name] = o
}

// InitSparse is like Init for objects whose fields follow the schema's field order:
// zero (if non-nil) registers the object's default Go type ((*T)(nil)) with s, and
// overrides lists only fields that need non-default flags, arguments, or marshalers.
// Link populates the full field list from the schema in order. When zero is a pointer to a
// struct, Link reads from it the fields that overrides give no Case or ResolveBatch, and
// resolve only resolves those with a Case: it is nil when there are none.
//
//go:noinline
func (o *Object[EC]) InitSparse(
	s *Schema[EC],
	name string,
	resolve Resolve[EC],
	zero any,
	overrides []Field[EC],
) {
	if zero != nil {
		s.RegisterType(name, zero)
	}
	var fs []field[EC]
	if len(overrides) > 0 {
		fs = make([]field[EC], len(overrides))
		for i := range overrides {
			fs[i] = field[EC]{Field: overrides[i]}
		}
	}
	*o = Object[EC]{
		Name:     name,
		resolver: resolve,
		sparse:   true,
		fields:   fs,
	}
	if _, ok := s.objects[name]; ok {
		panic("tableimpl:object " + strconv.Quote(name) + " registered twice")
	}
	s.objects[name] = o
}

// objectPart is what ExtendObject registers.
type objectPart[EC Context] struct {
	resolve Resolve[EC]
	fields  []Field[EC]
}

// ExtendObject registers resolve as the Resolve of some fields of the sparse object called
// name: fields are their entries. Generated code calls it for each schema file that adds
// fields to an object with extend type, so that the code of a field stays in the file
// generated for the schema file that declares it.
//
//go:noinline
func (s *Schema[EC]) ExtendObject(
	name string,
	resolve Resolve[EC],
	fields []Field[EC],
) {
	s.parts[name] = append(s.parts[name], objectPart[EC]{resolve, fields})
}

// linkParts has the fields of o resolved by the parts that name them, in place of the
// Resolve that InitSparse registered.
func (o *Object[EC]) linkParts(parts []objectPart[EC]) {
	for _, p := range parts {
		for i := range p.fields {
			// link reported the fields that the type does not have.
			if f := o.index[p.fields[i].Name]; f != nil {
				f.resolver = p.resolve
			}
		}
	}
}

// link reads what the tables leave to the schema: see Schema.Link.
func (o *Object[EC]) link(s *Schema[EC], name string) {
	def := s.definition(name)
	parts := s.parts[name]
	if len(parts) > 0 && !o.sparse {
		panic("tableimpl:ExtendObject of " + strconv.Quote(name) + ", which is not sparse")
	}
	for _, p := range parts {
		for i := range p.fields {
			o.fields = append(o.fields, field[EC]{Field: p.fields[i]})
		}
	}
	if o.sparse {
		byName := make(map[string]Field[EC], len(o.fields))
		var reservedOrder []string
		for i := range o.fields {
			f := o.fields[i].Field
			if _, ok := byName[f.Name]; ok {
				s.mismatch(fmt.Sprintf("tableimpl:%s.%s registered twice", name, f.Name))
				continue
			}
			byName[f.Name] = f
			if strings.HasPrefix(f.Name, "__") {
				reservedOrder = append(reservedOrder, f.Name)
			}
		}
		fs := make([]field[EC], 0, len(def.Fields))
		for _, fd := range def.Fields {
			if strings.HasPrefix(fd.Name, "__") {
				continue
			}
			f := byName[fd.Name]
			f.Name = fd.Name
			delete(byName, fd.Name)
			fs = append(fs, field[EC]{Field: f, index: len(fs)})
		}
		for _, rname := range reservedOrder {
			ov := byName[rname]
			delete(byName, rname)
			fs = append(fs, field[EC]{Field: ov, index: len(fs)})
		}
		for extra := range byName {
			s.mismatch(fmt.Sprintf("tableimpl:type %s has no field %s", name, extra))
		}
		o.fields = fs
		o.index = make(map[string]*field[EC], len(fs))
		for i := range fs {
			o.index[fs[i].Name] = &fs[i]
		}
		o.linkParts(parts)
	}
	o.omitPanicHandler = s.OmitPanicHandler
	_, o.fieldMiddleware = any(*new(EC)).(fieldMiddleware)
	o.implementors = []string{name}
	for _, abstract := range s.schema.GetImplements(def) {
		o.implementors = append(o.implementors, abstract.Name)
	}
	o.directives = s.applied(def.Directives, ast.LocationFieldDefinition)
	// The fields of the mutation type run one after the other.
	sequential := def == s.schema.Mutation
	var defFields map[string]*ast.FieldDefinition
	if len(def.Fields) > 8 {
		defFields = make(map[string]*ast.FieldDefinition, len(def.Fields))
		for _, fd := range def.Fields {
			defFields[fd.Name] = fd
		}
	}
	var slots *structSlots
	if t := s.defaultTypes[name]; o.sparse && !s.isRoot(def) && t != nil &&
		t.Kind() == reflect.Pointer &&
		t.Elem().Kind() == reflect.Struct {
		slots = newStructSlots(t.Elem())
	}
	resolved := o.resolver != nil || len(parts) > 0
	for i := range o.fields {
		s.linkObjectField(o, name, def, defFields, slots, i, sequential, resolved)
	}
}

func (s *Schema[EC]) linkObjectField(
	o *Object[EC],
	name string,
	def *ast.Definition,
	defFields map[string]*ast.FieldDefinition,
	slots *structSlots,
	i int,
	sequential, resolved bool,
) {
	defer func() {
		if v := recover(); v != nil {
			msg, ok := v.(string)
			if !ok || !strings.HasPrefix(msg, "tableimpl:") {
				panic(v)
			}
			s.mismatch(msg)
		}
	}()
	f := &o.fields[i]
	if f.resolver == nil {
		f.resolver = o.resolver
	}
	var fd *ast.FieldDefinition
	if defFields != nil {
		fd = defFields[f.Name]
	} else {
		fd = def.Fields.ForName(f.Name)
	}
	if fd == nil {
		panic(fmt.Sprintf("tableimpl:type %s has no field %s", name, f.Name))
	}
	s.checkDecl(name+"."+f.Name, f.Decl, fd)
	f.link(s, fd, sequential, o.sparse)
	switch {
	case f.ResolveBatch != nil:
	case f.Case == 0 && slots != nil && !f.IsResolver && !f.IsMethod && !f.rootValue:
		f.reader = slots.reader(o.Name, f.Name)
	case f.Case != 0 && f.resolver == nil,
		f.Case == 0 && (resolved || o.sparse && (f.IsResolver || f.IsMethod)):
		s.mismatch(fmt.Sprintf("tableimpl:no Resolve for %s.%s", name, f.Name))
	}
	if f.Out == nil {
		s.mismatch(fmt.Sprintf("tableimpl:no Out for %s.%s", name, f.Name))
	} else if f.reader.read != nil {
		// The schema may have changed since the code was generated, such as an embedded one.
		got, want := slots.typ.Field(f.reader.slot).Type, reflect.TypeOf(f.Out.zero)
		if want != nil && got != want {
			s.mismatch(fmt.Sprintf(
				"tableimpl:Go field for %s.%s in %s has type %s, want %s",
				name, f.Name, slots.typ, got, want,
			))
		}
	}
	if def == s.schema.Subscription && f.Stream == nil {
		s.mismatch(fmt.Sprintf("tableimpl:no Stream for %s.%s", name, f.Name))
	}
}

// Decl returns the arguments of fd and its type as the schema declares them, without what the
// runtime reads from the schema, such as the defaults of the arguments. See Field.Decl.
func Decl(fd *ast.FieldDefinition) string {
	if len(fd.Arguments) == 0 {
		return fd.Type.String()
	}
	args := make([]string, len(fd.Arguments))
	for i, arg := range fd.Arguments {
		args[i] = arg.Name + ": " + arg.Type.String()
	}
	return "(" + strings.Join(args, ", ") + "): " + fd.Type.String()
}

// checkDecl reports the field called name when the schema has changed since the code was
// generated with decl.
func (s *Schema[EC]) checkDecl(name, decl string, fd *ast.FieldDefinition) {
	if decl == "" {
		return
	}
	if got := Decl(fd); got != decl {
		s.mismatch(fmt.Sprintf(
			"tableimpl:the schema declares %s as %q, but the code was generated for %q",
			name, got, decl,
		))
	}
}

func (f *field[EC]) link(s *Schema[EC], fd *ast.FieldDefinition, sequential, sparse bool) {
	f.nonNull = fd.Type.NonNull
	f.takesArgs = f.IsMethod || f.IsResolver
	f.Concurrent = f.Concurrent || (f.IsResolver && !sequential)
	typ := s.definition(fd.Type.Name())
	f.rootValue = s.isRoot(typ)
	if typ.Kind == ast.Object {
		f.children = s.objects[typ.Name]
		if f.children == nil {
			panic("tableimpl:the tables have no object " + strconv.Quote(typ.Name))
		}
	} else {
		f.noChild = s.noChildFor(typ)
	}
	// The directives of a type that is not an object run around the fields that
	// return it, before the field's own; those of an object type run through children.
	if typ.Kind != ast.Object {
		f.directives = s.applied(typ.Directives, ast.LocationFieldDefinition)
	}
	f.directives = append(f.directives, s.applied(fd.Directives, "")...)
	if sparse && len(f.Args) == 0 && len(fd.Arguments) > 0 {
		f.args = make([]arg[EC], len(fd.Arguments))
		for i, decl := range fd.Arguments {
			in := s.defaultIn(decl.Type)
			if in == nil {
				panic("tableimpl:no default In for argument " + decl.Name + " of field " + fd.Name)
			}
			f.args[i] = arg[EC]{
				name:       decl.Name,
				typ:        in,
				directives: s.applied(decl.Directives, ""),
				nilOK:      in.nilable,
				withNull:   s.ArgumentDirectivesWithNull,
			}
		}
	} else {
		f.args = s.args(fd.Arguments, f.Args, "field "+fd.Name)
	}
	if f.Out == nil {
		if f.Type != nil {
			t, ok := goType(f.Type)
			if !ok {
				panic(notGoType("field "+fd.Name, f.Type))
			}
			f.Out = s.derivedOut(fd.Type, t)
		} else if out := s.defaultOut(fd.Type); out != nil {
			f.Out = out
		}
	}
}

// childFieldContext returns the field context of field, selected under this object. It
// backs FieldContext.Child for fields that return this object.
func (o *Object[EC]) childFieldContext(
	ctx context.Context,
	ec EC,
	field graphql.CollectedField,
) (*graphql.FieldContext, error) {
	f := o.index[field.Name]
	if f == nil {
		return nil, fmt.Errorf("no field named %q was found under type %s", field.Name, o.Name)
	}
	return o.fieldContext(ctx, ec, f, field)
}

// Marshal resolves the fields of obj selected by sel. A root operation type below the
// top of an operation, such as the type of a field query: Query!, resolves its fields
// as any other object does, as the functions mode does since it generates a nested
// root marshaler for it.
func (o *Object[EC]) Marshal(
	ctx context.Context,
	ec EC,
	sel ast.SelectionSet,
	obj any,
) graphql.Marshaler {
	return o.marshal(ctx, ec, sel, obj, false)
}

// MarshalOperation resolves the fields of o, the query or mutation type, selected by
// sel, the selection set of an operation. The fields run inside the root field
// middleware, with a root field context each, below an empty field context of the type.
// The subscription type is resolved by Subscribe instead.
func (o *Object[EC]) MarshalOperation(
	ctx context.Context,
	ec EC,
	sel ast.SelectionSet,
) graphql.Marshaler {
	return o.marshal(ctx, ec, sel, nil, true)
}

func (o *Object[EC]) marshal(
	ctx context.Context,
	ec EC,
	sel ast.SelectionSet,
	obj any,
	operation bool,
) graphql.Marshaler {
	oc := ec.OpCtx()
	fields := graphql.CollectFields(oc, sel, o.implementors)
	if operation {
		ctx = graphql.WithFieldContext(ctx, &graphql.FieldContext{Object: o.Name})
	}

	// marshal runs for every object of a response, often on the stack of a goroutine of
	// a list element or a concurrent field, which grows by copying when the frames on it
	// get large. Its frame is kept small: the work of the rare cases is done by the
	// methods it calls, whose frames are gone by the time the fields resolve.
	out := graphql.NewFieldSet(fields)
	var deferred *graphql.DeferredGroup
	for i := range fields {
		name := fields[i].Name
		if name == "__typename" {
			out.Values[i] = graphql.MarshalString(o.Name)
			continue
		}
		f := o.index[name]
		if f == nil {
			unknownField(name)
		}

		switch {
		case operation:
			o.resolveRootField(ctx, ec, out, i, f, fields[i])
		case f.Concurrent:
			deferred = o.resolveLater(ctx, ec, out, deferred, i, f, fields[i], obj)
		default:
			out.Values[i] = o.resolveField(ctx, ec, f, fields[i], obj)
			if f.isInvalid(out.Values[i]) {
				atomic.AddUint32(&out.Invalids, 1)
			}
		}
	}

	out.Dispatch(ctx)
	if out.Invalids > 0 {
		ec.FilterDeferredUnder(ctx)
		return graphql.Null
	}
	if deferred != nil {
		o.processDeferred(ec, deferred)
	}
	return out
}

func unknownField(name string) {
	panic("unknown field " + strconv.Quote(name))
}

// resolveLater schedules the concurrent field at i of out, as the functions mode
// schedules it, and returns deferred, the group of the deferred fields of the object. The
// functions mode makes the group for every object; it is only needed for a deferred field,
// so it is made for the first, and nil is passed for the others, which do not use it.
func (o *Object[EC]) resolveLater(
	ctx context.Context,
	ec EC,
	out *graphql.FieldSet,
	deferred *graphql.DeferredGroup,
	i int,
	f *field[EC],
	field graphql.CollectedField,
	obj any,
) *graphql.DeferredGroup {
	if field.IsDeferred() && deferred == nil {
		group := graphql.NewDeferredGroup(ctx)
		deferred = &group
	}
	resolve := func(ctx context.Context) graphql.Marshaler {
		return o.resolveField(ctx, ec, f, field, obj)
	}
	out.ResolveConcurrently(ec.OpCtx(), deferred, i, !o.omitPanicHandler, f.nonNull, resolve)
	return deferred
}

// processDeferred hands deferred, the group of the deferred fields of an object, to the
// execution context once the other fields have resolved.
func (o *Object[EC]) processDeferred(ec EC, deferred *graphql.DeferredGroup) {
	if n := len(deferred.Defers); n > 0 {
		ec.AddDeferred(int32(min(n, math.MaxInt32)))
		ec.ProcessDeferredGroup(*deferred)
	}
}

// resolveRootField resolves the field at i of out, a field of the root operation type,
// inside the root field middleware with a root field context. It is apart from marshal,
// which runs for every object of a response, so that the frame of marshal holds none of
// its locals: the fields of an object run on the stack of a goroutine of their own, which
// grows by copying when the frames on it get large.
func (o *Object[EC]) resolveRootField(
	ctx context.Context,
	ec EC,
	out *graphql.FieldSet,
	i int,
	f *field[EC],
	field graphql.CollectedField,
) {
	oc := ec.OpCtx()
	rootCtx := graphql.WithRootFieldContext(ctx, &graphql.RootFieldContext{
		Object: field.Name,
		Field:  field,
	})
	resolve := func(ctx context.Context) graphql.Marshaler {
		if f.Concurrent {
			growStack(0)
		}
		return o.resolveField(ctx, ec, f, field, nil)
	}
	if !f.Concurrent {
		out.Values[i] = oc.RootResolverMiddleware(rootCtx, resolve)
		if f.isInvalid(out.Values[i]) {
			atomic.AddUint32(&out.Invalids, 1)
		}
		return
	}
	// The concurrent fields are scheduled as the functions mode schedules them.
	out.ResolveRootConcurrently(rootCtx, oc, i, !o.omitPanicHandler, f.nonNull, resolve)
}

// isInvalid reports whether a resolved value makes the object null: a null in a
// non-null field, or a null that a field marked non-null at runtime asks to propagate.
func (f *field[EC]) isInvalid(res graphql.Marshaler) bool {
	if f.nonNull {
		return res == graphql.Null
	}
	return res == graphql.RequiredNull
}

// resolveField resolves one field of obj, as graphql.ResolveField does for the
// functions mode.
func (o *Object[EC]) resolveField(
	ctx context.Context,
	ec EC,
	f *field[EC],
	field graphql.CollectedField,
	obj any,
) (ret graphql.Marshaler) {
	oc := ec.OpCtx()
	fc, err := o.fieldContext(ctx, ec, f, field)
	if err != nil {
		return graphql.Null
	}
	ctx = graphql.WithFieldContext(ctx, fc)

	if !o.omitPanicHandler {
		defer func() {
			if r := recover(); r != nil {
				oc.Error(ctx, oc.Recover(ctx, r))
				ret = graphql.Null
			}
		}()
	}

	if f.rootValue {
		// The field returns an empty value of a root operation type, which cannot fail.
		res, _ := f.resolver(ctx, ec, obj, f.Case, nil)
		return f.marshal(ctx, ec, field.Selections, fc, res)
	}

	res, err := o.resolve(&ctx, ec, f, field, obj)
	if err != nil {
		oc.Error(ctx, err)
		if fc.NonNull && !f.nonNull {
			return graphql.RequiredNull
		}
		return graphql.Null
	}
	if res == nil {
		if f.nonNull || fc.NonNull {
			graphql.AddInvalidNullError(ctx, "")
		}
		if fc.NonNull && !f.nonNull {
			return graphql.RequiredNull
		}
		return graphql.Null
	}
	return f.marshal(ctx, ec, field.Selections, fc, res)
}

// resolve runs the resolver of the field f of o on obj inside the field's directives, the
// FIELD directives of the query and the resolver middleware. It sets *ctx to the context
// that the middleware passed to the resolver, which the children of the field use, and
// which the recover function gets when the resolver panics, as in the functions mode.
func (o *Object[EC]) resolve(
	ctx *context.Context,
	ec EC,
	f *field[EC],
	field graphql.CollectedField,
	obj any,
) (any, error) {
	var next graphql.Resolver
	switch {
	case f.ResolveBatch != nil:
		// Only this closure holds the field, so that the others stay as small.
		next = func(rctx context.Context) (any, error) {
			*ctx = rctx
			return f.ResolveBatch(rctx, ec, obj, field)
		}
	case f.reader.read != nil:
		next = f.reader.resolver(ctx, obj)
	default:
		next = func(rctx context.Context) (any, error) {
			*ctx = rctx // use context from middleware stack in children
			var args map[string]any
			// Only the resolvers and the methods take arguments, whose values the
			// functions mode reads from the field context there. Middleware may have
			// replaced it.
			if len(f.args) > 0 && f.takesArgs {
				args = graphql.GetFieldContext(rctx).Args
			}
			return f.resolver(rctx, ec, obj, f.Case, args)
		}
	}
	failed := failure{zero: f.Out.zero}
	if f.children != nil {
		next = chain(ec, obj, f.children.directives, next, failed)
	}
	next = chain(ec, obj, f.directives, next, failed)
	if o.fieldMiddleware {
		next = any(ec).(fieldMiddleware).FieldMiddleware(*ctx, obj, next)
	}
	return ec.OpCtx().ResolverMiddleware(*ctx, next)
}

// marshal marshals the resolved value res of f.
func (f *field[EC]) marshal(
	ctx context.Context,
	ec EC,
	sel ast.SelectionSet,
	fc *graphql.FieldContext,
	res any,
) graphql.Marshaler {
	if f.Out.accept(res) {
		fc.Result = res
		v := f.Out.marshal(ctx, ec, sel, res)
		if v == graphql.Null && !f.nonNull {
			return graphql.PropagateMarkedNull(ctx, v)
		}
		return v
	}
	if m, ok := res.(graphql.Marshaler); ok {
		fc.Result = m
		return m
	}
	graphql.AddErrorf(
		ctx,
		`unexpected type %T from middleware/directive chain, should be %s`,
		res,
		f.Out.name,
	)
	return graphql.Null
}

// fieldContext builds the field context of f and unmarshals its arguments.
func (o *Object[EC]) fieldContext(
	ctx context.Context,
	ec EC,
	f *field[EC],
	field graphql.CollectedField,
) (fc *graphql.FieldContext, err error) {
	fc = &graphql.FieldContext{
		Object:     o.Name,
		Field:      field,
		IsMethod:   f.IsMethod || f.IsResolver,
		IsResolver: f.IsResolver,
		Child:      f.child(ec),
	}
	if len(f.args) == 0 {
		return fc, nil
	}

	oc := ec.OpCtx()
	if !o.omitPanicHandler {
		defer func() {
			if r := recover(); r != nil {
				err = oc.Recover(ctx, r)
				oc.Error(ctx, err)
			}
		}()
	}
	ctx = graphql.WithFieldContext(ctx, fc)
	rawArgs := field.ArgumentMap(oc.Variables)
	if fc.Args, err = parseFieldArgs(ctx, ec, f.args, rawArgs); err != nil {
		oc.Error(ctx, err)
		return fc, err
	}
	return fc, nil
}

// childFunc is the type of FieldContext.Child.
type childFunc = func(context.Context, graphql.CollectedField) (*graphql.FieldContext, error)

// child returns the FieldContext.Child function of f.
func (f *field[EC]) child(ec EC) childFunc {
	if f.children == nil {
		return f.noChild
	}
	children := f.children
	return func(ctx context.Context, field graphql.CollectedField) (*graphql.FieldContext, error) {
		return children.childFieldContext(ctx, ec, field)
	}
}

// growStack grows the stack of the goroutine that resolves a concurrent root field to
// 8KB, when it is smaller, before the field resolves, so that it grows while it holds
// a few frames. A goroutine starts with a stack of 2KB, which grows by copying when the
// frames on it get large; the copy adjusts every frame on the stack, and costs the more
// the deeper it happens. The resolvers of the root fields, which read databases and
// call other services, often need more than 4KB, and their goroutine would then grow
// twice deep inside them. The functions mode grows the same stacks early as a side
// effect of the larger frames of its generated code.
//
// The frame of growStack is large enough that the check in its prologue grows the stack
// to 8KB, and n is never negative, so that the frame is not written: on a stack that
// is large enough, the call costs a call.
//
//go:noinline
func growStack(n int) {
	if n < 0 {
		var frame [5 << 10]byte
		keepFrame(frame[:])
	}
}

//go:noinline
func keepFrame([]byte) {}
