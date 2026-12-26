package transport

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMediaType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:  "plain type",
			input: "application/json",
			want:  "application/json",
		},
		{
			name:  "mixed case",
			input: "Application/JSON",
			want:  "application/json",
		},
		{
			name:  "leading and trailing spaces",
			input: "  application/json  ",
			want:  "application/json",
		},
		{
			name:  "charset parameter",
			input: "application/json;charset=utf-8",
			want:  "application/json",
		},
		{
			name:  "charset with spaces",
			input: "application/json; charset=utf-8",
			want:  "application/json",
		},
		{
			name:  "malformed parameter after valid type",
			input: "application/json; charset",
			want:  "application/json",
		},
		{
			name:  "wildcard star/star",
			input: "*/*",
			want:  "*/*",
		},
		{
			name:  "wildcard application/*",
			input: "application/*",
			want:  "application/*",
		},
		{
			name:    "empty string",
			input:   "",
			wantErr: true,
		},
		{
			name:    "only semicolon",
			input:   ";charset=utf-8",
			wantErr: true,
		},
		{
			name:    "invalid type",
			input:   "not a media type",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseMediaType(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDetermineResponseContentTypeAcceptAllocs(t *testing.T) {
	const params = 10000
	var accept strings.Builder
	accept.WriteString("application/json")
	for i := range params {
		fmt.Fprintf(&accept, "; p%d*0=v", i)
	}

	r := httptest.NewRequest(http.MethodPost, "/graphql", http.NoBody)
	r.Header.Set("Accept", accept.String())

	assert.Equal(t, "application/json", determineResponseContentType(nil, r, false))

	allocs := testing.AllocsPerRun(10, func() {
		_ = determineResponseContentType(nil, r, false)
	})
	assert.LessOrEqualf(
		t,
		allocs,
		20.0,
		"determineResponseContentType with %d Accept parameters",
		params,
	)
}

func TestDetermineResponseContentTypeMalformedParamPrecedence(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/graphql", http.NoBody)
	// A malformed parameter on the first Accept token must not skip it in favor
	// of a later token; parseMediaType keeps the type before the first ";".
	r.Header.Set("Accept", "application/json; broken, application/graphql-response+json")

	assert.Equal(t, "application/json", determineResponseContentType(nil, r, false))
	assert.Equal(t, "application/json", determineResponseContentType(nil, r, true))
}
