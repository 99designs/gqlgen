package transport_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/testserver"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

type ckey string

var _ transport.WebsocketImplementation = transport.CoderWebsocketImplementation{}

func TestWebsocket(t *testing.T) {
	handler := testserver.New()
	handler.AddTransport(transport.Websocket{})

	srv := httptest.NewServer(handler)
	defer srv.Close()

	t.Run("client must send valid json", func(t *testing.T) {
		c := wsConnect(srv.URL)
		defer c.Close()

		writeRaw(c, "hello")

		msg := readOp(c)
		assert.Equal(t, "connection_error", msg.Type)
		assert.JSONEq(t, `{"message":"invalid json"}`, string(msg.Payload))
	})

	t.Run("client can terminate before init", func(t *testing.T) {
		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionTerminateMsg}))

		_, _, err := c.ReadMessage()
		var closeErr coderws.CloseError
		require.ErrorAs(t, err, &closeErr)
		assert.Equal(t, coderws.StatusNormalClosure, closeErr.Code)
	})

	t.Run("client must send init first", func(t *testing.T) {
		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: startMsg}))

		msg := readOp(c)
		assert.Equal(t, connectionErrorMsg, msg.Type)
		assert.JSONEq(t, `{"message":"unexpected message start"}`, string(msg.Payload))
	})

	t.Run("server acks init", func(t *testing.T) {
		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))

		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
	})

	t.Run("client can terminate before run", func(t *testing.T) {
		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionTerminateMsg}))

		_, _, err := c.ReadMessage()
		var closeErr coderws.CloseError
		require.ErrorAs(t, err, &closeErr)
		assert.Equal(t, coderws.StatusNormalClosure, closeErr.Code)
	})

	t.Run("client gets parse errors", func(t *testing.T) {
		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{
			Type:    startMsg,
			ID:      "test_1",
			Payload: json.RawMessage(`{"query": "!"}`),
		}))

		msg := readOp(c)
		assert.Equal(t, errorMsg, msg.Type)
		assert.JSONEq(
			t,
			`[{"message":"Unexpected !","locations":[{"line":1,"column":1}],"extensions":{"code":"GRAPHQL_PARSE_FAILED"}}]`,
			string(msg.Payload),
		)
	})

	t.Run("client can receive data", func(t *testing.T) {
		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{
			Type:    startMsg,
			ID:      "test_1",
			Payload: json.RawMessage(`{"query": "subscription { name }"}`),
		}))

		handler.SendNextSubscriptionMessage()
		msg := readOp(c)
		require.Equal(t, dataMsg, msg.Type, string(msg.Payload))
		require.Equal(t, "test_1", msg.ID, string(msg.Payload))
		require.JSONEq(t, `{"data":{"name":"test"}}`, string(msg.Payload))

		handler.SendNextSubscriptionMessage()
		msg = readOp(c)
		require.Equal(t, dataMsg, msg.Type, string(msg.Payload))
		require.Equal(t, "test_1", msg.ID, string(msg.Payload))
		require.JSONEq(t, `{"data":{"name":"test"}}`, string(msg.Payload))

		require.NoError(t, c.WriteJSON(&operationMessage{Type: stopMsg, ID: "test_1"}))

		msg = readOp(c)
		require.Equal(t, completeMsg, msg.Type)
		require.Equal(t, "test_1", msg.ID)

		// At this point we should be done and should not receive another message.
		c.SetReadDeadline(time.Now().UTC().Add(1 * time.Millisecond))

		err := c.ReadJSON(&msg)
		if err == nil {
			// This should not send a second close message for the same id.
			require.NotEqual(t, completeMsg, msg.Type)
			require.NotEqual(t, "test_1", msg.ID)
		} else {
			require.ErrorIs(t, err, context.DeadlineExceeded)
		}
	})
}

// acceptFunc is a WebsocketImplementation made from a function, for tests that
// only need Accept to fail in a particular way.
type acceptFunc func(http.ResponseWriter, *http.Request) (transport.WebsocketConn, error)

func (f acceptFunc) Accept(
	w http.ResponseWriter,
	r *http.Request,
	_ transport.WebsocketAcceptOptions,
) (transport.WebsocketConn, error) {
	return f(w, r)
}

func TestWebsocketUpgradeError(t *testing.T) {
	errAccept := errors.New("custom adapter failed")

	for _, tc := range []struct {
		name   string
		method string
		impl   transport.WebsocketImplementation // nil for the default

		wantCode        int
		wantContentType string
		wantBody        string
		// skipBody skips wantBody for a response whose wording belongs to the
		// websocket library, not to gqlgen.
		skipBody bool
	}{
		{
			name:            "library response is not overwritten",
			method:          http.MethodPost,
			wantCode:        http.StatusMethodNotAllowed,
			wantContentType: "text/plain; charset=utf-8",
			skipBody:        true,
		},
		{
			name:   "adapter response is kept",
			method: http.MethodGet,
			impl: acceptFunc(func(w http.ResponseWriter, _ *http.Request) (transport.WebsocketConn, error) {
				http.Error(w, "custom adapter response", http.StatusBadGateway)
				return nil, errAccept
			}),
			wantCode:        http.StatusBadGateway,
			wantContentType: "text/plain; charset=utf-8",
			wantBody:        "custom adapter response\n",
		},
		{
			// WebsocketImplementation documents this: the transport writes nothing.
			name:   "adapter that writes nothing leaves the response unwritten",
			method: http.MethodGet,
			impl: acceptFunc(func(http.ResponseWriter, *http.Request) (transport.WebsocketConn, error) {
				return nil, errAccept
			}),
			wantCode: http.StatusOK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://example.com/graphql", http.NoBody)
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")

			rec := httptest.NewRecorder()
			transport.Websocket{Implementation: tc.impl}.Do(rec, req, nil)

			assert.Equal(t, tc.wantCode, rec.Code)
			assert.Equal(t, tc.wantContentType, rec.Header().Get("Content-Type"))
			assert.NotContains(t, rec.Body.String(), `"errors"`, "gqlgen wrote a second response")
			if !tc.skipBody {
				assert.Equal(t, tc.wantBody, rec.Body.String())
			}
		})
	}
}

