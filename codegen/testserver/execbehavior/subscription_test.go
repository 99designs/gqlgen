package execbehavior

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/testserver/execbehavior/internal/exectest"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
)

type eventKey struct{}

func newSubscriptionSchema() graphql.ExecutableSchema {
	resolvers := &Stub{}
	r := &resolvers.SubscriptionResolver
	r.Count = func(ctx context.Context, to int) (<-chan int, error) {
		ch := make(chan int, to)
		for i := 1; i <= to; i++ {
			ch <- i
		}
		close(ch)
		return ch, nil
	}
	r.Events = func(ctx context.Context, to int) (<-chan graphql.Event[int], error) {
		ch := make(chan graphql.Event[int], to)
		for i := 1; i <= to; i++ {
			// Odd events carry no context, and are paired with the context of the call.
			var eventCtx context.Context
			if i%2 == 0 {
				eventCtx = context.WithValue(ctx, eventKey{}, i)
			}
			ch <- graphql.Event[int]{Context: eventCtx, Value: i}
		}
		close(ch)
		return ch, nil
	}
	r.Failing = func(ctx context.Context) (<-chan int, error) {
		return nil, errors.New("failing stream")
	}
	r.FailingEvents = func(ctx context.Context) (<-chan graphql.Event[int], error) {
		return nil, errors.New("failing events")
	}
	r.NilStream = func(ctx context.Context) (<-chan int, error) { return make(chan int), nil }
	r.NullableNilStream = func(ctx context.Context) (<-chan *int, error) {
		return make(chan *int), nil
	}
	r.NilEvents = func(ctx context.Context) (<-chan graphql.Event[int], error) {
		return make(chan graphql.Event[int]), nil
	}
	r.NilChannel = func(ctx context.Context) (<-chan int, error) { return nil, nil }
	r.NullableNilChannel = func(ctx context.Context) (<-chan *int, error) { return nil, nil }
	r.NullableNilChannelEvents = func(ctx context.Context) (<-chan graphql.Event[*int], error) {
		return nil, nil
	}
	r.Panicking = func(ctx context.Context) (<-chan int, error) { panic("panicking stream") }
	r.ReplacedStream = func(ctx context.Context) (<-chan *string, error) {
		return make(chan *string), nil
	}
	r.ReplacedEvents = func(ctx context.Context) (<-chan graphql.Event[*string], error) {
		return make(chan graphql.Event[*string]), nil
	}
	r.WrongType = func(ctx context.Context) (<-chan *int, error) { return make(chan *int), nil }
	r.WrongTypeEvents = func(ctx context.Context) (<-chan graphql.Event[*int], error) {
		return make(chan graphql.Event[*int]), nil
	}
	nilAnimal := func(ctx context.Context) (<-chan Animal, error) {
		ch := make(chan Animal, 1)
		ch <- nil
		close(ch)
		return ch, nil
	}
	r.NilAnimal = nilAnimal
	r.NullableNilAnimal = nilAnimal
	r.NilAnimalEvents = func(ctx context.Context) (<-chan graphql.Event[Animal], error) {
		ch := make(chan graphql.Event[Animal], 1)
		ch <- graphql.Event[Animal]{}
		close(ch)
		return ch, nil
	}

	once := func(field string) func() graphql.Marshaler {
		sent := false
		return func() graphql.Marshaler {
			if sent {
				return nil
			}
			sent = true
			return graphql.WriterFunc(func(w io.Writer) {
				_, _ = io.WriteString(w, `{"`+field+`":"from directive"}`)
			})
		}
	}
	return NewExecutableSchema(Config{
		Resolvers: resolvers,
		Directives: DirectiveRoot{
			ReplaceStream: func(ctx context.Context, obj any, next graphql.Resolver, with string) (any, error) {
				if _, err := next(ctx); err != nil {
					return nil, err
				}
				switch with {
				case "stream":
					next := once("replacedStream")
					return func(context.Context) graphql.Marshaler { return next() }, nil
				case "events":
					next := once("replacedEvents")
					return func(ctx context.Context) (context.Context, graphql.Marshaler) {
						return ctx, next()
					}, nil
				case "nil":
					return nil, nil
				}
				return 42, nil
			},
		},
	})
}

