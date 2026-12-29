// introspection implements the spec defined in
// https://github.com/facebook/graphql/blob/master/spec/Section%204%20--%20Introspection.md#schema-introspection
package introspection

import (
	"github.com/vektah/gqlparser/v2/ast"
)

type (
	Directive struct {
		Name        string
		description string
		Locations   []string
		// Args holds every argument, including deprecated ones. Introspection
		// reports VisibleArgs instead.
		Args         []InputValue
		IsRepeatable bool
	}

	EnumValue struct {
		Name        string
		description string
		deprecation *ast.Directive
	}

	Field struct {
		Name        string
		description string
		Type        *Type
		// Args holds every argument, including deprecated ones. Introspection
		// reports VisibleArgs instead.
		Args        []InputValue
		deprecation *ast.Directive
	}

	InputValue struct {
		Name         string
		description  string
		DefaultValue *string
		Type         *Type
		deprecation  *ast.Directive
	}
)

// WrapSchema returns the introspection view of schema, which must have been loaded with
// validation, as gqlparser.LoadSchema does: validation binds each directive to its definition,
// and without that the default reason of @deprecated is unknown and reported as null.
func WrapSchema(schema *ast.Schema) *Schema {
	return &Schema{schema: schema}
}

func (f *EnumValue) Description() *string {
	if f.description == "" {
		return nil
	}
	return &f.description
}

func (f *EnumValue) IsDeprecated() bool {
	return f.deprecation != nil
}

func (f *EnumValue) DeprecationReason() *string {
	return deprecationReason(f.deprecation)
}

func (f *Field) Description() *string {
	if f.description == "" {
		return nil
	}
	return &f.description
}

func (f *Field) IsDeprecated() bool {
	return f.deprecation != nil
}

func (f *Field) DeprecationReason() *string {
	return deprecationReason(f.deprecation)
}

func (f *InputValue) IsDeprecated() bool {
	return f.deprecation != nil
}

func (f *InputValue) DeprecationReason() *string {
	return deprecationReason(f.deprecation)
}

// deprecationReason returns the reason argument of a @deprecated directive, or nil when there is
// no directive or its reason is null. An omitted reason takes the default the schema declares for
// @deprecated, "No longer supported" in the prelude, since a schema may declare the directive
// itself. The arguments of a directive in a schema are constants, so resolving them cannot fail.
func deprecationReason(deprecation *ast.Directive) *string {
	if deprecation == nil {
		return nil
	}

	reason, ok := deprecation.ArgumentMap(nil)["reason"].(string)
	if !ok {
		return nil
	}
	return &reason
}

func (f *InputValue) Description() *string {
	if f.description == "" {
		return nil
	}
	return &f.description
}

func (f *Directive) Description() *string {
	if f.description == "" {
		return nil
	}
	return &f.description
}

// VisibleArgs returns the arguments that __Directive.args reports: all of Args
// when includeDeprecated is true, otherwise only those not marked @deprecated.
func (f *Directive) VisibleArgs(includeDeprecated bool) []InputValue {
	return visibleInputValues(f.Args, includeDeprecated)
}

// VisibleArgs returns the arguments that __Field.args reports: all of Args when
// includeDeprecated is true, otherwise only those not marked @deprecated.
func (f *Field) VisibleArgs(includeDeprecated bool) []InputValue {
	return visibleInputValues(f.Args, includeDeprecated)
}

// visibleInputValues filters out deprecated values unless includeDeprecated is
// set, which is how the spec defines every includeDeprecated argument. It
// returns values itself when nothing is filtered.
func visibleInputValues(values []InputValue, includeDeprecated bool) []InputValue {
	if includeDeprecated {
		return values
	}
	visible := make([]InputValue, 0, len(values))
	for _, v := range values {
		if !v.IsDeprecated() {
			visible = append(visible, v)
		}
	}
	return visible
}
