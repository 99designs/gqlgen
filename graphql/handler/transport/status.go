package transport

import (
	"context"
	"net/http"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler/internal/httpresponse"
)

// ResponseStatusFunc picks the HTTP status code for the response of an executed
// operation. The transport still encodes and writes the body, so the response
// keeps its errors, extensions and negotiated Content-Type whatever the status.
//
// It is called once per request, after the operation has executed and before
// any byte of the response is written. It is never called for request errors
// that stop the operation before it runs (an unreadable, too large or malformed
// body, a parse, validation, complexity or persisted query error, or an
// operation other than a query sent with GET); those keep the status the
// transport picks for them. It is never called with a nil response.
//
// ctx carries the request's OperationContext, so graphql.GetOperationContext
// gives the operation that ran. mediaType is the response's media type in lower
// case without parameters, such as "application/json" or
// "application/graphql-response+json"; a configured Content-Type that cannot be
// parsed is passed as is. resp.Errors holds the errors the error presenter
// returned; the default presenter keeps the resolver's error, so errors.Is and
// errors.As find it. The result must be a valid status code, which net/http
// requires.
//
// For application/graphql-response+json, the GraphQL over HTTP specification
// says a 4xx or 5xx status is not appropriate when the response has data,
// because clients that understand that media type read the outcome from the
// body.
type ResponseStatusFunc func(ctx context.Context, mediaType string, resp *graphql.Response) int

// writeExecutedResponse writes the response of an executed operation, the last
// step of every single-response HTTP transport.
//
// Requires: the response headers, including Content-Type, are already set and
// nothing has been written.
// Ensures: resp is written as JSON. With a nil responseStatus, or a nil resp, no
// WriteHeader call is made, so the status stays the implicit 200 that
// ResponseWriter wrappers in front of the handler have always seen.
func writeExecutedResponse(
	ctx context.Context,
	w http.ResponseWriter,
	contentType string,
	resp *graphql.Response,
	responseStatus ResponseStatusFunc,
) {
	status := http.StatusOK
	explicitStatus := responseStatus != nil && resp != nil
	if explicitStatus {
		mediaType, err := parseMediaType(contentType)
		if err != nil {
			mediaType = contentType
		}
		status = responseStatus(ctx, mediaType, resp)
	}
	observer := httpresponse.GetObserver(ctx)
	if observer == nil {
		if explicitStatus {
			w.WriteHeader(status)
		}
		writeJson(w, resp)
		return
	}

	// A marshal failure is recovered as a request error. Do not commit a cache
	// policy or status before we know the response can be sent.
	body := marshalResponse(resp)
	observer.ObserveResponse(ctx, contentType, status, resp)
	if explicitStatus {
		w.WriteHeader(status)
	}
	_, _ = w.Write(body)
}
