package graphql

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

type (
	OperationMiddleware func(ctx context.Context, next OperationHandler) ResponseHandler
	OperationHandler    func(ctx context.Context) ResponseHandler

	// ResponseHandler acts as an iterator for responses. For simple requests, it will
	// yield a single response and then nil. For streaming requests (like subscriptions),
	// it can yield multiple responses before returning nil to indicate the end of the stream.
	ResponseHandler    func(ctx context.Context) *Response
	ResponseMiddleware func(ctx context.Context, next ResponseHandler) *Response

	// ResponseHandlerWithContext is the per-iteration response handler returned by
	// [ExecutableSchemaWithEventContext.ExecWithEventContext]. Each call yields one
	// response and the context under which subsequent middleware — notably
	// AroundResponses — should run for that response.
	//
	// For queries and mutations the returned context is the operation context
	// unchanged. For subscriptions whose fields are marked with
	// @subscriptionContext, it is the per-event context attached by the resolver
	// via [Event].
	ResponseHandlerWithContext func(ctx context.Context) (context.Context, *Response)

	Resolver        func(ctx context.Context) (res any, err error)
	FieldMiddleware func(ctx context.Context, next Resolver) (res any, err error)

	RootResolver        func(ctx context.Context) Marshaler
	RootFieldMiddleware func(ctx context.Context, next RootResolver) Marshaler

	RawParams struct {
		Query         string         `json:"query"`
		OperationName string         `json:"operationName"`
		Variables     map[string]any `json:"variables"`
		Extensions    map[string]any `json:"extensions"`

		Headers  http.Header `json:"-"`
		ReadTime TraceTiming `json:"-"`
	}

	GraphExecutor interface {
		CreateOperationContext(
			ctx context.Context,
			params *RawParams,
		) (*OperationContext, gqlerror.List)
		DispatchOperation(
			ctx context.Context,
			opCtx *OperationContext,
		) (ResponseHandler, context.Context)
		DispatchError(ctx context.Context, list gqlerror.List) *Response
	}

	// HandlerExtension adds functionality to the http handler. See the list of possible hook points
	// below. Its important to understand the lifecycle of a graphql request and the terminology we
	// use in gqlgen before working with these.
	//
	//  +--- REQUEST   POST /graphql --------------------------------------------+
	//  | +- OPERATION query OpName { viewer { name } } -----------------------+ |
	//  | |  RESPONSE  { "data": { "viewer": { "name": "bob" } } }             | |
	//  | +- OPERATION subscription OpName2 { chat { message } } --------------+ |
	//  | |  RESPONSE  { "data": { "chat": { "message": "hello" } } }          | |
	//  | |  RESPONSE  { "data": { "chat": { "message": "byee" } } }           | |
	//  | +--------------------------------------------------------------------+ |
	//  +------------------------------------------------------------------------+
	//
	// NOTE When aborting the http handler using a HandlerExtension, it is important to use the
	// graphql.OneShot function to wrap the static response, otherwise streaming transports like
	// Websockets will spin indefinitely.
	HandlerExtension interface {
		// ExtensionName should be a CamelCase string version of the extension which may be shown in
		// stats and logging.
		ExtensionName() string
		// Validate is called when adding an extension to the server, it allows validation against
		// the servers schema.
		Validate(schema ExecutableSchema) error
	}

	// OperationParameterMutator is called before creating a request context. allows manipulating
	// the raw query
	// on the way in.
	OperationParameterMutator interface {
		MutateOperationParameters(ctx context.Context, request *RawParams) *gqlerror.Error
	}

	// OperationContextMutator is called after creating the request context, but before executing
	// the root resolver.
	OperationContextMutator interface {
		MutateOperationContext(ctx context.Context, opCtx *OperationContext) *gqlerror.Error
	}

	// OperationInterceptor is called for each incoming query, for basic requests the writer will be
	// invoked once,
	// for subscriptions it will be invoked multiple times.
	//
	// WARNING: If you choose to short-circuit the request and return an error without calling next(),
	// you MUST wrap your error response in graphql.OneShot(graphql.ErrorResponse(...)).
	// Otherwise, streaming transports like WebSockets will loop infinitely.
	OperationInterceptor interface {
		InterceptOperation(ctx context.Context, next OperationHandler) ResponseHandler
	}

	// ResponseInterceptor is called around each graphql operation response. This can be called many
	// times for a single
	// operation the case of subscriptions.
	ResponseInterceptor interface {
		InterceptResponse(ctx context.Context, next ResponseHandler) *Response
	}

	RootFieldInterceptor interface {
		InterceptRootField(ctx context.Context, next RootResolver) Marshaler
	}

	// FieldInterceptor called around each field
	FieldInterceptor interface {
		InterceptField(ctx context.Context, next Resolver) (res any, err error)
	}

	// Transport provides support for different wire level encodings of graphql requests, eg Form,
	// Get, Post, Websocket
	Transport interface {
		Supports(r *http.Request) bool
		Do(w http.ResponseWriter, r *http.Request, exec GraphExecutor)
		String() string
	}
)

type Status int

// AddUpload stores upload in p.Variables at path, one of the paths that a multipart
// request's map field lists for the file part named key, such as "variables.input.files.0".
//
// The multipart request spec has clients send a placeholder, usually null, at each file's
// position in operations, and AddUpload replaces it. When the last segment of path names an
// object key that operations lacks, AddUpload adds the key, as the spec's reference server
// graphql-upload does; for the same reason it creates p.Variables when operations has no
// variables and path puts the file directly in it. Every earlier segment must already
// exist. It returns an error, leaving p.Variables unchanged, when path doesn't start with
// "variables.", when a segment before the last is missing or null, or when a segment is
// out of range or of the wrong type.
func (p *RawParams) AddUpload(upload Upload, key, path string) *gqlerror.Error {
	if !strings.HasPrefix(path, "variables.") {
		return gqlerror.Errorf("invalid operations paths for key %s", key)
	}

	// Walk a stand-in for a nil p.Variables, and keep it only once the upload is stored in
	// it, so a failed path leaves p.Variables nil.
	variables := p.Variables
	if variables == nil {
		variables = map[string]any{}
	}
	var ptr any = variables
	parts := strings.Split(path, ".")

	// skip the first part (variables) because we started there
	for i, part := range parts[1:] {
		last := i == len(parts)-2
		if ptr == nil {
			return gqlerror.Errorf(
				"invalid operations path for key %s, path: %s: %s is null",
				key,
				path,
				strings.Join(parts[:i+1], "."),
			)
		}
		if index, parseNbrErr := strconv.Atoi(part); parseNbrErr == nil {
			values, ok := ptr.([]any)
			if !ok || index < 0 || index >= len(values) {
				return gqlerror.Errorf("invalid operations path for key %s, path: %s", key, path)
			}
			if last {
				values[index] = upload
			} else {
				ptr = values[index]
			}
		} else {
			values, ok := ptr.(map[string]any)
			if !ok {
				return gqlerror.Errorf("invalid operations path for key %s, path: %s", key, path)
			}
			if last {
				values[part] = upload
			} else {
				value, found := values[part]
				if !found {
					return gqlerror.Errorf(
						"invalid operations path for key %s, path: %s: %s not found",
						key,
						path,
						strings.Join(parts[:i+2], "."),
					)
				}
				ptr = value
			}
		}
	}

	p.Variables = variables
	return nil
}
