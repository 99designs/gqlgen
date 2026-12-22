package executor

import (
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql/errcode"
)

// checkIfArguments rejects an explicit null for a variable used in @skip(if:) or
// @include(if:). Validation lets a nullable variable with a default into that
// non-null position, so without this check field collection panics on the null.
func checkIfArguments(set ast.SelectionSet, variables map[string]any) *gqlerror.Error {
	// Most requests carry no null variable, so spare them the walk.
	hasNull := false
	for _, v := range variables {
		hasNull = hasNull || v == nil
	}
	if !hasNull {
		return nil
	}

	visited := map[*ast.FragmentDefinition]bool{}

	var walk func(ast.SelectionSet) *gqlerror.Error
	walk = func(set ast.SelectionSet) *gqlerror.Error {
		for _, selection := range set {
			var directives ast.DirectiveList
			var children ast.SelectionSet
			var fragment *ast.FragmentDefinition

			switch s := selection.(type) {
			case *ast.Field:
				directives, children = s.Directives, s.SelectionSet
			case *ast.InlineFragment:
				directives, children = s.Directives, s.SelectionSet
			case *ast.FragmentSpread:
				directives, fragment = s.Directives, s.Definition
			}

			excluded := false
			for _, name := range []string{"skip", "include"} {
				d := directives.ForName(name)
				if d == nil {
					continue
				}
				arg := d.Arguments.ForName("if")
				if arg == nil {
					continue
				}
				value, err := arg.Value.Value(variables)
				if err != nil {
					continue
				}
				if value == nil {
					err := gqlerror.ErrorPathf(
						ast.Path{ast.PathName("variable"), ast.PathName(arg.Value.Raw)},
						"cannot be null",
					)
					errcode.Set(err, errcode.ValidationFailed)
					return err
				}
				excluded = excluded || value == (name == "skip")
			}

			// Nothing below an excluded selection is ever collected.
			if excluded {
				continue
			}

			if fragment != nil && !visited[fragment] {
				visited[fragment] = true
				children = fragment.SelectionSet
			}
			if err := walk(children); err != nil {
				return err
			}
		}
		return nil
	}

	return walk(set)
}
