package transport

import (
	"net/http"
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
