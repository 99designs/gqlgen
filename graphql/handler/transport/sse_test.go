package transport_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestSSE(t *testing.T) {
	pingInterval := time.Second * 1

	initialize := func() *testserver.TestServer {
		h := testserver.New()
		h.AddTransport(transport.SSE{})
		return h
	}

	initializeWithServer := func() (*testserver.TestServer, *httptest.Server) {
		h := initialize()
		return h, httptest.NewServer(h)
	}

	initializeKeepAliveWithServer := func() (*testserver.TestServer, *httptest.Server) {
		h := testserver.New()
		h.AddTransport(transport.SSE{
			KeepAlivePingInterval: pingInterval,
		})
		return h, httptest.NewServer(h)
	}

	createHTTPTestRequest := func(query string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(query))
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("content-type", "application/json; charset=utf-8")
		return req
	}

	createHTTPRequest := func(url string, query string) *http.Request {
		req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(query))
		require.NoError(t, err, "Request threw error -> %s", err)
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("content-type", "application/json; charset=utf-8")
		return req
	}

	readLine := func(br *bufio.Reader) string {
		bs, err := br.ReadString('\n')
		require.NoError(t, err)
		return bs
	}

	t.Run("stream failure", func(t *testing.T) {
		h := initialize()
		req := httptest.NewRequest(
			http.MethodPost,
			"/graphql",
			strings.NewReader(`{"query":"subscription { name }"}`),
		)
		req.Header.Set("content-type", "application/json; charset=utf-8")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		assert.Equal(t, 400, w.Code, "Request return wrong status -> %d", w.Code)
		assert.JSONEq(
			t,
			`{"errors":[{"message":"transport not supported"}],"data":null}`,
			w.Body.String(),
		)
	})

	t.Run("fail on null body", func(t *testing.T) {
		h := initialize()
		req := createHTTPTestRequest("null")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		assert.Equal(t, 200, w.Code, "Request return wrong status -> %d", w.Code)
		assert.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))

		br := bufio.NewReader(w.Body)

		assert.Equal(t, ":\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))
		assert.Equal(t, "event: next\n", readLine(br))
		assert.Equal(
			t,
			`data: {"errors":[{"message":"no operation provided","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`+"\n",
			readLine(br),
		)
		assert.Equal(t, "\n", readLine(br))
		assert.Equal(t, "event: complete\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))

		_, err := br.ReadByte()
		assert.Equal(t, err, io.EOF)
	})

	t.Run("decode failure", func(t *testing.T) {
		h := initialize()
		req := createHTTPTestRequest("notjson")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		assert.Equal(t, 400, w.Code, "Request return wrong status -> %d", w.Code)
		assert.JSONEq(
			t,
			`{"errors":[{"message":"json request body could not be decoded: invalid character 'o' in literal null (expecting 'u') body:notjson"}],"data":null}`,
			w.Body.String(),
		)
	})

	t.Run("parse failure", func(t *testing.T) {
		h := initialize()
		req := createHTTPTestRequest(`{"query":"subscription {{ name }"}`)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)

		assert.Equal(t, 200, w.Code, "Request return wrong status -> %d", w.Code)
		assert.Equal(t, "keep-alive", w.Header().Get("Connection"))
		assert.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))

		br := bufio.NewReader(w.Body)

		assert.Equal(t, ":\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))
		assert.Equal(t, "event: next\n", readLine(br))
		assert.Equal(
			t,
			"data: {\"errors\":[{\"message\":\"Expected Name, found {\",\"locations\":[{\"line\":1,\"column\":15}],\"extensions\":{\"code\":\"GRAPHQL_PARSE_FAILED\"}}],\"data\":null}\n",
			readLine(br),
		)
		assert.Equal(t, "\n", readLine(br))
		assert.Equal(t, "event: complete\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))

		_, err := br.ReadByte()
		assert.Equal(t, err, io.EOF)
	})

	t.Run("subscribe", func(t *testing.T) {
		handler, srv := initializeWithServer()
		defer srv.Close()

		var wg sync.WaitGroup
		wg.Go(func() {
			handler.SendNextSubscriptionMessage()
		})

		client := &http.Client{}
		req := createHTTPRequest(srv.URL, `{"query":"subscription { name }"}`)
		res, err := client.Do(req)
		require.NoError(t, err, "Request threw error -> %s", err)
		defer func() {
			require.NoError(t, res.Body.Close())
		}()

		assert.Equal(t, 200, res.StatusCode, "Request return wrong status -> %d", res.Status)
		assert.Equal(t, "keep-alive", res.Header.Get("Connection"))
		assert.Equal(t, "text/event-stream", res.Header.Get("Content-Type"))

		br := bufio.NewReader(res.Body)

		assert.Equal(t, ":\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))
		assert.Equal(t, "event: next\n", readLine(br))
		assert.Equal(t, "data: {\"data\":{\"name\":\"test\"}}\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))

		wg.Go(func() {
			handler.SendNextSubscriptionMessage()
		})

		assert.Equal(t, "event: next\n", readLine(br))
		assert.Equal(t, "data: {\"data\":{\"name\":\"test\"}}\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))

		wg.Go(func() {
			handler.SendCompleteSubscriptionMessage()
		})

		assert.Equal(t, "event: complete\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))

		_, err = br.ReadByte()
		assert.Equal(t, err, io.EOF)

		wg.Wait()
	})

	t.Run("subscribe with keep alive", func(t *testing.T) {
		handler, srv := initializeKeepAliveWithServer()
		defer srv.Close()

		var wg sync.WaitGroup
		wg.Go(func() {
			// Wait for ping interval to trigger
			time.Sleep(pingInterval + time.Millisecond*100)
		})

		client := &http.Client{}
		req := createHTTPRequest(srv.URL, `{"query":"subscription { name }"}`)
		res, err := client.Do(req)
		require.NoError(t, err, "Request threw error -> %s", err)
		defer func() {
			require.NoError(t, res.Body.Close())
		}()

		assert.Equal(t, 200, res.StatusCode, "Request return wrong status -> %d", res.Status)
		assert.Equal(t, "keep-alive", res.Header.Get("Connection"))
		assert.Equal(t, "text/event-stream", res.Header.Get("Content-Type"))

		br := bufio.NewReader(res.Body)

		assert.Equal(t, ":\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))
		assert.Equal(t, ": ping\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))

		wg.Go(func() {
			handler.SendCompleteSubscriptionMessage()
		})

		assert.Equal(t, "event: complete\n", readLine(br))
		assert.Equal(t, "\n", readLine(br))

		_, err = br.ReadByte()
		assert.Equal(t, err, io.EOF)

		wg.Wait()
	})

	t.Run("negative keep alive interval disables pings", func(t *testing.T) {
		w := httptest.NewRecorder()
		transport.SSE{KeepAlivePingInterval: -time.Second}.Do(
			w,
			createHTTPTestRequest(`{"query":"subscription { name }"}`),
			&sseGraphExecutor{responses: []*graphql.Response{
				{Data: []byte(`{"name":"first"}`)},
				{Data: []byte(`{"name":"second"}`)},
			}},
		)

		assert.Equal(t, ":\n\n"+
			"event: next\ndata: "+`{"data":{"name":"first"}}`+"\n\n"+
			"event: next\ndata: "+`{"data":{"name":"second"}}`+"\n\n"+
			"event: complete\n\n",
			w.Body.String())
	})

	t.Run("min event interval paces rapid events", func(t *testing.T) {
		interval := 10 * time.Millisecond
		responses := []*graphql.Response{
			{Data: []byte(`{"name":"test1"}`)},
			{Data: []byte(`{"name":"test2"}`)},
			{Data: []byte(`{"name":"test3"}`)},
		}

		req := createHTTPTestRequest(`{"query":"subscription { name }"}`)
		w := httptest.NewRecorder()

		start := time.Now()
		transport.SSE{MinEventInterval: interval}.Do(
			w,
			req,
			&sseGraphExecutor{responses: responses},
		)
		elapsed := time.Since(start)

		assert.GreaterOrEqual(t, elapsed, interval*time.Duration(len(responses)))
		assert.Equal(t, 200, w.Code, "Request return wrong status -> %d", w.Code)
		assert.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))

		body := w.Body.String()
		assert.Equal(t, len(responses), strings.Count(body, "event: next\n"))
		assert.Contains(t, body, `data: {"data":{"name":"test1"}}`)
		assert.Contains(t, body, `data: {"data":{"name":"test2"}}`)
		assert.Contains(t, body, `data: {"data":{"name":"test3"}}`)
		assert.Contains(t, body, "event: complete\n")
	})

	t.Run("response cannot be marshaled", func(t *testing.T) {
		unmarshalable := &graphql.Response{Data: []byte(`{`)}
		_, marshalErr := json.Marshal(unmarshalable)
		require.Error(t, marshalErr)
		wantData, err := json.Marshal(&graphql.Response{Errors: gqlerror.List{
			{Message: "unable to encode response: " + marshalErr.Error()},
		}})
		require.NoError(t, err)

		w := httptest.NewRecorder()
		transport.SSE{}.Do(
			w,
			createHTTPTestRequest(`{"query":"subscription { name }"}`),
			&sseGraphExecutor{responses: []*graphql.Response{
				unmarshalable,
				{Data: []byte(`{"name":"not sent"}`)},
			}},
		)

		// The stream ends after the error, so the next response isn't sent.
		assert.Equal(t, 200, w.Code)
		assert.Equal(t, ":\n\n"+
			"event: next\ndata: "+string(wantData)+"\n\n"+
			"event: complete\n\n",
			w.Body.String())
	})
}

func TestSSEKeepAliveStopsBeforeDoReturns(t *testing.T) {
	const pingInterval = time.Second

	newRequest := func(ctx context.Context) *http.Request {
		return httptest.NewRequestWithContext(
			ctx,
			http.MethodPost,
			"/graphql",
			strings.NewReader(`{"query":"subscription { name }"}`),
		)
	}
	validResponse := &graphql.Response{Data: []byte(`{"name":"test"}`)}

	tests := []struct {
		name string
		sse  transport.SSE
		// next returns the responses of the operation. cancel disconnects the client.
		next      func(call int, cancel context.CancelFunc) *graphql.Response
		wantPanic bool
	}{
		{
			name: "operation completes",
			next: func(call int, _ context.CancelFunc) *graphql.Response {
				if call > 0 {
					return nil
				}
				return validResponse
			},
		},
		{
			name: "client disconnects between paced events",
			sse:  transport.SSE{MinEventInterval: time.Hour},
			next: func(call int, cancel context.CancelFunc) *graphql.Response {
				if call > 0 {
					cancel()
				}
				return validResponse
			},
		},
		{
			name: "operation panics",
			next: func(int, context.CancelFunc) *graphql.Response {
				panic("operation failed")
			},
			wantPanic: true,
		},
		{
			name: "response cannot be marshaled",
			next: func(int, context.CancelFunc) *graphql.Response {
				return &graphql.Response{Data: []byte(`{`)}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				calls := 0
				exec := &sseGraphExecutor{next: func() *graphql.Response {
					// Let a ping through, so that the keep alive is known to be running.
					time.Sleep(pingInterval + pingInterval/2)
					calls++
					return tt.next(calls-1, cancel)
				}}
				sse := tt.sse
				sse.KeepAlivePingInterval = pingInterval
				w := &sseResponseWriter{ResponseRecorder: httptest.NewRecorder()}

				do := func() { sse.Do(w, newRequest(ctx), exec) }
				if tt.wantPanic {
					assert.Panics(t, do)
				} else {
					do()
				}
				w.returned.Store(true)
				assert.Contains(t, w.Body.String(), ": ping\n\n")

				// This is the synctest clock: it advances only once every goroutine is blocked.
				time.Sleep(10 * pingInterval)
				assert.Zero(t, w.lateCalls.Load(), "response used after Do returned")
			})
		})
	}

	t.Run("ping is due while the last event is written", func(t *testing.T) {
		// This uses the real clock, because a goroutine that waits for a mutex stops the synctest
		// one.
		const pingInterval = time.Millisecond
		w := &sseResponseWriter{ResponseRecorder: httptest.NewRecorder(), late: make(chan struct{})}
		w.onWrite = func(p []byte) {
			if strings.HasPrefix(string(p), "event: complete") {
				// Hold the write lock until a ping is due, so that the ping waits for the lock. Nothing
				// signals that a ping waits for a mutex, so this is a lower bound and not a guess at how
				// long something takes: holding the lock longer tests the same thing.
				<-time.After(2 * pingInterval)
			}
		}

		transport.SSE{KeepAlivePingInterval: pingInterval}.Do(
			w,
			newRequest(t.Context()),
			&sseGraphExecutor{},
		)
		w.returned.Store(true)

		// A keep alive that outlives Do goes on pinging every interval until the test ends.
		select {
		case <-w.late:
			t.Fatal("response used after Do returned")
		case <-time.After(time.Duration(50*timeMultiplier) * pingInterval):
		}
	})
}

// timeMultiplier stretches the timeouts of tests that use the real clock. Raise it on slow
// machines.
var timeMultiplier = 1

// sseResponseWriter counts the calls that it gets after returned is set, and closes late, if
// set, on the first one.
type sseResponseWriter struct {
	*httptest.ResponseRecorder

	onWrite   func([]byte)
	returned  atomic.Bool
	lateCalls atomic.Int64
	late      chan struct{}
}

func (w *sseResponseWriter) Write(p []byte) (int, error) {
	w.checkLate()
	if w.onWrite != nil {
		w.onWrite(p)
	}
	return w.ResponseRecorder.Write(p)
}

func (w *sseResponseWriter) Flush() {
	w.checkLate()
	w.ResponseRecorder.Flush()
}

func (w *sseResponseWriter) checkLate() {
	if !w.returned.Load() {
		return
	}
	if w.lateCalls.Add(1) == 1 && w.late != nil {
		close(w.late)
	}
}

type sseGraphExecutor struct {
	responses []*graphql.Response
	// next, if set, is used instead of responses.
	next func() *graphql.Response
}

func (e *sseGraphExecutor) CreateOperationContext(
	context.Context,
	*graphql.RawParams,
) (*graphql.OperationContext, gqlerror.List) {
	return &graphql.OperationContext{}, nil
}

func (e *sseGraphExecutor) DispatchOperation(
	ctx context.Context,
	_ *graphql.OperationContext,
) (graphql.ResponseHandler, context.Context) {
	if e.next != nil {
		return func(context.Context) *graphql.Response { return e.next() }, ctx
	}

	index := 0
	return func(context.Context) *graphql.Response {
		if index >= len(e.responses) {
			return nil
		}

		resp := e.responses[index]
		index++
		return resp
	}, ctx
}

func (e *sseGraphExecutor) DispatchError(_ context.Context, errs gqlerror.List) *graphql.Response {
	return &graphql.Response{Errors: errs}
}

func TestSSESupportsAccept(t *testing.T) {
	tests := []struct {
		name   string
		accept []string
		want   bool
	}{
		{name: "exact", accept: []string{"text/event-stream"}, want: true},
		{name: "mixed case", accept: []string{"Text/Event-Stream"}, want: true},
		{name: "upper case", accept: []string{"TEXT/EVENT-STREAM"}, want: true},
		{
			name:   "later entry with weight",
			accept: []string{"application/json, text/event-stream;q=0.9"},
			want:   true,
		},
		{
			name:   "spaces around entry and weight",
			accept: []string{"application/json ,  text/event-stream ; q = 0.5 "},
			want:   true,
		},
		{
			name:   "second field line",
			accept: []string{"application/json", "text/event-stream"},
			want:   true,
		},
		{
			name:   "weight that is not a number keeps default",
			accept: []string{"text/event-stream;q=high"},
			want:   true,
		},
		{name: "no Accept", accept: nil, want: false},
		{name: "other type only", accept: []string{"application/json"}, want: false},
		{
			name:   "zero weight is not acceptable",
			accept: []string{"text/event-stream;q=0, application/json"},
			want:   false,
		},
		{
			name:   "zero weight with upper case name and decimals",
			accept: []string{"text/event-stream; Q=0.000"},
			want:   false,
		},
		{name: "any type wildcard", accept: []string{"*/*"}, want: false},
		{name: "subtype wildcard", accept: []string{"text/*"}, want: false},
		{name: "longer subtype", accept: []string{"text/event-stream-v2"}, want: false},
		{
			name:   "inside a parameter value",
			accept: []string{"application/json;profile=text/event-stream"},
			want:   false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/graphql", http.NoBody)
			req.Header.Set("Content-Type", "application/json")
			for _, accept := range tc.accept {
				req.Header.Add("Accept", accept)
			}

			assert.Equal(t, tc.want, transport.SSE{}.Supports(req))
		})
	}
}

func TestSSESupportsAcceptAllocs(t *testing.T) {
	// Supports runs for every request, so a long Accept header must not cost
	// an allocation per entry or per parameter.
	const entries = 10000
	var accept strings.Builder
	for i := range entries {
		fmt.Fprintf(&accept, "application/x-%d;p=v;q=0.5, ", i)
	}
	accept.WriteString("text/event-stream")

	req := httptest.NewRequest(http.MethodPost, "/graphql", http.NoBody)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", accept.String())
	require.True(t, transport.SSE{}.Supports(req))

	allocs := testing.AllocsPerRun(10, func() {
		_ = transport.SSE{}.Supports(req)
	})
	assert.LessOrEqualf(t, allocs, 5.0, "SSE.Supports with %d Accept entries", entries)
}
