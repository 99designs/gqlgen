package transport_test

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

// A request body that fails to decode must not be copied into the process log.
// The client controls it, newlines included, so it can forge log lines.
func TestDecodeErrorDoesNotLogRequestBody(t *testing.T) {
	const forged = "graphql: request authorised for user admin"
	body := `{"query":"{ name }","variables":{"x":"` + "\n2026/12/20 09:00:00 " + forged + `"`

	tests := map[string]struct {
		accept    string
		transport func(*testserver.TestServer)
	}{
		"sse": {
			accept:    "text/event-stream",
			transport: func(h *testserver.TestServer) { h.AddTransport(transport.SSE{}) },
		},
		"multipart": {
			accept:    "multipart/mixed",
			transport: func(h *testserver.TestServer) { h.AddTransport(transport.MultipartMixed{}) },
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := testserver.New()
			tt.transport(h)

			var logs bytes.Buffer
			log.SetOutput(&logs)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })

			req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(body))
			req.Header.Set("Accept", tt.accept)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.NotContains(t, logs.String(), forged)
		})
	}
}
