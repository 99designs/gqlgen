package transport

import (
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
)

// UrlEncodedForm implements the application/x-www-form-urlencoded side of the
// default HTTP transport. It reads the same query, operationName, variables and
// extensions fields as the GET transport, with variables and extensions holding
// JSON.
//
// For compatibility with older clients it also accepts a JSON request body, and
// a body that names none of those fields is treated as a raw GraphQL document.
type UrlEncodedForm struct {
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

var _ graphql.Transport = UrlEncodedForm{}

func (h UrlEncodedForm) Supports(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" {
		return false
	}

	mediaType, err := parseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}

	return r.Method == http.MethodPost && mediaType == "application/x-www-form-urlencoded"
}

func (h UrlEncodedForm) Do(w http.ResponseWriter, r *http.Request, exec graphql.GraphExecutor) {
	ctx := r.Context()
	contentType := determineResponseContentType(h.ResponseHeaders, r, false)
	writeResponseHeaders(w, h.ResponseHeaders, contentType)
	start := graphql.Now()

	body, err := readRequestBody(w, r, h.MaxBodySize)
	if err != nil {
		if isBodyTooLarge(err) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		gqlErr := gqlerror.Errorf("could not get form body: %+v", err)
		resp := exec.DispatchError(ctx, gqlerror.List{gqlErr})
		writeJson(w, resp)
		return
	}

	params, err := h.parseBody(string(body))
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

func (h UrlEncodedForm) parseBody(bodyString string) (*graphql.RawParams, error) {
	// Form encoders escape '{', so a body that starts with one is never a form.
	// It is either a JSON request or a raw anonymous document.
	if strings.HasPrefix(strings.TrimSpace(bodyString), "{") {
		if strings.Contains(bodyString, "\"query\":") {
			return h.parseJson(bodyString)
		}
		return &graphql.RawParams{Query: bodyString}, nil
	}

	// Classify on the keys alone, so that a form with a malformed escape is
	// reported as such instead of being reread as a raw document.
	if !hasGraphQLField(bodyString) {
		return &graphql.RawParams{Query: bodyString}, nil
	}

	form, err := url.ParseQuery(bodyString)
	if err != nil {
		return nil, err
	}

	return rawParamsFromValues(form)
}

// hasGraphQLField reports whether any field of bodyString, read as a urlencoded
// form, is a GraphQL request parameter.
func hasGraphQLField(bodyString string) bool {
	for field := range strings.SplitSeq(bodyString, "&") {
		key, _, _ := strings.Cut(field, "=")
		if key, err := url.QueryUnescape(key); err == nil {
			switch key {
			case "query", "operationName", "variables", "extensions":
				return true
			}
		}
	}
	return false
}

func (h UrlEncodedForm) parseJson(bodyString string) (*graphql.RawParams, error) {
	params := &graphql.RawParams{}
	bodyReader := io.NopCloser(strings.NewReader(bodyString))

	err := jsonDecode(bodyReader, params)
	if err != nil {
		return nil, err
	}

	return params, nil
}
