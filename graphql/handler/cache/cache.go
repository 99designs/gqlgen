// Package cache implements Apollo-style GraphQL cache hints and HTTP cache control.
package cache

import (
	"context"
	"sync"
	"time"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler/internal/httpresponse"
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
// Install it before other field extensions and serve the server with [Middleware].
// Use a separate instance for each server.
type Extension struct {
	schema          *ast.Schema
	queryTypes      []string
	untrackedFields map[*ast.FieldDefinition]struct{}
}

// ExtensionName returns the gqlgen extension name.
func (*Extension) ExtensionName() string { return "CacheControl" }

// Validate checks the @cacheControl definition, if present, and binds the extension to the schema.
func (e *Extension) Validate(es graphql.ExecutableSchema) error {
	schema := es.Schema()
	if err := validateDirective(schema); err != nil {
		return err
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

// InterceptOperation enables hint collection for a query served over eligible HTTP transports.
func (e *Extension) InterceptOperation(
	ctx context.Context,
	next graphql.OperationHandler,
) graphql.ResponseHandler {
	request, _ := httpresponse.GetObserver(ctx).(*requestState)
	if request != nil && request.eligible &&
		graphql.GetOperationContext(ctx).Operation.Operation == ast.Query {
		ctx = context.WithValue(ctx, operationKey{}, &operationState{extension: e})
	}
	return next(ctx)
}

// InterceptField contributes the field's final hint to the request's cache policy.
func (e *Extension) InterceptField(ctx context.Context, next graphql.Resolver) (any, error) {
	state, _ := ctx.Value(operationKey{}).(*operationState)
	if state == nil {
		return next(ctx)
	}
	fc := graphql.GetFieldContext(ctx)
	result, err := next(ctx)
	state.collect(fc, e.schema, err)
	return result, err
}

// Restrict sets or tightens the current resolver's cache hint. It cannot extend an
// explicit maxAge or move a private field to public scope. A nonpositive maxAge
// disables caching, as does a positive duration shorter than one second.
// It has no effect outside a field resolver served by Extension and Middleware.
func Restrict(ctx context.Context, scope Scope, maxAge time.Duration) {
	state, _ := ctx.Value(operationKey{}).(*operationState)
	if state == nil {
		return
	}
	fc := graphql.GetFieldContext(ctx)
	if fc == nil {
		return
	}
	seconds := max(int64(maxAge/time.Second), 0)
	if scope != ScopePublic && scope != ScopePrivate {
		seconds = 0
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.dynamic == nil {
		state.dynamic = make(map[*graphql.FieldContext]hint)
	}
	h := state.dynamic[fc]
	h.restrict(hint{maxAge: seconds, hasMaxAge: true, scope: scope})
	state.dynamic[fc] = h
}

type hint struct {
	maxAge    int64
	hasMaxAge bool
	scope     Scope
}

func (h *hint) restrict(other hint) {
	if other.hasMaxAge && (!h.hasMaxAge || other.maxAge < h.maxAge) {
		h.maxAge = other.maxAge
		h.hasMaxAge = true
	}
	if other.scope == ScopePrivate {
		h.scope = ScopePrivate
	}
}

type operationKey struct{}

type operationState struct {
	extension *Extension

	mu        sync.Mutex
	dynamic   map[*graphql.FieldContext]hint
	policy    hint
	rootCount int
}

func (s *operationState) collect(fc *graphql.FieldContext, schema *ast.Schema, err error) {
	if fc == nil || fc.Field.Field == nil || err != nil {
		s.mu.Lock()
		s.policy.restrict(hint{hasMaxAge: true})
		s.mu.Unlock()
		return
	}

	// Use the executed object's field. A selection via an interface can refer to a different
	// definition, including a different return type for a covariant implementation.
	field := fc.Field.Definition
	if fc.Field.ObjectDefinition == nil || fc.Field.ObjectDefinition.Name != fc.Object {
		if obj := schema.Types[fc.Object]; obj != nil {
			field = obj.Fields.ForName(fc.Field.Name)
		}
	}
	h, composite, inherit := fieldHint(schema, field)
	root := isRootField(fc)
	s.mu.Lock()
	defer s.mu.Unlock()
	if dynamic, ok := s.dynamic[fc]; ok {
		h.restrict(dynamic)
		delete(s.dynamic, fc)
	}
	if root {
		s.rootCount++
	}
	if !h.hasMaxAge && (field == nil || root || (composite && !inherit)) {
		h.hasMaxAge = true // Unhinted roots and non-inheriting composite fields default to zero.
	}
	s.policy.restrict(h)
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
