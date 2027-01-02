package fieldset

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/templates"
)

// Set represents a FieldSet that is used in federation directives @key and @requires.
type Set []Field

// Field is the names of the fields on the path from a FieldSet's root to one
// of its leaves: the keys that lead to the leaf's value in an entity
// representation.
type Field []string

// Step is one field on the path from a FieldSet's root to one of its leaves.
type Step struct {
	// Name is the field's name, without arguments. It may be __typename.
	Name string
	// TypeCondition is the type named by the innermost inline fragment that
	// selects the field, or "" when the field is selected directly.
	TypeCondition string
}

// Path is the steps from a FieldSet's root to one of its leaves.
type Path []Step

// Field returns the field names along p. An inline fragment adds no level to
// an entity representation, so its type condition adds no name.
func (p Path) Field() Field {
	names := make(Field, len(p))
	for i, step := range p {
		names[i] = step.Name
	}
	return names
}

// Parse parses a FieldSet, the selection syntax of @key(fields:) and
// @requires(fields:).
//
// Requires: raw is a selection set without its enclosing braces.
// Ensures: one Path per leaf field, in document order, or none when raw is
// blank; or an error when ParseSelection rejects raw.
func Parse(raw string) ([]Path, error) {
	set, err := ParseSelection(raw)
	if err != nil {
		return nil, err
	}
	return appendPaths(nil, nil, "", set), nil
}

// ParseSelection parses a FieldSet into its selection set, for callers that
// validate it against a schema.
//
// Requires: raw is a selection set without its enclosing braces.
// Ensures: the selections of raw, or nil when raw is blank; or an error when
// raw is not a selection set, or uses an alias, a fragment spread or a
// directive, which a FieldSet cannot.
func ParseSelection(raw string) (ast.SelectionSet, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	doc, err := parser.ParseQuery(&ast.Source{Input: "{" + raw + "}"})
	if err != nil {
		return nil, fmt.Errorf("invalid field set %q: %w", raw, err)
	}
	// A stray "}" in raw closes the selection set early and starts another
	// definition.
	if len(doc.Operations) != 1 || len(doc.Fragments) != 0 {
		return nil, fmt.Errorf("invalid field set %q: unbalanced braces", raw)
	}
	set := doc.Operations[0].SelectionSet
	if err := checkFieldSet(set); err != nil {
		return nil, fmt.Errorf("invalid field set %q: %w", raw, err)
	}
	return set, nil
}

// checkFieldSet returns an error for the first selection in set that a
// FieldSet cannot have: an alias, a fragment spread or a directive.
func checkFieldSet(set ast.SelectionSet) error {
	for _, selection := range set {
		switch selection := selection.(type) {
		case *ast.Field:
			if selection.Alias != selection.Name {
				return fmt.Errorf("alias %q is not allowed", selection.Alias)
			}
			if err := checkNoDirectives(selection.Directives); err != nil {
				return err
			}
			if err := checkFieldSet(selection.SelectionSet); err != nil {
				return err
			}
		case *ast.InlineFragment:
			if err := checkNoDirectives(selection.Directives); err != nil {
				return err
			}
			if err := checkFieldSet(selection.SelectionSet); err != nil {
				return err
			}
		case *ast.FragmentSpread:
			return fmt.Errorf("fragment spread %q is not allowed", selection.Name)
		default:
			return errors.New("unknown selection")
		}
	}
	return nil
}

// appendPaths appends to paths a Path for each leaf of set, each starting with
// prefix; typeCondition is the condition of the inline fragment set is in.
//
// Requires: checkFieldSet accepts set.
func appendPaths(paths []Path, prefix Path, typeCondition string, set ast.SelectionSet) []Path {
	for _, selection := range set {
		switch selection := selection.(type) {
		case *ast.Field:
			path := append(
				slices.Clip(prefix),
				Step{Name: selection.Name, TypeCondition: typeCondition},
			)
			if len(selection.SelectionSet) == 0 {
				paths = append(paths, path)
				continue
			}
			paths = appendPaths(paths, path, "", selection.SelectionSet)
		case *ast.InlineFragment:
			condition := selection.TypeCondition
			if condition == "" {
				condition = typeCondition
			}
			paths = appendPaths(paths, prefix, condition, selection.SelectionSet)
		}
	}
	return paths
}

