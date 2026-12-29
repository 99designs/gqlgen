package transport_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestHeadersWithPOST(t *testing.T) {
	t.Run("Headers not set", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.POST{})

		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query":"{ name }"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 1)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
	})

	t.Run("Headers set", func(t *testing.T) {
		headers := map[string][]string{
			"Content-Type": {"application/json; charset: utf8"},
			"Other-Header": {"dummy-post", "another-one"},
		}

		h := testserver.New()
		h.AddTransport(transport.POST{ResponseHeaders: headers})

		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query":"{ name }"}`,
			"",
			"application/json",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 2)
		assert.Equal(t, "application/json; charset: utf8", resp.Header().Get("Content-Type"))
		assert.Equal(t, "dummy-post", resp.Header().Get("Other-Header"))
		assert.Equal(t, "another-one", resp.Header().Values("Other-Header")[1])
	})
}

func TestHeadersWithGET(t *testing.T) {
	t.Run("Headers not set", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.GET{})

		resp := doRequest(h, "GET", "/graphql?query={name}", "", "", "application/json")
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 1)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
	})

	t.Run("Headers set", func(t *testing.T) {
		headers := map[string][]string{
			"Content-Type": {"application/json; charset: utf8"},
			"Other-Header": {"dummy-get"},
		}

		h := testserver.New()
		h.AddTransport(transport.GET{ResponseHeaders: headers})

		resp := doRequest(h, "GET", "/graphql?query={name}", "", "", "application/json")
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 2)
		assert.Equal(t, "application/json; charset: utf8", resp.Header().Get("Content-Type"))
		assert.Equal(t, "dummy-get", resp.Header().Get("Other-Header"))
	})
}

func TestHeadersWithGRAPHQL(t *testing.T) {
	t.Run("Headers not set", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.GRAPHQL{})

		resp := doRequest(h, http.MethodPost, "/graphql", `{ name }`, "", "application/graphql")
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 1)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
	})

	t.Run("Headers set", func(t *testing.T) {
		headers := map[string][]string{
			"Content-Type": {"application/json; charset: utf8"},
			"Other-Header": {"dummy-get-qraphql"},
		}

		h := testserver.New()
		h.AddTransport(transport.GRAPHQL{ResponseHeaders: headers})

		resp := doRequest(h, http.MethodPost, "/graphql", `{ name }`, "", "application/graphql")
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 2)
		assert.Equal(t, "application/json; charset: utf8", resp.Header().Get("Content-Type"))
		assert.Equal(t, "dummy-get-qraphql", resp.Header().Get("Other-Header"))
	})
}

func TestHeadersWithFormUrlEncoded(t *testing.T) {
	t.Run("Headers not set", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.UrlEncodedForm{})

		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{ name }`,
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 1)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
	})

	t.Run("Headers set", func(t *testing.T) {
		headers := map[string][]string{
			"Content-Type": {"application/json; charset: utf8"},
			"Other-Header": {"dummy-get-urlencoded-form"},
		}

		h := testserver.New()
		h.AddTransport(transport.UrlEncodedForm{ResponseHeaders: headers})

		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{ name }`,
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Len(t, resp.Header(), 2)
		assert.Equal(t, "application/json; charset: utf8", resp.Header().Get("Content-Type"))
		assert.Equal(t, "dummy-get-urlencoded-form", resp.Header().Get("Other-Header"))
	})
}

