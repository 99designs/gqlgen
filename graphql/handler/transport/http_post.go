package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
)

// POST implements the POST side of the default HTTP transport
// defined in https://github.com/APIs-guru/graphql-over-http#post
type POST struct {
	// ResponseHeaders are added to every response; keys match in any letter
	// case. A Content-Type entry with a non-empty first value is sent as is.
	// Otherwise the Content-Type is negotiated from the Accept header, trying
	// its media types in order: application/json and
	// application/graphql-response+json are used as named, a wildcard or a
	// missing Accept header gives application/json (or
	// application/graphql-response+json when UseGrapQLResponseJsonByDefault is
	// set), and when nothing matches the result is
	// application/graphql-response+json.
	ResponseHeaders map[string][]string

	// UseGrapQLResponseJsonByDefault determines whether to use 'application/graphql-response+json'
	// as the response content type
	// when the Accept header is empty or 'application/*' or '*/*'.
	UseGrapQLResponseJsonByDefault bool

	// MaxBodySize is the maximum size, in bytes, of a request body. A longer
	// body is refused with 413 Content Too Large before it is decoded or
	// parsed. Zero or a negative value means 4 MiB. To accept bodies of any
	// size, set it to math.MaxInt64.
	MaxBodySize int64

	// WriteResponseFunc, if set, writes the response of an executed operation instead of
	// the default JSON write. Use it to pick a different status code or body encoding.
	// It is not called for requests that fail before execution (unreadable or too large
	// body, invalid JSON, parse, validation, complexity or APQ errors) - those keep the
	// status code the transport picked for them.
	WriteResponseFunc WriteResponseFunc
}

// WriteResponseFunc writes the response of an executed operation.
// The implementation owns both the status code and the body.
type WriteResponseFunc func(ctx context.Context, w http.ResponseWriter, resp *graphql.Response)

var _ graphql.Transport = POST{}

func (h POST) Supports(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" {
		return false
	}

	mediaType, err := parseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}

	return r.Method == http.MethodPost && mediaType == "application/json"
}

// defaultMaxBodySize is the request body limit used by the transports whose
// MaxBodySize is zero or negative. It leaves room for operations that a
// federation router expands before forwarding them to a subgraph: Apollo
// Router limits client request bodies to 2,000,000 bytes by default.
const defaultMaxBodySize = 4 << 20

// readRequestBody reads the whole request body, failing with an error that
// isBodyTooLarge reports when the body is longer than limit bytes. A limit of
// zero or less means defaultMaxBodySize. Reading past the limit also tells the
// server to close the connection, so the client can't keep streaming.
func readRequestBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = defaultMaxBodySize
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if isBodyTooLarge(err) {
		// Naming the limit lets an operator tell a limit that is too tight
		// from a client that sent too much.
		return nil, fmt.Errorf("request body is larger than %d bytes: %w", limit, err)
	}
	if err != nil {
		return nil, fmt.Errorf("unable to get Request Body %w", err)
	}
	return body, nil
}

// isBodyTooLarge reports whether err came from a request body that exceeded
// its transport's MaxBodySize.
func isBodyTooLarge(err error) bool {
	var maxBytesErr *http.MaxBytesError
	return errors.As(err, &maxBytesErr)
}

var pool = sync.Pool{
	New: func() any {
		return &graphql.RawParams{}
	},
}

func (h POST) Do(w http.ResponseWriter, r *http.Request, exec graphql.GraphExecutor) {
	ctx := r.Context()
	contentType := determineResponseContentType(
		h.ResponseHeaders,
		r,
		h.UseGrapQLResponseJsonByDefault,
	)
	writeResponseHeaders(w, h.ResponseHeaders, contentType)
	params := pool.Get().(*graphql.RawParams)
	defer func() {
		params.Headers = nil
		params.ReadTime = graphql.TraceTiming{}
		params.Extensions = nil
		params.OperationName = ""
		params.Query = ""
		params.Variables = nil

		pool.Put(params)
	}()
	start := graphql.Now()

	bodyBytes, err := readRequestBody(w, r, h.MaxBodySize)
	if err != nil {
		if isBodyTooLarge(err) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		}
		gqlErr := gqlerror.Errorf("could not read request body: %+v", err)
		resp := exec.DispatchError(ctx, gqlerror.List{gqlErr})
		writeJson(w, resp)
		return
	}

	bodyReader := bytes.NewReader(bodyBytes)
	if err := jsonDecode(bodyReader, params); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		gqlErr := gqlerror.Errorf(
			"json request body could not be decoded: %+v body:%s",
			err,
			string(bodyBytes),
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
	if opErr != nil {
		w.WriteHeader(statusForContentType(contentType, opErr))
		resp := exec.DispatchError(graphql.WithOperationContext(ctx, rc), opErr)
		writeJson(w, resp)
		return
	}

	var responses graphql.ResponseHandler
	responses, ctx = exec.DispatchOperation(ctx, rc)
	resp := responses(ctx)
	if h.WriteResponseFunc != nil {
		h.WriteResponseFunc(ctx, w, resp)
	} else {
		writeJson(w, resp)
	}
}
