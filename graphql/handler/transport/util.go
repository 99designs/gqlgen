package transport

import (
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"strings"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
)

// parseMediaType returns the media type from a Content-Type or Accept token.
// It ignores parameters after the first ";", so callers that only need the type
// do not allocate a parameter map proportional to header size.
func parseMediaType(v string) (string, error) {
	mediaType, _, _ := strings.Cut(v, ";")
	mediaType, _, err := mime.ParseMediaType(mediaType)
	return mediaType, err
}

func writeJson(w io.Writer, response *graphql.Response) {
	w.Write(marshalResponse(response))
}

func marshalResponse(response *graphql.Response) []byte {
	b, err := json.Marshal(response)
	if err != nil {
		panic(fmt.Errorf("unable to marshal %s: %w", string(response.Data), err))
	}
	return b
}

func writeJsonError(w io.Writer, msg string) {
	writeJson(w, &graphql.Response{Errors: gqlerror.List{{Message: msg}}})
}

func writeJsonErrorf(w io.Writer, format string, args ...any) {
	writeJson(w, &graphql.Response{Errors: gqlerror.List{{Message: fmt.Sprintf(format, args...)}}})
}

func writeJsonGraphqlError(w io.Writer, err ...*gqlerror.Error) {
	writeJson(w, &graphql.Response{Errors: err})
}