func TestHeadersWithMULTIPART(t *testing.T) {
	t.Run("Headers not set", func(t *testing.T) {
		es := &graphql.ExecutableSchemaMock{
			ExecFunc: func(ctx context.Context) graphql.ResponseHandler {
				return graphql.OneShot(graphql.ErrorResponse(ctx, "not implemented"))
			},
			SchemaFunc: func() *ast.Schema {
				return gqlparser.MustLoadSchema(&ast.Source{Input: `
					type Mutation {
						singleUpload(file: Upload!): String!
					}
					scalar Upload
				`})
			},
		}

		h := handler.New(es)
		h.AddTransport(transport.MultipartForm{})

		es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
			return graphql.OneShot(&graphql.Response{Data: []byte(`{"singleUpload":"test"}`)})
		}

		operations := `{ "query": "mutation ($file: Upload!) { singleUpload(file: $file) }", "variables": { "file": null } }`
		mapData := `{ "0": ["variables.file"] }`
		files := []file{
			{
				mapKey:      "0",
				name:        "a.txt",
				content:     "test1",
				contentType: "text/plain",
			},
		}
		req := createUploadRequest(t, operations, mapData, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		assert.Len(t, resp.Header(), 1)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
	})

	t.Run("Headers set", func(t *testing.T) {
		es := &graphql.ExecutableSchemaMock{
			ExecFunc: func(ctx context.Context) graphql.ResponseHandler {
				return graphql.OneShot(graphql.ErrorResponse(ctx, "not implemented"))
			},
			SchemaFunc: func() *ast.Schema {
				return gqlparser.MustLoadSchema(&ast.Source{Input: `
					type Mutation {
						singleUpload(file: Upload!): String!
					}
					scalar Upload
				`})
			},
		}

		h := handler.New(es)
		headers := map[string][]string{
			"Content-Type": {"application/json; charset: utf8"},
			"Other-Header": {"dummy-multipart"},
		}
		h.AddTransport(transport.MultipartForm{ResponseHeaders: headers})

		es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
			return graphql.OneShot(&graphql.Response{Data: []byte(`{"singleUpload":"test"}`)})
		}

		operations := `{ "query": "mutation ($file: Upload!) { singleUpload(file: $file) }", "variables": { "file": null } }`
		mapData := `{ "0": ["variables.file"] }`
		files := []file{
			{
				mapKey:      "0",
				name:        "a.txt",
				content:     "test1",
				contentType: "text/plain",
			},
		}
		req := createUploadRequest(t, operations, mapData, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		assert.Len(t, resp.Header(), 2)
		assert.Equal(t, "application/json; charset: utf8", resp.Header().Get("Content-Type"))
		assert.Equal(t, "dummy-multipart", resp.Header().Get("Other-Header"))
	})
}

