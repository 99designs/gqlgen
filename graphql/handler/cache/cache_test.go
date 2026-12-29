package cache_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	fixture "github.com/99designs/gqlgen/codegen/testserver/execbehavior"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/cache"
	"github.com/99designs/gqlgen/graphql/handler/lru"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

// Use the generated test executor with a schema that adds cache annotations to its fields.
const directive = `
	enum CacheControlScope { PUBLIC PRIVATE }
	directive @cacheControl(maxAge: Int, scope: CacheControlScope!, inheritMaxAge: Boolean)
		on FIELD_DEFINITION | OBJECT | INTERFACE | UNION
`

const schemaSource = `
	type Query {
		ping: String! @cacheControl(maxAge: 90, scope: PUBLIC)
		maybeNonNull(v: String!): String!
		ctxMaybeNonNull(v: String!): String! @cacheControl(maxAge: 25, scope: PRIVATE)
		deferItem: DeferItem
		deferItems: [DeferItem!]! @cacheControl(maxAge: 120, scope: PUBLIC)
		childProbe: ChildProbe @cacheControl(maxAge: 60, scope: PUBLIC)
		viewer: Viewer! @cacheControl(maxAge: 100, scope: PUBLIC)
		animals: [Animal]!
		pets: [Pet!]!
		strangeAnimal(kind: String!): Animal @cacheControl(inheritMaxAge: true, scope: PUBLIC)
	}
	type Mutation { touch: String! @cacheControl(maxAge: 60, scope: PUBLIC) }
	type DeferItem @cacheControl(maxAge: 80, scope: PRIVATE) {
		id: Int!
		slow: String! @cacheControl(maxAge: 12, scope: PRIVATE)
		failing: String @cacheControl(maxAge: 5, scope: PUBLIC)
		child: DeferChild @cacheControl(inheritMaxAge: true, scope: PUBLIC)
	}
	type DeferChild { id: Int! }
	type ChildProbe { object: ChildProbeObject }
	type ChildProbeObject { id: String! }
	type Viewer {
		name: String!
		query: Query! @cacheControl(maxAge: 60, scope: PRIVATE)
	}
	interface Animal @cacheControl(maxAge: 65, scope: PUBLIC) { name: String! }
	type Dog implements Animal {
		name: String! @cacheControl(scope: PRIVATE)
		barks: Boolean! @cacheControl(maxAge: 0, scope: PUBLIC)
	}
	type Cat implements Animal {
		name: String!
		lives: Int! @cacheControl(maxAge: -5, scope: PUBLIC)
	}
	union Pet @cacheControl(maxAge: 55, scope: PUBLIC) = Dog | Cat
`

func newServer(stub *fixture.Stub) *handler.Server {
	schema := gqlparser.MustLoadSchema(&ast.Source{Input: directive + schemaSource})
	srv := handler.New(fixture.NewExecutableSchema(fixture.Config{Schema: schema, Resolvers: stub}))
	srv.Use(&cache.Extension{})
	srv.SetRecoverFunc(func(_ context.Context, v any) error { return gqlerror.Errorf("%v", v) })
	return srv
}