// ginStyleWriter behaves like gin's ResponseWriter: WriteHeader only records the
// status, WriteHeaderNow sends it, and Hijack does not. coder/websocket calls
// WriteHeaderNow to send the 101 before it hijacks (coder/websocket#166), so it
// must still find that method on the writer the transport passes to Accept.
type ginStyleWriter struct {
	http.ResponseWriter

	status int
	sent   bool
}

func (w *ginStyleWriter) WriteHeader(code int) {
	w.status = code
}

func (w *ginStyleWriter) WriteHeaderNow() {
	if !w.sent {
		w.sent = true
		w.ResponseWriter.WriteHeader(w.status)
	}
}

func (w *ginStyleWriter) Write(b []byte) (int, error) {
	w.WriteHeaderNow()
	return w.ResponseWriter.Write(b)
}

func (w *ginStyleWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func TestWebsocketGinStyleWriter(t *testing.T) {
	h := testserver.New()
	h.AddTransport(transport.Websocket{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(&ginStyleWriter{ResponseWriter: w, status: http.StatusOK}, r)
	}))
	defer srv.Close()

	// Not wsConnect, which waits forever: a writer that hides WriteHeaderNow
	// leaves the handshake without a response.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := coderws.Dial(ctx, strings.Replace(srv.URL, "http://", "ws://", 1), nil)
	require.NoError(t, err)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	c := &testWebsocketClient{conn: conn}
	defer c.Close()

	require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
	assert.Equal(t, connectionAckMsg, readOp(c).Type)
}

func TestWebsocketWithKeepAlive(t *testing.T) {
	h := testserver.New()
	h.AddTransport(transport.Websocket{
		KeepAlivePingInterval: 100 * time.Millisecond,
	})

	srv := httptest.NewServer(h)
	defer srv.Close()

	c := wsConnect(srv.URL)
	defer c.Close()

	require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
	assert.Equal(t, connectionAckMsg, readOp(c).Type)
	assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

	require.NoError(t, c.WriteJSON(&operationMessage{
		Type:    startMsg,
		ID:      "test_1",
		Payload: json.RawMessage(`{"query": "subscription { name }"}`),
	}))

	// keepalive
	msg := readOp(c)
	assert.Equal(t, connectionKeepAliveMsg, msg.Type)

	// server message
	h.SendNextSubscriptionMessage()
	msg = readOp(c)
	assert.Equal(t, dataMsg, msg.Type)

	// keepalive
	msg = readOp(c)
	assert.Equal(t, connectionKeepAliveMsg, msg.Type)
}

func TestWebsocketWithPassedHeaders(t *testing.T) {
	h := testserver.New()
	h.AddTransport(transport.Websocket{
		KeepAlivePingInterval: 100 * time.Millisecond,
	})

	h.AroundOperations(
		func(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
			assert.NotNil(t, graphql.GetOperationContext(ctx).Headers)

			return next(ctx)
		},
	)

	srv := httptest.NewServer(h)
	defer srv.Close()

	c := wsConnect(srv.URL)
	defer c.Close()

	require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
	assert.Equal(t, connectionAckMsg, readOp(c).Type)
	assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

	require.NoError(t, c.WriteJSON(&operationMessage{
		Type:    startMsg,
		ID:      "test_1",
		Payload: json.RawMessage(`{"query": "subscription { name }"}`),
	}))

	// keepalive
	msg := readOp(c)
	assert.Equal(t, connectionKeepAliveMsg, msg.Type)

	// server message
	h.SendNextSubscriptionMessage()
	msg = readOp(c)
	assert.Equal(t, dataMsg, msg.Type)

	// keepalive
	msg = readOp(c)
	assert.Equal(t, connectionKeepAliveMsg, msg.Type)
}

