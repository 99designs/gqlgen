package cache

import (
	"context"
	"time"

	"github.com/99designs/gqlgen/graphql"
)

// Hint carries the optional parts of a cache policy. A nil MaxAge or an empty
// Scope leaves that part unchanged; a non-nil zero MaxAge disables caching.
// Durations are rounded down to whole seconds. Negative durations and invalid
// nonempty scopes disable caching.
type Hint struct {
	MaxAge *time.Duration
	Scope  Scope
}

// FieldHint returns a snapshot of the current resolver's hint, before applying
// the default max age. The second return value is false outside a tracked field.
func FieldHint(ctx context.Context) (Hint, bool) {
	state, fc := fieldState(ctx)
	if state == nil {
		return Hint{}, false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.currentFieldHint(fc).snapshot(), true
}

// HintFromType returns the annotation on a named object, interface or union.
// The second result is false outside a tracked operation or for an unknown or
// non-composite type. A type without an annotation returns an empty hint.
func HintFromType(ctx context.Context, name string) (Hint, bool) {
	state := getOperationState(ctx)
	if state == nil {
		return Hint{}, false
	}
	typ := state.extension.schema.Types[name]
	if typ == nil || !typ.IsCompositeType() {
		return Hint{}, false
	}
	h, _ := annotation(state.extension.schema, typ.Directives)
	return h.snapshot(), true
}

// SetHint replaces the supplied parts of the current resolver's hint, including
// parts set in the SDL. Only use it to relax a hint if the resolver can prove the
// returned data is safe under the new policy. It cannot relax other fields' or
// the operation's restrictions. Use [Restrict] to tighten without replacing.
func SetHint(ctx context.Context, h Hint) {
	updateFieldHint(ctx, h, true)
}

// Restrict sets or tightens parts of the current resolver's hint. It cannot
// extend an explicit max age or make a private field public.
func Restrict(ctx context.Context, h Hint) {
	updateFieldHint(ctx, h, false)
}

// OverallPolicy returns the accumulated policy of a tracked query or mutation.
// Inspect it after calling next in response middleware for the completed result,
// or in the HTTP response status callback. It does not account for HTTP status,
// cookies, errors, incremental delivery, or pre-existing headers.
func OverallPolicy(ctx context.Context) (Hint, bool) {
	state := getOperationState(ctx)
	if state == nil {
		return Hint{}, false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.policy.snapshot(), true
}

// RestrictOverallPolicy sets or tightens an operation-wide hint without bypassing
// field restrictions. It has no effect outside a tracked query or mutation.
func RestrictOverallPolicy(ctx context.Context, h Hint) {
	state := getOperationState(ctx)
	if state == nil {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	state.policy.restrict(normalizeHint(h))
}

func fieldState(ctx context.Context) (*operationState, *graphql.FieldContext) {
	state := getOperationState(ctx)
	fc := graphql.GetFieldContext(ctx)
	if state == nil || fc == nil || fc.Field.Field == nil {
		return nil, nil
	}
	return state, fc
}

func (s *operationState) currentFieldHint(fc *graphql.FieldContext) hint {
	if h, ok := s.dynamic[fc]; ok {
		return h
	}
	h, _, _ := fieldHint(s.extension.schema, s.fieldDefinition(fc))
	return h
}

func updateFieldHint(ctx context.Context, value Hint, replace bool) {
	state, fc := fieldState(ctx)
	if state == nil {
		return
	}
	incoming := normalizeHint(value)
	if !incoming.hasMaxAge && incoming.scope == "" {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	current := state.currentFieldHint(fc)
	if replace {
		current.replace(incoming)
	} else {
		current.restrict(incoming)
	}
	if state.dynamic == nil {
		state.dynamic = make(map[*graphql.FieldContext]hint)
	}
	state.dynamic[fc] = current
}

type hint struct {
	maxAge    int64
	hasMaxAge bool
	scope     Scope
}

func maxAgeSeconds(d time.Duration) int64 {
	return max(int64(d/time.Second), 0)
}

func normalizeHint(h Hint) hint {
	out := hint{scope: h.Scope}
	if h.MaxAge != nil {
		out.maxAge, out.hasMaxAge = maxAgeSeconds(*h.MaxAge), true
	}
	if h.Scope != "" && h.Scope != ScopePrivate && h.Scope != ScopePublic {
		out.maxAge, out.hasMaxAge, out.scope = 0, true, ScopePrivate
	}
	return out
}

func (h hint) snapshot() Hint {
	out := Hint{Scope: h.scope}
	if h.hasMaxAge {
		age := time.Duration(h.maxAge) * time.Second
		out.MaxAge = &age
	}
	return out
}

func (h *hint) replace(other hint) {
	if other.hasMaxAge {
		h.maxAge, h.hasMaxAge = other.maxAge, true
	}
	if other.scope != "" {
		h.scope = other.scope
	}
}

func (h *hint) restrict(other hint) {
	if other.hasMaxAge && (!h.hasMaxAge || other.maxAge < h.maxAge) {
		h.maxAge, h.hasMaxAge = other.maxAge, true
	}
	if other.scope != "" && h.scope != ScopePrivate {
		h.scope = other.scope
	}
}
