package execbehavior

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
)

func TestMarkNonNull(t *testing.T) {
	// newMarkedServer returns a server that marks the field named marked non-null, whose
	// child holds value, and whose resolvedValue resolves to resolved and resolvedErr.
	newMarkedServer := func(
		marked string,
		value, resolved *string,
		resolvedErr error,
	) *handler.Server {
		resolvers := &Stub{}
		resolvers.QueryResolver.MarkedParent = func(ctx context.Context) (*MarkedParent, error) {
			name := "parent"
			return &MarkedParent{Name: &name, Child: &MarkedChild{Value: value}}, nil
		}
		resolvers.MarkedChildResolver.ResolvedValue = func(ctx context.Context, obj *MarkedChild) (*string, error) {
			return resolved, resolvedErr
		}
		resolvers.MarkedChildResolver.Node = func(ctx context.Context, obj *MarkedChild) (MarkedNode, error) {
			return nil, nil
		}
		srv := newServer(resolvers, DirectiveRoot{})
		srv.AroundFields(func(ctx context.Context, next graphql.Resolver) (any, error) {
			if graphql.GetFieldContext(ctx).Field.Name == marked {
				graphql.MarkNonNull(ctx)
			}
			return next(ctx)
		})
		return srv
	}
	s := "s"
	// nilMarked is the error of a nil in the marked field of MarkedChild named field, of type typ.
	nilMarked := func(field, typ string) string {
		return `{"message":"cannot return null for non-null field MarkedChild.` + field +
			` (` + typ + `): the field was marked non-null at runtime and resolved to nil",` +
			`"path":["markedParent","child","` + field + `"]}`
	}

	tests := []struct {
		name        string
		marked      string
		value       *string
		resolved    *string
		resolvedErr error
		query       string
		want        string
	}{
		{
			name:  "unmarked null field stays null",
			value: nil,
			query: `{ markedParent { name child { value } } }`,
			want:  `{"data":{"markedParent":{"name":"parent","child":{"value":null}}}}`,
		},
		{
			name:   "marked field with a value",
			marked: "value",
			value:  &s,
			query:  `{ markedParent { name child { value } } }`,
			want:   `{"data":{"markedParent":{"name":"parent","child":{"value":"s"}}}}`,
		},
		{
			name:        "marked resolver field that fails nulls its parent",
			marked:      "resolvedValue",
			resolvedErr: errors.New("resolver failed"),
			query:       `{ markedParent { name child { resolvedValue } } }`,
			want: `{"data":{"markedParent":{"name":"parent","child":null}},"errors":[
				{"message":"resolver failed","path":["markedParent","child","resolvedValue"]}]}`,
		},
		{
			name:   "marked field resolving to a nil interface nulls its parent",
			marked: "node",
			query:  `{ markedParent { name child { node { id } } } }`,
			want: `{"data":{"markedParent":{"name":"parent","child":null}},"errors":[
				` + nilMarked("node", "MarkedNode") + `]}`,
		},
		{
			name:   "marked struct field holding a nil interface nulls its parent",
			marked: "plainNode",
			query:  `{ markedParent { name child { plainNode { id } } } }`,
			want: `{"data":{"markedParent":{"name":"parent","child":null}},"errors":[
				` + nilMarked("plainNode", "MarkedNode") + `]}`,
		},
		{
			name:   "marked struct field holding a nil pointer nulls its parent",
			marked: "value",
			query:  `{ markedParent { name child { value } } }`,
			want: `{"data":{"markedParent":{"name":"parent","child":null}},"errors":[
				` + nilMarked("value", "String") + `]}`,
		},
		{
			name:   "marked resolver field returning a nil pointer nulls its parent",
			marked: "resolvedValue",
			query:  `{ markedParent { name child { resolvedValue } } }`,
			want: `{"data":{"markedParent":{"name":"parent","child":null}},"errors":[
				` + nilMarked("resolvedValue", "String") + `]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newMarkedServer(tt.marked, tt.value, tt.resolved, tt.resolvedErr)
			require.JSONEq(t, tt.want, post(t, srv, tt.query))
		})
	}
}

func TestMarkNonNullChildProbe(t *testing.T) {
	// newProbeServer returns a server that marks the ChildProbe field named marked
	// non-null, and whose childProbe resolves to probe.
	newProbeServer := func(marked string, probe *ChildProbe) *handler.Server {
		resolvers := &Stub{}
		resolvers.QueryResolver.ChildProbe = func(ctx context.Context) (*ChildProbe, error) {
			return probe, nil
		}
		srv := newServer(resolvers, DirectiveRoot{})
		srv.AroundFields(func(ctx context.Context, next graphql.Resolver) (any, error) {
			if graphql.GetFieldContext(ctx).Field.Name == marked {
				graphql.MarkNonNull(ctx)
			}
			return next(ctx)
		})
		return srv
	}

	tests := []struct {
		name   string
		marked string
		probe  *ChildProbe
		query  string
		want   string
	}{
		{
			name:   "marked list field holding a nil slice nulls its parent",
			marked: "list",
			probe:  &ChildProbe{},
			query:  `{ childProbe { scalar list { id } } }`,
			want: `{"data":{"childProbe":null},"errors":[
				{"message":"cannot return null for non-null field ChildProbe.list ([ChildProbeObject!]): ` +
				`the field was marked non-null at runtime and resolved to nil",` +
				`"path":["childProbe","list"]}]}`,
		},
		{
			name:   "marked interface field holding a typed nil pointer nulls its parent",
			marked: "iface",
			probe:  &ChildProbe{Iface: (*MarkedLeaf)(nil)},
			query:  `{ childProbe { scalar iface { id } } }`,
			want: `{"data":{"childProbe":null},"errors":[
				{"message":"cannot return null for non-null field ChildProbe.iface (MarkedNode): ` +
				`the field was marked non-null at runtime and resolved to nil",` +
				`"path":["childProbe","iface"]}]}`,
		},
		{
			name:   "marked list field nulled by a nil non-null element nulls its parent",
			marked: "list",
			probe:  &ChildProbe{List: []*ChildProbeObject{nil}},
			query:  `{ childProbe { scalar list { id } } }`,
			want: `{"data":{"childProbe":null},"errors":[
				{"message":"cannot return null for non-null element of field ChildProbe.list ` +
				`(ChildProbeObject!): the list element was nil","path":["childProbe","list",0]}]}`,
		},
		{
			name:  "unmarked list field holding a nil slice stays null",
			probe: &ChildProbe{},
			query: `{ childProbe { scalar list { id } } }`,
			want:  `{"data":{"childProbe":{"scalar":null,"list":null}}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newProbeServer(tt.marked, tt.probe)
			require.JSONEq(t, tt.want, post(t, srv, tt.query))
		})
	}
}