func TestWebsocketInitFunc(t *testing.T) {
	t.Run("accept connection if WebsocketInitFunc is NOT provided", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.Websocket{})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))

		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
	})

	t.Run(
		"accept connection if WebsocketInitFunc is provided and is accepting connection",
		func(t *testing.T) {
			h := testserver.New()
			h.AddTransport(transport.Websocket{
				InitFunc: func(ctx context.Context, initPayload transport.InitPayload) (context.Context, *transport.InitPayload, error) {
					return context.WithValue(ctx, ckey("newkey"), "newvalue"), nil, nil
				},
			})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnect(srv.URL)
			defer c.Close()

			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))

			assert.Equal(t, connectionAckMsg, readOp(c).Type)
			assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		},
	)

	t.Run(
		"reject connection if WebsocketInitFunc is provided and is accepting connection",
		func(t *testing.T) {
			h := testserver.New()
			h.AddTransport(transport.Websocket{
				InitFunc: func(ctx context.Context, initPayload transport.InitPayload) (context.Context, *transport.InitPayload, error) {
					return ctx, nil, errors.New("invalid init payload")
				},
			})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnect(srv.URL)
			defer c.Close()

			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))

			msg := readOp(c)
			assert.Equal(t, connectionErrorMsg, msg.Type)
			assert.JSONEq(t, `{"message":"invalid init payload"}`, string(msg.Payload))
		},
	)

	t.Run("can return context for request from WebsocketInitFunc", func(t *testing.T) {
		es := &graphql.ExecutableSchemaMock{
			ExecFunc: func(ctx context.Context) graphql.ResponseHandler {
				assert.Equal(t, "newvalue", ctx.Value(ckey("newkey")))
				return graphql.OneShot(&graphql.Response{Data: []byte(`{"empty":"ok"}`)})
			},
			SchemaFunc: func() *ast.Schema {
				return gqlparser.MustLoadSchema(&ast.Source{Input: `
					schema { query: Query }
					type Query {
						empty: String
					}
				`})
			},
		}
		h := handler.New(es)

		h.AddTransport(transport.Websocket{
			InitFunc: func(ctx context.Context, initPayload transport.InitPayload) (context.Context, *transport.InitPayload, error) {
				return context.WithValue(ctx, ckey("newkey"), "newvalue"), nil, nil
			},
		})

		c := client.New(h)

		socket := c.Websocket("{ empty } ")
		defer socket.Close()
		var resp struct {
			Empty string
		}
		err := socket.Next(&resp)
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Empty)
	})

	t.Run(
		"can set a deadline on a websocket connection and close it with a reason",
		func(t *testing.T) {
			h := testserver.New()
			var cancel func()
			h.AddTransport(transport.Websocket{
				InitFunc: func(ctx context.Context, _ transport.InitPayload) (newCtx context.Context, _ *transport.InitPayload, _ error) {
					newCtx, cancel = context.WithTimeout(
						transport.AppendCloseReason(ctx, "beep boop"),
						time.Millisecond*5,
					)
					return
				},
			})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnect(srv.URL)
			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
			assert.Equal(t, connectionAckMsg, readOp(c).Type)
			assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

			// Cancel should contain an actual value now, so let's call it when we exit this scope
			// (to make the linter happy)
			defer cancel()

			time.Sleep(time.Millisecond * 10)
			m := readOp(c)
			assert.Equal(t, connectionErrorMsg, m.Type)
			assert.JSONEq(t, `{"message":"beep boop"}`, string(m.Payload))
		},
	)
	t.Run("does not send complete when the connection context is cancelled", func(t *testing.T) {
		h := testserver.New()
		cancels := make(chan context.CancelFunc, 1)
		h.AddTransport(transport.Websocket{
			InitFunc: func(ctx context.Context, _ transport.InitPayload) (context.Context, *transport.InitPayload, error) {
				ctx, cancel := context.WithCancel(ctx)
				cancels <- cancel
				return ctx, nil, nil
			},
		})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		defer c.Close()
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{
			Type:    startMsg,
			ID:      "test_1",
			Payload: json.RawMessage(`{"query": "subscription { name }"}`),
		}))
		h.SendNextSubscriptionMessage()
		assert.Equal(t, dataMsg, readOp(c).Type)

		(<-cancels)()

		c.SetReadDeadline(time.Now().Add(time.Second))
		var msg operationMessage
		err := c.ReadJSON(&msg)
		var closeErr coderws.CloseError
		require.ErrorAs(t, err, &closeErr, "got %q before the close frame", msg.Type)
		assert.Equal(t, coderws.StatusNormalClosure, closeErr.Code)
	})
	t.Run(
		"accept connection if WebsocketInitFunc is provided and is accepting connection",
		func(t *testing.T) {
			h := testserver.New()
			h.AddTransport(transport.Websocket{
				InitFunc: func(ctx context.Context, initPayload transport.InitPayload) (context.Context, *transport.InitPayload, error) {
					initResponsePayload := transport.InitPayload{"trackingId": "123-456"}
					return context.WithValue(
						ctx,
						ckey("newkey"),
						"newvalue",
					), &initResponsePayload, nil
				},
			})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnect(srv.URL)
			defer c.Close()

			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))

			connAck := readOp(c)
			assert.Equal(t, connectionAckMsg, connAck.Type)

			var payload map[string]any
			err := json.Unmarshal(connAck.Payload, &payload)
			if err != nil {
				t.Fatal("Unexpected Error", err)
			}
			assert.EqualValues(t, "123-456", payload["trackingId"])
			assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		},
	)

	t.Run(
		"closes with custom close code and reason when InitFunc returns error",
		func(t *testing.T) {
			h := testserver.New()
			customCode := int(coderws.StatusPolicyViolation) // 1008
			customReason := "unauthorized: token expired"

			h.AddTransport(transport.Websocket{
				InitFunc: func(ctx context.Context, initPayload transport.InitPayload) (context.Context, *transport.InitPayload, error) {
					ctx = transport.WithWebsocketCloseCode(ctx, customCode)
					ctx = transport.AppendCloseReason(ctx, customReason)
					return ctx, nil, errors.New("invalid init payload")
				},
			})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnect(srv.URL)
			defer c.Close()

			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))

			errMsg := readOp(c)
			assert.Equal(t, connectionErrorMsg, errMsg.Type)
			assert.JSONEq(t, `{"message":"invalid init payload"}`, string(errMsg.Payload))

			_, _, err := c.ReadMessage()
			require.Error(t, err)

			var closeErr coderws.CloseError
			ok := errors.As(err, &closeErr)
			assert.True(t, ok, "expected coderws.CloseError, got %T", err)
			assert.Equal(t, coderws.StatusCode(customCode), closeErr.Code)
			assert.Equal(t, customReason, closeErr.Reason)
		},
	)

	t.Run("uses default close code and reason when not set via context", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.Websocket{
			InitFunc: func(ctx context.Context, initPayload transport.InitPayload) (context.Context, *transport.InitPayload, error) {
				return ctx, nil, errors.New("auth failed")
			},
		})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		defer c.Close()

		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))

		errMsg := readOp(c)
		assert.Equal(t, connectionErrorMsg, errMsg.Type)

		_, _, err := c.ReadMessage()
		require.Error(t, err)

		var closeErr coderws.CloseError
		ok := errors.As(err, &closeErr)
		assert.True(t, ok)
		assert.Equal(t, coderws.StatusNormalClosure, closeErr.Code)
		assert.Equal(t, "terminated", closeErr.Reason)
	})
}

