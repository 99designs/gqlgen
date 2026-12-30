// Package cache implements Apollo-style GraphQL cache hints and HTTP cache control.
package cache

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

// Scope controls whether a response can be cached by shared caches.
type Scope string

const (
	// ScopePublic allows shared caching.
	ScopePublic Scope = "PUBLIC"
	// ScopePrivate allows only private caching.
	ScopePrivate Scope = "PRIVATE"
)

// Extension reads @cacheControl from the schema and collects the hints of executed fields.
// Install it before other field extensions. Use a separate instance for each server
// and configure it before registration. [Middleware] is only needed to write HTTP headers.
type Extension struct {
	// DefaultMaxAge applies to root fields and non-inheriting composite fields
	// that did not set a max age. A positive value can opt unannotated data into
	// shared caching; leave it at zero unless that is safe for the entire schema.
	DefaultMaxAge time.Duration

	// SkipDirectiveValidation allows legacy definitions, including nullable scope.
	SkipDirectiveValidation bool
	schema                  *ast.Schema
	queryTypes              []string
	untrackedFields         map[*ast.FieldDefinition]struct{}
}

// ExtensionName returns the gqlgen extension name.
func (*Extension) ExtensionName() string { return "CacheControl" }

// Validate checks the @cacheControl definition, if present, and binds the extension to the schema.
func (e *Extension) Validate(es graphql.ExecutableSchema) error {
	schema := es.Schema()
	if e.DefaultMaxAge < 0 {
		return errors.New("cache control DefaultMaxAge must not be negative")
	}
	if !e.SkipDirectiveValidation {
		if err := validateDirective(schema); err != nil {
			return err
		}
	}
	e.schema = schema
	e.untrackedFields = rootTypedFields(schema)
	e.queryTypes = nil
	if schema.Query != nil {
		e.queryTypes = []string{schema.Query.Name}
		for _, t := range schema.GetImplements(schema.Query) {
			e.queryTypes = append(e.queryTypes, t.Name)
		}
	}
	return nil
}

// InterceptOperation initializes an isolated policy for a query or mutation.
func (e *Extension) InterceptOperation(
	ctx context.Context,
	next graphql.OperationHandler,
) graphql.ResponseHandler {
	op := graphql.GetOperationContext(ctx).Operation.Operation
	if op == ast.Query || op == ast.Mutation {
		ctx = context.WithValue(ctx, operationKey{}, &operationState{extension: e})
	}
	return next(ctx)
}

// InterceptField contributes the field's final hint to the request's cache policy.
func (e *Extension) InterceptField(ctx context.Context, next graphql.Resolver) (any, error) {
	state := getOperationState(ctx)
	if state == nil {
		return next(ctx)
	}
	fc := graphql.GetFieldContext(ctx)
	result, err := next(ctx)
	state.collect(fc, err)
	return result, err
}

type operationKey struct{}

func getOperationState(ctx context.Context) *operationState {
	state, _ := ctx.Value(operationKey{}).(*operationState)
	return state
}

type operationState struct {
	extension *Extension

	mu        sync.Mutex
	dynamic   map[*graphql.FieldContext]hint
	policy    hint
	rootCount int
	failed    bool
}

func (s *operationState) collect(fc *graphql.FieldContext, err error) {
	if fc == nil || fc.Field.Field == nil {
		s.mu.Lock()
		s.failed = true
		s.mu.Unlock()
		return
	}

	field := s.fieldDefinition(fc)
	h, composite, inherit := fieldHint(s.extension.schema, field)
	root := isRootField(fc)

	s.mu.Lock()
	defer s.mu.Unlock()
	if dynamic, ok := s.dynamic[fc]; ok {
		h = dynamic
		delete(s.dynamic, fc)
	}
	if err != nil || field == nil {
		s.failed = true
	}
	if root {
		s.rootCount++
	}
	if !h.hasMaxAge && (root || (composite && !inherit)) {
		h.maxAge = maxAgeSeconds(s.extension.DefaultMaxAge)
		h.hasMaxAge = true
	}
	s.policy.restrict(h)
}

func (s *operationState) fieldDefinition(fc *graphql.FieldContext) *ast.FieldDefinition {
	// A selection via an interface may have a different definition than the
	// executed object's field, including a covariantly narrowed return type.
	if fc.Field.ObjectDefinition != nil && fc.Field.ObjectDefinition.Name == fc.Object {
		return fc.Field.Definition
	}
	if obj := s.extension.schema.Types[fc.Object]; obj != nil {
		return obj.Fields.ForName(fc.Field.Name)
	}
	return nil
}

func isRootField(fc *graphql.FieldContext) bool {
	for parent := fc.Parent; parent != nil; parent = parent.Parent {
		if parent.Field.Field != nil {
			return false
		}
	}
	return true
}

// gqlgen generates no resolver middleware call for fields returning a root type.
// Include matching interface declarations because an implementation can narrow its return type.
func rootTypedFields(schema *ast.Schema) map[*ast.FieldDefinition]struct{} {
	var fields map[*ast.FieldDefinition]struct{}
	for _, obj := range schema.Types {
		if obj.Kind != ast.Object {
			continue
		}
		for _, field := range obj.Fields {
			target := schema.Types[field.Type.Name()]
			if target == nil || (target != schema.Query && target != schema.Mutation &&
				target != schema.Subscription) {
				continue
			}
			if fields == nil {
				fields = make(map[*ast.FieldDefinition]struct{})
			}
			fields[field] = struct{}{}
			for _, parent := range schema.GetImplements(obj) {
				if def := parent.Fields.ForName(field.Name); def != nil {
					fields[def] = struct{}{}
				}
			}
		}
	}
	return fields
}

func selectsUntrackedField(
	set ast.SelectionSet,
	fields map[*ast.FieldDefinition]struct{},
	visited map[*ast.FragmentDefinition]bool,
) bool {
	for _, sel := range set {
		switch node := sel.(type) {
		case *ast.Field:
			if _, skipped := fields[node.Definition]; skipped ||
				selectsUntrackedField(node.SelectionSet, fields, visited) {
				return true
			}
		case *ast.InlineFragment:
			if selectsUntrackedField(node.SelectionSet, fields, visited) {
				return true
			}
		case *ast.FragmentSpread:
			if frag := node.Definition; frag != nil && !visited[frag] {
				visited[frag] = true
				if selectsUntrackedField(frag.SelectionSet, fields, visited) {
					return true
				}
			}
		}
	}
	return false
}
