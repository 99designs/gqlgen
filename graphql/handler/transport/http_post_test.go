package transport_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestPOST(t *testing.T) {
	h := testserver.New()
	h.AddTransport(transport.POST{})

	graphqlResponseH := testserver.New()
	graphqlResponseH.AddTransport(transport.POST{UseGrapQLResponseJsonByDefault: true})

	jsonH := testserver.New()
	jsonH.AddTransport(transport.POST{
		ResponseHeaders: map[string][]string{
			"Content-Type": {"application/json"},
		},
	})

	t.Run("success with accept application/json", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query":"{ name }"}`,
			"application/json",
			"application/json",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
	})

	t.Run("success with accept application/graphql-response+json", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query":"{ name }"}`,
			"application/graphql-response+json; charset=utf-8",
			"application/json",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Equal(t, "application/graphql-response+json", resp.Header().Get("Content-Type"))
		assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
	})

	t.Run(
		"success with accept wildcard with enabling application/graphql-response+json",
		func(t *testing.T) {
			resp := doRequest(
				graphqlResponseH,
				http.MethodPost,
				"/graphql",
				`{"query":"{ name }"}`,
				"*/*",
				"application/json",
			)
			assert.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, "application/graphql-response+json", resp.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
		},
	)

	t.Run(
		"success with accept wildcard without enabling application/graphql-response+json",
		func(t *testing.T) {
			resp := doRequest(
				h,
				http.MethodPost,
				"/graphql",
				`{"query":"{ name }"}`,
				"*/*",
				"application/json",
			)
			assert.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
			assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
		},
	)

	t.Run("success with json only", func(t *testing.T) {
		resp := doRequest(
			jsonH,
			http.MethodPost,
			"/graphql",
			`{"query":"{ name }"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
	})

	t.Run("fail on null body", func(t *testing.T) {
		resp := doRequest(
			jsonH,
			http.MethodPost,
			"/graphql",
			"null",
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"no operation provided","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("decode failure", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			"notjson",
			"application/json",
			"application/json",
		)
		assert.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"json request body could not be decoded: invalid character 'o' in literal null (expecting 'u') body:notjson"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("parse failure", func(t *testing.T) {
		resp := doRequest(h, http.MethodPost, "/graphql", `{"query": "!"}`, "", "application/json")
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"Unexpected !","locations":[{"line":1,"column":1}],"extensions":{"code":"GRAPHQL_PARSE_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("parse failure with json only", func(t *testing.T) {
		resp := doRequest(
			jsonH,
			http.MethodPost,
			"/graphql",
			`{"query": "!"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"Unexpected !","locations":[{"line":1,"column":1}],"extensions":{"code":"GRAPHQL_PARSE_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("validation failure", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query": "{ title }"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"Cannot query field \"title\" on type \"Query\".","locations":[{"line":1,"column":3}],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("validation failure with json only", func(t *testing.T) {
		resp := doRequest(
			jsonH,
			http.MethodPost,
			"/graphql",
			`{"query": "{ title }"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"Cannot query field \"title\" on type \"Query\".","locations":[{"line":1,"column":3}],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("invalid variable", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query": "query($id:Int!){find(id:$id)}","variables":{"id":false}}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"cannot use bool as Int","path":["variable","id"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("invalid variable with json only", func(t *testing.T) {
		resp := doRequest(
			jsonH,
			http.MethodPost,
			"/graphql",
			`{"query": "query($id:Int!){find(id:$id)}","variables":{"id":false}}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"cannot use bool as Int","path":["variable","id"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("execution failure", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query": "mutation { name }"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"mutations are not supported"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("execution failure with json only", func(t *testing.T) {
		resp := doRequest(
			jsonH,
			http.MethodPost,
			"/graphql",
			`{"query": "mutation { name }"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"mutations are not supported"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("validate content type", func(t *testing.T) {
		doReq := func(handler http.Handler, method string, target string, body string, contentType string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, target, strings.NewReader(body))
			if contentType != "" {
				r.Header.Set("Content-Type", contentType)
			}
			w := httptest.NewRecorder()

			handler.ServeHTTP(w, r)
			return w
		}

		validContentTypes := []string{
			"application/json",
			"application/json; charset=utf-8",
		}

		for _, contentType := range validContentTypes {
			t.Run(fmt.Sprintf("allow for content type %s", contentType), func(t *testing.T) {
				resp := doReq(h, http.MethodPost, "/graphql", `{"query":"{ name }"}`, contentType)
				assert.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
				assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
			})
		}

		invalidContentTypes := []string{
			"",
			"text/plain",
		}

		for _, tc := range invalidContentTypes {
			t.Run(fmt.Sprintf("reject for content type %s", tc), func(t *testing.T) {
				resp := doReq(h, http.MethodPost, "/graphql", `{"query":"{ name }"}`, tc)
				assert.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
				assert.JSONEq(
					t,
					fmt.Sprintf(
						`{"errors":[{"message":"%s"}],"data":null}`,
						"transport not supported",
					),
					resp.Body.String(),
				)
			})
		}
	})

	t.Run("validate SSE", func(t *testing.T) {
		doReq := func(handler http.Handler, method string, target string, body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, target, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "text/event-stream")
			w := httptest.NewRecorder()

			handler.ServeHTTP(w, r)
			return w
		}

		resp := doReq(h, http.MethodPost, "/graphql", `{"query":"{ name }"}`)
		assert.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
	})
	t.Run("use custom write func", func(t *testing.T) {
		srv := testserver.New()
		srv.AddTransport(transport.POST{
			WriteResponseFunc: func(_ context.Context, w http.ResponseWriter, resp *graphql.Response) {
				w.WriteHeader(http.StatusInternalServerError)
				w.Write(resp.Data)
			},
		})

		resp := doRequest(
			srv,
			http.MethodPost,
			"/graphql",
			`{"query":"{ name }"}`,
			"application/json",
			"application/json",
		)
		assert.Equal(t, http.StatusInternalServerError, resp.Code)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(t, `{"name":"test"}`, resp.Body.String())
	})

	t.Run("custom write func is not called before execution", func(t *testing.T) {
		srv := testserver.New()
		called := false
		srv.AddTransport(transport.POST{
			MaxBodySize: 64,
			WriteResponseFunc: func(context.Context, http.ResponseWriter, *graphql.Response) {
				called = true
			},
		})

		for name, tc := range map[string]struct {
			body       string
			wantStatus int
		}{
			"body too large": {strings.Repeat(" ", 65), http.StatusRequestEntityTooLarge},
			"invalid JSON":   {"notjson", http.StatusBadRequest},
			"parse error":    {`{"query":"!"}`, http.StatusUnprocessableEntity},
		} {
			t.Run(name, func(t *testing.T) {
				resp := doRequest(
					srv,
					http.MethodPost,
					"/graphql",
					tc.body,
					"application/json",
					"application/json",
				)
				assert.Equal(t, tc.wantStatus, resp.Code, resp.Body.String())
				assert.False(t, called)
			})
		}
	})
}

// The client chooses the Content-Type, so choosing the transport must not
// allocate in proportion to the number of parameters in it.
func TestSupportsContentTypeAllocs(t *testing.T) {
	const params = 10000
	var contentType strings.Builder
	contentType.WriteString("application/json")
	for i := range params {
		fmt.Fprintf(&contentType, "; p%d*0=v", i)
	}
	r := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader("{}"))
	r.Header.Set("Content-Type", contentType.String())
	r.Header.Set("Accept", "text/event-stream, multipart/mixed")

	transports := []interface{ Supports(*http.Request) bool }{
		transport.GRAPHQL{},
		transport.UrlEncodedForm{},
		transport.MultipartForm{},
		transport.MultipartMixed{},
		transport.SSE{},
		transport.POST{},
	}
	assert.True(t, transport.POST{}.Supports(r))

	allocs := testing.AllocsPerRun(10, func() {
		for _, tr := range transports {
			tr.Supports(r)
		}
	})
	assert.LessOrEqualf(t, allocs, 20.0, "Supports with %d parameters in Content-Type", params)
}

func doRequest(
	handler http.Handler,
	method, target, body, accept, contentType string,
) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	r.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()

	handler.ServeHTTP(w, r)
	return w
}
