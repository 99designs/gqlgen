package transport_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/lru"
	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestUrlEncodedForm(t *testing.T) {
	h := testserver.New()
	h.AddTransport(transport.UrlEncodedForm{})

	t.Run("success json", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query":"{ name }"}`,
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
	})

	t.Run("success urlencoded", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`query=%7B%20name%20%7D`,
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
	})

	t.Run("form fields", func(t *testing.T) {
		const query = "{ name }"
		sum := sha256.Sum256([]byte(query))
		hash := hex.EncodeToString(sum[:])
		cache := lru.New[string](100)
		cache.Add(t.Context(), hash, query)
		apq := testserver.New()
		apq.AddTransport(transport.UrlEncodedForm{})
		apq.Use(extension.AutomaticPersistedQuery{Cache: cache})

		cases := map[string]struct {
			body     string
			code     int
			response string
		}{
			"operation name": {
				body: url.Values{
					"query":         {"query A { name } query B { name }"},
					"operationName": {"A"},
				}.Encode(),
				code:     http.StatusOK,
				response: `{"data":{"name":"test"}}`,
			},
			"query not first": {
				body:     "variables=%7B%7D&query=%7B%20name%20%7D",
				code:     http.StatusOK,
				response: `{"data":{"name":"test"}}`,
			},
			"variables read": {
				body: url.Values{
					"query":     {"query($id: Int!) { find(id: $id) }"},
					"variables": {`{"id":false}`},
				}.Encode(),
				code:     http.StatusUnprocessableEntity,
				response: `{"errors":[{"message":"cannot use bool as Int","path":["variable","id"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			},
			"unencoded variables naming query": {
				body:     `query=query($query:Int!){find(id:$query)}&variables={"query":false}`,
				code:     http.StatusUnprocessableEntity,
				response: `{"errors":[{"message":"cannot use bool as Int","path":["variable","query"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			},
			"persisted query hash only": {
				body: url.Values{
					"extensions": {`{"persistedQuery":{"version":1,"sha256Hash":"` + hash + `"}}`},
				}.Encode(),
				code:     http.StatusOK,
				response: `{"data":{"name":"test"}}`,
			},
			"variables not json": {
				body:     url.Values{"query": {query}, "variables": {"notjson"}}.Encode(),
				code:     http.StatusUnprocessableEntity,
				response: `{"errors":[{"message":"could not cleanup body: variables could not be decoded"}],"data":null}`,
			},
			"extensions not json": {
				body:     url.Values{"query": {query}, "extensions": {"notjson"}}.Encode(),
				code:     http.StatusUnprocessableEntity,
				response: `{"errors":[{"message":"could not cleanup body: extensions could not be decoded"}],"data":null}`,
			},
			"bad escape in query": {
				body:     "query=%7B%ZZname%7D",
				code:     http.StatusUnprocessableEntity,
				response: `{"errors":[{"message":"could not cleanup body: invalid URL escape \"%ZZ\""}],"data":null}`,
			},
			"bad escape in another field": {
				body:     "query=%7Bname%7D&variables=%ZZ",
				code:     http.StatusUnprocessableEntity,
				response: `{"errors":[{"message":"could not cleanup body: invalid URL escape \"%ZZ\""}],"data":null}`,
			},
			"raw named document": {
				body:     "query Q { name }",
				code:     http.StatusOK,
				response: `{"data":{"name":"test"}}`,
			},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				resp := doRequest(
					apq,
					http.MethodPost,
					"/graphql",
					tc.body,
					"",
					"application/x-www-form-urlencoded",
				)
				assert.Equal(t, tc.code, resp.Code, resp.Body.String())
				assert.JSONEq(t, tc.response, resp.Body.String())
			})
		}
	})

	t.Run("success plain", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`query={ name }`,
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.JSONEq(t, `{"data":{"name":"test"}}`, resp.Body.String())
	})

	t.Run("fail on no query", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query": ""}`,
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code)
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"no operation provided","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("decode failure json", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			"notjson",
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"Unexpected Name \"notjson\"","locations":[{"line":1,"column":1}],"extensions":{"code":"GRAPHQL_PARSE_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("decode failure urlencoded", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			"query=%7Bnot-good",
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"Expected Name, found \u003cInvalid\u003e","locations":[{"line":1,"column":6}],"extensions":{"code":"GRAPHQL_PARSE_FAILED"}}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("parse query failure", func(t *testing.T) {
		resp := doRequest(
			h,
			http.MethodPost,
			"/graphql",
			`{"query":{"wrong": "format"}}`,
			"",
			"application/x-www-form-urlencoded",
		)
		assert.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		assert.JSONEq(
			t,
			`{"errors":[{"message":"could not cleanup body: json: cannot unmarshal object into Go struct field RawParams.query of type string"}],"data":null}`,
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
			"application/x-www-form-urlencoded",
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
}
