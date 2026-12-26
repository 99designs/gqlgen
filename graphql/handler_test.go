package graphql

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

func TestAddUploadToOperations(t *testing.T) {
	key := "0"

	t.Run("valid variable", func(t *testing.T) {
		file, _ := os.Open("path/to/file")
		request := &RawParams{
			Variables: map[string]any{
				"file": nil,
			},
		}

		upload := Upload{
			File:        file,
			Filename:    "a.txt",
			Size:        int64(5),
			ContentType: "text/plain",
		}

		expected := &RawParams{
			Variables: map[string]any{
				"file": upload,
			},
		}

		path := "variables.file"
		err := request.AddUpload(upload, key, path)
		require.Equal(t, (*gqlerror.Error)(nil), err)

		require.Equal(t, expected, request)
	})

	t.Run("valid nested variable", func(t *testing.T) {
		file, _ := os.Open("path/to/file")
		request := &RawParams{
			Variables: map[string]any{
				"req": []any{
					map[string]any{
						"file": nil,
					},
				},
			},
		}

		upload := Upload{
			File:        file,
			Filename:    "a.txt",
			Size:        int64(5),
			ContentType: "text/plain",
		}

		expected := &RawParams{
			Variables: map[string]any{
				"req": []any{
					map[string]any{
						"file": upload,
					},
				},
			},
		}

		path := "variables.req.0.file"
		err := request.AddUpload(upload, key, path)
		require.Equal(t, (*gqlerror.Error)(nil), err)
		require.Equal(t, expected, request)
	})

	t.Run("valid variable with non-null placeholder", func(t *testing.T) {
		// gqlgen's client leaves the file in variables, which marshals to {}.
		request := &RawParams{
			Variables: map[string]any{
				"file": map[string]any{},
			},
		}
		upload := Upload{Filename: "a.txt"}

		err := request.AddUpload(upload, key, "variables.file")
		require.Equal(t, (*gqlerror.Error)(nil), err)
		require.Equal(t, map[string]any{"file": upload}, request.Variables)
	})

	t.Run("valid variable without operations variables", func(t *testing.T) {
		// As with graphql-upload, a file placed directly in variables creates them.
		request := &RawParams{}
		upload := Upload{Filename: "a.txt"}

		err := request.AddUpload(upload, key, "variables.file")
		require.Equal(t, (*gqlerror.Error)(nil), err)
		require.Equal(t, map[string]any{"file": upload}, request.Variables)
	})

	t.Run("valid variable missing from operations", func(t *testing.T) {
		// A client that leaves out the placeholder still works, as with graphql-upload.
		request := &RawParams{
			Variables: map[string]any{
				"input": map[string]any{"id": 1},
			},
		}
		upload := Upload{Filename: "a.txt"}

		err := request.AddUpload(upload, key, "variables.input.file")
		require.Equal(t, (*gqlerror.Error)(nil), err)
		require.Equal(
			t,
			map[string]any{"input": map[string]any{"id": 1, "file": upload}},
			request.Variables,
		)
	})
}

func TestAddUploadInvalidPath(t *testing.T) {
	// variables builds a fresh copy for each use, so a test can check that a failed
	// AddUpload left the variables unchanged.
	cases := map[string]struct {
		variables func() map[string]any
		path      string
		wantErr   string
	}{
		"no variables, nested path": {
			variables: func() map[string]any { return nil },
			path:      "variables.input.file",
			wantErr:   "input: invalid operations path for key 0, path: variables.input.file: variables.input not found",
		},
		"no variables, list index": {
			variables: func() map[string]any { return nil },
			path:      "variables.0",
			wantErr:   "input: invalid operations path for key 0, path: variables.0",
		},
		"null object": {
			variables: func() map[string]any { return map[string]any{"input": nil} },
			path:      "variables.input.file",
			wantErr:   "input: invalid operations path for key 0, path: variables.input.file: variables.input is null",
		},
		"null list element": {
			variables: func() map[string]any { return map[string]any{"req": []any{nil}} },
			path:      "variables.req.0.file",
			wantErr:   "input: invalid operations path for key 0, path: variables.req.0.file: variables.req.0 is null",
		},
		"missing object": {
			variables: func() map[string]any { return map[string]any{} },
			path:      "variables.input.file",
			wantErr:   "input: invalid operations path for key 0, path: variables.input.file: variables.input not found",
		},
		"empty segment": {
			variables: func() map[string]any { return map[string]any{"input": map[string]any{}} },
			path:      "variables..file",
			wantErr:   "input: invalid operations path for key 0, path: variables..file: variables. not found",
		},
		"index into empty list": {
			variables: func() map[string]any { return map[string]any{"files": []any{}} },
			path:      "variables.files.0",
			wantErr:   "input: invalid operations path for key 0, path: variables.files.0",
		},
		"index out of range": {
			variables: func() map[string]any { return map[string]any{"files": []any{nil}} },
			path:      "variables.files.1",
			wantErr:   "input: invalid operations path for key 0, path: variables.files.1",
		},
		"negative index": {
			variables: func() map[string]any { return map[string]any{"files": []any{nil}} },
			path:      "variables.files.-1",
			wantErr:   "input: invalid operations path for key 0, path: variables.files.-1",
		},
		"index into object": {
			variables: func() map[string]any { return map[string]any{"input": map[string]any{}} },
			path:      "variables.input.0",
			wantErr:   "input: invalid operations path for key 0, path: variables.input.0",
		},
		"key into list": {
			variables: func() map[string]any { return map[string]any{"files": []any{nil}} },
			path:      "variables.files.file",
			wantErr:   "input: invalid operations path for key 0, path: variables.files.file",
		},
		"key into scalar": {
			variables: func() map[string]any { return map[string]any{"name": "a"} },
			path:      "variables.name.file",
			wantErr:   "input: invalid operations path for key 0, path: variables.name.file",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			request := &RawParams{Variables: tc.variables()}

			err := request.AddUpload(Upload{Filename: "a.txt"}, "0", tc.path)
			require.EqualError(t, err, tc.wantErr)
			require.Equal(t, tc.variables(), request.Variables)
		})
	}
}

func TestHeadersNotMarshalled(t *testing.T) {
	// Injecting headers in the body should not override the request headers.
	// Test that the Headers field is ignored when unmarshalling the body.
	params := &RawParams{}
	body := `{
		"query":"query todos {todos{id}}",
		"operationName":"todos",
		"variables":{"id":"1"},
		"extensions":{},
		"headers":{"Authorization":["Bearer token"]}
	}`
	err := json.Unmarshal([]byte(body), &params)
	require.NoError(t, err)
	require.Empty(t, params.Headers, "Headers injected in Body will override request headers")
}
