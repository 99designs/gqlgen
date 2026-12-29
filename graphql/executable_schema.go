//go:generate go tool -modfile=../bin/_tools/go.mod mockery --config=.mockery.yaml

package graphql

import (
	"context"
	"fmt"
	"slices"

	"github.com/vektah/gqlparser/v2/ast"
)

type ExecutableSchema interface {
	Schema() *ast.Schema

	Complexity(
		ctx context.Context,
		typeName, fieldName string,
		childComplexity int,
		args map[string]any,
	) (int, bool)
	Exec(ctx context.Context) ResponseHandler
}

// ExecutableSchemaWithEventContext is the optional interface a generated
// [ExecutableSchema] implements when at least one of its subscription fields
// is annotated with the @subscriptionContext directive. The graphql executor
// type-asserts for this interface; absence falls back to
// [ExecutableSchema.Exec] with no behavior change.
//
// Implementations must guarantee that the returned [ResponseHandlerWithContext]
// reports a context derived from the subscription's request context for every
// iteration — never an unrelated background context — so request-scoped
// values remain reachable.
type ExecutableSchemaWithEventContext interface {
	ExecutableSchema
	ExecWithEventContext(ctx context.Context) ResponseHandlerWithContext
}

// ExecutableSchemaWithVariableCoercion is the optional interface a generated
// [ExecutableSchema] implements so the executor can coerce variable values with
// the Go unmarshalers of the schema before the operation runs. The graphql
// executor type-asserts for this interface; absence leaves the current behavior
// unchanged, including for schemas generated before this method existed.
//
// CoerceVariables is called after variable values are coerced by the parser
// validator and before operation-context mutators. A non-nil error fails the
// request.
type ExecutableSchemaWithVariableCoercion interface {
	ExecutableSchema
	CoerceVariables(ctx context.Context) error
}

// CollectFields returns the fields of selSet that apply to an object, following the GraphQL
// spec's CollectFields: fragments whose type condition is not in satisfies are skipped, and the
// remaining fields are grouped into one [CollectedField] per response key.
//
// satisfies names the resolved object type plus every interface and union it belongs to, as
// generated code passes it. Validation then guarantees that fields sharing a response key can be
// merged, whichever fragment or abstract type they were selected through. A nil or empty
// satisfies applies every fragment regardless of its type condition; use it only to discover
// which fields were selected, since fields with the same name and alias from fragments on
// different object types are then merged too and the entry keeps the first one's arguments.
//
// Each entry holds the first field selected with its name and alias, and Selections holds the
// sub-selections of every field merged into it, in document order.
func CollectFields(
	reqCtx *OperationContext,
	selSet ast.SelectionSet,
	satisfies []string,
) []CollectedField {
	cacheKey := makeCollectFieldsCacheKey(selSet, satisfies)

	if cached, ok := reqCtx.collectFieldsCache.Get(cacheKey); ok {
		return cached
	}

	result := collectFields(reqCtx, selSet, satisfies, map[string]bool{}, false)

	return reqCtx.collectFieldsCache.Add(cacheKey, result)
}

func collectFields(
	reqCtx *OperationContext,
	selSet ast.SelectionSet,
	satisfies []string,
	visited map[string]bool,
	parentIsDeferredFragment bool,
) []CollectedField {
	groupedFields := make([]CollectedField, 0, len(selSet))

	for _, sel := range selSet {
		switch sel := sel.(type) {
		case *ast.Field:
			if !shouldIncludeNode(sel.Directives, reqCtx.Variables) {
				continue
			}
			f, _ := getOrCreateAndAppendField(&groupedFields, CollectedField{Field: sel})

			if !parentIsDeferredFragment {
				f.IsNonDeferrable = true
			}
			f.Selections = append(f.Selections, sel.SelectionSet...)

		case *ast.InlineFragment:
			if !shouldIncludeNode(sel.Directives, reqCtx.Variables) {
				continue
			}
			if !doesFragmentConditionMatch(sel.TypeCondition, satisfies) {
				continue
			}

			shouldDefer, label := deferrable(sel.Directives, reqCtx.Variables)
			childFields := collectFields(
				reqCtx,
				sel.SelectionSet,
				satisfies,
				visited,
				shouldDefer || parentIsDeferredFragment,
			)
			mergeFragmentFields(&groupedFields, childFields, shouldDefer, label)

		case *ast.FragmentSpread:
			fragmentName := sel.Name
			if _, seen := visited[fragmentName]; seen {
				continue
			}
			if !shouldIncludeNode(sel.Directives, reqCtx.Variables) {
				continue
			}
			visited[fragmentName] = true

			fragment := reqCtx.Doc.Fragments.ForName(fragmentName)
			if fragment == nil {
				// should never happen, validator has already run
				panic(fmt.Errorf("missing fragment %s", fragmentName))
			}
			if !doesFragmentConditionMatch(fragment.TypeCondition, satisfies) {
				continue
			}

			shouldDefer, label := deferrable(sel.Directives, reqCtx.Variables)

			childFields := collectFields(
				reqCtx,
				fragment.SelectionSet,
				satisfies,
				visited,
				shouldDefer || parentIsDeferredFragment,
			)
			mergeFragmentFields(&groupedFields, childFields, shouldDefer, label)

		default:
			panic(fmt.Errorf("unsupported %T", sel))
		}
	}

	return groupedFields
}

