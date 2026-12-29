package transport

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
)

// GRAPHQL implements the application/graphql side of the HTTP transport
// see: https://graphql.org/learn/serving-over-http/#post-request
// If the "application/graphql" Content-Type header is present, treat
// the HTTP POST body contents as the GraphQL query string.
type GRAPHQL struct {
	// ResponseHeaders are added to every response; keys match in any letter
	// case. A Content-Type entry with a non-empty first value is sent as is.
	// Otherwise the Content-Type is negotiated from the Accept header, trying
	// its media types in order: application/json and
	// application/graphql-response+json are used as named, a wildcard or a
	// missing Accept header gives application/json, and when nothing matches
	// the result is application/graphql-response+json.
	ResponseHeaders map[string][]string

	// MaxBodySize is the maximum size, in bytes, of a request body. A longer
	// body is refused with 413 Content Too Large before it is decoded or
	// parsed. Zero or a negative value means 4 MiB. To accept bodies of any
	// size, set it to math.MaxInt64.
	MaxBodySize int64

	// ResponseStatus, if set, picks the status code of the response of an
	// executed operation; see ResponseStatusFunc for when it is called. When it
	// is nil, that response is sent with 200 OK.
	ResponseStatus ResponseStatusFunc
}

var _ graphql.Transport = GRAPHQL{}

func (h GRAPHQL) Supports(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" {
		return false
	}

	mediaType, err := parseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}

	return r.Method == http.MethodPost && mediaType == "application/graphql"
}

func (h GRAPHQL) Do(w http.ResponseWriter, r *http.Request, exec graphql.GraphExecutor) {
	ctx := r.Context()
	contentType := determineResponseContentType(h.ResponseHeaders, r, false)
	writeResponseHeaders(w, h.ResponseHeaders, contentType)
	params := &graphql.RawParams{}
	start := graphql.Now()

	body, err := readRequestBody(w, r, h.MaxBodySize)
	if err != nil {
		if isBodyTooLarge(err) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		}
		gqlErr := gqlerror.Errorf("could not get request body: %+v", err)
		resp := exec.DispatchError(ctx, gqlerror.List{gqlErr})
		writeJson(w, resp)
		return
	}

	params.Query, err = cleanupBody(string(body))
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		gqlErr := gqlerror.Errorf("could not cleanup body: %+v", err)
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
	writeExecutedResponse(ctx, w, contentType, responses(ctx), h.ResponseStatus)
}

// Makes sure we strip "query=" keyword from body and
// that body is not url escaped
func cleanupBody(body string) (out string, err error) {
	// Some clients send 'query=' at the start of body payload. Let's remove
	// it to get GQL query only.
	body = strings.TrimPrefix(body, "query=")

	// Body payload can be url encoded or not. We check if %7B - "{" character
	// is where query starts. If it is, query is url encoded.
	if strings.HasPrefix(body, "%7B") {
		body, err = url.QueryUnescape(body)
		if err != nil {
			return body, err
		}
	}

	return body, err
}
