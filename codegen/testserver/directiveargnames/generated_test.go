//go:generate rm -f resolver.go
//go:generate go run ../../../testdata/gqlgen.go -config gqlgen.yml -stub stub.go

package directiveargnames

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

// The generated code declares the arguments of a directive as variables beside the object
// it passes to the directive, the next resolver, its receiver, the packages it calls and the
// values it writes for the other arguments, and DirectiveRoot declares them as parameters
// beside ctx, obj, next, res and err. Arguments with the names of those must not hide them,
// at any of the locations whose directives the generated code calls from a closure.
func TestDirectiveArgumentNames(t *testing.T) {
	var (
		mu    sync.Mutex
		calls []string
	)
	// record keeps a call of a directive. The directives may run concurrently, so it takes
	// the lock, and they call it before next rather than holding the lock around next, so
	// that a directive that runs inside another one does not wait for it.
	record := func(call string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, call)
	}
	resolvers := &Stub{}
	resolvers.QueryResolver.Root = func(ctx context.Context) (*string, error) {
		return nil, nil
	}
	resolvers.QueryResolver.Probed = func(
		ctx context.Context, x *string, input *ProbeInput,
	) (*string, error) {
		return x, nil
	}
	resolvers.QueryResolver.Literals = func(ctx context.Context, x *string) (*string, error) {
		return x, nil
	}
	resolvers.QueryResolver.Shelf = func(ctx context.Context) (*Shelf, error) {
		return &Shelf{Box: &Box{}}, nil
	}
	srv := handler.New(NewExecutableSchema(Config{
		Resolvers: resolvers,
		Directives: DirectiveRoot{
			Probe: func(
				ctx context.Context, obj any, next graphql.Resolver,
				objArg, rawArgs, asMap, it, ctxArg, errArg, ec, nextArg, resArg, directive0,
				errorsArg, anyArg, nilArg *string, trueArg, falseArg *bool, fooBar, fooBarArg *string,
				on *bool, list []*string, contextArg *string,
			) (any, error) {
				got := []string{"obj=" + show(obj)}
				for _, a := range []struct {
					name  string
					value string
				}{
					{"obj", deref(objArg)}, {"rawArgs", deref(rawArgs)}, {"asMap", deref(asMap)},
					{"it", deref(it)}, {"ctx", deref(ctxArg)}, {"err", deref(errArg)},
					{"ec", deref(ec)}, {"next", deref(nextArg)}, {"res", deref(resArg)},
					{"directive0", deref(directive0)}, {"errors", deref(errorsArg)},
					{"any", deref(anyArg)}, {"nil", deref(nilArg)}, {"true", deref(trueArg)},
					{"false", deref(falseArg)}, {"foo_bar", deref(fooBar)}, {"fooBar", deref(fooBarArg)},
					{"on", deref(on)}, {"context", deref(contextArg)},
				} {
					if a.value != "nil" {
						got = append(got, a.name+"="+a.value)
					}
				}
				if list != nil {
					values := make([]string, len(list))
					for i, v := range list {
						values[i] = deref(v)
					}
					got = append(got, fmt.Sprintf("list=%v", values))
				}
				record(strings.Join(got, " "))
				return next(ctx)
			},
			ProbeObject: func(
				ctx context.Context, obj any, next graphql.Resolver, objArg, directive0 *string,
			) (any, error) {
				// The object is shown by its type, as it holds a pointer whose address varies.
				record(fmt.Sprintf("obj=%T obj=%s directive0=%s", obj, deref(objArg), deref(directive0)))
				return next(ctx)
			},
		},
	}))
	srv.AddTransport(transport.POST{})
	c := client.New(srv)

	for name, tc := range map[string]struct {
		query string
		want  []string
	}{
		"root field": {
			query: `{ root }`,
			want:  []string{"obj=<nil> ctx=dc any=a nil=n context=cx list=[l]"},
		},
		"argument": {
			query: `{ probed(x: "a") }`,
			want: []string{
				"obj=map[x:a] obj=o rawArgs=r ctx=c err=e ec=ec next=nx res=rs directive0=d0 " +
					"errors=er foo_bar=fb fooBar=fB",
			},
		},
		"boolean literals": {
			query: `{ literals(x: "a") }`,
			want:  []string{"obj=map[x:a] ctx=dc true=false false=true on=true"},
		},
		// The directive of the input field runs while the field is unmarshaled, before that of
		// the input object, which runs once every field is unmarshaled.
		"input field and input object": {
			query: `{ probed(input: {v: "b"}) }`,
			want: []string{
				"obj=map[v:b] obj=vo ctx=dc directive0=vd",
				"obj=map[v:b] asMap=m it=i ctx=dc",
			},
		},
		// The directive of an object type runs around the field that returns the type, with
		// the object that holds the field.
		"object": {
			query: `{ shelf { box { v } } }`,
			want:  []string{"obj=*directiveargnames.Shelf obj=bo directive0=bd"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			calls = nil
			var resp map[string]any
			require.NoError(t, c.Post(tc.query, &resp))
			require.Equal(t, tc.want, calls)
		})
	}
}

func deref[T any](p *T) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprint(*p)
}

// show formats the object that a directive receives, following a pointer to its value, so
// that a directive that receives an argument in place of the object shows its value.
func show(obj any) string {
	if v := reflect.ValueOf(obj); v.Kind() == reflect.Pointer && !v.IsNil() {
		return "&" + fmt.Sprint(v.Elem().Interface())
	}
	return fmt.Sprint(obj)
}