func TestWebSocketInitTimeout(t *testing.T) {
	t.Run(
		"times out if no init message is received within the configured duration",
		func(t *testing.T) {
			h := testserver.New()
			h.AddTransport(transport.Websocket{
				InitTimeout: 5 * time.Millisecond,
			})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnect(srv.URL)
			defer c.Close()

			var msg operationMessage
			err := c.ReadJSON(&msg)
			require.Error(t, err)
		},
	)

	t.Run("keeps waiting for an init message if no time out is configured", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.Websocket{})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		defer c.Close()

		done := make(chan any, 1)
		go func() {
			var msg operationMessage
			_ = c.ReadJSON(&msg)
			done <- 1
		}()

		select {
		case <-done:
			assert.Fail(t, "web socket read operation finished while it shouldn't have")
		case <-time.After(100 * time.Millisecond):
			// Success! I guess? Can't really wait forever to see if the read waits forever...
		}
	})
}

func TestWebSocketErrorFunc(t *testing.T) {
	t.Run("the error handler gets called when an error occurs", func(t *testing.T) {
		errFuncCalled := make(chan bool, 1)
		h := testserver.New()
		h.AddTransport(transport.Websocket{
			ErrorFunc: func(_ context.Context, err error) {
				require.EqualError(t, err, "websocket read: invalid message received")

				var websocketError transport.WebsocketError
				require.ErrorAs(t, err, &websocketError)
				require.True(t, websocketError.IsReadError)
				require.Error(t, websocketError.Unwrap())

				errFuncCalled <- true
			},
		})

		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		require.NoError(
			t,
			c.WriteText([]byte("mark my words, you will regret this")),
		)

		select {
		case res := <-errFuncCalled:
			assert.True(t, res)
		case <-time.NewTimer(time.Millisecond * 20).C:
			assert.Fail(t, "The fail handler was not called in time")
		}
	})

	t.Run("normal close errors do not call the error handler", func(t *testing.T) {
		errFuncCalled := make(chan error, 1)
		h := testserver.New()
		h.AddTransport(transport.Websocket{
			ErrorFunc: func(_ context.Context, err error) {
				errFuncCalled <- err
			},
		})

		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		require.NoError(t, c.WriteCloseFrame(coderws.StatusNormalClosure, "bye"))
		defer c.Close()

		select {
		case err := <-errFuncCalled:
			assert.Fail(t, "The error handler was called for a normal websocket close", err.Error())
		case <-time.NewTimer(time.Millisecond * 20).C:
			// ok
		}
	})

	t.Run("init func errors do not call the error handler", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.Websocket{
			InitFunc: func(ctx context.Context, _ transport.InitPayload) (context.Context, *transport.InitPayload, error) {
				return ctx, nil, errors.New("this is not what we agreed upon")
			},
			ErrorFunc: func(_ context.Context, err error) {
				assert.Fail(
					t,
					"the error handler got called when it shouldn't have",
					"error: "+err.Error(),
				)
			},
		})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		time.Sleep(time.Millisecond * 20)
	})

	t.Run("init func context closes do not call the error handler", func(t *testing.T) {
		h := testserver.New()
		h.AddTransport(transport.Websocket{
			InitFunc: func(ctx context.Context, _ transport.InitPayload) (context.Context, *transport.InitPayload, error) {
				newCtx, cancel := context.WithCancel(ctx)
				time.AfterFunc(time.Millisecond*5, cancel)
				return newCtx, nil, nil
			},
			ErrorFunc: func(_ context.Context, err error) {
				assert.Fail(
					t,
					"the error handler got called when it shouldn't have",
					"error: "+err.Error(),
				)
			},
		})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		time.Sleep(time.Millisecond * 20)
	})

	t.Run("init func context deadlines do not call the error handler", func(t *testing.T) {
		h := testserver.New()
		var cancel func()
		h.AddTransport(transport.Websocket{
			InitFunc: func(ctx context.Context, _ transport.InitPayload) (newCtx context.Context, _ *transport.InitPayload, _ error) {
				newCtx, cancel = context.WithDeadline(ctx, time.Now().Add(time.Millisecond*5))
				return newCtx, nil, nil
			},
			ErrorFunc: func(_ context.Context, err error) {
				assert.Fail(
					t,
					"the error handler got called when it shouldn't have",
					"error: "+err.Error(),
				)
			},
		})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

		// Cancel should contain an actual value now, so let's call it when we exit this scope (to
		// make the linter happy)
		defer cancel()

		time.Sleep(time.Millisecond * 20)
	})
}

func TestWebSocketCloseFunc(t *testing.T) {
	t.Run("the on close handler gets called when the websocket is closed", func(t *testing.T) {
		closeFuncCalled := make(chan bool, 1)
		h := testserver.New()
		h.AddTransport(transport.Websocket{
			CloseFunc: func(_ context.Context, _closeCode int) {
				closeFuncCalled <- true
			},
		})

		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionTerminateMsg}))

		select {
		case res := <-closeFuncCalled:
			assert.True(t, res)
		case <-time.NewTimer(time.Millisecond * 20).C:
			assert.Fail(t, "The close handler was not called in time")
		}
	})

	t.Run(
		"the on close handler gets called only once when the websocket is closed",
		func(t *testing.T) {
			closeFuncCalled := make(chan bool, 1)
			h := testserver.New()
			h.AddTransport(transport.Websocket{
				CloseFunc: func(_ context.Context, _closeCode int) {
					closeFuncCalled <- true
				},
			})

			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnect(srv.URL)
			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
			assert.Equal(t, connectionAckMsg, readOp(c).Type)
			assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionTerminateMsg}))

			select {
			case res := <-closeFuncCalled:
				assert.True(t, res)
			case <-time.NewTimer(time.Millisecond * 20).C:
				assert.Fail(t, "The close handler was not called in time")
			}

			select {
			case <-closeFuncCalled:
				assert.Fail(t, "The close handler was called more than once")
			case <-time.NewTimer(time.Millisecond * 20).C:
				// ok
			}
		},
	)

	t.Run("init func errors call the close handler", func(t *testing.T) {
		h := testserver.New()
		closeFuncCalled := make(chan bool, 1)
		h.AddTransport(transport.Websocket{
			InitFunc: func(ctx context.Context, _ transport.InitPayload) (context.Context, *transport.InitPayload, error) {
				return ctx, nil, errors.New("error during init")
			},
			CloseFunc: func(_ context.Context, _closeCode int) {
				closeFuncCalled <- true
			},
		})
		srv := httptest.NewServer(h)
		defer srv.Close()

		c := wsConnect(srv.URL)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		select {
		case res := <-closeFuncCalled:
			assert.True(t, res)
		case <-time.NewTimer(time.Millisecond * 20).C:
			assert.Fail(t, "The close handler was not called in time")
		}
	})
}