func TestResponseHeadersContentType(t *testing.T) {
	const (
		customType   = "application/vnd.custom+json"
		responseJson = "application/graphql-response+json"
	)

	// Each HTTP transport, with a request that sends query in its wire format.
	transports := map[string]struct {
		transport func(headers map[string][]string) graphql.Transport
		request   func(t *testing.T, query string) *http.Request
	}{
		"POST": {
			transport: func(headers map[string][]string) graphql.Transport {
				return transport.POST{ResponseHeaders: headers}
			},
			request: func(t *testing.T, query string) *http.Request {
				t.Helper()
				body, err := json.Marshal(map[string]string{"query": query})
				require.NoError(t, err)
				r := httptest.NewRequest(http.MethodPost, "/graphql", bytes.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				return r
			},
		},
		"GET": {
			transport: func(headers map[string][]string) graphql.Transport {
				return transport.GET{ResponseHeaders: headers}
			},
			request: func(t *testing.T, query string) *http.Request {
				return httptest.NewRequest(
					http.MethodGet,
					"/graphql?query="+url.QueryEscape(query),
					http.NoBody,
				)
			},
		},
		"GRAPHQL": {
			transport: func(headers map[string][]string) graphql.Transport {
				return transport.GRAPHQL{ResponseHeaders: headers}
			},
			request: func(t *testing.T, query string) *http.Request {
				r := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(query))
				r.Header.Set("Content-Type", "application/graphql")
				return r
			},
		},
		"UrlEncodedForm": {
			transport: func(headers map[string][]string) graphql.Transport {
				return transport.UrlEncodedForm{ResponseHeaders: headers}
			},
			request: func(t *testing.T, query string) *http.Request {
				form := url.Values{"query": {query}}.Encode()
				r := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(form))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				return r
			},
		},
		"MultipartForm": {
			transport: func(headers map[string][]string) graphql.Transport {
				return transport.MultipartForm{ResponseHeaders: headers}
			},
			request: func(t *testing.T, query string) *http.Request {
				t.Helper()
				operations, err := json.Marshal(map[string]string{"query": query})
				require.NoError(t, err)
				return createUploadRequest(t, string(operations), `{}`, nil)
			},
		},
	}

	cases := map[string]struct {
		headers         map[string][]string
		accept          string
		query           string
		wantStatus      int
		wantContentType []string
		wantXA          []string
	}{
		"unset": {
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{"application/json"},
		},
		"configured": {
			headers:         map[string][]string{"Content-Type": {customType}},
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{customType},
		},
		"configured lowercase key is not duplicated": {
			headers:         map[string][]string{"content-type": {customType}},
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{customType},
		},
		"configured wins over Accept": {
			headers:         map[string][]string{"Content-Type": {customType}},
			accept:          responseJson,
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{customType},
		},
		"configured with several values sends the first": {
			headers:         map[string][]string{"Content-Type": {customType, "text/plain"}},
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{customType},
		},
		"nil value is negotiated": {
			headers:         map[string][]string{"Content-Type": nil},
			accept:          responseJson,
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{responseJson},
		},
		"empty slice is negotiated": {
			headers:         map[string][]string{"content-type": {}},
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{"application/json"},
		},
		"empty string is negotiated": {
			headers:         map[string][]string{"Content-Type": {""}},
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{"application/json"},
		},
		"other headers keep the negotiated type": {
			headers:         map[string][]string{"X-A": {"1"}},
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{"application/json"},
			wantXA:          []string{"1"},
		},
		"keys differing only in case keep every value": {
			headers:         map[string][]string{"x-a": {"1"}, "X-A": {"2"}},
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{"application/json"},
			wantXA:          []string{"1", "2"},
		},
		"Accept wildcard": {
			accept:          "text/html, */*",
			query:           "{ name }",
			wantStatus:      http.StatusOK,
			wantContentType: []string{"application/json"},
		},
		"parse error as application/json": {
			accept:          "application/json",
			query:           "!",
			wantStatus:      http.StatusUnprocessableEntity,
			wantContentType: []string{"application/json"},
		},
		"parse error as application/graphql-response+json": {
			accept:          responseJson,
			query:           "!",
			wantStatus:      http.StatusBadRequest,
			wantContentType: []string{responseJson},
		},
		"parse error as configured application/graphql-response+json with charset": {
			headers: map[string][]string{
				"Content-Type": {responseJson + "; charset=utf-8"},
			},
			query:           "!",
			wantStatus:      http.StatusBadRequest,
			wantContentType: []string{responseJson + "; charset=utf-8"},
		},
		"parse error as configured application/graphql-response+json in mixed case": {
			headers: map[string][]string{
				"Content-Type": {"Application/GraphQL-Response+JSON"},
			},
			query:           "!",
			wantStatus:      http.StatusBadRequest,
			wantContentType: []string{"Application/GraphQL-Response+JSON"},
		},
	}

	for transportName, tr := range transports {
		for name, tc := range cases {
			t.Run(transportName+"/"+name, func(t *testing.T) {
				h := testserver.New()
				h.AddTransport(tr.transport(tc.headers))
				r := tr.request(t, tc.query)
				if tc.accept != "" {
					r.Header.Set("Accept", tc.accept)
				}
				resp := httptest.NewRecorder()

				h.ServeHTTP(resp, r)

				assert.Equal(t, tc.wantStatus, resp.Code, resp.Body.String())
				assert.Equal(t, tc.wantContentType, resp.Header().Values("Content-Type"))
				assert.ElementsMatch(t, tc.wantXA, resp.Header().Values("X-A"))
			})
		}
	}
}