func resolvers() *fixture.Stub {
	stub := &fixture.Stub{}
	stub.QueryResolver.Ping = func(context.Context) (string, error) { return "pong", nil }
	stub.QueryResolver.MaybeNonNull = func(ctx context.Context, v string) (string, error) {
		switch v {
		case "public":
			cache.Restrict(ctx, cache.ScopePublic, 40*time.Second)
		case "private":
			cache.Restrict(ctx, cache.ScopePrivate, 30*time.Second)
			cache.Restrict(ctx, cache.ScopePublic, 60*time.Second)
		case "subsecond":
			cache.Restrict(ctx, cache.ScopePublic, 500*time.Millisecond)
		}
		return v, nil
	}
	stub.QueryResolver.CtxMaybeNonNull = func(ctx context.Context, _ string) (string, error) {
		cache.Restrict(ctx, cache.ScopePublic, 100*time.Second)
		return "private", nil
	}
	stub.QueryResolver.DeferItem = func(context.Context) (*fixture.DeferItem, error) {
		return &fixture.DeferItem{ID: 1}, nil
	}
	stub.QueryResolver.DeferItems = func(context.Context) ([]*fixture.DeferItem, error) {
		return []*fixture.DeferItem{{ID: 1}, {ID: 2}}, nil
	}
	stub.DeferItemResolver.Slow = func(context.Context, *fixture.DeferItem) (string, error) {
		return "resolved", nil
	}
	stub.DeferItemResolver.Failing = func(context.Context, *fixture.DeferItem) (*string, error) {
		return nil, errors.New("resolver failure")
	}
	stub.DeferItemResolver.Child = func(context.Context, *fixture.DeferItem) (*fixture.DeferChild, error) {
		return &fixture.DeferChild{ID: 2}, nil
	}
	stub.QueryResolver.ChildProbe = func(context.Context) (*fixture.ChildProbe, error) {
		return &fixture.ChildProbe{Object: &fixture.ChildProbeObject{ID: "child"}}, nil
	}
	stub.QueryResolver.Viewer = func(context.Context) (*fixture.Viewer, error) {
		return &fixture.Viewer{Name: "viewer"}, nil
	}
	stub.QueryResolver.Animals = func(context.Context) ([]fixture.Animal, error) {
		return []fixture.Animal{&fixture.Dog{Name: "Spot"}, &fixture.Cat{Name: "Kit"}}, nil
	}
	stub.QueryResolver.Pets = func(context.Context) ([]fixture.Pet, error) {
		return []fixture.Pet{&fixture.Cat{Name: "Kit"}}, nil
	}
	stub.QueryResolver.StrangeAnimal = func(context.Context, string) (fixture.Animal, error) {
		return &fixture.Cat{Name: "Kit"}, nil
	}
	stub.MutationResolver.Touch = func(context.Context) (string, error) { return "touched", nil }
	return stub
}

func get(t *testing.T, query string) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/graphql?"+url.Values{"query": {query}}.Encode(), http.NoBody,
	)
}

func post(t *testing.T, body string) *http.Request {
	t.Helper()
	r := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/graphql",
		strings.NewReader(body),
	)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func responseHeaders(w *httptest.ResponseRecorder) http.Header {
	res := w.Result()
	defer res.Body.Close()
	return res.Header
}

func TestCacheControlHints(t *testing.T) {
	srv := newServer(resolvers())
	srv.AddTransport(transport.GET{})
	h := cache.Middleware(srv)
	for _, tc := range []struct{ name, query, want string }{
		{"public root", `{ ping }`, "max-age=90, public"},
		{"unhinted root", `{ maybeNonNull(v:"unset") }`, "no-store"},
		{"unhinted sibling", `{ ping maybeNonNull(v:"unset") }`, "no-store"},
		{"skipped sibling", `{ ping maybeNonNull(v:"unset") @skip(if: true) }`, "max-age=90, public"},
		{"type hint and scalar inheritance", `{ deferItem { id } }`, "max-age=80, private"},
		{"field overrides return type", `{ deferItems { id } }`, "max-age=120, public"},
		{"composite inherits", `{ deferItems { child { id } } }`, "max-age=120, public"},
		{"unhinted composite", `{ childProbe { object { id } } }`, "no-store"},
		{"minimum TTL and private wins", `{ ping deferItems { slow } }`, "max-age=12, private"},
		{"interface list and concrete field", `{ animals { name } }`, "max-age=65, private"},
		{"union and named fragment", `{ pets { ...cat } } fragment cat on Cat { alias: name }`, "max-age=55, public"},
		{"inherit does not erase type TTL", `{ strangeAnimal(kind:"cat") { name } }`, "max-age=65, public"},
		{"zero TTL", `{ animals { name ... on Dog { barks } } }`, "no-store"},
		{"negative TTL", `{ pets { ... on Cat { lives } } }`, "no-store"},
		{"dynamic opt in", `{ maybeNonNull(v:"public") }`, "max-age=40, public"},
		{"dynamic calls only tighten", `{ maybeNonNull(v:"private") }`, "max-age=30, private"},
		{"dynamic does not loosen SDL", `{ ctxMaybeNonNull(v:"value") }`, "max-age=25, private"},
		{"subsecond rounds down", `{ maybeNonNull(v:"subsecond") }`, "no-store"},
		{"meta field without middleware", `{ ping __typename }`, "no-store"},
		{"unselected synthetic field", `{ viewer { name } }`, "max-age=100, public"},
		{"synthetic field bypasses middleware", `{ viewer { ...item } } fragment item on Viewer { query { __typename } }`, "no-store"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serve(h, get(t, tc.query))
			require.Equal(t, http.StatusOK, w.Code)
			require.NotContains(t, w.Body.String(), `"errors"`)
			require.Equal(t, tc.want, responseHeaders(w).Get("Cache-Control"))
		})
	}
}

