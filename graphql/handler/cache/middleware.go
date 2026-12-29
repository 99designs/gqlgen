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

// Middleware writes Cache-Control for a server using [Extension]. It permits caching only
// successful, single-result GET and JSON POST queries with a positive max age. It defaults
// to no-store, including for request errors, mutations, and streaming responses.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		eligible := r.Method == http.MethodGet
		if r.Method == http.MethodPost {
			mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			eligible = mediaType == "application/json"
		}
		state := &requestState{eligible: eligible && r.Header.Get("Upgrade") == ""}
		writer := &responseWriter{ResponseWriter: w, state: state}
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
	if status != http.StatusOK || resp == nil || len(resp.Errors) != 0 ||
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
	state, _ := ctx.Value(operationKey{}).(*operationState)
	if state == nil {
		return
	}
	state.mu.Lock()
	policy, roots := state.policy, state.rootCount
	state.mu.Unlock()
	if !policy.hasMaxAge || policy.maxAge <= 0 || roots == 0 {
		return
	}
	// A result must not inherit another root's hint if a root was answered
	// without running field middleware (for example, by root middleware).
	op := graphql.GetOperationContext(ctx)
	selection := op.Operation.SelectionSet
	ext := state.extension
	if roots != len(graphql.CollectFields(op, selection, ext.queryTypes)) {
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
		applyCacheControl(w.Header(), w.state.responsePolicy)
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

func applyCacheControl(headers http.Header, policy hint) {
	understood, noStore := true, false
	for name, values := range headers {
		switch {
		case strings.EqualFold(name, "Set-Cookie"):
			policy.hasMaxAge = false
		case strings.EqualFold(name, cacheControl):
			for _, value := range values {
				if strings.EqualFold(strings.TrimSpace(value), "no-store") {
					noStore = true
					continue
				}
				understood = restrictHeader(&policy, value) && understood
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
	for name := range headers {
		if strings.EqualFold(name, cacheControl) {
			delete(headers, name)
		}
	}
	if policy.maxAge <= 0 || !policy.hasMaxAge {
		headers.Set(cacheControl, "no-store")
		return
	}
	scope := "public"
	if policy.scope == ScopePrivate {
		scope = "private"
	}
	headers.Set(
		cacheControl,
		"max-age="+strconv.FormatInt(min(policy.maxAge, math.MaxInt32), 10)+", "+scope,
	)
}

func restrictHeader(policy *hint, value string) bool {
	for part := range strings.SplitSeq(value, ",") {
		part = strings.TrimSpace(part)
		name, age, hasValue := strings.Cut(part, "=")
		switch {
		case part == "", strings.EqualFold(part, "public"):
		case strings.EqualFold(part, "private"):
			policy.scope = ScopePrivate
		case hasValue && strings.EqualFold(strings.TrimSpace(name), "max-age"):
			seconds, err := strconv.ParseUint(strings.TrimSpace(age), 10, 31)
			if err != nil {
				return false
			}
			// A configured header can only reduce the lifetime of a hinted response.
			policy.maxAge = min(policy.maxAge, int64(seconds))
		default:
			return false
		}
	}
	return true
}