// mergeFragmentFields adds the fields collected from one fragment to
// groupedFields, merging each into the entry with its response key. When the
// fragment is deferred, every field it selects also records label.
func mergeFragmentFields(
	groupedFields *[]CollectedField,
	childFields []CollectedField,
	shouldDefer bool,
	label string,
) {
	for _, childField := range childFields {
		f, created := getOrCreateAndAppendField(groupedFields, childField)

		if !created {
			f.Selections = append(f.Selections, childField.Selections...)
			for _, d := range childField.Deferrables {
				f.Deferrables = appendDeferrable(f.Deferrables, d)
			}
			f.IsNonDeferrable = f.IsNonDeferrable || childField.IsNonDeferrable
		}

		if shouldDefer {
			f.Deferrables = appendDeferrable(f.Deferrables, &Deferrable{Label: label})
		}
	}
}

// appendDeferrable appends d to ds unless ds already holds d's label. See
// [CollectedField.Deferrables] for why a label is recorded once.
func appendDeferrable(ds []*Deferrable, d *Deferrable) []*Deferrable {
	if slices.ContainsFunc(ds, func(have *Deferrable) bool { return have.Label == d.Label }) {
		return ds
	}
	return append(ds, d)
}

type CollectedField struct {
	*ast.Field

	Selections ast.SelectionSet

	// IsNonDeferrable reports whether the field cannot be deferred,
	// regardless of what [Deferrables] reports. This is the case when the
	// same field is selected in a query from both within a deferred fragment,
	// and outside of one.
	//
	// Example - account cannot be deferred in this example:
	//	query {
	//		... @defer(label: "foo") {
	//			account {
	//				id
	//			}
	//		}
	//
	//		account {
	//			id
	//		}
	//	}
	IsNonDeferrable bool

	// Deferrables holds one entry per label of the @defer fragments the field
	// is selected in; an unlabeled @defer has the label "". A label is recorded
	// once however many of its fragments select the field: each label's
	// [FieldSetView] waits for one result per index it holds, and the field
	// resolves once, so a repeated label would leave its view waiting forever.
	Deferrables []*Deferrable
}

// IsDeferred reports whether this field's resolution should be deferred
// (collected into a [FieldSetView] keyed by every label in [Deferrables])
// rather than emitted in the initial response. A field is deferred when it
// appears inside at least one @defer fragment and is not also selected
// outside of one — the [IsNonDeferrable] flag overrides Deferrables.
func (f CollectedField) IsDeferred() bool {
	return len(f.Deferrables) > 0 && !f.IsNonDeferrable
}

func doesFragmentConditionMatch(typeCondition string, satisfies []string) bool {
	// To allow simplified "collect all" types behavior, pass an empty list of types
	// that the type condition must satisfy: we will apply the fragment regardless of
	// type condition.
	if len(satisfies) == 0 {
		return true
	}

	// When the type condition is not set (... { field }) we will apply the fragment
	// to any satisfying types.
	if typeCondition == "" {
		return true
	}

	// To handle abstract types we pass in a list of all known types that the current
	// type will satisfy.
	return slices.Contains(satisfies, typeCondition)
}

// getOrCreateAndAppendField returns the entry in c with f's name and alias,
// appending f as a new entry when there is none. created reports whether f
// was appended. It does not compare the types fields were selected on; see
// [CollectFields] for why that is safe.
func getOrCreateAndAppendField(
	c *[]CollectedField,
	f CollectedField,
) (_ *CollectedField, created bool) {
	for i, cf := range *c {
		if cf.Name == f.Name && cf.Alias == f.Alias {
			return &(*c)[i], false
		}
	}

	*c = append(*c, f)
	return &(*c)[len(*c)-1], true
}

func shouldIncludeNode(directives ast.DirectiveList, variables map[string]any) bool {
	if len(directives) == 0 {
		return true
	}

	skip, include := false, true

	if d := directives.ForName("skip"); d != nil {
		skip = resolveIfArgument(d, variables)
	}

	if d := directives.ForName("include"); d != nil {
		include = resolveIfArgument(d, variables)
	}

	return !skip && include
}

func deferrable(
	directives ast.DirectiveList,
	variables map[string]any,
) (shouldDefer bool, label string) {
	d := directives.ForName("defer")
	if d == nil {
		return false, ""
	}

	shouldDefer = true

	for _, arg := range d.Arguments {
		switch arg.Name {
		case "if":
			if value, err := arg.Value.Value(variables); err == nil {
				shouldDefer, _ = value.(bool)
			}
		case "label":
			if value, err := arg.Value.Value(variables); err == nil {
				label, _ = value.(string)
			}
		default:
			panic(fmt.Sprintf("defer: argument '%s' not supported", arg.Name))
		}
	}

	return shouldDefer, label
}

func resolveIfArgument(d *ast.Directive, variables map[string]any) bool {
	arg := d.Arguments.ForName("if")
	if arg == nil {
		panic(fmt.Sprintf("%s: argument 'if' not defined", d.Name))
	}
	value, err := arg.Value.Value(variables)
	if err != nil {
		panic(err)
	}
	ret, ok := value.(bool)
	if !ok {
		panic(fmt.Sprintf("%s: argument 'if' is not a boolean", d.Name))
	}
	return ret
}
