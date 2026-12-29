package transport

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/errcode"
)

// GET implements the GET side of the default HTTP transport
// defined in https://github.com/APIs-guru/graphql-over-http#get
type GET struct {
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

	// ResponseStatus, if set, picks the status code of the response of an
	// executed operation; see ResponseStatusFunc for when it is called. When it
	// is nil, that response is sent with 200 OK.
	ResponseStatus ResponseStatusFunc
}

var _ graphql.Transport = GET{}

func (h GET) Supports(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" {
		return false
	}

	return r.Method == http.MethodGet
}

func (h GET) Do(w http.ResponseWriter, r *http.Request, exec graphql.GraphExecutor) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJsonError(w, err.Error())
		return
	}
	contentType := determineResponseContentType(
		h.ResponseHeaders,
		r,
		h.UseGrapQLResponseJsonByDefault,
	)
	writeResponseHeaders(w, h.ResponseHeaders, contentType)

	start := graphql.Now()
	raw, err := rawParamsFromValues(query)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		writeJsonError(w, err.Error())
		return
	}
	raw.Headers = r.Header
	raw.ReadTime.Start = start
	raw.ReadTime.End = graphql.Now()

	opCtx, gqlError := exec.CreateOperationContext(r.Context(), raw)
	if gqlError != nil {
		w.WriteHeader(statusForContentType(contentType, gqlError))
		resp := exec.DispatchError(graphql.WithOperationContext(r.Context(), opCtx), gqlError)
		writeJson(w, resp)
		return
	}
	op := opCtx.Doc.Operations.ForName(opCtx.OperationName)
	if op.Operation != ast.Query {
		w.WriteHeader(http.StatusNotAcceptable)
		writeJsonError(w, "GET requests only allow query operations")
		return
	}

	responses, ctx := exec.DispatchOperation(r.Context(), opCtx)
	writeExecutedResponse(ctx, w, contentType, responses(ctx), h.ResponseStatus)
}

// rawParamsFromValues reads the request parameters from the query,
// operationName, variables and extensions fields of a URL query string or
// urlencoded form, decoding the last two as JSON. The GET and urlencoded form
// transports share it so the same fields are read the same way.
func rawParamsFromValues(values url.Values) (*graphql.RawParams, error) {
	params := &graphql.RawParams{
		Query:         values.Get("query"),
		OperationName: values.Get("operationName"),
	}

	if variables := values.Get("variables"); variables != "" {
		if err := jsonDecode(strings.NewReader(variables), &params.Variables); err != nil {
			return nil, paramDecodeError{field: "variables", err: err}
		}
	}

	if extensions := values.Get("extensions"); extensions != "" {
		if err := jsonDecode(strings.NewReader(extensions), &params.Extensions); err != nil {
			return nil, paramDecodeError{field: "extensions", err: err}
		}
	}

	return params, nil
}

// paramDecodeError reports a request parameter whose value is not valid JSON.
// Its message names only the field, which is what clients have always been
// shown; the decoder's error is kept for errors.Is and errors.As.
type paramDecodeError struct {
	field string
	err   error
}

func (e paramDecodeError) Error() string {
	return e.field + " could not be decoded"
}

func (e paramDecodeError) Unwrap() error {
	return e.err
}

func jsonDecode(r io.Reader, val any) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	return dec.Decode(val)
}

func statusFor(errs gqlerror.List) int {
	switch errcode.GetErrorKind(errs) {
	case errcode.KindProtocol:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusOK
	}
}

// statusForContentType picks the status for a request error by the media type
// the response is sent as: application/graphql-response+json has its own
// status rules, while application/json keeps the original ones. Only the media
// type counts: RFC 9110 makes it case-insensitive and parameters such as
// charset do not change it, so a configured
// "application/graphql-response+json; charset=utf-8" gets the same rules.
func statusForContentType(contentType string, errs gqlerror.List) int {
	mediaType, err := parseMediaType(contentType)
	if err == nil && mediaType == acceptApplicationGraphqlResponseJson {
		return statusForGraphQLResponse(errs)
	}
	return statusFor(errs)
}

func statusForGraphQLResponse(errs gqlerror.List) int {
	// https://graphql.github.io/graphql-over-http/draft/#sec-application-graphql-response-json
	switch errcode.GetErrorKind(errs) {
	case errcode.KindProtocol:
		return http.StatusBadRequest
	default:
		return http.StatusOK
	}
}
