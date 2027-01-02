package tableimpl

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

func TestEventStreamReceive(t *testing.T) {
	type key struct{}
	caller := t.Context()
	event := context.WithValue(caller, key{}, "event")
	ch := make(chan graphql.Event[*int], 2)
	ch <- graphql.Event[*int]{Context: event}
	ch <- graphql.Event[*int]{Value: new(17)}
	close(ch)
	recv, ok := EventStreamOf[*int]().recv((<-chan graphql.Event[*int])(ch))
	require.True(t, ok)
	ctx, v, ok := recv(caller)
	require.True(t, ok)
	require.Same(t, event, ctx)
	require.Nil(t, v)
	ctx, v, ok = recv(caller)
	require.True(t, ok)
	require.Same(t, caller, ctx)
	require.Equal(t, new(17), v)
	ctx, _, ok = recv(caller)
	require.False(t, ok)
	require.Same(t, caller, ctx)
}

func TestStreamCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// No sender is ready, so cancellation is the only eligible select arm.
	for _, tc := range []struct {
		stream  *Stream
		channel any
	}{
		{StreamOf[int](), (<-chan int)(make(chan int))},
		{EventStreamOf[int](), (<-chan graphql.Event[int])(make(chan graphql.Event[int]))},
	} {
		recv, ok := tc.stream.recv(tc.channel)
		require.True(t, ok)
		got, _, ok := recv(ctx)
		require.False(t, ok)
		require.Same(t, ctx, got)
	}
}

func TestNilChannel(t *testing.T) {
	for _, tc := range []struct {
		stream  *Stream
		channel any
	}{
		{StreamOf[int](), (<-chan int)(nil)},
		{EventStreamOf[int](), (<-chan graphql.Event[int])(nil)},
	} {
		recv, ok := tc.stream.recv(tc.channel)
		require.True(t, ok)
		require.Nil(t, recv, "receiving from a nil channel would block forever")
	}
}

// A nil stream does not start the subscription, and a nil event of a non-null field makes the
// data null. Neither is a nil from the resolver of a non-null field.
func TestSubscribeNonNullField(t *testing.T) {
	events := make(chan *string, 1)
	events <- nil
	close(events)
	for _, tc := range []struct {
		name    string
		stream  <-chan *string
		want    []string
		wantErr string
	}{
		{
			name:    "nil stream",
			wantErr: "input:1:16: s cannot subscribe to field Subscription.s: the resolver returned a nil stream\n",
		},
		{
			name:   "nil event",
			stream: events,
			want:   []string{"null"},
			wantErr: "input:1:16: s cannot return null for non-null field Subscription.s (String!): " +
				"the subscription event was nil\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := gqlparser.MustLoadSchema(&ast.Source{Input: `
type Query { a: String }
type Subscription { s: String! }
`})
			s := NewSchema[*opTestEC](schema)
			var query, subscription Object[*opTestEC]
			resolve := func(context.Context, *opTestEC, any, int, map[string]any) (any, error) {
				return tc.stream, nil
			}
			query.Init(s, "Query", resolve, []Field[*opTestEC]{{Name: "a", Case: 1}})
			subscription.Init(s, "Subscription", resolve, []Field[*opTestEC]{{
				Name: "s", Case: 1, IsResolver: true,
				Out:    OutOf(MarshalFuncPtr[*opTestEC]("String!", graphql.MarshalString)).Out,
				Stream: StreamOf[*string](),
			}})
			s.Link()

			doc := gqlparser.MustLoadQueryWithRules(schema, `subscription { s }`, nil)
			ec := &opTestEC{op: &graphql.OperationContext{
				Doc: doc,
				ResolverMiddleware: func(ctx context.Context, next graphql.Resolver) (any, error) {
					return next(ctx)
				},
			}}
			ctx := graphql.WithOperationContext(responseCtx(), ec.op)
			next := subscription.Subscribe(ctx, ec, doc.Operations[0].SelectionSet)
			var got []string
			for m := next(ctx); m != nil; m = next(ctx) {
				got = append(got, render(m))
			}
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantErr, graphql.GetErrors(ctx).Error())
		})
	}
}
