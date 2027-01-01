package cache_test

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	fixture "github.com/99designs/gqlgen/codegen/testserver/execbehavior"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/cache"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

//go:embed testdata/apollo-matrix.json
var apolloMatrix []byte

type apolloCase struct {
	Name, Query, Method, Mode, Apollo, Existing, Policy string
	Gqlgen                                              *string
	Replace                                             []string
	DefaultMaxAge, BeforeAge, AfterAge, Status          int
	Reject, SkipValidation, Cookie, Errors, Incremental bool
}

// The same annotated schema, operations, options and expectations are verified
// against the pinned Apollo Server by the optional script in testdata.
func TestApolloCacheControlMatrix(t *testing.T) {
	var cases []apolloCase
	require.NoError(t, json.Unmarshal(apolloMatrix, &cases))
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) { runApolloCase(t, tc) })
	}
}

func runApolloCase(t *testing.T, tc apolloCase) {
	t.Helper()
	source := schemaSource
	for i := 0; i < len(tc.Replace); i += 2 {
		require.Contains(t, source, tc.Replace[i])
		source = strings.Replace(source, tc.Replace[i], tc.Replace[i+1], 1)
	}
	schema := gqlparser.MustLoadSchema(&ast.Source{Input: source})
	es := fixture.NewExecutableSchema(fixture.Config{Schema: schema, Resolvers: parityResolvers(t)})
	ext := &cache.Extension{
		DefaultMaxAge:           time.Duration(tc.DefaultMaxAge) * time.Second,
		SkipDirectiveValidation: tc.SkipValidation,
	}
	if tc.Reject {
		require.ErrorContains(t, ext.Validate(es), "@cacheControl")
		return
	}
	srv := handler.New(es)
	srv.Use(ext)
	if tc.BeforeAge != 0 {
		srv.AroundOperations(
			func(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
				cache.RestrictOverallPolicy(ctx, cache.Hint{
					MaxAge: seconds(tc.BeforeAge),
					Scope:  cache.ScopePublic,
				})
				return next(ctx)
			},
		)
	}
	if tc.AfterAge != 0 || tc.Policy != "" {
		srv.AroundResponses(
			func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
				response := next(ctx)
				if tc.AfterAge != 0 {
					cache.RestrictOverallPolicy(ctx, cache.Hint{
						MaxAge: seconds(tc.AfterAge),
						Scope:  cache.ScopePrivate,
					})
				}
				if tc.Policy != "" {
					h, ok := cache.OverallPolicy(ctx)
					require.True(t, ok)
					require.NotNil(t, h.MaxAge)
					assert.Equal(
						t,
						tc.Policy,
						fmt.Sprintf("%d, %s", *h.MaxAge/time.Second, h.Scope),
					)
				}
				return response
			},
		)
	}
	status := tc.Status
	if status == 0 {
		status = http.StatusOK
	}
	statusFunc := func(_ context.Context, _ string, _ *graphql.Response) int { return status }
	if tc.Incremental {
		srv.AddTransport(transport.MultipartMixed{})
	}
	configured := make(http.Header)
	if tc.Cookie {
		configured.Set("Set-Cookie", "test=1")
	}
	if tc.Existing != "" {
		configured.Set("Cache-Control", tc.Existing)
	}
	srv.AddTransport(transport.GET{ResponseHeaders: configured, ResponseStatus: statusFunc})
	srv.AddTransport(transport.POST{ResponseHeaders: configured, ResponseStatus: statusFunc})
	mode := cache.HeadersAlways
	switch tc.Mode {
	case "if-cacheable":
		mode = cache.HeadersIfCacheable
	case "disabled":
		mode = cache.HeadersDisabled
	}
	request := get(t, tc.Query)
	if tc.Method != http.MethodGet {
		body, err := json.Marshal(map[string]string{"query": tc.Query})
		require.NoError(t, err)
		request = post(t, string(body))
	}
	request.Header.Set("Accept", "application/graphql-response+json")
	if tc.Incremental {
		request.Header.Set("Accept", "multipart/mixed; incrementalSpec=v0.2")
	}
	w := serve(cache.Middleware(srv, mode), request)
	want := tc.Apollo
	if tc.Gqlgen != nil {
		want = *tc.Gqlgen
	}
	assert.Equal(t, want, strings.Join(responseHeaders(w).Values("Cache-Control"), ", "))
	if tc.Status != 0 {
		assert.Equal(t, tc.Status, w.Code)
	}
	if tc.Cookie {
		assert.Equal(t, "test=1", responseHeaders(w).Get("Set-Cookie"))
	}
	if tc.Incremental {
		assert.Contains(t, w.Body.String(), `"hasNext":true`)
		assert.Contains(t, w.Body.String(), `"slow":"resolved"`)
	} else {
		assert.Equal(t, tc.Errors, strings.Contains(w.Body.String(), `"errors"`), w.Body.String())
	}
}

func parityResolvers(t *testing.T) *fixture.Stub {
	t.Helper()
	stub := resolvers()
	stub.QueryResolver.CtxMaybeNonNull = func(ctx context.Context, v string) (string, error) {
		switch v {
		case "replaceAge":
			cache.SetHint(ctx, cache.Hint{MaxAge: seconds(100)})
		case "replaceScope":
			cache.SetHint(ctx, cache.Hint{Scope: cache.ScopePublic})
		case "ordered":
			before, ok := cache.FieldHint(ctx)
			assert.True(t, ok)
			assert.Equal(t, cache.Hint{MaxAge: seconds(25), Scope: cache.ScopePrivate}, before)
			cache.Restrict(ctx, cache.Hint{MaxAge: seconds(5)})
			cache.SetHint(ctx, cache.Hint{MaxAge: seconds(100), Scope: cache.ScopePublic})
			cache.Restrict(ctx, cache.Hint{MaxAge: seconds(15)})
			after, _ := cache.FieldHint(ctx)
			assert.Equal(t, cache.Hint{MaxAge: seconds(15), Scope: cache.ScopePublic}, after)
			assert.Equal(t, cache.Hint{MaxAge: seconds(25), Scope: cache.ScopePrivate}, before)
		default:
			cache.Restrict(ctx, cache.Hint{MaxAge: seconds(100), Scope: cache.ScopePublic})
		}
		return "private", nil
	}
	stub.QueryResolver.StrangeAnimal = func(ctx context.Context, kind string) (fixture.Animal, error) {
		if kind == "useCatHint" {
			h, ok := cache.HintFromType(ctx, "Cat")
			assert.True(t, ok)
			assert.Equal(t, cache.Hint{MaxAge: seconds(18), Scope: cache.ScopePrivate}, h)
			_, ok = cache.HintFromType(ctx, "String")
			assert.False(t, ok)
			cache.Restrict(ctx, h)
		}
		return &fixture.Cat{Name: "Kit", Lives: 9}, nil
	}
	return stub
}
