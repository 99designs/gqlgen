package tableimpl

import (
	"context"
	"fmt"

	"github.com/99designs/gqlgen/graphql"
)

// arg is one argument of a field or directive, as Schema.Link reads it from the schema.
type arg[EC Context] struct {
	name string
	// index is the position of the argument in the tables, where generated code reads
	// the value of a directive argument from: see DirectiveDef.Call.
	index int
	// directives are the directives applied to the argument. They receive the map of
	// raw arguments.
	directives []directive[EC]
	// nilOK is set when a directive may return nil for the argument, which is when
	// the argument's Go type can be nil.
	nilOK bool
	// withNull runs the directives even when the argument is absent, as set by
	// call_argument_directives_with_null.
	withNull bool
	// typ unmarshals the argument.
	typ *In[EC]
	// goType is the Go type of the argument that errors name, when it is not the name of
	// typ. See Arg.GoType.
	goType string
}

// Arg describes how one argument of a field or directive is unmarshaled from Go.
// Generated code sets its name and what ties it to Go; Schema.Link finds the argument of
// that name in the schema and reads the rest from there, so that the tables keep working
// when the schema declares the arguments in another order, and Link panics when the
// schema has no argument of that name.
type Arg[EC Context] struct {
	Name string
	// In unmarshals the argument.
	In *In[EC]
	// Default is set instead of In when the argument has the default In of its type, as an
	// argument of a field without Args has.
	Default bool
	// Type is set instead of In when Link derives the In from the type of the argument
	// and its Go type, which Type gives as a nil pointer to it. An argument with none
	// of the three is not bound to Go, such as one that the method of the field does not
	// take: it is left out, as the functions mode leaves it out of its arguments function.
	Type any
	// GoType is the Go type of the argument that errors name, as the generated package
	// writes it. Generated code gives it where the runtime would write the type
	// otherwise: reflect does not tell []byte from []uint8, nor interface{} from any.
	GoType string
}

// parseArgs unmarshals rawArgs into a map that holds a value of the argument's Go type
// for every argument, absent ones included. withPath adds the name of each argument to
// the path of its errors. The functions mode leaves it out for the arguments of the
// directives in the schema, which it unmarshals in place.
func parseArgs[EC Context](
	ctx context.Context,
	ec EC,
	args []arg[EC],
	rawArgs map[string]any,
	withPath bool,
) (map[string]any, error) {
	return parseArgsInto(ctx, ec, args, rawArgs, withPath, make(map[string]any, len(args)))
}

// parseFieldArgs may reuse the fresh map from Field.ArgumentMap if the keys match
// and no argument directive needs to see the raw values of earlier arguments.
func parseFieldArgs[EC Context](
	ctx context.Context, ec EC, args []arg[EC], raw map[string]any,
) (map[string]any, error) {
	if len(raw) != len(args) {
		return parseArgs(ctx, ec, args, raw, true)
	}
	for i := range args {
		if _, ok := raw[args[i].name]; !ok || len(args[i].directives) != 0 {
			return parseArgs(ctx, ec, args, raw, true)
		}
	}
	return parseArgsInto(ctx, ec, args, raw, true, raw)
}

func parseArgsInto[EC Context](
	ctx context.Context,
	ec EC,
	args []arg[EC],
	rawArgs map[string]any,
	withPath bool,
	res map[string]any,
) (map[string]any, error) {
	for i := range args {
		v, err := args[i].parse(ctx, ec, rawArgs, withPath)
		if err != nil {
			return nil, err
		}
		res[args[i].name] = v
	}
	return res, nil
}

// parseArgList unmarshals rawArgs, the arguments of a directive, into a slice of n, the
// number of arguments of the tables, that holds the value of each argument at its index:
// see DirectiveDef.Call. As for the functions mode, which unmarshals them in place, the
// errors do not name the arguments in their path.
func parseArgList[EC Context](
	ctx context.Context,
	ec EC,
	args []arg[EC],
	n int,
	rawArgs map[string]any,
) ([]any, error) {
	res := make([]any, n)
	for i := range args {
		v, err := args[i].parse(ctx, ec, rawArgs, false)
		if err != nil {
			return nil, err
		}
		res[args[i].index] = v
	}
	return res, nil
}

func (a *arg[EC]) parse(
	ctx context.Context,
	ec EC,
	rawArgs map[string]any,
	withPath bool,
) (any, error) {
	raw, ok := rawArgs[a.name]
	if len(a.directives) == 0 {
		if !ok {
			return a.typ.zero, nil
		}
		if withPath {
			ctx = graphql.WithPathContext(ctx, graphql.NewPathWithField(a.name))
		}
		return a.typ.unmarshal(ctx, ec, raw)
	}

	if !ok && !a.withNull {
		return a.typ.zero, nil
	}
	ctx = graphql.WithPathContext(ctx, graphql.NewPathWithField(a.name))
	next := func(ctx context.Context) (any, error) {
		// The directives receive rawArgs and may change it, so the argument is read when
		// they call next, as in the functions mode.
		raw, ok := rawArgs[a.name]
		if !ok {
			return a.typ.zero, nil
		}
		return a.typ.unmarshal(ctx, ec, raw)
	}
	tmp, err := run(ctx, ec, rawArgs, a.directives, next, failure{zero: a.typ.zero})
	if err != nil {
		return a.typ.zero, graphql.ErrorOnPath(ctx, err)
	}
	if a.typ.accept(tmp) {
		return tmp, nil
	}
	if a.nilOK && tmp == nil {
		return a.typ.zero, nil
	}
	goType := typeString(a.typ.goType)
	if a.goType != "" {
		goType = a.goType
	}
	return a.typ.zero, graphql.ErrorOnPath(ctx, fmt.Errorf(
		"unexpected type %T from directive, should be %s", tmp, goType))
}
