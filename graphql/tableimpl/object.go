package tableimpl

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

// Marshal converts V into a response value. Generated code passes its marshal
// functions.
type Marshal[EC, V any] func(ctx context.Context, ec EC, sel ast.SelectionSet, v V) graphql.Marshaler

// Resolve resolves the field at index field of the table of an object type on obj, with
// the arguments unmarshaled into the field context. It returns any, so that directives
// and middleware can replace the value. Generated code declares one per object type, a
// function that switches on the index: what the compiler spends on a package grows with
// the number of its functions, and a closure per field would add one for every field of
// the schema. A field read from its object declares the value with the Go type that the
// field's Out marshals before it returns it, so that the compiler checks that the field
// has that type.
type Resolve[EC any] func(ctx context.Context, ec EC, obj any, field int, args map[string]any) (any, error)

// NoField is the error of a Resolve for an index that is not a field of its table, which
// means that the code was generated wrong.
func NoField(field int) error {
	return fmt.Errorf("tableimpl:the table has no field %d", field)
}

// Context is implemented by the generated executionContext: table mode generates OpCtx and
// AddDeferred, and ProcessDeferredGroup comes from the graphql.ExecutionContextState it
// embeds.
type Context interface {
	OpCtx() *graphql.OperationContext
	AddDeferred(n int32)
	ProcessDeferredGroup(dg graphql.DeferredGroup)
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

	// resolver resolves the fields of the object by their index.
	resolver Resolve[EC]
	// complexityRoot and complexityNames name the field of the ComplexityRoot that holds
	// the functions of the fields, and those of the fields without arguments, which
	// Schema.ComplexitiesOf reads. complexity computes the complexity of the fields with
	// arguments by their index. complexityRoot is empty when the ComplexityRoot has no
	// functions for the fields. See SetComplexity.
	complexityRoot  string
	complexityNames []string
	complexity      ComplexityOf[EC]
	// complexityIndex is the index of the object in the Complexities, which Link sets.
	complexityIndex int
	// sparse is set when InitSparse registered only field overrides, leaving Link to
	// populate all fields in schema order. allResolvers defaults IsResolver to true for
	// non-introspection fields of a sparse object.
	sparse       bool
	allResolvers bool
	fields       []field[EC]
	index        map[string]*field[EC]
}

