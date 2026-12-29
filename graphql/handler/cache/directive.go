package cache

import (
	"fmt"
	"strconv"

	"github.com/vektah/gqlparser/v2/ast"
)

const directiveName = "cacheControl"

func validateDirective(schema *ast.Schema) error {
	d := schema.Directives[directiveName]
	if d == nil {
		return nil // Resolver hints can be used without a schema directive.
	}
	if d.IsRepeatable {
		return fmt.Errorf("@%s must not be repeatable", directiveName)
	}
	for _, loc := range d.Locations {
		switch loc {
		case ast.LocationFieldDefinition,
			ast.LocationObject,
			ast.LocationInterface,
			ast.LocationUnion:
		default:
			return fmt.Errorf("@%s is not supported on %s", directiveName, loc)
		}
	}
	for _, arg := range d.Arguments {
		switch arg.Name {
		case "maxAge":
			if arg.Type.String() != "Int" {
				return fmt.Errorf("@%s maxAge must have type Int", directiveName)
			}
		case "inheritMaxAge":
			if arg.Type.String() != "Boolean" {
				return fmt.Errorf("@%s inheritMaxAge must have type Boolean", directiveName)
			}
		case "scope":
			// Checked below, including when the definition leaves it out.
		default:
			return fmt.Errorf("@%s has unexpected argument %s", directiveName, arg.Name)
		}
	}
	arg := d.Arguments.ForName("scope")
	if arg != nil && arg.Type.NonNull && arg.Type.Elem == nil {
		t := schema.Types[arg.Type.Name()]
		if t != nil && t.Kind == ast.Enum && len(t.EnumValues) == 2 &&
			t.EnumValues.ForName(string(ScopePublic)) != nil &&
			t.EnumValues.ForName(string(ScopePrivate)) != nil {
			return nil
		}
	}
	return fmt.Errorf(
		"@%s scope must be a non-null enum with PUBLIC and PRIVATE values",
		directiveName,
	)
}

func fieldHint(schema *ast.Schema, field *ast.FieldDefinition) (h hint, composite, inherit bool) {
	if field == nil {
		return hint{}, false, false
	}
	if target := schema.Types[field.Type.Name()]; target != nil && target.IsCompositeType() {
		composite = true
		h, inherit = annotation(schema, target.Directives)
	}
	fieldHint, fieldInherits := annotation(schema, field.Directives)
	// A field overrides the return type per argument. inheritMaxAge omits a
	// default, but never discards an explicit maxAge from the return type.
	if fieldHint.hasMaxAge {
		h.maxAge, h.hasMaxAge = fieldHint.maxAge, true
	}
	if fieldHint.scope != "" {
		h.scope = fieldHint.scope
	}
	return h, composite, inherit || fieldInherits
}

func annotation(schema *ast.Schema, directives ast.DirectiveList) (h hint, inherit bool) {
	d := directives.ForName(directiveName)
	if d == nil {
		return hint{}, false
	}
	value := func(name string) *ast.Value {
		if arg := d.Arguments.ForName(name); arg != nil {
			return arg.Value
		}
		if def := schema.Directives[directiveName]; def != nil {
			if arg := def.Arguments.ForName(name); arg != nil {
				return arg.DefaultValue
			}
		}
		return nil
	}
	scope := value("scope")
	if scope == nil || (scope.Raw != string(ScopePublic) && scope.Raw != string(ScopePrivate)) {
		return hint{hasMaxAge: true}, false
	}
	h.scope = Scope(scope.Raw)
	if flag := value("inheritMaxAge"); flag != nil {
		inherit = flag.Kind == ast.BooleanValue && flag.Raw == "true"
	}
	if age := value("maxAge"); !inherit && age != nil && age.Kind != ast.NullValue {
		seconds, err := strconv.ParseInt(age.Raw, 10, 32)
		if err != nil || seconds < 0 {
			seconds = 0
		}
		h.maxAge, h.hasMaxAge = seconds, true
	}
	return h, inherit
}
