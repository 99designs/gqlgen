package complexity

import (
	"context"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

func Calculate(
	ctx context.Context,
	es graphql.ExecutableSchema,
	op *ast.OperationDefinition,
	vars map[string]any,
	opts ...Option,
) int {
	os := defaultOptions
	for _, o := range opts {
		o(&os)
	}
	walker := complexityWalker{
		es:     es,
		schema: es.Schema(),
		vars:   vars,
		opts:   os,
	}
	return walker.selectionSetComplexity(ctx, op.SelectionSet)
}

type complexityWalker struct {
	es     graphql.ExecutableSchema
	schema *ast.Schema
	vars   map[string]any
	opts   complexityOptions
	// fragments caches the complexity of each named fragment, so a fragment spread many times
	// is walked once. Re-walking it at every spread grows exponentially when fragments nest.
	// Caching by name is only correct while a fragment's cost does not depend on where it is
	// spread: its fields are typed by its type condition and the variables belong to the
	// operation. Scoring a fragment by its spread site, such as evaluating @skip, @include or
	// narrowing type conditions to the parent type, needs a different cache key.
	fragments map[string]int
}

func (cw *complexityWalker) selectionSetComplexity(
	ctx context.Context,
	selectionSet ast.SelectionSet,
) int {
	var complexity int
	for _, selection := range selectionSet {
		switch s := selection.(type) {
		case *ast.Field:
			// Introspection meta fields (the only fields the GraphQL spec allows
			// to start with "__") are free: they read from the schema, not from
			// resolvers, so they should neither count against complexity limits
			// nor need ignore entries.
			if s.Name == "__typename" || s.Name == "__schema" || s.Name == "__type" {
				continue
			}

			fieldDefinition := cw.schema.Types[s.Definition.Type.Name()]

			if _, ok := cw.opts.ignoreFields[s.ObjectDefinition.Name+"."+s.Name]; ok {
				continue
			}

			var childComplexity int
			switch fieldDefinition.Kind {
			case ast.Object, ast.Interface, ast.Union:
				childComplexity = cw.selectionSetComplexity(ctx, s.SelectionSet)
			}

			args := s.ArgumentMap(cw.vars)
			var fieldComplexity int
			if s.ObjectDefinition.Kind == ast.Interface {
				fieldComplexity = cw.interfaceFieldComplexity(
					ctx,
					s.ObjectDefinition,
					fieldDefinition.Kind,
					s.Name,
					childComplexity,
					args,
				)
			} else {
				fieldComplexity = cw.fieldComplexity(
					ctx,
					s.ObjectDefinition,
					fieldDefinition.Kind,
					s.Name,
					childComplexity,
					args,
				)
			}
			complexity = safeAdd(complexity, fieldComplexity)

		case *ast.FragmentSpread:
			fragmentComplexity, ok := cw.fragments[s.Name]
			if !ok {
				fragmentComplexity = cw.selectionSetComplexity(ctx, s.Definition.SelectionSet)
				if cw.fragments == nil {
					cw.fragments = map[string]int{}
				}
				cw.fragments[s.Name] = fragmentComplexity
			}
			complexity = safeAdd(complexity, fragmentComplexity)

		case *ast.InlineFragment:
			complexity = safeAdd(complexity, cw.selectionSetComplexity(ctx, s.SelectionSet))
		}
	}
	return complexity
}

func (cw *complexityWalker) interfaceFieldComplexity(
	ctx context.Context,
	def *ast.Definition,
	fieldKind ast.DefinitionKind,
	field string,
	childComplexity int,
	args map[string]any,
) int {
	// Interfaces don't have their own separate field costs, so they have to assume the worst case.
	// We iterate over all implementors and choose the most expensive one.
	maxComplexity := 0
	implementors := cw.schema.GetPossibleTypes(def)
	for _, t := range implementors {
		fieldComplexity := cw.fieldComplexity(ctx, t, fieldKind, field, childComplexity, args)
		if fieldComplexity > maxComplexity {
			maxComplexity = fieldComplexity
		}
	}
	return maxComplexity
}

func (cw *complexityWalker) fieldComplexity(
	ctx context.Context,
	def *ast.Definition,
	fieldKind ast.DefinitionKind,
	field string,
	childComplexity int,
	args map[string]any,
) int {
	if customComplexity, ok := cw.es.Complexity(ctx, def.Name, field, childComplexity, args); ok &&
		customComplexity >= 1 {
		return customComplexity
	}

	// default complexity calculation
	defaultComplexity := 1
	switch fieldKind {
	case ast.Scalar, ast.Enum:
		defaultComplexity = cw.opts.fixedScalarValue // also defaults to 1 unless explicitly set
	}

	return safeAdd(defaultComplexity, childComplexity)
}

const maxInt = int(^uint(0) >> 1)

// safeAdd is a saturating add of a and b that ignores negative operands.
// If a + b would overflow through normal Go addition,
// it returns the maximum integer value instead.
//
// Adding complexities with this function prevents attackers from intentionally
// overflowing the complexity calculation to allow overly-complex queries.
//
// It also helps mitigate the impact of custom complexities that accidentally
// return negative values.
func safeAdd(a, b int) int {
	// Ignore negative operands.
	if a < 0 {
		if b < 0 {
			return 1
		}
		return b
	} else if b < 0 {
		return a
	}

	c := a + b
	if c < a {
		// Set c to maximum integer instead of overflowing.
		c = maxInt
	}
	return c
}
