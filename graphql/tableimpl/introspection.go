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
	nonNullLeaf := nonNull
	nonNullLeaf.Leaf = true
	nullable := nonNull
	nullable.Nullable = true
	locations := ListOut(
		MarshalFunc[EC]("__DirectiveLocation!", graphql.MarshalString),
		nonNullLeaf,
	)
	types := listObjectOut[EC, introspection.Type](&typ, nonNull)
	typesOrNull := listObjectOut[EC, introspection.Type](&typ, nullable)
	fields := listObjectOut[EC, introspection.Field](&field, nullable)
	args := listObjectOut[EC, introspection.InputValue](&inputValue, nonNull)
	inputFields := listObjectOut[EC, introspection.InputValue](&inputValue, nullable)
	enumValues := listObjectOut[EC, introspection.EnumValue](&enumValue, nullable)
	directives := listObjectOut[EC, introspection.Directive](&directive, nonNull)

	s.defaultTypes["__Schema"] = reflect.TypeFor[*introspection.Schema]()
	s.defaultTypes["__Type"] = reflect.TypeFor[*introspection.Type]()

	schema.Init(s, "__Schema", resolveSchema[EC], []Field[EC]{
		{Name: "description", Case: 1, IsMethod: true, Out: stringPtr},
		{Name: "types", Case: 2, IsMethod: true, Out: types},
		{Name: "queryType", Case: 3, IsMethod: true, Type: typePtr},
		{Name: "mutationType", Case: 4, IsMethod: true, Type: typePtr},
		{Name: "subscriptionType", Case: 5, IsMethod: true, Type: typePtr},
		{Name: "directives", Case: 6, IsMethod: true, Out: directives},
	})
	typ.Init(s, "__Type", resolveType[EC], []Field[EC]{
		{Name: "kind", Case: 1, IsMethod: true, Out: typeKind},
		{Name: "name", Case: 2, IsMethod: true, Out: stringPtr},
		{Name: "description", Case: 3, IsMethod: true, Out: stringPtr},
		{Name: "specifiedByURL", Case: 4, IsMethod: true, Out: stringPtr},
		{Name: "fields", Case: 5, IsMethod: true, Args: includeDeprecated, Out: fields},
		{Name: "interfaces", Case: 6, IsMethod: true, Out: typesOrNull},
		{Name: "possibleTypes", Case: 7, IsMethod: true, Out: typesOrNull},
		{Name: "enumValues", Case: 8, IsMethod: true, Args: includeDeprecated, Out: enumValues},
		{Name: "inputFields", Case: 9, IsMethod: true, Args: includeDeprecated, Out: inputFields},
		{Name: "ofType", Case: 10, IsMethod: true, Type: typePtr},
		{Name: "isOneOf", Case: 11, IsMethod: true, Out: boolean},
	})
	field.Init(s, "__Field", resolveField[EC], []Field[EC]{
		{Name: "name", Case: 1, Out: nonNullString},
		{Name: "description", Case: 2, IsMethod: true, Out: stringPtr},
		{Name: "args", Case: 3, IsMethod: true, Args: includeDeprecated, Out: args},
		{Name: "type", Case: 4, Type: typePtr},
		{Name: "isDeprecated", Case: 5, IsMethod: true, Out: nonNullBoolean},
		{Name: "deprecationReason", Case: 6, IsMethod: true, Out: stringPtr},
	})
	inputValue.Init(s, "__InputValue", resolveInputValue[EC], []Field[EC]{
		{Name: "name", Case: 1, Out: nonNullString},
		{Name: "description", Case: 2, IsMethod: true, Out: stringPtr},
		{Name: "type", Case: 3, Type: typePtr},
		{Name: "defaultValue", Case: 4, Out: stringPtr},
		{Name: "isDeprecated", Case: 5, IsMethod: true, Out: nonNullBoolean},
		{Name: "deprecationReason", Case: 6, IsMethod: true, Out: stringPtr},
	})
	enumValue.Init(s, "__EnumValue", resolveEnumValue[EC], []Field[EC]{
		{Name: "name", Case: 1, Out: nonNullString},
		{Name: "description", Case: 2, IsMethod: true, Out: stringPtr},
		{Name: "isDeprecated", Case: 3, IsMethod: true, Out: nonNullBoolean},
		{Name: "deprecationReason", Case: 4, IsMethod: true, Out: stringPtr},
	})
	directive.Init(s, "__Directive", resolveDirective[EC], []Field[EC]{
		{Name: "name", Case: 1, Out: nonNullString},
		{Name: "description", Case: 2, IsMethod: true, Out: stringPtr},
		{Name: "isRepeatable", Case: 3, Out: nonNullBoolean},
		{Name: "locations", Case: 4, Out: locations},
		{Name: "args", Case: 5, IsMethod: true, Args: includeDeprecated, Out: args},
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
	case 1: // description
		return obj.Description(), nil
	case 2: // types
		return obj.Types(), nil
	case 3: // queryType
		return obj.QueryType(), nil
	case 4: // mutationType
		return obj.MutationType(), nil
	case 5: // subscriptionType
		return obj.SubscriptionType(), nil
	case 6: // directives
		return obj.Directives(), nil
	}
	return nil, NoCase(field)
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
	case 1: // kind
		return obj.Kind(), nil
	case 2: // name
		return obj.Name(), nil
	case 3: // description
		return obj.Description(), nil
	case 4: // specifiedByURL
		return obj.SpecifiedByURL(), nil
	case 5: // fields
		return obj.Fields(args["includeDeprecated"].(bool)), nil
	case 6: // interfaces
		return obj.Interfaces(), nil
	case 7: // possibleTypes
		return obj.PossibleTypes(), nil
	case 8: // enumValues
		return obj.EnumValues(args["includeDeprecated"].(bool)), nil
	case 9: // inputFields
		return obj.VisibleInputFields(args["includeDeprecated"].(bool)), nil
	case 10: // ofType
		return obj.OfType(), nil
	case 11: // isOneOf
		return obj.IsOneOf(), nil
	}
	return nil, NoCase(field)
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
	case 1: // name
		return obj.Name, nil
	case 2: // description
		return obj.Description(), nil
	case 3: // args
		return obj.VisibleArgs(args["includeDeprecated"].(bool)), nil
	case 4: // type
		return obj.Type, nil
	case 5: // isDeprecated
		return obj.IsDeprecated(), nil
	case 6: // deprecationReason
		return obj.DeprecationReason(), nil
	}
	return nil, NoCase(field)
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
	case 1: // name
		return obj.Name, nil
	case 2: // description
		return obj.Description(), nil
	case 3: // type
		return obj.Type, nil
	case 4: // defaultValue
		return obj.DefaultValue, nil
	case 5: // isDeprecated
		return obj.IsDeprecated(), nil
	case 6: // deprecationReason
		return obj.DeprecationReason(), nil
	}
	return nil, NoCase(field)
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
	case 1: // name
		return obj.Name, nil
	case 2: // description
		return obj.Description(), nil
	case 3: // isDeprecated
		return obj.IsDeprecated(), nil
	case 4: // deprecationReason
		return obj.DeprecationReason(), nil
	}
	return nil, NoCase(field)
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
	case 1: // name
		return obj.Name, nil
	case 2: // description
		return obj.Description(), nil
	case 3: // isRepeatable
		return obj.IsRepeatable, nil
	case 4: // locations
		return obj.Locations, nil
	case 5: // args
		return obj.VisibleArgs(args["includeDeprecated"].(bool)), nil
	}
	return nil, NoCase(field)
}