func TestCacheControlHTTP(t *testing.T) {
	srv := newServer(resolvers())
	srv.AddTransport(transport.SSE{})
	srv.AddTransport(transport.MultipartMixed{})
	srv.AddTransport(transport.GET{})
	srv.AddTransport(transport.GRAPHQL{})
	srv.AddTransport(transport.POST{MaxBodySize: 256})
	h := cache.Middleware(srv)

	for _, tc := range []struct {
		name, body, accept, contentType, header, responseContains string
		status                                                    int
	}{
		{"JSON query", `{"query":"{ ping }"}`, "application/graphql-response+json", "", "max-age=90, public", `"ping":"pong"`, http.StatusOK},
		{"mutation", `{"query":"mutation { touch }"}`, "", "", "no-store", `"touch":"touched"`, http.StatusOK},
		{"resolver error", `{"query":"{ deferItem { id failing } }"}`, "", "", "no-store", `resolver failure`, http.StatusOK},
		{"invalid JSON", `{"query":`, "", "", "no-store", `could not be decoded`, http.StatusBadRequest},
		{"batching unsupported", `[{"query":"{ ping }"}]`, "", "", "no-store", `could not be decoded`, http.StatusBadRequest},
		{"validation error", `{"query":"{ unknownField }"}`, "application/graphql-response+json", "", "no-store", `Cannot query field`, http.StatusBadRequest},
		{"oversized", strings.Repeat("x", 257), "", "", "no-store", `request body`, http.StatusRequestEntityTooLarge},
		{"raw GraphQL transport", `{ ping }`, "", "application/graphql", "no-store", `"ping":"pong"`, http.StatusOK},
		{"incremental on JSON transport", `{"query":"{ deferItem { id ... @defer { slow } } }"}`, "", "", "no-store", `"hasNext":true`, http.StatusOK},
		{"inactive defer", `{"query":"{ deferItem { id ... @defer(if:false) { slow } } }"}`, "", "", "max-age=12, private", `"slow":"resolved"`, http.StatusOK},
		{"multipart transport", `{"query":"{ ping }"}`, "multipart/mixed", "", "no-cache, no-store", `"ping":"pong"`, http.StatusOK},
		{"SSE transport", `{"query":"{ ping }"}`, "text/event-stream", "", "no-cache, no-store", `"ping":"pong"`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := post(t, tc.body)
			if tc.accept != "" {
				r.Header.Set("Accept", tc.accept)
			}
			if tc.contentType != "" {
				r.Header.Set("Content-Type", tc.contentType)
			}
			w := serve(h, r)
			headers := responseHeaders(w)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), tc.responseContains)
			require.Equal(t, tc.header, strings.Join(headers.Values("Cache-Control"), ", "))
			if tc.accept == "application/graphql-response+json" {
				require.Equal(t, tc.accept, headers.Get("Content-Type"))
			}
		})
	}

	t.Run("unsupported method", func(t *testing.T) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/graphql", http.NoBody)
		w := serve(h, r)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Equal(t, "no-store", responseHeaders(w).Get("Cache-Control"))
	})

	t.Run("unsupported upgrade", func(t *testing.T) {
		r := get(t, "{ ping }")
		r.Header.Set("Upgrade", "unsupported")
		w := serve(h, r)
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Equal(t, "no-store", responseHeaders(w).Get("Cache-Control"))
	})
}