func TestWebsocketGraphqltransportwsSubprotocol(t *testing.T) {
	initialize := func(ws transport.Websocket) (*testserver.TestServer, *httptest.Server) {
		h := testserver.New()
		h.AddTransport(ws)
		return h, httptest.NewServer(h)
	}

	t.Run("server acks init", func(t *testing.T) {
		_, srv := initialize(transport.Websocket{})
		defer srv.Close()

		c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
		defer c.Close()

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
		)
		assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)
	})

	t.Run("client can receive data", func(t *testing.T) {
		handler, srv := initialize(transport.Websocket{})
		defer srv.Close()

		c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
		defer c.Close()

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
		)
		assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{
			Type:    graphqltransportwsSubscribeMsg,
			ID:      "test_1",
			Payload: json.RawMessage(`{"query": "subscription { name }"}`),
		}))

		handler.SendNextSubscriptionMessage()
		msg := readOp(c)
		require.Equal(t, graphqltransportwsNextMsg, msg.Type, string(msg.Payload))
		require.Equal(t, "test_1", msg.ID, string(msg.Payload))
		require.JSONEq(t, `{"data":{"name":"test"}}`, string(msg.Payload))

		handler.SendNextSubscriptionMessage()
		msg = readOp(c)
		require.Equal(t, graphqltransportwsNextMsg, msg.Type, string(msg.Payload))
		require.Equal(t, "test_1", msg.ID, string(msg.Payload))
		require.JSONEq(t, `{"data":{"name":"test"}}`, string(msg.Payload))

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsCompleteMsg, ID: "test_1"}),
		)

		msg = readOp(c)
		require.Equal(t, graphqltransportwsCompleteMsg, msg.Type)
		require.Equal(t, "test_1", msg.ID)
	})

	t.Run("does not send complete when the connection context is cancelled", func(t *testing.T) {
		cancels := make(chan context.CancelFunc, 1)
		handler, srv := initialize(transport.Websocket{
			InitFunc: func(ctx context.Context, _ transport.InitPayload) (context.Context, *transport.InitPayload, error) {
				ctx, cancel := context.WithCancel(ctx)
				cancels <- cancel
				return ctx, nil, nil
			},
		})
		defer srv.Close()

		c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
		defer c.Close()

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
		)
		assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{
			Type:    graphqltransportwsSubscribeMsg,
			ID:      "test_1",
			Payload: json.RawMessage(`{"query": "subscription { name }"}`),
		}))
		handler.SendNextSubscriptionMessage()
		assert.Equal(t, graphqltransportwsNextMsg, readOp(c).Type)

		(<-cancels)()

		c.SetReadDeadline(time.Now().Add(time.Second))
		var msg operationMessage
		err := c.ReadJSON(&msg)
		var closeErr coderws.CloseError
		require.ErrorAs(t, err, &closeErr, "got %q before the close frame", msg.Type)
		assert.Equal(t, coderws.StatusNormalClosure, closeErr.Code)
	})

	t.Run("fail on null payload", func(t *testing.T) {
		handler, srv := initialize(transport.Websocket{})
		defer srv.Close()

		c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
		defer c.Close()

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
		)
		assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{
			Type:    graphqltransportwsSubscribeMsg,
			ID:      "test_1",
			Payload: json.RawMessage(`null`),
		}))

		handler.SendNextSubscriptionMessage()
		msg := readOp(c)
		require.Equal(t, errorMsg, msg.Type, string(msg.Payload))
		require.Equal(t, "test_1", msg.ID, string(msg.Payload))
		require.JSONEq(
			t,
			`[{"message":"no operation provided","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]`,
			string(msg.Payload),
		)
		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsCompleteMsg, ID: "test_1"}),
		)

		msg = readOp(c)
		require.Equal(t, graphqltransportwsCompleteMsg, msg.Type)
		require.Equal(t, "test_1", msg.ID)
	})

	t.Run("receives no graphql-ws keep alive messages", func(t *testing.T) {
		_, srv := initialize(transport.Websocket{KeepAlivePingInterval: 5 * time.Millisecond})
		defer srv.Close()

		c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
		defer c.Close()

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
		)
		assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

		// If the keep-alives are sent, this deadline will not be used, and no timeout error will be
		// found
		c.SetReadDeadline(time.Now().UTC().Add(50 * time.Millisecond))
		var msg operationMessage
		err := c.ReadJSON(&msg)
		require.Error(t, err)
	})
}