// checkNoDirectives returns an error naming the first of directives, if any.
// Federation rejects directive applications in a FieldSet.
func checkNoDirectives(directives ast.DirectiveList) error {
	if len(directives) > 0 {
		return fmt.Errorf("directive @%s is not allowed", directives[0].Name)
	}
	return nil
}

// New parses a FieldSet into the field names of each path in it, each after
// prefix. It panics if raw is not a valid FieldSet; use Parse to get an error.
func New(raw string, prefix []string) Set {
	paths, err := Parse(raw)
	if err != nil {
		panic(err.Error())
	}
	ret := make(Set, 0, len(paths))
	for _, path := range paths {
		ret = append(ret, append(slices.Clip(Field(prefix)), path.Field()...))
	}
	return ret
}

// FieldDefinition looks up a field in the type.
func (f Field) FieldDefinition(
	schemaType *ast.Definition,
	schema *ast.Schema,
) *ast.FieldDefinition {
	objType := schemaType
	def := objType.Fields.ForName(f[0])

	for _, part := range f[1:] {
		// A missing first or intermediate segment leaves def nil; return nil
		// (the "field not found" contract) rather than dereferencing it below.
		// The caller turns this into an actionable error.
		if def == nil {
			return nil
		}
		if objType.Kind != ast.Object {
			panic(fmt.Sprintf(`invalid sub-field reference "%s" in %v: `, objType.Name, f))
		}
		x := def.Type.Name()
		objType = schema.Types[x]
		if objType == nil {
			panic("invalid schema type: " + x)
		}
		def = objType.Fields.ForName(part)
	}
	if def == nil {
		return nil
	}
	ret := *def // shallow copy
	ret.Name = f.ToGoPrivate()

	return &ret
}

// TypeReference looks up the type of a field.
func (f Field) TypeReference(obj *codegen.Object, objects codegen.Objects) *codegen.Field {
	var def *codegen.Field

	for _, part := range f {
		def = fieldByName(obj, part)
		if def == nil {
			panic("unable to find field " + f[0])
		}
		obj = objects.ByName(def.TypeReference.Definition.Name)
	}
	return def
}

// ToGo converts a (possibly nested) field into a proper public Go name.
func (f Field) ToGo() string {
	var ret string

	var retSb91 strings.Builder
	for _, field := range f {
		retSb91.WriteString(templates.ToGo(field))
	}
	ret += retSb91.String()
	return ret
}

// ToGoPrivate converts a (possibly nested) field into a proper private Go name.
func (f Field) ToGoPrivate() string {
	var ret string

	var retSb101 strings.Builder
	for i, field := range f {
		if i == 0 {
			retSb101.WriteString(templates.ToGoPrivate(field))
			continue
		}
		retSb101.WriteString(templates.ToGo(field))
	}
	ret += retSb101.String()
	return ret
}

// Join concatenates the field parts with a string separator between. Useful in templates.
func (f Field) Join(str string) string {
	return strings.Join(f, str)
}

// JoinGo concatenates the Go name of field parts with a string separator between. Useful in
// templates.
func (f Field) JoinGo(str string) string {
	strs := []string{}

	for _, s := range f {
		strs = append(strs, templates.ToGo(s))
	}
	return strings.Join(strs, str)
}

func (f Field) LastIndex() int {
	return len(f) - 1
}

func fieldByName(obj *codegen.Object, name string) *codegen.Field {
	for _, field := range obj.Fields {
		field.Name = trimArgumentFromFieldName(field.Name)
		if field.Name == name {
			return field
		}
	}
	return nil
}

// trimArgumentFromFieldName removes any arguments from the field name.
// It removes any suffixes from the raw string, starting from the argument-open character `(`
func trimArgumentFromFieldName(raw string) string {
	return strings.Split(raw, "(")[0]
}
