package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
)

type (
	SSE struct {
		// KeepAlivePingInterval sets the idle time between pings. Zero or a negative value disables pings.
		KeepAlivePingInterval time.Duration
		// MinEventInterval optionally paces SSE event frames for high-throughput streams.
		MinEventInterval time.Duration

		// MaxBodySize is the maximum size, in bytes, of a request body. A longer
		// body is refused with 413 Content Too Large before it is decoded or
		// parsed. Zero or a negative value means 4 MiB. To accept bodies of any
		// size, set it to math.MaxInt64.
		MaxBodySize int64
	}

	sseConnection struct {
		mu              sync.Mutex
		f               http.Flusher
		keepAliveTicker *time.Ticker
	}
)

var _ graphql.Transport = SSE{}

// Supports reports whether r is a JSON POST whose Accept header asks for
// text/event-stream; see acceptsMediaType for how Accept is matched.
func (t SSE) Supports(r *http.Request) bool {
	if !acceptsMediaType(r.Header.Values("Accept"), "text/event-stream") {
		return false
	}
	mediaType, err := parseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	return r.Method == http.MethodPost && mediaType == "application/json"
}

func (t SSE) Do(w http.ResponseWriter, r *http.Request, exec graphql.GraphExecutor) {
	ctx := r.Context()
	flusher, ok := w.(http.Flusher)
	if !ok {
		SendErrorf(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	c := &sseConnection{f: flusher}

	defer c.flush()

	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Content-Type", "application/json")

	params := &graphql.RawParams{}
	start := graphql.Now()

	body, err := readRequestBody(w, r, t.MaxBodySize)
	if err != nil {
		if isBodyTooLarge(err) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		}
		gqlErr := gqlerror.Errorf("could not get json request body: %+v", err)
		resp := exec.DispatchError(ctx, gqlerror.List{gqlErr})
		log.Printf("could not get json request body: %+v", err.Error())
		writeJson(w, resp)
		return
	}

	bodyReader := bytes.NewReader(body)
	if err = jsonDecode(bodyReader, params); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		gqlErr := gqlerror.Errorf(
			"json request body could not be decoded: %+v body:%s",
			err,
			body,
		)
		resp := exec.DispatchError(ctx, gqlerror.List{gqlErr})
		writeJson(w, resp)
		return
	}

	params.Headers = r.Header
	params.ReadTime = graphql.TraceTiming{
		Start: start,
		End:   graphql.Now(),
	}

	rc, opErr := exec.CreateOperationContext(ctx, params)
	ctx = graphql.WithOperationContext(ctx, rc)

	w.Header().Set("Content-Type", "text/event-stream")
	c.writeAndFlush(w, []byte(":\n\n"))

	lastEventSent := time.Time{}
	eventCtx := ctx
	writeEvent := func(ctx context.Context, event []byte) bool {
		if !waitForMinEventInterval(ctx, lastEventSent, t.MinEventInterval) {
			return false
		}

		c.writeAndFlush(w, event)
		lastEventSent = time.Now()
		return true
	}

	if t.KeepAlivePingInterval > 0 {
		c.mu.Lock()
		c.keepAliveTicker = time.NewTicker(t.KeepAlivePingInterval)
		c.mu.Unlock()

		// The ResponseWriter must not be used once Do has returned, so stop the pings and wait for
		// one that is already in progress. Being deferred, this also runs if the operation panics.
		keepAliveCtx, stopKeepAlive := context.WithCancel(ctx)
		var wg sync.WaitGroup
		wg.Go(func() {
			c.keepAlive(keepAliveCtx, w)
		})
		defer func() {
			stopKeepAlive()
			wg.Wait()
		}()
	}

	if opErr != nil {
		if !writeEvent(ctx, mustEncodeNextEvent(exec.DispatchError(ctx, opErr))) {
			return
		}
	} else {
		responses, dispatchCtx := exec.DispatchOperation(ctx, rc)
		eventCtx = dispatchCtx
		for {
			response := responses(dispatchCtx)
			if response == nil {
				break
			}

			event, encodeErr := encodeNextEvent(response)
			if encodeErr != nil {
				// A response that can't be encoded is a server bug. Tell the client, and end the
				// stream rather than go on without data that the client would never know it missed.
				gqlErr := gqlerror.Errorf("unable to encode response: %v", encodeErr)
				event = mustEncodeNextEvent(exec.DispatchError(ctx, gqlerror.List{gqlErr}))
			}
			if !writeEvent(dispatchCtx, event) {
				return
			}
			if encodeErr != nil {
				break
			}

			c.resetTicker(t.KeepAlivePingInterval)
		}
	}

	writeEvent(eventCtx, []byte("event: complete\n\n"))
}

func waitForMinEventInterval(
	ctx context.Context,
	lastEventSent time.Time,
	minInterval time.Duration,
) bool {
	if minInterval <= 0 || lastEventSent.IsZero() {
		return true
	}

	wait := time.Until(lastEventSent.Add(minInterval))
	if wait <= 0 {
		return true
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *sseConnection) resetTicker(interval time.Duration) {
	if interval > 0 {
		c.mu.Lock()
		c.keepAliveTicker.Reset(interval)
		c.mu.Unlock()
	}
}

func (c *sseConnection) keepAlive(ctx context.Context, w io.Writer) {
	for {
		select {
		case <-ctx.Done():
			c.keepAliveTicker.Stop()
			return
		case <-c.keepAliveTicker.C:
			c.writeAndFlush(w, []byte(": ping\n\n"))
		}
	}
}

func (c *sseConnection) flush() {
	c.mu.Lock()
	c.f.Flush()
	c.mu.Unlock()
}

func (c *sseConnection) writeAndFlush(w io.Writer, event []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = w.Write(event)
	c.f.Flush()
}

// encodeNextEvent fails only when response holds a value that encoding/json can't marshal, such
// as Data that isn't valid JSON.
func encodeNextEvent(response *graphql.Response) ([]byte, error) {
	b, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "event: next\ndata: %s\n\n", b), nil
}

// mustEncodeNextEvent is encodeNextEvent for a response that holds only errors, which always
// encodes unless a response middleware added extensions that can't be marshaled.
func mustEncodeNextEvent(response *graphql.Response) []byte {
	event, err := encodeNextEvent(response)
	if err != nil {
		panic(fmt.Errorf("unable to encode error response: %w", err))
	}
	return event
}