func TestWebsocketRejectsDuplicateOperationID(t *testing.T) {
	cases := map[string]struct {
		subprotocol       string
		startMsg          string
		keepAliveAfterAck bool
		duplicatePayload  string
		framesBeforeClose []string
		closeCode         coderws.StatusCode
	}{
		"graphql-ws": {
			startMsg:          startMsg,
			keepAliveAfterAck: true,
			duplicatePayload:  `{"query": "subscription { name }"}`,
			framesBeforeClose: []string{connectionErrorMsg},
			closeCode:         coderws.StatusProtocolError,
		},
		"graphql-ws with an invalid duplicate": {
			startMsg:          startMsg,
			keepAliveAfterAck: true,
			duplicatePayload:  `{"query": "!"}`,
			framesBeforeClose: []string{connectionErrorMsg},
			closeCode:         coderws.StatusProtocolError,
		},
		"graphql-transport-ws": {
			subprotocol:      graphqltransportwsSubprotocol,
			startMsg:         graphqltransportwsSubscribeMsg,
			duplicatePayload: `{"query": "subscription { name }"}`,
			closeCode:        transport.WebsocketCloseSubscriberAlreadyExists,
		},
		"graphql-transport-ws with an invalid duplicate": {
			subprotocol:      graphqltransportwsSubprotocol,
			startMsg:         graphqltransportwsSubscribeMsg,
			duplicatePayload: `{"query": "!"}`,
			closeCode:        transport.WebsocketCloseSubscriberAlreadyExists,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := testserver.New()
			h.AddTransport(transport.Websocket{})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnectWithSubprotocol(srv.URL, tc.subprotocol)
			defer c.Close()

			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
			assert.Equal(t, connectionAckMsg, readOp(c).Type)
			if tc.keepAliveAfterAck {
				assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
			}

			require.NoError(t, c.WriteJSON(&operationMessage{
				Type:    tc.startMsg,
				ID:      "dup",
				Payload: json.RawMessage(`{"query": "subscription { name }"}`),
			}))
			require.NoError(t, c.WriteJSON(&operationMessage{
				Type:    tc.startMsg,
				ID:      "dup",
				Payload: json.RawMessage(tc.duplicatePayload),
			}))

			// No frame may refer to "dup": the client would take it as the end of
			// the first operation, which the server is still running.
			c.SetReadDeadline(time.Now().Add(time.Second))
			var frames []string
			var closeErr coderws.CloseError
			for {
				var msg operationMessage
				err := c.ReadJSON(&msg)
				if err != nil {
					require.ErrorAs(t, err, &closeErr, "frames before the error: %v", frames)
					break
				}
				frames = append(frames, msg.Type)
			}
			assert.Equal(t, tc.framesBeforeClose, frames)
			assert.Equal(t, tc.closeCode, closeErr.Code)
			assert.Equal(t, "Subscriber for dup already exists", closeErr.Reason)
		})
	}
}

func TestWebsocketReusesCompletedOperationID(t *testing.T) {
	cases := map[string]struct {
		subprotocol       string
		startMsg          string
		dataMsg           string
		keepAliveAfterAck bool
		clientStopMsg     string
	}{
		"graphql-ws after client stop": {
			startMsg:          startMsg,
			dataMsg:           dataMsg,
			keepAliveAfterAck: true,
			clientStopMsg:     stopMsg,
		},
		"graphql-ws after server completion": {
			startMsg:          startMsg,
			dataMsg:           dataMsg,
			keepAliveAfterAck: true,
		},
		"graphql-transport-ws after client complete": {
			subprotocol:   graphqltransportwsSubprotocol,
			startMsg:      graphqltransportwsSubscribeMsg,
			dataMsg:       graphqltransportwsNextMsg,
			clientStopMsg: graphqltransportwsCompleteMsg,
		},
		"graphql-transport-ws after server completion": {
			subprotocol: graphqltransportwsSubprotocol,
			startMsg:    graphqltransportwsSubscribeMsg,
			dataMsg:     graphqltransportwsNextMsg,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := testserver.New()
			h.AddTransport(transport.Websocket{})
			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnectWithSubprotocol(srv.URL, tc.subprotocol)
			defer c.Close()

			require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
			assert.Equal(t, connectionAckMsg, readOp(c).Type)
			if tc.keepAliveAfterAck {
				assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
			}

			c.SetReadDeadline(time.Now().Add(time.Second))
			for round := range 2 {
				require.NoError(t, c.WriteJSON(&operationMessage{
					Type:    tc.startMsg,
					ID:      "reused",
					Payload: json.RawMessage(`{"query": "subscription { name }"}`),
				}))
				h.SendNextSubscriptionMessage()
				msg := readOp(c)
				require.Equal(t, tc.dataMsg, msg.Type, "round %d: %s", round, msg.Payload)
				require.Equal(t, "reused", msg.ID, "round %d", round)

				// The protocol lets the client reuse an id once it has seen complete,
				// so the next round starts as soon as complete arrives.
				if tc.clientStopMsg != "" {
					require.NoError(
						t,
						c.WriteJSON(&operationMessage{Type: tc.clientStopMsg, ID: "reused"}),
					)
				} else {
					h.SendCompleteSubscriptionMessage()
				}
				msg = readOp(c)
				require.Equal(t, completeMsg, msg.Type, "round %d: %s", round, msg.Payload)
				require.Equal(t, "reused", msg.ID, "round %d", round)
			}
		})
	}
}

func TestWebsocketWithCustomImplementation(t *testing.T) {
	customImplementation := &customWebsocketImplementation{}
	h := testserver.New()
	h.AddTransport(transport.Websocket{
		Implementation: customImplementation,
	})

	srv := httptest.NewServer(h)
	defer srv.Close()

	c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
	defer c.Close()

	require.NoError(
		t,
		c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
	)
	assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)
	assert.Contains(t, customImplementation.subprotocols, "graphql-ws")
	assert.Contains(t, customImplementation.subprotocols, graphqltransportwsSubprotocol)
}

