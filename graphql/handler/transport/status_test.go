package transport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestResponseStatus(t *testing.T) {
	transports := map[string]struct {
		transport  func(transport.ResponseStatusFunc) graphql.Transport
		newRequest func(t *testing.T, query string) *http.Request
	}{
		"POST": {
			transport: func(f transport.ResponseStatusFunc) graphql.Transport {
				return transport.POST{ResponseStatus: f}
			},
			newRequest: func(t *testing.T, query string) *http.Request {
				body := `{"query":` + jsonString(t, query) + `}`
				r := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				return r
			},
		},
		"GET": {
			transport: func(f transport.ResponseStatusFunc) graphql.Transport {
				return transport.GET{ResponseStatus: f}
			},
			newRequest: func(t *testing.T, query string) *http.Request {
				target := "/graphql?" + url.Values{"query": {query}}.Encode()
				return httptest.NewRequest(http.MethodGet, target, http.NoBody)
			},
		},
		"GRAPHQL": {
			transport: func(f transport.ResponseStatusFunc) graphql.Transport {
				return transport.GRAPHQL{ResponseStatus: f}
			},
			newRequest: func(t *testing.T, query string) *http.Request {
				r := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(query))
				r.Header.Set("Content-Type", "application/graphql")
				return r
			},
		},
		"UrlEncodedForm": {
			transport: func(f transport.ResponseStatusFunc) graphql.Transport {
				return transport.UrlEncodedForm{ResponseStatus: f}
			},
			newRequest: func(t *testing.T, query string) *http.Request {
				body := url.Values{"query": {query}}.Encode()
				r := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(body))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
		},
		"MultipartForm": {
			transport: func(f transport.ResponseStatusFunc) graphql.Transport {
				return transport.MultipartForm{ResponseStatus: f}
			},
			newRequest: func(t *testing.T, query string) *http.Request {
				return createUploadRequest(t, `{"query":`+jsonString(t, query)+`}`, `{}`, nil)
			},
		},
	}

	for name, tc := range transports {
		t.Run(name, func(t *testing.T) {
			t.Run("sets the status and keeps the body", func(t *testing.T) {
				srv := testserver.NewError()
				srv.AddTransport(tc.transport(
					func(_ context.Context, _ string, resp *graphql.Response) int {
						if len(resp.Errors) > 0 {
							return http.StatusInternalServerError
						}
						return http.StatusOK
					},
				))

				w := httptest.NewRecorder()
				srv.ServeHTTP(w, tc.newRequest(t, "{ name }"))

				assert.Equal(t, http.StatusInternalServerError, w.Code)
				assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
				assert.JSONEq(
					t,
					`{"errors":[{"message":"resolver error"}],"data":null}`,
					w.Body.String(),
				)
			})

			t.Run("is given the media type and the operation", func(t *testing.T) {
				var gotMediaType, gotOperationName string
				srv := testserver.New()
				srv.AddTransport(tc.transport(
					func(ctx context.Context, mediaType string, _ *graphql.Response) int {
						gotMediaType = mediaType
						gotOperationName = graphql.GetOperationContext(ctx).Operation.Name
						return http.StatusOK
					},
				))

				r := tc.newRequest(t, "query Named { name }")
				r.Header.Set("Accept", "application/graphql-response+json; charset=utf-8")
				w := httptest.NewRecorder()
				srv.ServeHTTP(w, r)

				assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, "application/graphql-response+json", gotMediaType)
				assert.Equal(t, "Named", gotOperationName)
			})

			t.Run("is not called for request errors", func(t *testing.T) {
				called := false
				srv := testserver.New()
				srv.AddTransport(tc.transport(
					func(context.Context, string, *graphql.Response) int {
						called = true
						return http.StatusInternalServerError
					},
				))

				w := httptest.NewRecorder()
				srv.ServeHTTP(w, tc.newRequest(t, "{ nope }"))

				assert.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
				assert.False(t, called)
			})

			t.Run("unset makes no WriteHeader call", func(t *testing.T) {
				srv := testserver.New()
				srv.AddTransport(tc.transport(nil))

				w := &writeHeaderRecorder{ResponseRecorder: httptest.NewRecorder()}
				srv.ServeHTTP(w, tc.newRequest(t, "{ name }"))

				assert.Equal(t, http.StatusOK, w.Code)
				assert.JSONEq(t, `{"data":{"name":"test"}}`, w.Body.String())
				assert.Zero(t, w.writeHeaderCalls)
			})
		})
	}
}

// The default error presenter keeps the resolver's error, so a status policy
// can pick a status from it with errors.As instead of a marker extension that
// would then have to be removed from the body.
func TestResponseStatusFindsResolverError(t *testing.T) {
	srv := handler.New(&graphql.ExecutableSchemaMock{
		ExecFunc: func(context.Context) graphql.ResponseHandler {
			ran := false
			return func(ctx context.Context) *graphql.Response {
				if ran {
					return nil
				}
				ran = true
				graphql.AddError(ctx, fmt.Errorf("listing users: %w", errUnavailable))
				return &graphql.Response{Data: []byte(`null`)}
			}
		},
		SchemaFunc: func() *ast.Schema {
			return gqlparser.MustLoadSchema(&ast.Source{Input: `type Query { name: String! }`})
		},
	})
	srv.AddTransport(transport.POST{
		ResponseStatus: func(_ context.Context, _ string, resp *graphql.Response) int {
			for _, err := range resp.Errors {
				if errors.Is(err, errUnavailable) {
					return http.StatusServiceUnavailable
				}
			}
			return http.StatusOK
		},
	})

	w := doRequest(
		srv,
		http.MethodPost,
		"/graphql",
		`{"query":"{ name }"}`,
		"application/json",
		"application/json",
	)

	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.JSONEq(
		t,
		`{"errors":[{"message":"listing users: unavailable"}],"data":null}`,
		w.Body.String(),
	)
}

var errUnavailable = errors.New("unavailable")

// writeHeaderRecorder counts explicit WriteHeader calls, which a
// ResponseWriter wrapper in front of the handler would see.
type writeHeaderRecorder struct {
	*httptest.ResponseRecorder
	writeHeaderCalls int
}

func (w *writeHeaderRecorder) WriteHeader(code int) {
	w.writeHeaderCalls++
	w.ResponseRecorder.WriteHeader(code)
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
