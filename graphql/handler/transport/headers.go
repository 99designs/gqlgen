package transport

import (
	"net/http"
	"strconv"
	"strings"
)

const (
	acceptApplicationJson                = "application/json"
	acceptApplicationGraphqlResponseJson = "application/graphql-response+json"
)

// determineResponseContentType is the single place that decides the response
// Content-Type. A configured Content-Type wins when its key matches in any
// letter case and its first value is non-empty; a nil, empty, or "" value means
// the type is negotiated from the Accept header instead.
func determineResponseContentType(
	explicitHeaders map[string][]string,
	r *http.Request,
	useGrapQLResponseJsonByDefault bool,
) string {
	for k, v := range explicitHeaders {
		if strings.EqualFold(k, "Content-Type") && len(v) > 0 && v[0] != "" {
			return v[0]
		}
	}

	accept := r.Header.Get("Accept")
	if accept == "" {
		if useGrapQLResponseJsonByDefault {
			return acceptApplicationGraphqlResponseJson
		}
		return acceptApplicationJson
	}

	for acceptPart := range strings.SplitSeq(accept, ",") {
		mediaType, err := parseMediaType(strings.TrimSpace(acceptPart))
		if err != nil {
			continue
		}
		switch mediaType {
		case "*/*", "application/*":
			if useGrapQLResponseJsonByDefault {
				return acceptApplicationGraphqlResponseJson
			}
			return acceptApplicationJson
		case "application/json":
			return acceptApplicationJson
		case "application/graphql-response+json":
			return acceptApplicationGraphqlResponseJson
		}
	}

	return acceptApplicationGraphqlResponseJson
}

// acceptsMediaType reports whether the Accept header, given as all of its field
// lines, lists mediaType with a weight above zero. mediaType must be a lowercase
// type/subtype literal such as "text/event-stream".
//
// Type and subtype match in any letter case (RFC 9110 section 8.3.1), and every
// field line counts, because a client may split Accept across several (RFC 9110
// section 5.3). An entry weighted q=0 means "not acceptable" (RFC 9110 section
// 12.4.2), so it does not count. Wildcards such as */* deliberately do not match:
// a streaming transport must be asked for by name, or every client that sends
// */* would be routed to it ahead of POST.
func acceptsMediaType(accept []string, mediaType string) bool {
	for _, line := range accept {
		for entry := range strings.SplitSeq(line, ",") {
			// Comparing with the one wanted literal, instead of calling
			// parseMediaType, allocates nothing. Supports runs on every request.
			typ, params, _ := strings.Cut(entry, ";")
			if strings.EqualFold(strings.TrimSpace(typ), mediaType) && !weightIsZero(params) {
				return true
			}
		}
	}
	return false
}

// weightIsZero reports whether the parameters of one Accept entry, the text
// after its first ";", carry a q weight of zero or less. The first q parameter
// decides. An entry with no q, or a q that is not a number, keeps the default
// weight of 1, as Supports treated every entry before weights were read.
func weightIsZero(params string) bool {
	for param := range strings.SplitSeq(params, ";") {
		name, value, _ := strings.Cut(param, "=")
		if !strings.EqualFold(strings.TrimSpace(name), "q") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return err == nil && q <= 0
	}
	return false
}

// writeResponseHeaders writes the configured response headers and exactly one
// Content-Type. Configured Content-Type keys, in any letter case, are skipped
// because determineResponseContentType has already chosen between them and the
// negotiated type. Set rather than Add keeps the header single-valued even when
// middleware in front of the handler has already set one.
func writeResponseHeaders(
	w http.ResponseWriter,
	configured map[string][]string,
	contentType string,
) {
	for key, values := range configured {
		if strings.EqualFold(key, "Content-Type") {
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.Header().Set("Content-Type", contentType)
}
