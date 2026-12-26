package transport_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

// Every transport that reads a request body caps it, so an oversized request
// is refused before it is decoded, parsed or validated. A body at the limit
// must still be served: an off-by-one would reject the largest legitimate
// request a client was told it could send.
func TestMaxBodySize(t *testing.T) {
	const (
		limit       = 64
		defaultSize = 4 << 20
	)

	// Trailing whitespace is insignificant in both JSON and GraphQL, so
	// padding a valid request reaches an exact size without changing its
	// meaning.
	pad := func(body string, size int) string {
		return body + strings.Repeat(" ", size-len(body))
	}

	transports := map[string]struct {
		build       func(maxBodySize int64) graphql.Transport
		body        string
		accept      string
		contentType string
	}{
		"POST": {
			build:       func(n int64) graphql.Transport { return transport.POST{MaxBodySize: n} },
			body:        `{"query":"{ name }"}`,
			accept:      "application/json",
			contentType: "application/json",
		},
		"GRAPHQL": {
			build:       func(n int64) graphql.Transport { return transport.GRAPHQL{MaxBodySize: n} },
			body:        `{ name }`,
			contentType: "application/graphql",
		},
		"UrlEncodedForm": {
			build: func(n int64) graphql.Transport {
				return transport.UrlEncodedForm{MaxBodySize: n}
			},
			body:        `query={ name }`,
			contentType: "application/x-www-form-urlencoded",
		},
		"MultipartMixed": {
			build: func(n int64) graphql.Transport {
				return transport.MultipartMixed{Boundary: "graphql", MaxBodySize: n}
			},
			body:        `{"query":"{ name }"}`,
			accept:      "multipart/mixed",
			contentType: "application/json",
		},
		"SSE": {
			build:       func(n int64) graphql.Transport { return transport.SSE{MaxBodySize: n} },
			body:        `{"query":"{ name }"}`,
			accept:      "text/event-stream",
			contentType: "application/json",
		},
	}

	cases := map[string]struct {
		maxBodySize int64
		size        int
		wantStatus  int
		wantLimit   int
	}{
		"a body at the configured limit is served": {
			maxBodySize: limit,
			size:        limit,
			wantStatus:  http.StatusOK,
		},
		"a body one byte over the configured limit is refused": {
			maxBodySize: limit,
			size:        limit + 1,
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantLimit:   limit,
		},
		"zero means the default, which serves a body at 4 MiB": {
			size:       defaultSize,
			wantStatus: http.StatusOK,
		},
		"zero means the default, which refuses a body over 4 MiB": {
			size:       defaultSize + 1,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantLimit:  defaultSize,
		},
		"a negative value means the default too": {
			maxBodySize: -1,
			size:        defaultSize + 1,
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantLimit:   defaultSize,
		},
	}

	for transportName, tr := range transports {
		for name, tc := range cases {
			t.Run(transportName+"/"+name, func(t *testing.T) {
				h := testserver.New()
				h.AddTransport(tr.build(tc.maxBodySize))

				resp := doRequest(
					h,
					http.MethodPost,
					"/graphql",
					pad(tr.body, tc.size),
					tr.accept,
					tr.contentType,
				)

				assert.Equal(t, tc.wantStatus, resp.Code, resp.Body.String())
				if tc.wantLimit != 0 {
					// Naming the limit is what lets an operator tell a limit
					// that is too tight from a client that sent too much.
					assert.Contains(t, resp.Body.String(),
						"request body is larger than "+strconv.Itoa(tc.wantLimit)+" bytes")
				}
			})
		}
	}
}