func TestCacheControlWebSocket(t *testing.T) {
	srv := newServer(resolvers())
	srv.AddTransport(transport.Websocket{})
	server := httptest.NewServer(cache.Middleware(srv))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	conn, resp, err := websocket.Dial(ctx, server.URL, &websocket.DialOptions{
		Subprotocols: []string{"graphql-transport-ws"},
	})
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	require.NoError(t, err)
	defer conn.CloseNow()
	require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))

	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(`{"type":"connection_init"}`)))
	_, ack, err := conn.Read(ctx)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"connection_ack"}`, string(ack))
}

func TestCacheControlExistingHeaders(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		existing    http.Header
		want        []string
	}{
		{"shorter and private", "{ ping }", http.Header{"cache-control": {"max-age=8, private"}}, []string{"max-age=8, private"}},
		{"multiple values", "{ ping }", http.Header{"Cache-Control": {"max-age=10", "MAX-AGE=7", "private"}}, []string{"max-age=7, private"}},
		{"cannot publicize", `{ ctxMaybeNonNull(v:"value") }`, http.Header{"Cache-Control": {"max-age=300, public"}}, []string{"max-age=25, private"}},
		{"existing no-store", "{ ping }", http.Header{"Cache-Control": {"no-store"}}, []string{"no-store"}},
		{"max-age zero", "{ ping }", http.Header{"Cache-Control": {"max-age=0, private"}}, []string{"no-store"}},
		{"unknown policy", "{ ping }", http.Header{"Cache-Control": {`private="Authorization", s-maxage=8`}}, []string{`private="Authorization", s-maxage=8`, "no-store"}},
		{"response error", "{ deferItem { failing } }", http.Header{"Cache-Control": {"max-age=300, public"}}, []string{"no-store"}},
		{"set-cookie", "{ ping }", http.Header{"Cache-Control": {"max-age=300, public"}, "Set-Cookie": {"token=new"}}, []string{"no-store"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServer(resolvers())
			srv.AddTransport(transport.GET{ResponseHeaders: tc.existing})
			w := serve(cache.Middleware(srv), get(t, tc.query))
			require.Equal(t, http.StatusOK, w.Code)
			headers := responseHeaders(w)
			require.Equal(t, tc.want, headers.Values("Cache-Control"))
			require.Equal(t, tc.existing.Get("Set-Cookie"), headers.Get("Set-Cookie"))
		})
	}
}

func TestCacheControlFinalResponse(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		wantStatus int
		amend      func(*graphql.Response)
		want       string
	}{
		{name: "explicit 200", status: http.StatusOK, wantStatus: http.StatusOK, want: "max-age=90, public"},
		{name: "explicit 202", status: http.StatusAccepted, wantStatus: http.StatusAccepted, want: "no-store"},
		{
			name: "response middleware adds error", status: http.StatusOK, wantStatus: http.StatusOK,
			amend: func(r *graphql.Response) { r.Errors = gqlerror.List{gqlerror.Errorf("response error")} },
			want:  "no-store",
		},
		{
			name: "encoding error before explicit status", status: http.StatusOK, wantStatus: http.StatusInternalServerError,
			amend: func(r *graphql.Response) { r.Extensions = map[string]any{"bad": make(chan int)} },
			want:  "no-store",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newServer(resolvers())
			srv.AddTransport(transport.GET{
				ResponseStatus: func(context.Context, string, *graphql.Response) int { return tc.status },
			})
			if tc.amend != nil {
				srv.AroundResponses(
					func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
						res := next(ctx)
						tc.amend(res)
						return res
					},
				)
			}
			w := serve(cache.Middleware(srv), get(t, "{ ping }"))
			require.Equal(t, tc.wantStatus, w.Code)
			require.Equal(t, tc.want, responseHeaders(w).Get("Cache-Control"))
		})
	}

	t.Run("root middleware bypasses field", func(t *testing.T) {
		srv := newServer(resolvers())
		srv.AddTransport(transport.GET{})
		srv.AroundRootFields(
			func(ctx context.Context, next graphql.RootResolver) graphql.Marshaler {
				if graphql.GetRootFieldContext(ctx).Field.Name == "maybeNonNull" {
					return graphql.MarshalString("from root middleware")
				}
				return next(ctx)
			},
		)
		w := serve(cache.Middleware(srv), get(t, `{ ping maybeNonNull(v:"unset") }`))
		require.JSONEq(
			t,
			`{"data":{"ping":"pong","maybeNonNull":"from root middleware"}}`,
			w.Body.String(),
		)
		require.Equal(t, "no-store", responseHeaders(w).Get("Cache-Control"))
	})
}

func TestCacheControlConcurrentOperations(t *testing.T) {
	type barrierKey struct{}
	stub := resolvers()
	stub.QueryResolver.MaybeNonNull = func(ctx context.Context, v string) (string, error) {
		right := ctx.Value(barrierKey{}).(chan struct{})
		if graphql.GetFieldContext(ctx).Field.Alias == "right" {
			if v == "private" {
				cache.Restrict(ctx, cache.ScopePrivate, 10*time.Second)
			}
			cache.Restrict(ctx, cache.ScopePublic, 60*time.Second)
			close(right)
		} else {
			cache.Restrict(ctx, cache.ScopePublic, 40*time.Second)
			select {
			case <-right:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return v, nil
	}
	srv := newServer(stub)
	srv.AddTransport(transport.POST{})
	srv.SetQueryCache(lru.New[*ast.QueryDocument](1))
	h := cache.Middleware(srv)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range 24 {
		value, want := "public", "max-age=40, public"
		if i%2 != 0 {
			value, want = "private", "max-age=10, private"
		}
		r := post(
			t,
			fmt.Sprintf(
				`{"query":"query($v:String!){left:maybeNonNull(v:$v) right:maybeNonNull(v:$v)}","variables":{"v":%q}}`,
				value,
			),
		)
		r = r.WithContext(context.WithValue(ctx, barrierKey{}, make(chan struct{})))
		wg.Go(func() {
			w := serve(h, r)
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.NotContains(t, w.Body.String(), `"errors"`)
			assert.Equal(t, want, responseHeaders(w).Get("Cache-Control"))
		})
	}
	wg.Wait()
}

func TestCacheControlResolverWithoutDirective(t *testing.T) {
	schema := gqlparser.MustLoadSchema(&ast.Source{
		Input: `type Query { maybeNonNull(v: String!): String! }`,
	})
	srv := handler.New(fixture.NewExecutableSchema(fixture.Config{
		Schema: schema, Resolvers: resolvers(),
	}))
	srv.Use(&cache.Extension{})
	srv.AddTransport(transport.GET{})

	w := serve(cache.Middleware(srv), get(t, `{ maybeNonNull(v:"public") }`))
	require.JSONEq(t, `{"data":{"maybeNonNull":"public"}}`, w.Body.String())
	require.Equal(t, "max-age=40, public", responseHeaders(w).Get("Cache-Control"))
}

func TestCacheControlRejectsNullableScope(t *testing.T) {
	schema := gqlparser.MustLoadSchema(
		&ast.Source{
			Input: strings.Replace(
				directive,
				"CacheControlScope!",
				"CacheControlScope",
				1,
			) + `type Query { ping: String! }`,
		},
	)
	es := fixture.NewExecutableSchema(fixture.Config{Schema: schema, Resolvers: resolvers()})
	require.ErrorContains(t, (&cache.Extension{}).Validate(es), "scope must be a non-null enum")
}