func TestWebsocketWithPingPongInterval(t *testing.T) {
	initialize := func(ws transport.Websocket) (*testserver.TestServer, *httptest.Server) {
		h := testserver.New()
		h.AddTransport(ws)
		return h, httptest.NewServer(h)
	}

	t.Run("client receives ping and responds with pong", func(t *testing.T) {
		_, srv := initialize(transport.Websocket{PingPongInterval: 50 * time.Millisecond})
		defer srv.Close()

		c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
		defer c.Close()

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
		)
		assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

		assert.Equal(t, graphqltransportwsPingMsg, readOp(c).Type)
		require.NoError(t, c.WriteJSON(&operationMessage{Type: graphqltransportwsPongMsg}))
		assert.Equal(t, graphqltransportwsPingMsg, readOp(c).Type)
	})

	t.Run("client sends ping and expects pong", func(t *testing.T) {
		_, srv := initialize(transport.Websocket{PingPongInterval: 50 * time.Millisecond})
		defer srv.Close()
	})

	t.Run("client sends ping and expects pong", func(t *testing.T) {
		_, srv := initialize(transport.Websocket{PingPongInterval: 50 * time.Millisecond})
		defer srv.Close()

		c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
		defer c.Close()

		require.NoError(
			t,
			c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
		)
		assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

		require.NoError(t, c.WriteJSON(&operationMessage{Type: graphqltransportwsPingMsg}))
		assert.Equal(t, graphqltransportwsPongMsg, readOp(c).Type)
	})

	t.Run(
		"server closes with error if client does not pong and !MissingPongOk",
		func(t *testing.T) {
			h := testserver.New()
			closeFuncCalled := make(chan bool, 1)
			h.AddTransport(transport.Websocket{
				MissingPongOk: false, // default value but being explicit for test clarity.
				// The server sets a read deadline of 2*PingPongInterval when the
				// connection starts, so the first ping must be written before then
				// or the client sees EOF instead of a ping. Keep the interval large
				// enough to survive scheduler delays on slow CI runners (Windows).
				PingPongInterval: 50 * time.Millisecond,
				CloseFunc: func(_ context.Context, _closeCode int) {
					closeFuncCalled <- true
				},
			})

			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
			defer c.Close()

			require.NoError(
				t,
				c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
			)
			assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

			assert.Equal(t, graphqltransportwsPingMsg, readOp(c).Type)

			select {
			case res := <-closeFuncCalled:
				assert.True(t, res)
			case <-time.NewTimer(time.Second).C:
				// The close should happen ~100ms (2*PingPongInterval) after connect;
				// this is only an upper bound, so make it generous.
				assert.Fail(t, "The close handler was not called in time")
			}
		},
	)

	t.Run(
		"server does not close with error if client does not pong and MissingPongOk",
		func(t *testing.T) {
			h := testserver.New()
			closeFuncCalled := make(chan bool, 1)
			h.AddTransport(transport.Websocket{
				MissingPongOk:    true,
				PingPongInterval: 50 * time.Millisecond,
				CloseFunc: func(_ context.Context, _closeCode int) {
					closeFuncCalled <- true
				},
			})

			srv := httptest.NewServer(h)
			defer srv.Close()

			c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
			defer c.Close()

			require.NoError(
				t,
				c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
			)
			assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

			assert.Equal(t, graphqltransportwsPingMsg, readOp(c).Type)

			select {
			case <-closeFuncCalled:
				assert.Fail(t, "The close handler was called even with MissingPongOk = true")
			// Wait past 2*PingPongInterval, when a !MissingPongOk server would close.
			case _, ok := <-time.NewTimer(150 * time.Millisecond).C:
				assert.True(t, ok)
			}
		},
	)

	t.Run("ping-pongs are not sent when the graphql-ws sub protocol is used", func(t *testing.T) {
		// Regression test
		// ---
		// Before the refactor, the code would try to convert a ping message to a graphql-ws message
		// type
		// But since this message type does not exist in the graphql-ws sub protocol, it would fail

		_, srv := initialize(transport.Websocket{
			PingPongInterval:      5 * time.Millisecond,
			KeepAlivePingInterval: 10 * time.Millisecond,
		})
		defer srv.Close()

		// Create connection
		c := wsConnect(srv.URL)
		defer c.Close()

		// Initialize connection
		require.NoError(t, c.WriteJSON(&operationMessage{Type: connectionInitMsg}))
		assert.Equal(t, connectionAckMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)

		// Wait for a few more keep alives to be sure nothing goes wrong
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
		assert.Equal(t, connectionKeepAliveMsg, readOp(c).Type)
	})
	t.Run(
		"pong only messages are sent when configured with graphql-transport-ws",
		func(t *testing.T) {
			h, srv := initialize(transport.Websocket{PongOnlyInterval: 50 * time.Millisecond})
			defer srv.Close()

			c := wsConnectWithSubprotocol(srv.URL, graphqltransportwsSubprotocol)
			defer c.Close()

			require.NoError(
				t,
				c.WriteJSON(&operationMessage{Type: graphqltransportwsConnectionInitMsg}),
			)
			assert.Equal(t, graphqltransportwsConnectionAckMsg, readOp(c).Type)

			assert.Equal(t, graphqltransportwsPongMsg, readOp(c).Type)

			require.NoError(t, c.WriteJSON(&operationMessage{
				Type:    graphqltransportwsSubscribeMsg,
				ID:      "test_1",
				Payload: json.RawMessage(`{"query": "subscription { name }"}`),
			}))

			// pong
			msg := readOp(c)
			assert.Equal(t, graphqltransportwsPongMsg, msg.Type)

			// server message
			h.SendNextSubscriptionMessage()
			msg = readOp(c)
			require.Equal(t, graphqltransportwsNextMsg, msg.Type, string(msg.Payload))
			require.Equal(t, "test_1", msg.ID, string(msg.Payload))
			require.JSONEq(t, `{"data":{"name":"test"}}`, string(msg.Payload))

			// keepalive
			msg = readOp(c)
			assert.Equal(t, graphqltransportwsPongMsg, msg.Type)
		},
	)
}

