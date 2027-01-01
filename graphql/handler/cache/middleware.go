package cache

import (
	"bytes"
	"context"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler/internal/httpresponse"
)

const cacheControl = "Cache-Control"

// HeaderMode controls when the middleware adds or updates Cache-Control.
type HeaderMode uint8

const (
	// HeadersAlways also writes no-store for responses that must not be cached.
	HeadersAlways HeaderMode = iota
	// HeadersIfCacheable omits the header for uncacheable responses unless they
	// set a cookie or a pre-existing header needs to be tightened.
	HeadersIfCacheable
	// HeadersDisabled leaves header handling entirely to the application.
	HeadersDisabled
)

// Middleware writes Cache-Control for a server using [Extension]. It permits
// caching only successful, single-result GET and JSON POST queries. The mode
// does not affect hint calculation. An unrecognized mode acts like [HeadersAlways].
func Middleware(next http.Handler, mode HeaderMode) http.Handler {
	if mode == HeadersDisabled {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		eligible := r.Method == http.MethodGet
		if r.Method == http.MethodPost {
			mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			eligible = mediaType == "application/json"
		}
		state := &requestState{eligible: eligible && r.Header.Get("Upgrade") == ""}
		writer := &responseWriter{ResponseWriter: w, state: state, mode: mode}
		next.ServeHTTP(
			wrapWriter(writer),
			r.WithContext(httpresponse.WithObserver(r.Context(), state)),
		)
		writer.commitHeader()
	})
}

type requestState struct {
	eligible bool
	// Set only by the transport's HTTP goroutine, after encoding the final response.
	responsePolicy hint
}

func (s *requestState) ObserveResponse(
	ctx context.Context,
	contentType string,
	status int,
	resp *graphql.Response,
) {
	if !s.eligible || status != http.StatusOK || resp == nil || len(resp.Errors) != 0 ||
		resp.HasNext != nil || resp.Label != "" || len(resp.Path) != 0 || ctx.Err() != nil {
		return
	}
	if data := bytes.TrimSpace(resp.Data); len(data) == 0 || data[0] != '{' {
		return
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType != "application/json" && mediaType != "application/graphql-response+json" {
		return
	}
	state := getOperationState(ctx)
	if state == nil {
		return
	}
	op := graphql.GetOperationContext(ctx)
	if op.Operation.Operation != ast.Query {
		return
	}
	state.mu.Lock()
	policy, roots, failed := state.policy, state.rootCount, state.failed
	state.mu.Unlock()
	if failed || !policy.hasMaxAge || policy.maxAge <= 0 || roots == 0 {
		return
	}

	// A result cannot inherit another root's hint if a root was answered
	// without field middleware. __typename only describes the schema type
	// and does not run a resolver in either gqlgen or Apollo.
	selection := op.Operation.SelectionSet
	ext := state.extension
	for _, field := range graphql.CollectFields(op, selection, ext.queryTypes) {
		if field.Name != "__typename" {
			roots--
		}
	}
	if roots != 0 {
		return
	}
	if len(ext.untrackedFields) > 0 &&
		selectsUntrackedField(
			selection,
			ext.untrackedFields,
			make(map[*ast.FragmentDefinition]bool),
		) {
		return
	}
	s.responsePolicy = policy
}

type responseWriter struct {
	http.ResponseWriter
	state   *requestState
	mode    HeaderMode
	written bool
}

// Streaming and WebSocket transports may probe these interfaces directly.
func wrapWriter(w *responseWriter) http.ResponseWriter {
	f, canFlush := w.ResponseWriter.(http.Flusher)
	h, canHijack := w.ResponseWriter.(http.Hijacker)
	if canFlush {
		fw := &flushingResponseWriter{responseWriter: w, flusher: f}
		if canHijack {
			return struct {
				*flushingResponseWriter
				http.Hijacker
			}{fw, h}
		}
		return fw
	}
	if canHijack {
		return struct {
			*responseWriter
			http.Hijacker
		}{w, h}
	}
	return w
}

func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseWriter) Write(b []byte) (int, error) {
	w.commitHeader()
	return w.ResponseWriter.Write(b)
}

func (w *responseWriter) WriteHeader(status int) {
	if status >= 200 || status == http.StatusSwitchingProtocols {
		w.commitHeader()
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) commitHeader() {
	if !w.written {
		applyCacheControl(w.Header(), w.state.responsePolicy, w.mode)
		w.written = true
	}
}

type flushingResponseWriter struct {
	*responseWriter
	flusher http.Flusher
}

func (w *flushingResponseWriter) Flush() {
	w.commitHeader()
	w.flusher.Flush()
}

func (w *flushingResponseWriter) FlushError() error {
	w.commitHeader()
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func applyCacheControl(headers http.Header, policy hint, mode HeaderMode) {
	understood, noStore, hasHeader, setsCookie := true, false, false, false
	var headerPolicy hint
	for name, values := range headers {
		switch {
		case strings.EqualFold(name, "Set-Cookie") && len(values) > 0:
			setsCookie = true
		case strings.EqualFold(name, cacheControl):
			for _, value := range values {
				if strings.TrimSpace(value) == "" {
					continue
				}
				hasHeader = true
				if strings.EqualFold(strings.TrimSpace(value), "no-store") {
					noStore = true
					continue
				}
				understood = restrictHeader(&headerPolicy, value) && understood
			}
		}
	}
	if noStore {
		return
	}
	if !understood {
		// Preserve policies we cannot combine (for example s-maxage or no-cache).
		// A separate no-store directive does not weaken any existing directive.
		headers.Add(cacheControl, "no-store")
		return
	}
	// An existing HTTP header may tighten, but never supply an otherwise missing TTL.
	cacheable := !setsCookie && policy.hasMaxAge && policy.maxAge > 0
	policy.restrict(headerPolicy)
	if !cacheable || policy.maxAge <= 0 {
		if mode == HeadersIfCacheable && !hasHeader && !setsCookie {
			return
		}
		setCacheControl(headers, "no-store")
		return
	}

	value := "max-age=" + strconv.FormatInt(min(policy.maxAge, math.MaxInt32), 10)
	if policy.scope == ScopePrivate {
		value += ", private"
	} else if !hasHeader || headerPolicy.scope == ScopePublic {
		// Do not add an explicit public directive to an existing max-age-only
		// header: public changes shared-cache behavior for Authorization requests.
		value += ", public"
	}
	setCacheControl(headers, value)
}

func setCacheControl(headers http.Header, value string) {
	for name := range headers {
		if strings.EqualFold(name, cacheControl) {
			delete(headers, name)
		}
	}
	headers.Set(cacheControl, value)
}

func restrictHeader(policy *hint, value string) bool {
	for part := range strings.SplitSeq(value, ",") {
		part = strings.TrimSpace(part)
		name, age, hasValue := strings.Cut(part, "=")
		switch {
		case part == "":
		case strings.EqualFold(part, "public"):
			policy.restrict(hint{scope: ScopePublic})
		case strings.EqualFold(part, "private"):
			policy.restrict(hint{scope: ScopePrivate})
		case hasValue && strings.EqualFold(strings.TrimSpace(name), "max-age"):
			seconds, err := strconv.ParseUint(strings.TrimSpace(age), 10, 31)
			if err != nil {
				return false
			}
			policy.restrict(hint{maxAge: int64(seconds), hasMaxAge: true})
		default:
			return false
		}
	}
	return true
}
