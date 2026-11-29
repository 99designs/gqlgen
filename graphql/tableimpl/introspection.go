package tableimpl

import (
	"context"
	"reflect"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/introspection"
)

// The types of introspection are the same in every schema, so the runtime builds their
// tables, which the generated code would otherwise build alike for every schema. The
// generator leaves them out when the schema binds them as gqlgen does by default: to the
// types of the graphql/introspection package, and their scalars and enums to the
// marshalers of the graphql package. A schema that binds String, Boolean or the enums of
// introspection to other marshalers, which the functions mode passes the values of
// introspection through as well, keeps the generated tables, which use them. Link builds
// the tables of the types that the generated code did not register.

// introspectionTypes are the names of the types of introspection, whose tables the runtime
// builds.
var introspectionTypes = []string{
	"__Schema", "__Type", "__Field", "__InputValue", "__EnumValue", "__Directive",
}

// initIntrospection registers the tables of the types of introspection that the generated
// code did not register, as the generator writes them for the default bindings, when the
// schema declares them, as every schema that gqlparser loads does. The lists marshal as
// the generated ones do, with the WorkerLimit and OmitPanicHandler of s.
func (s *Schema[EC]) initIntrospection() {
	if s.schema == nil || s.schema.Types["__Schema"] == nil {
		return
	}
	if s.objects["__Schema"] != nil {
		for _, name := range introspectionTypes {
			if s.objects[name] == nil {
				panic("tableimpl:the tables have __Schema but no object " + name)
			}
		}
		return
	}
	var schema, typ, field, inputValue, enumValue, directive Object[EC]

	nonNullString := s.Scalars.String.NonNull.Out
	stringPtr := s.Scalars.String.NullablePtr.Out
	nonNullBoolean := s.Scalars.Boolean.NonNull.Out
	boolean := s.Scalars.Boolean.Nullable.Out
	typeKind := OutOf(MarshalFunc[EC]("__TypeKind!", graphql.MarshalString)).Out
	includeDeprecated := []Arg[EC]{{Name: "includeDeprecated", In: s.Scalars.Boolean.InValue.In}}
	typePtr := (**introspection.Type)(nil)

	nonNull := ListOptions{
		ElemNonNull:      true,
		WorkerLimit:      s.WorkerLimit,
		OmitPanicHandler: s.OmitPanicHandler,
	}
	nullable := nonNull
	nullable.Nullable = true
	locations := ListOut(MarshalFunc[EC]("__DirectiveLocation!", graphql.MarshalString), nonNull)
	types := ListOut(MarshalObject[EC, introspection.Type](&typ), nonNull)
	typesOrNull := ListOut(MarshalObject[EC, introspection.Type](&typ), nullable)
	fields := ListOut(MarshalObject[EC, introspection.Field](&field), nullable)
	args := ListOut(MarshalObject[EC, introspection.InputValue](&inputValue), nonNull)
	inputFields := ListOut(MarshalObject[EC, introspection.InputValue](&inputValue), nullable)
	enumValues := ListOut(MarshalObject[EC, introspection.EnumValue](&enumValue), nullable)
	directives := ListOut(MarshalObject[EC, introspection.Directive](&directive), nonNull)

	s.defaultTypes["__Schema"] = reflect.TypeFor[*introspection.Schema]()
	s.defaultTypes["__Type"] = reflect.TypeFor[*introspection.Type]()

	schema.Init(s, "__Schema", resolveSchema[EC], []Field[EC]{
		{Name: "description", IsMethod: true, Out: stringPtr},
		{Name: "types", IsMethod: true, Out: types},
		{Name: "queryType", IsMethod: true, Type: typePtr},
		{Name: "mutationType", IsMethod: true, Type: typePtr},
		{Name: "subscriptionType", IsMethod: true, Type: typePtr},
		{Name: "directives", IsMethod: true, Out: directives},
	})
	typ.Init(s, "__Type", resolveType[EC], []Field[EC]{
		{Name: "kind", IsMethod: true, Out: typeKind},
		{Name: "name", IsMethod: true, Out: stringPtr},
		{Name: "description", IsMethod: true, Out: stringPtr},
		{Name: "specifiedByURL", IsMethod: true, Out: stringPtr},
		{Name: "fields", IsMethod: true, Args: includeDeprecated, Out: fields},
		{Name: "interfaces", IsMethod: true, Out: typesOrNull},
		{Name: "possibleTypes", IsMethod: true, Out: typesOrNull},
		{Name: "enumValues", IsMethod: true, Args: includeDeprecated, Out: enumValues},
		{Name: "inputFields", IsMethod: true, Args: includeDeprecated, Out: inputFields},
		{Name: "ofType", IsMethod: true, Type: typePtr},
		{Name: "isOneOf", IsMethod: true, Out: boolean},
	})
	field.Init(s, "__Field", resolveField[EC], []Field[EC]{
		{Name: "name", Out: nonNullString},
		{Name: "description", IsMethod: true, Out: stringPtr},
		{Name: "args", IsMethod: true, Args: includeDeprecated, Out: args},
		{Name: "type", Type: typePtr},
		{Name: "isDeprecated", IsMethod: true, Out: nonNullBoolean},
		{Name: "deprecationReason", IsMethod: true, Out: stringPtr},
	})
	inputValue.Init(s, "__InputValue", resolveInputValue[EC], []Field[EC]{
		{Name: "name", Out: nonNullString},
		{Name: "description", IsMethod: true, Out: stringPtr},
		{Name: "type", Type: typePtr},
		{Name: "defaultValue", Out: stringPtr},
		{Name: "isDeprecated", IsMethod: true, Out: nonNullBoolean},
		{Name: "deprecationReason", IsMethod: true, Out: stringPtr},
	})
	enumValue.Init(s, "__EnumValue", resolveEnumValue[EC], []Field[EC]{
		{Name: "name", Out: nonNullString},
		{Name: "description", IsMethod: true, Out: stringPtr},
		{Name: "isDeprecated", IsMethod: true, Out: nonNullBoolean},
		{Name: "deprecationReason", IsMethod: true, Out: stringPtr},
	})
	directive.Init(s, "__Directive", resolveDirective[EC], []Field[EC]{
		{Name: "name", Out: nonNullString},
		{Name: "description", IsMethod: true, Out: stringPtr},
		{Name: "isRepeatable", Out: nonNullBoolean},
		{Name: "locations", Out: locations},
		{Name: "args", IsMethod: true, Args: includeDeprecated, Out: args},
	})
}

