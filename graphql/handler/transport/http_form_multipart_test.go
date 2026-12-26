package transport_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestFileUpload(t *testing.T) {
	es := &graphql.ExecutableSchemaMock{
		ExecFunc: func(ctx context.Context) graphql.ResponseHandler {
			return graphql.OneShot(graphql.ErrorResponse(ctx, "not implemented"))
		},
		SchemaFunc: func() *ast.Schema {
			return gqlparser.MustLoadSchema(&ast.Source{Input: `
				type Mutation {
					singleUpload(file: Upload!): String!
					singleUploadWithPayload(req: UploadFile!): String!
					multipleUpload(files: [Upload!]!): String!
					multipleUploadWithPayload(req: [UploadFile!]!): String!
				}
				scalar Upload
				scalar UploadFile
			`})
		},
	}

	h := handler.New(es)
	multipartForm := transport.MultipartForm{}
	h.AddTransport(&multipartForm)

	t.Run("valid single file upload", func(t *testing.T) {
		es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
			op := graphql.GetOperationContext(ctx).Operation
			require.Len(t, op.VariableDefinitions, 1)
			require.Equal(t, "file", op.VariableDefinitions[0].Variable)
			return graphql.OneShot(&graphql.Response{Data: []byte(`{"singleUpload":"test"}`)})
		}

		operations := `{ "query": "mutation ($file: Upload!) { singleUpload(file: $file) }", "variables": { "file": null } }`
		mapData := `{ "0": ["variables.file"] }`
		files := []file{
			{
				mapKey:      "0",
				name:        "a.txt",
				content:     "test1",
				contentType: "text/plain",
			},
		}
		req := createUploadRequest(t, operations, mapData, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		require.JSONEq(t, `{"data":{"singleUpload":"test"}}`, resp.Body.String())
	})

	t.Run("valid single file upload without operations variables", func(t *testing.T) {
		// As with graphql-upload, a file placed directly in variables creates them.
		es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
			upload, ok := graphql.GetOperationContext(ctx).Variables["file"].(graphql.Upload)
			require.True(t, ok)
			require.Equal(t, "a.txt", upload.Filename)
			return graphql.OneShot(&graphql.Response{Data: []byte(`{"singleUpload":"test"}`)})
		}

		operations := `{ "query": "mutation ($file: Upload!) { singleUpload(file: $file) }" }`
		mapData := `{ "0": ["variables.file"] }`
		files := []file{
			{
				mapKey:      "0",
				name:        "a.txt",
				content:     "test1",
				contentType: "text/plain",
			},
		}
		req := createUploadRequest(t, operations, mapData, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		require.JSONEq(t, `{"data":{"singleUpload":"test"}}`, resp.Body.String())
	})

	t.Run("valid single file upload with payload", func(t *testing.T) {
		es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
			op := graphql.GetOperationContext(ctx).Operation
			require.Len(t, op.VariableDefinitions, 1)
			require.Equal(t, "req", op.VariableDefinitions[0].Variable)
			return graphql.OneShot(
				&graphql.Response{Data: []byte(`{"singleUploadWithPayload":"test"}`)},
			)
		}

		operations := `{ "query": "mutation ($req: UploadFile!) { singleUploadWithPayload(req: $req) }", "variables": { "req": {"file": null, "id": 1 } } }`
		mapData := `{ "0": ["variables.req.file"] }`
		files := []file{
			{
				mapKey:      "0",
				name:        "a.txt",
				content:     "test1",
				contentType: "text/plain",
			},
		}
		req := createUploadRequest(t, operations, mapData, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		require.JSONEq(t, `{"data":{"singleUploadWithPayload":"test"}}`, resp.Body.String())
	})

	t.Run("valid file list upload", func(t *testing.T) {
		es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
			op := graphql.GetOperationContext(ctx).Operation
			require.Len(t, op.VariableDefinitions, 1)
			require.Equal(t, "files", op.VariableDefinitions[0].Variable)
			return graphql.OneShot(
				&graphql.Response{Data: []byte(`{"multipleUpload":[{"id":1},{"id":2}]}`)},
			)
		}

		operations := `{ "query": "mutation($files: [Upload!]!) { multipleUpload(files: $files) }", "variables": { "files": [null, null] } }`
		mapData := `{ "0": ["variables.files.0"], "1": ["variables.files.1"] }`
		files := []file{
			{
				mapKey:      "0",
				name:        "a.txt",
				content:     "test1",
				contentType: "text/plain",
			},
			{
				mapKey:      "1",
				name:        "b.txt",
				content:     "test2",
				contentType: "text/plain",
			},
		}
		req := createUploadRequest(t, operations, mapData, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		require.JSONEq(t, `{"data":{"multipleUpload":[{"id":1},{"id":2}]}}`, resp.Body.String())
	})

	t.Run("valid file list upload with payload", func(t *testing.T) {
		es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
			op := graphql.GetOperationContext(ctx).Operation
			require.Len(t, op.VariableDefinitions, 1)
			require.Equal(t, "req", op.VariableDefinitions[0].Variable)
			return graphql.OneShot(
				&graphql.Response{
					Data: []byte(`{"multipleUploadWithPayload":[{"id":1},{"id":2}]}`),
				},
			)
		}

		operations := `{ "query": "mutation($req: [UploadFile!]!) { multipleUploadWithPayload(req: $req) }", "variables": { "req": [ { "id": 1, "file": null }, { "id": 2, "file": null } ] } }`
		mapData := `{ "0": ["variables.req.0.file"], "1": ["variables.req.1.file"] }`
		files := []file{
			{
				mapKey:      "0",
				name:        "a.txt",
				content:     "test1",
				contentType: "text/plain",
			},
			{
				mapKey:      "1",
				name:        "b.txt",
				content:     "test2",
				contentType: "text/plain",
			},
		}
		req := createUploadRequest(t, operations, mapData, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusOK, resp.Code)
		require.JSONEq(
			t,
			`{"data":{"multipleUploadWithPayload":[{"id":1},{"id":2}]}}`,
			resp.Body.String(),
		)
	})

	t.Run("valid file list upload with payload and file reuse", func(t *testing.T) {
		test := func(uploadMaxMemory int64) {
			es.ExecFunc = func(ctx context.Context) graphql.ResponseHandler {
				op := graphql.GetOperationContext(ctx).Operation
				require.Len(t, op.VariableDefinitions, 1)
				require.Equal(t, "req", op.VariableDefinitions[0].Variable)
				return graphql.OneShot(
					&graphql.Response{
						Data: []byte(`{"multipleUploadWithPayload":[{"id":1},{"id":2}]}`),
					},
				)
			}
			multipartForm.MaxMemory = uploadMaxMemory

			operations := `{ "query": "mutation($req: [UploadFile!]!) { multipleUploadWithPayload(req: $req) }", "variables": { "req": [ { "id": 1, "file": null }, { "id": 2, "file": null } ] } }`
			mapData := `{ "0": ["variables.req.0.file", "variables.req.1.file"] }`
			files := []file{
				{
					mapKey:      "0",
					name:        "a.txt",
					content:     "test1",
					contentType: "text/plain",
				},
			}
			req := createUploadRequest(t, operations, mapData, files)

			resp := httptest.NewRecorder()
			h.ServeHTTP(resp, req)
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			require.JSONEq(
				t,
				`{"data":{"multipleUploadWithPayload":[{"id":1},{"id":2}]}}`,
				resp.Body.String(),
			)
		}

		t.Run("payload smaller than UploadMaxMemory, stored in memory", func(t *testing.T) {
			test(5000)
		})

		t.Run("payload bigger than UploadMaxMemory, persisted to disk", func(t *testing.T) {
			test(2)
		})
	})

	validOperations := `{ "query": "mutation ($file: Upload!) { singleUpload(file: $file) }", "variables": { "file": null } }`
	validMap := `{ "0": ["variables.file"] }`
	validFiles := []file{
		{
			mapKey:      "0",
			name:        "a.txt",
			content:     "test1",
			contentType: "text/plain",
		},
	}

	t.Run("failed invalid multipart", func(t *testing.T) {
		req := &http.Request{
			Method: http.MethodPost,
			Header: http.Header{"Content-Type": {`multipart/form-data; boundary="foo123"`}},
			Body:   io.NopCloser(new(bytes.Buffer)),
		}
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		require.JSONEq(
			t,
			`{"errors":[{"message":"first part must be operations"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("fail parse operation", func(t *testing.T) {
		operations := `invalid operation`
		req := createUploadRequest(t, operations, validMap, validFiles)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		require.JSONEq(
			t,
			`{"errors":[{"message":"operations form field could not be decoded"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("fail parse map", func(t *testing.T) {
		mapData := `invalid map`
		req := createUploadRequest(t, validOperations, mapData, validFiles)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		require.JSONEq(
			t,
			`{"errors":[{"message":"map form field could not be decoded"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("fail missing file", func(t *testing.T) {
		var files []file
		req := createUploadRequest(t, validOperations, validMap, files)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		require.JSONEq(
			t,
			`{"errors":[{"message":"failed to get key 0 from form"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("fail nested map entry for operations without variables", func(t *testing.T) {
		operations := `{ "query": "mutation ($req: UploadFile!) { singleUploadWithPayload(req: $req) }" }`
		mapData := `{ "0": ["variables.req.file"] }`
		req := createUploadRequest(t, operations, mapData, validFiles)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		require.JSONEq(
			t,
			`{"errors":[{"message":"invalid operations path for key 0, path: variables.req.file: variables.req not found"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("fail map entry with invalid operations paths prefix", func(t *testing.T) {
		mapData := `{ "0": ["var.file"] }`
		req := createUploadRequest(t, validOperations, mapData, validFiles)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusUnprocessableEntity, resp.Code, resp.Body.String())
		require.JSONEq(
			t,
			`{"errors":[{"message":"invalid operations paths for key 0"}],"data":null}`,
			resp.Body.String(),
		)
	})

	t.Run("fail parse request big body", func(t *testing.T) {
		multipartForm.MaxUploadSize = 2
		req := createUploadRequest(t, validOperations, validMap, validFiles)

		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, resp.Code, resp.Body.String())
		require.JSONEq(
			t,
			`{"errors":[{"message":"failed to parse multipart form, request body too large"}],"data":null}`,
			resp.Body.String(),
		)
	})
}

type file struct {
	mapKey      string
	name        string
	content     string
	contentType string
}

func createUploadRequest(t *testing.T, operations, mapData string, files []file) *http.Request {
	bodyBuf := &bytes.Buffer{}
	bodyWriter := multipart.NewWriter(bodyBuf)

	err := bodyWriter.WriteField("operations", operations)
	require.NoError(t, err)

	err = bodyWriter.WriteField("map", mapData)
	require.NoError(t, err)

	for i := range files {
		h := make(textproto.MIMEHeader)
		h.Set(
			"Content-Disposition",
			fmt.Sprintf(`form-data; name="%s"; filename="%s"`, files[i].mapKey, files[i].name),
		)
		h.Set("Content-Type", files[i].contentType)
		ff, err := bodyWriter.CreatePart(h)
		require.NoError(t, err)
		_, err = ff.Write([]byte(files[i].content))
		require.NoError(t, err)
	}
	err = bodyWriter.Close()
	require.NoError(t, err)

	req, err := http.NewRequest(http.MethodPost, "/graphql", bodyBuf)
	require.NoError(t, err)

	req.Header.Set("Content-Type", bodyWriter.FormDataContentType())
	return req
}

func TestFileUploadContentTypeLength(t *testing.T) {
	es := &graphql.ExecutableSchemaMock{
		ExecFunc: func(ctx context.Context) graphql.ResponseHandler {
			return graphql.OneShot(&graphql.Response{Data: []byte(`{"singleUpload":"test"}`)})
		},
		SchemaFunc: func() *ast.Schema {
			return gqlparser.MustLoadSchema(&ast.Source{Input: `
				type Mutation {
					singleUpload(file: Upload!): String!
				}
				scalar Upload
			`})
		},
	}
	operations := `{ "query": "mutation ($file: Upload!) { singleUpload(file: $file) }", "variables": { "file": null } }`
	mapData := `{ "0": ["variables.file"] }`
	files := []file{{mapKey: "0", name: "a.txt", content: "test1", contentType: "text/plain"}}

	// withParams appends n parameters to the Content-Type of a valid upload, so
	// that only the length of the header differs from an ordinary request.
	withParams := func(t *testing.T, n int) *http.Request {
		t.Helper()
		req := createUploadRequest(t, operations, mapData, files)
		var contentType strings.Builder
		contentType.WriteString(req.Header.Get("Content-Type"))
		for i := range n {
			fmt.Fprintf(&contentType, "; p%d=v", i)
		}
		req.Header.Set("Content-Type", contentType.String())
		return req
	}

	tests := []struct {
		name     string
		maxLen   int
		params   int
		wantCode int
		wantBody string
	}{
		{
			name:     "default limit accepts an ordinary header",
			wantCode: http.StatusOK,
			wantBody: `{"data":{"singleUpload":"test"}}`,
		},
		{
			name:     "default limit refuses a long header",
			params:   200,
			wantCode: http.StatusRequestHeaderFieldsTooLarge,
			wantBody: `{"errors":[{"message":"failed to parse multipart form, ` +
				`Content-Type header too large"}],"data":null}`,
		},
		{
			name:     "negative limit uses the default",
			maxLen:   -1,
			params:   200,
			wantCode: http.StatusRequestHeaderFieldsTooLarge,
			wantBody: `{"errors":[{"message":"failed to parse multipart form, ` +
				`Content-Type header too large"}],"data":null}`,
		},
		{
			name:     "larger limit accepts a long header",
			maxLen:   1 << 20,
			params:   200,
			wantCode: http.StatusOK,
			wantBody: `{"data":{"singleUpload":"test"}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.New(es)
			h.AddTransport(transport.MultipartForm{MaxContentTypeLength: tc.maxLen})

			resp := httptest.NewRecorder()
			h.ServeHTTP(resp, withParams(t, tc.params))
			require.Equal(t, tc.wantCode, resp.Code, resp.Body.String())
			require.JSONEq(t, tc.wantBody, resp.Body.String())
		})
	}
}

// The client chooses the Content-Type, so refusing a long one must not allocate in
// proportion to the number of parameters in it, as net/http's parse of it does.
func TestFileUploadContentTypeAllocs(t *testing.T) {
	const params = 10000
	var contentType strings.Builder
	contentType.WriteString("multipart/form-data; boundary=x")
	for i := range params {
		fmt.Fprintf(&contentType, "; p%d*0=v", i)
	}
	r := httptest.NewRequest(http.MethodPost, "/graphql", http.NoBody)
	r.Header.Set("Content-Type", contentType.String())

	f := transport.MultipartForm{}
	require.True(t, f.Supports(r))

	// Each run needs its own request: net/http refuses a second MultipartReader
	// call on a request without parsing the header again.
	allocs := testing.AllocsPerRun(10, func() {
		f.Do(httptest.NewRecorder(), r.Clone(t.Context()), nil)
	})
	// About 20 with the limit, and about 70000 when net/http parses the header.
	require.LessOrEqualf(t, allocs, 100.0, "Do with %d parameters in Content-Type", params)
}