func TestSubscription(t *testing.T) {
	es := newSubscriptionSchema()
	for _, tc := range []struct {
		name  string
		query string
		want  string
	}{
		{
			name:  "one response per event",
			query: `subscription { count(to: 3) }`,
			want:  `[{"data":{"count":1}},{"data":{"count":2}},{"data":{"count":3}}]`,
		},
		{
			name:  "events with and without their own context",
			query: `subscription { events(to: 3) }`,
			want:  `[{"data":{"events":1}},{"data":{"events":2}},{"data":{"events":3}}]`,
		},
		{
			name:  "alias",
			query: `subscription { n: count(to: 1) }`,
			want:  `[{"data":{"n":1}}]`,
		},
		{
			name:  "resolver error",
			query: `subscription { failing }`,
			want:  `[{"errors":[{"message":"failing stream","path":["failing"]}],"data":null}]`,
		},
		{
			name:  "resolver error of a field with event context",
			query: `subscription { failingEvents }`,
			want:  `[{"errors":[{"message":"failing events","path":["failingEvents"]}],"data":null}]`,
		},
		{
			name:  "nil for a non-null field",
			query: `subscription { nilStream }`,
			want: `[{"errors":[{"message":"cannot subscribe to field ` +
				`Subscription.nilStream: the resolver returned a nil stream",` +
				`"path":["nilStream"]}],"data":null}]`,
		},
		{
			// A nil stream never delivers an event, so the subscription cannot start
			// even when the field is nullable.
			name:  "nil for a nullable field",
			query: `subscription { nullableNilStream }`,
			want: `[{"errors":[{"message":"cannot subscribe to field ` +
				`Subscription.nullableNilStream: the resolver returned a nil stream",` +
				`"path":["nullableNilStream"]}],"data":null}]`,
		},
		{
			name:  "nil for a non-null field with event context",
			query: `subscription { nilEvents }`,
			want: `[{"errors":[{"message":"cannot subscribe to field ` +
				`Subscription.nilEvents: the resolver returned a nil stream",` +
				`"path":["nilEvents"]}],"data":null}]`,
		},
		{
			// A nil channel is a nil stream too: receiving from it would block forever.
			name:  "nil channel for a non-null field",
			query: `subscription { nilChannel }`,
			want: `[{"errors":[{"message":"cannot subscribe to field ` +
				`Subscription.nilChannel: the resolver returned a nil stream",` +
				`"path":["nilChannel"]}],"data":null}]`,
		},
		{
			name:  "nil channel for a nullable field",
			query: `subscription { nullableNilChannel }`,
			want: `[{"errors":[{"message":"cannot subscribe to field ` +
				`Subscription.nullableNilChannel: the resolver returned a nil stream",` +
				`"path":["nullableNilChannel"]}],"data":null}]`,
		},
		{
			name:  "nil channel for a nullable field with event context",
			query: `subscription { nullableNilChannelEvents }`,
			want: `[{"errors":[{"message":"cannot subscribe to field ` +
				`Subscription.nullableNilChannelEvents: the resolver returned a nil stream",` +
				`"path":["nullableNilChannelEvents"]}],"data":null}]`,
		},
		{
			name:  "nil event for a non-null interface",
			query: `subscription { nilAnimal { name } }`,
			want: `[{"errors":[{"message":"cannot return null for non-null field ` +
				`Subscription.nilAnimal (Animal!): the subscription event was nil",` +
				`"path":["nilAnimal"]}],"data":null}]`,
		},
		{
			name:  "nil event for a non-null interface with event context",
			query: `subscription { nilAnimalEvents { name } }`,
			want: `[{"errors":[{"message":"cannot return null for non-null field ` +
				`Subscription.nilAnimalEvents (Animal!): the subscription event was nil",` +
				`"path":["nilAnimalEvents"]}],"data":null}]`,
		},
		{
			name:  "nil event for a nullable interface",
			query: `subscription { nullableNilAnimal { name } }`,
			want:  `[{"data":{"nullableNilAnimal":null}}]`,
		},
		{
			name:  "resolver panic",
			query: `subscription { panicking }`,
			want:  `[{"errors":[{"message":"internal system error","path":["panicking"]}],"data":null}]`,
		},
		{
			// strictField is from executable_directives.graphql.
			name:  "argument of a directive that fails to unmarshal",
			query: `subscription { count(to: 1) @strictField(v: "bad") }`,
			want:  `[{"errors":[{"message":"strict rejects this value","path":["count","v"]}],"data":null}]`,
		},
		{
			name:  "the only field is skipped",
			query: `subscription { count(to: 1) @skip(if: true) }`,
			want:  `[{"errors":[{"message":"must subscribe to exactly one stream"}],"data":null}]`,
		},
		{
			name:  "directive returns the stream",
			query: `subscription { replacedStream }`,
			want:  `[{"data":{"replacedStream":"from directive"}}]`,
		},
		{
			name:  "directive returns the stream with event context",
			query: `subscription { replacedEvents }`,
			want:  `[{"data":{"replacedEvents":"from directive"}}]`,
		},
		{
			name:  "directive returns the wrong type",
			query: `subscription { wrongType }`,
			want: `[{"errors":[{"message":"unexpected type int from middleware/directive chain, ` +
				`should be \u003c-chan *int","path":["wrongType"]}],"data":null}]`,
		},
		{
			name:  "directive returns the wrong type for a field with event context",
			query: `subscription { wrongTypeEvents }`,
			want: `[{"errors":[{"message":"unexpected type int from middleware/directive chain, ` +
				`should be \u003c-chan graphql.Event[*int]","path":["wrongTypeEvents"]}],"data":null}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.JSONEq(t, tc.want, subscribe(t, es, tc.query))
		})
	}
}

// TestSubscriptionMarkNonNull checks that a null event of a field marked with MarkNonNull
// makes the data of its response null, as an event of a non-null field does. An event
// nulled by a non-null child reports only the child's error.
func TestSubscriptionMarkNonNull(t *testing.T) {
	resolvers := &Stub{}
	resolvers.SubscriptionResolver.NullableNilAnimal = func(ctx context.Context) (<-chan Animal, error) {
		ch := make(chan Animal, 2)
		ch <- nil
		ch <- &Dog{Name: "Rex"}
		close(ch)
		return ch, nil
	}
	resolvers.SubscriptionResolver.SilentEvents = func(ctx context.Context) (<-chan graphql.Event[*int], error) {
		ch := make(chan graphql.Event[*int], 1)
		ch <- graphql.Event[*int]{}
		close(ch)
		return ch, nil
	}
	es := NewExecutableSchema(Config{Resolvers: resolvers})

	for _, tc := range []struct {
		name string
		// nilField is a field, as Object.field, that the middleware resolves to nil.
		nilField string
		query    string
		want     string
	}{
		{
			name:  "nil event, then a value",
			query: `subscription { nullableNilAnimal { name } }`,
			want: `[{"errors":[{"message":"cannot return null for non-null field ` +
				`Subscription.nullableNilAnimal (Animal): the subscription event was nil",` +
				`"path":["nullableNilAnimal"]}],"data":null},` +
				`{"data":{"nullableNilAnimal":{"name":"Rex"}}}]`,
		},
		{
			name:  "nil event with event context",
			query: `subscription { silentEvents }`,
			want: `[{"errors":[{"message":"cannot return null for non-null field ` +
				`Subscription.silentEvents (Int): the subscription event was nil",` +
				`"path":["silentEvents"]}],"data":null}]`,
		},
		{
			name:     "event nulled by a non-null child",
			nilField: "Dog.name",
			query:    `subscription { nullableNilAnimal { name } }`,
			want: `[{"errors":[{"message":"cannot return null for non-null field ` +
				`Subscription.nullableNilAnimal (Animal): the subscription event was nil",` +
				`"path":["nullableNilAnimal"]}],"data":null},` +
				`{"errors":[{"message":"cannot return null for non-null field ` +
				`Dog.name (String!): the model struct field was nil and the field has no resolver",` +
				`"path":["nullableNilAnimal","name"]}],"data":null}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec := executor.New(es)
			exec.AroundFields(func(ctx context.Context, next graphql.Resolver) (any, error) {
				fc := graphql.GetFieldContext(ctx)
				if fc.Object == "Subscription" {
					graphql.MarkNonNull(ctx)
				}
				if fc.Object+"."+fc.Field.Name == tc.nilField {
					return nil, nil
				}
				return next(ctx)
			})
			require.JSONEq(t, tc.want, exectest.Subscribe(t, exec, tc.query))
		})
	}
}

// subscribe runs the subscription query on es with exectest.Subscribe, with the panics of
// the resolvers recovered as "internal system error".
func subscribe(t *testing.T, es graphql.ExecutableSchema, query string) string {
	t.Helper()

	exec := executor.New(es)
	exec.SetRecoverFunc(func(ctx context.Context, err any) error {
		return errors.New("internal system error")
	})
	return exectest.Subscribe(t, exec, query)
}

// Errors added after the resolver has returned its channel are sent once.
func TestSubscriptionErrorsAfterStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resolvers := &Stub{}
		resolvers.SubscriptionResolver.Events = func(
			ctx context.Context, to int,
		) (<-chan graphql.Event[int], error) {
			ch := make(chan graphql.Event[int])
			go func() {
				defer close(ch)
				synctest.Wait() // the subscription has started
				graphql.RegisterExtension(ctx, "from", "resolver")
				graphql.AddError(ctx, errors.New("lagging"))
				ch <- graphql.Event[int]{Context: ctx, Value: 1}
				ch <- graphql.Event[int]{Context: ctx, Value: 2}
				own := graphql.WithFreshResponseContext(ctx)
				graphql.AddError(own, errors.New("partial"))
				ch <- graphql.Event[int]{Context: own, Value: 3}
				synctest.Wait() // the event is sent
				graphql.AddError(ctx, errors.New("upstream broke"))
			}()
			return ch, nil
		}
		es := NewExecutableSchema(Config{Resolvers: resolvers})
		require.JSONEq(t, `[
			{"errors":[{"message":"lagging","path":["events"]}],"data":{"events":1},
				"extensions":{"from":"resolver"}},
			{"data":{"events":2},"extensions":{"from":"resolver"}},
			{"errors":[{"message":"partial","path":["events"]}],"data":{"events":3}},
			{"errors":[{"message":"upstream broke","path":["events"]}],"data":null}
		]`, subscribe(t, es, `subscription { events(to: 3) }`))
	})
}

// A nil event of a non-null field reports the null, also when its context comes from the
// resolver, unless the resolver has added an error that explains it.
func TestSubscriptionNilEventWithResolverContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		resolvers := &Stub{}
		resolvers.SubscriptionResolver.NilAnimalEvents = func(
			ctx context.Context,
		) (<-chan graphql.Event[Animal], error) {
			ch := make(chan graphql.Event[Animal])
			go func() {
				defer close(ch)
				ch <- graphql.Event[Animal]{Context: ctx}
				synctest.Wait() // the event is sent
				graphql.AddError(ctx, errors.New("no animal"))
				ch <- graphql.Event[Animal]{Context: ctx}
			}()
			return ch, nil
		}
		es := NewExecutableSchema(Config{Resolvers: resolvers})
		require.JSONEq(t, `[
			{"errors":[{"message":"cannot return null for non-null field `+
			`Subscription.nilAnimalEvents (Animal!): the subscription event was nil",
				"path":["nilAnimalEvents"]}],"data":null},
			{"errors":[{"message":"no animal","path":["nilAnimalEvents"]}],"data":null}
		]`, subscribe(t, es, `subscription { nilAnimalEvents { name } }`))
	})
}

// Errors that other goroutines add until the channel is closed are sent once each,
// whichever response they go to.
func TestSubscriptionErrorsFromGoroutines(t *testing.T) {
	const n = 50
	resolvers := &Stub{}
	resolvers.SubscriptionResolver.Count = func(ctx context.Context, to int) (<-chan int, error) {
		ch := make(chan int)
		go func() {
			defer close(ch)
			ch <- 0 // once received, the subscription has started
			var wg sync.WaitGroup
			defer wg.Wait()
			for i := range n {
				wg.Go(func() { graphql.AddErrorf(ctx, "error %d", i) })
			}
			for i := range to {
				ch <- i
			}
		}()
		return ch, nil
	}
	es := NewExecutableSchema(Config{Resolvers: resolvers})
	var responses []graphql.Response
	require.NoError(t, json.Unmarshal(
		[]byte(subscribe(t, es, `subscription { count(to: 10) }`)), &responses))

	var got, want []string
	for _, resp := range responses {
		for _, err := range resp.Errors {
			got = append(got, err.Message)
		}
	}
	for i := range n {
		want = append(want, fmt.Sprintf("error %d", i))
	}
	require.ElementsMatch(t, want, got)
}

func TestSubscriptionEndsWithContext(t *testing.T) {
	start := func(t *testing.T) (graphql.ResponseHandler, context.Context) {
		t.Helper()
		resolvers := &Stub{}
		silent := make(chan graphql.Event[*int])
		resolvers.SubscriptionResolver.SilentEvents = func(ctx context.Context) (<-chan graphql.Event[*int], error) {
			return silent, nil
		}
		exec := executor.New(NewExecutableSchema(Config{Resolvers: resolvers}))
		// The deadline makes a handler that stops watching its context fail the test
		// instead of blocking it.
		ctx, cancel := context.WithTimeout(t.Context(), exectest.Timeout)
		t.Cleanup(cancel)
		ctx = graphql.StartOperationTrace(ctx)
		opCtx, errs := exec.CreateOperationContext(ctx, &graphql.RawParams{
			Query: `subscription { silentEvents }`,
		})
		require.Empty(t, errs)
		return exec.DispatchOperation(ctx, opCtx)
	}

	t.Run("cancelled before the next event is asked for", func(t *testing.T) {
		handler, ctx := start(t)
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		require.Nil(t, handler(ctx))
	})

	t.Run("cancelled while waiting for the next event", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			handler, ctx := start(t)
			ctx, cancel := context.WithCancel(ctx)
			go func() {
				// Cancel once the handler waits for an event that never comes.
				synctest.Wait()
				cancel()
			}()
			require.Nil(t, handler(ctx))
		})
	})
}