// The Resolves of the types of introspection, as the generator writes them: each field
// returns the value of the Go type that its Out marshals.

func resolveSchema[EC any](
	_ context.Context,
	_ EC,
	o any,
	field int,
	_ map[string]any,
) (any, error) {
	obj := o.(*introspection.Schema)
	switch field {
	case 0:
		return obj.Description(), nil
	case 1:
		return obj.Types(), nil
	case 2:
		return obj.QueryType(), nil
	case 3:
		return obj.MutationType(), nil
	case 4:
		return obj.SubscriptionType(), nil
	case 5:
		return obj.Directives(), nil
	}
	return nil, NoField(field)
}

func resolveType[EC any](
	_ context.Context,
	_ EC,
	o any,
	field int,
	args map[string]any,
) (any, error) {
	obj := o.(*introspection.Type)
	switch field {
	case 0:
		return obj.Kind(), nil
	case 1:
		return obj.Name(), nil
	case 2:
		return obj.Description(), nil
	case 3:
		return obj.SpecifiedByURL(), nil
	case 4:
		return obj.Fields(args["includeDeprecated"].(bool)), nil
	case 5:
		return obj.Interfaces(), nil
	case 6:
		return obj.PossibleTypes(), nil
	case 7:
		return obj.EnumValues(args["includeDeprecated"].(bool)), nil
	case 8:
		return obj.VisibleInputFields(args["includeDeprecated"].(bool)), nil
	case 9:
		return obj.OfType(), nil
	case 10:
		return obj.IsOneOf(), nil
	}
	return nil, NoField(field)
}

func resolveField[EC any](
	_ context.Context,
	_ EC,
	o any,
	field int,
	args map[string]any,
) (any, error) {
	obj := o.(*introspection.Field)
	switch field {
	case 0:
		return obj.Name, nil
	case 1:
		return obj.Description(), nil
	case 2:
		return obj.VisibleArgs(args["includeDeprecated"].(bool)), nil
	case 3:
		return obj.Type, nil
	case 4:
		return obj.IsDeprecated(), nil
	case 5:
		return obj.DeprecationReason(), nil
	}
	return nil, NoField(field)
}

func resolveInputValue[EC any](
	_ context.Context,
	_ EC,
	o any,
	field int,
	_ map[string]any,
) (any, error) {
	obj := o.(*introspection.InputValue)
	switch field {
	case 0:
		return obj.Name, nil
	case 1:
		return obj.Description(), nil
	case 2:
		return obj.Type, nil
	case 3:
		return obj.DefaultValue, nil
	case 4:
		return obj.IsDeprecated(), nil
	case 5:
		return obj.DeprecationReason(), nil
	}
	return nil, NoField(field)
}

func resolveEnumValue[EC any](
	_ context.Context,
	_ EC,
	o any,
	field int,
	_ map[string]any,
) (any, error) {
	obj := o.(*introspection.EnumValue)
	switch field {
	case 0:
		return obj.Name, nil
	case 1:
		return obj.Description(), nil
	case 2:
		return obj.IsDeprecated(), nil
	case 3:
		return obj.DeprecationReason(), nil
	}
	return nil, NoField(field)
}

func resolveDirective[EC any](
	_ context.Context,
	_ EC,
	o any,
	field int,
	args map[string]any,
) (any, error) {
	obj := o.(*introspection.Directive)
	switch field {
	case 0:
		return obj.Name, nil
	case 1:
		return obj.Description(), nil
	case 2:
		return obj.IsRepeatable, nil
	case 3:
		return obj.Locations, nil
	case 4:
		return obj.VisibleArgs(args["includeDeprecated"].(bool)), nil
	}
	return nil, NoField(field)
}