// testWebsocketClient wraps a coder/websocket connection with a gorilla-style
// API to keep the assertions in this file readable.
type testWebsocketClient struct {
	conn         *coderws.Conn
	readDeadline time.Time
}

func (c *testWebsocketClient) Close() error {
	return c.conn.CloseNow()
}

func (c *testWebsocketClient) readContext() (context.Context, context.CancelFunc) {
	if c.readDeadline.IsZero() {
		return context.WithCancel(context.Background())
	}
	return context.WithDeadline(context.Background(), c.readDeadline)
}

func (c *testWebsocketClient) SetReadDeadline(t time.Time) {
	c.readDeadline = t
}

func (c *testWebsocketClient) WriteJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.conn.Write(context.Background(), coderws.MessageText, data)
}

func (c *testWebsocketClient) ReadJSON(v any) error {
	ctx, cancel := c.readContext()
	defer cancel()
	_, data, err := c.conn.Read(ctx)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func (c *testWebsocketClient) WriteText(data []byte) error {
	return c.conn.Write(context.Background(), coderws.MessageText, data)
}

func (c *testWebsocketClient) WriteCloseFrame(code coderws.StatusCode, reason string) error {
	return c.conn.Close(code, reason)
}

func (c *testWebsocketClient) ReadMessage() (coderws.MessageType, []byte, error) {
	ctx, cancel := c.readContext()
	defer cancel()
	return c.conn.Read(ctx)
}

func wsConnect(url string) *testWebsocketClient {
	return wsConnectWithSubprotocol(url, "")
}

func wsConnectWithSubprotocol(url, subprotocol string) *testWebsocketClient {
	opts := &coderws.DialOptions{}
	if subprotocol != "" {
		opts.Subprotocols = []string{subprotocol}
	}

	wsURL := strings.ReplaceAll(url, "http://", "ws://")
	c, resp, err := coderws.Dial(context.Background(), wsURL, opts)
	if err != nil {
		panic(err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}

	return &testWebsocketClient{conn: c}
}

func writeRaw(c *testWebsocketClient, msg string) {
	if err := c.WriteText([]byte(msg)); err != nil {
		panic(err)
	}
}

func readOp(c *testWebsocketClient) operationMessage {
	var msg operationMessage
	if err := c.ReadJSON(&msg); err != nil {
		panic(err)
	}
	return msg
}

func TestWebsocketWithPayloadReadLimit(t *testing.T) {
	// Set a very small limit so we can trigger it easily in a test
	limit := int64(100)
	h := testserver.New()
	h.AddTransport(transport.Websocket{PayloadReadLimit: &limit})

	srv := httptest.NewServer(h)
	defer srv.Close()

	c := wsConnect(srv.URL)
	defer c.Close()

	// Send a payload that exceeds the 100-byte limit
	oversized := strings.Repeat("x", 200)
	err := c.WriteText([]byte(oversized))
	require.NoError(t, err)

	// The server closes the connection when the read limit is exceeded
	_, _, err = c.ReadMessage()
	require.Error(t, err)
}

// copied out from websocket_graphqlws.go to keep these private

const (
	connectionInitMsg      = "connection_init"      // Client -> Server
	connectionTerminateMsg = "connection_terminate" // Client -> Server
	startMsg               = "start"                // Client -> Server
	stopMsg                = "stop"                 // Client -> Server
	connectionAckMsg       = "connection_ack"       // Server -> Client
	connectionErrorMsg     = "connection_error"     // Server -> Client
	dataMsg                = "data"                 // Server -> Client
	errorMsg               = "error"                // Server -> Client
	completeMsg            = "complete"             // Server -> Client
	connectionKeepAliveMsg = "ka"                   // Server -> Client
)

// copied out from websocket_graphql_transport_ws.go to keep these private

const (
	graphqltransportwsSubprotocol = "graphql-transport-ws"

	graphqltransportwsConnectionInitMsg = "connection_init"
	graphqltransportwsConnectionAckMsg  = "connection_ack"
	graphqltransportwsSubscribeMsg      = "subscribe"
	graphqltransportwsNextMsg           = "next"
	graphqltransportwsCompleteMsg       = "complete"
	graphqltransportwsPingMsg           = "ping"
	graphqltransportwsPongMsg           = "pong"
)

type operationMessage struct {
	Payload json.RawMessage `json:"payload,omitempty"`
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
}

type customWebsocketImplementation struct {
	subprotocols []string
}

func (u *customWebsocketImplementation) Accept(
	w http.ResponseWriter,
	r *http.Request,
	options transport.WebsocketAcceptOptions,
) (transport.WebsocketConn, error) {
	u.subprotocols = append([]string(nil), options.Subprotocols...)

	for key, values := range options.ResponseHeader {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}

	conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{
		Subprotocols: options.Subprotocols,
	})
	if err != nil {
		return nil, err
	}

	return customWebsocketConn{conn: conn}, nil
}

type customWebsocketConn struct {
	conn *coderws.Conn
}

func (c customWebsocketConn) Close() error {
	return c.conn.CloseNow()
}

func (c customWebsocketConn) NextReader() (int, io.Reader, error) {
	messageType, data, err := c.conn.Read(context.Background())
	if err != nil {
		switch coderws.CloseStatus(err) {
		case coderws.StatusNormalClosure, coderws.StatusNoStatusRcvd:
			return int(messageType), nil, transport.ErrWebsocketClosed
		}
		return int(messageType), nil, err
	}

	return int(messageType), bytes.NewReader(data), nil
}

func (c customWebsocketConn) WriteJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.conn.Write(context.Background(), coderws.MessageText, data)
}

func (c customWebsocketConn) WriteClose(closeCode int, message string) error {
	return c.conn.Close(coderws.StatusCode(closeCode), message)
}

func (c customWebsocketConn) Subprotocol() string {
	return c.conn.Subprotocol()
}