// Field describes how one field of an object is resolved from Go. Generated code sets
// its name and what ties it to Go; Schema.Link reads the rest from the schema into field.
type Field[EC Context] struct {
	Name string
	// Concurrent is set for fields that are resolved in their own goroutine, and may
	// be deferred, besides the resolvers, which Link marks itself.
	Concurrent bool
	// IsMethod is set for fields read by calling a method, besides the resolvers.
	IsMethod   bool
	IsResolver bool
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

	// index is the position of the field in the table, by which the Resolve of the object
	// resolves it.
	index int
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
// index in fields, and registers it with s. Generated code calls it once, when it builds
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
// Link populates the full field list from the schema in order.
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

// InitSparseResolvers is like InitSparse with IsResolver defaulting to true for every
// non-introspection field.
//
//go:noinline
func (o *Object[EC]) InitSparseResolvers(
	s *Schema[EC],
	name string,
	resolve Resolve[EC],
	zero any,
	overrides []Field[EC],
) {
	o.InitSparse(s, name, resolve, zero, overrides)
	o.allResolvers = true
}

// SparseObject describes a sparse object with no field overrides for InitSparseObjects.
type SparseObject[EC Context] struct {
	Name    string
	Resolve Resolve[EC]
	Zero    any
}

// InitSparseObjects initializes each object in dst with the corresponding entry in specs.
//
//go:noinline
func InitSparseObjects[EC Context](s *Schema[EC], dst []Object[EC], specs []SparseObject[EC]) {
	if len(dst) != len(specs) {
		panic("tableimpl:InitSparseObjects length mismatch")
	}
	for i := range specs {
		sp := &specs[i]
		dst[i].InitSparse(s, sp.Name, sp.Resolve, sp.Zero, nil)
	}
}

// link reads what the tables leave to the schema: see Schema.Link.
func (o *Object[EC]) link(s *Schema[EC], name string) {
	def := s.definition(name)
	if o.sparse {
		byName := make(map[string]Field[EC], len(o.fields))
		var reservedOrder []string
		for i := range o.fields {
			f := o.fields[i].Field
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
			f := Field[EC]{Name: fd.Name, IsResolver: o.allResolvers}
			if ov, ok := byName[fd.Name]; ok {
				f = ov
				if o.allResolvers {
					f.IsResolver = true
				}
				delete(byName, fd.Name)
			}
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
	}
	if len(o.complexityNames) > len(o.fields) {
		panic("tableimpl:object " + strconv.Quote(o.Name) + " has complexity names for " +
			strconv.Itoa(len(o.complexityNames)) + " fields but " + strconv.Itoa(len(o.fields)))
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
	for i := range o.fields {
		s.linkPart(func() {
			f := &o.fields[i]
			fd := def.Fields.ForName(f.Name)
			if fd == nil {
				panic(fmt.Sprintf("tableimpl:type %s has no field %s", name, f.Name))
			}
			f.link(s, fd, sequential, o.sparse)
			if f.Out == nil {
				s.mismatch(fmt.Sprintf("tableimpl:no Out for %s.%s", name, f.Name))
			}
			if def == s.schema.Subscription && f.Stream == nil {
				s.mismatch(fmt.Sprintf("tableimpl:no Stream for %s.%s", name, f.Name))
			}
		})
	}
}

func (f *field[EC]) link(s *Schema[EC], fd *ast.FieldDefinition, sequential, sparse bool) {
	f.nonNull = fd.Type.NonNull
	f.takesArgs = f.IsMethod || f.IsResolver
	f.Concurrent = f.Concurrent || (f.IsResolver && !sequential)
	typ := s.definition(fd.Type.Name())
	f.rootValue = s.isRoot(typ)
	switch {
	case typ.Kind == ast.Object:
		f.children = s.objects[typ.Name]
		if f.children == nil {
			panic("tableimpl:the tables have no object " + strconv.Quote(typ.Name))
		}
	case len(typ.Fields) > 0:
		msg := "FieldContext.Child cannot be called on type " + string(typ.Kind)
		f.noChild = func(context.Context, graphql.CollectedField) (*graphql.FieldContext, error) {
			return nil, errors.New(msg)
		}
	default:
		msg := "field of type " + typ.Name + " does not have child fields"
		f.noChild = func(context.Context, graphql.CollectedField) (*graphql.FieldContext, error) {
			return nil, errors.New(msg)
		}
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

	out := graphql.NewFieldSet(fields)
	var deferred graphql.DeferredGroup
	for i, field := range fields {
		if field.Name == "__typename" {
			out.Values[i] = graphql.MarshalString(o.Name)
			continue
		}
		f := o.index[field.Name]
		if f == nil {
			panic("unknown field " + strconv.Quote(field.Name))
		}

		var rootCtx context.Context
		if operation {
			rootCtx = graphql.WithRootFieldContext(ctx, &graphql.RootFieldContext{
				Object: field.Name,
				Field:  field,
			})
		}

		if !f.Concurrent {
			if operation {
				out.Values[i] = oc.RootResolverMiddleware(
					rootCtx,
					func(ctx context.Context) graphql.Marshaler {
						return o.resolveField(ctx, ec, f, field, obj)
					},
				)
			} else {
				out.Values[i] = o.resolveField(ctx, ec, f, field, obj)
			}
			if f.isInvalid(out.Values[i]) {
				atomic.AddUint32(&out.Invalids, 1)
			}
			continue
		}

		// The concurrent fields are scheduled as the functions mode schedules them.
		resolve := func(ctx context.Context) graphql.Marshaler {
			return o.resolveField(ctx, ec, f, field, obj)
		}
		if operation {
			out.ResolveRootConcurrently(rootCtx, oc, i, !o.omitPanicHandler, f.nonNull, resolve)
			continue
		}
		// The functions mode makes the group for every object; it is only needed for a
		// deferred field, so it is made for the first.
		if field.IsDeferred() && deferred.FieldSet == nil {
			deferred = graphql.NewDeferredGroup(ctx)
		}
		out.ResolveConcurrently(oc, &deferred, i, !o.omitPanicHandler, f.nonNull, resolve)
	}

	out.Dispatch(ctx)
	if out.Invalids > 0 {
		return graphql.Null
	}

	if n := len(deferred.Defers); n > 0 {
		ec.AddDeferred(int32(min(n, math.MaxInt32)))
		ec.ProcessDeferredGroup(deferred)
	}

	return out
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
		res, _ := o.resolver(ctx, ec, obj, f.index, nil)
		return f.marshal(ctx, ec, field.Selections, fc, res)
	}

	res, err := o.resolve(&ctx, ec, f, field, obj)
	if err != nil {
		oc.Error(ctx, graphql.AddFieldLocationToError(ctx, err))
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
	if f.ResolveBatch != nil {
		// Only this closure holds the field, so that the others stay as small.
		next = func(rctx context.Context) (any, error) {
			*ctx = rctx
			return f.ResolveBatch(rctx, ec, obj, field)
		}
	} else {
		next = func(rctx context.Context) (any, error) {
			*ctx = rctx // use context from middleware stack in children
			var args map[string]any
			// Only the resolvers and the methods take arguments, whose values the
			// functions mode reads from the field context there. Middleware may have
			// replaced it.
			if len(f.args) > 0 && f.takesArgs {
				args = graphql.GetFieldContext(rctx).Args
			}
			return o.resolver(rctx, ec, obj, f.index, args)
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
		return f.Out.marshal(ctx, ec, sel, res)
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
	if fc.Args, err = parseArgs(ctx, ec, f.args, rawArgs, true); err != nil {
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
