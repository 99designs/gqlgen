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
	// inheritMaxAge omits a default, but never discards an explicit maxAge from
	// the return type. An explicit scope still replaces the type's scope.
	h.replace(fieldHint)
	return h, composite, inherit || fieldInherits
}

func annotation(schema *ast.Schema, directives ast.DirectiveList) (h hint, inherit bool) {
	var d *ast.Directive
	for _, candidate := range directives {
		if candidate.Name != directiveName {
			continue
		}
		if d != nil {
			// With validation disabled, do not silently ignore a competing hint.
			return hint{hasMaxAge: true, scope: ScopePrivate}, false
		}
		d = candidate
	}
	if d == nil {
		return hint{}, false
	}

	if arg := d.Arguments.ForName("scope"); arg != nil {
		switch {
		case arg.Value.Kind == ast.NullValue:
		case arg.Value.Kind == ast.EnumValue &&
			(arg.Value.Raw == string(ScopePublic) || arg.Value.Raw == string(ScopePrivate)):
			h.scope = Scope(arg.Value.Raw)
		default:
			return hint{hasMaxAge: true, scope: ScopePrivate}, false
		}
	} else if def := schema.Directives[directiveName]; def != nil {
		// Apollo uses AST literals, not input defaults. Honor an omitted private
		// scope default anyway; ignoring it can expose data in a shared cache.
		if arg := def.Arguments.ForName("scope"); arg != nil && arg.DefaultValue != nil &&
			arg.DefaultValue.Kind == ast.EnumValue && arg.DefaultValue.Raw == string(ScopePrivate) {
			h.scope = ScopePrivate
		}
	}

	if arg := d.Arguments.ForName("inheritMaxAge"); arg != nil {
		switch arg.Value.Kind {
		case ast.BooleanValue:
			inherit = arg.Value.Raw == "true"
		case ast.NullValue:
		default:
			return hint{hasMaxAge: true, scope: h.scope}, false
		}
	}
	if inherit {
		return h, true
	}
	if arg := d.Arguments.ForName("maxAge"); arg != nil && arg.Value.Kind != ast.NullValue {
		h.hasMaxAge = true
		if arg.Value.Kind == ast.IntValue {
			if ttl, err := strconv.ParseInt(arg.Value.Raw, 10, 32); err == nil {
				h.maxAge = max(ttl, 0)
			}
		}
	}
	return h, false
}
