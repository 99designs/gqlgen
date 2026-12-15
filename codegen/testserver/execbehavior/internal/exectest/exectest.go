// Package exectest holds the helpers that the tests of execbehavior and of its
// subpackages share.
package exectest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/errcode"
	"github.com/99designs/gqlgen/graphql/executor"
)

// RawPost sends query with variables to srv as a JSON POST request, and returns the
// recorded response as it is.
func RawPost(
	t testing.TB,
	srv http.Handler,
	query string,
	variables map[string]any,
) *httptest.ResponseRecorder {
	t.Helper()

	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w
}

// Post sends query with variables to srv and returns the response body as JSON, with the
// errors normalized by NormalizeErrors, so that tests can compare it as a whole. The
// other keys of the body are kept as they are, so that a response without data differs
// from one whose data is null. Post also checks that the status of the response agrees
// with its errors, as the transport decides it: 422 when the errors have the codes of a
// request that cannot be executed, such as validation errors, and 200 otherwise. Tests
// that compare a raw response from RawPost check its status themselves.
func Post(t testing.TB, srv http.Handler, query string, variables map[string]any) string {
	t.Helper()

	w := RawPost(t, srv, query, variables)
	var resp map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	var errs gqlerror.List
	if raw, ok := resp["errors"]; ok {
		require.NoError(t, json.Unmarshal(raw, &errs))
		NormalizeErrors(errs)
		var err error
		resp["errors"], err = json.Marshal(errs)
		require.NoError(t, err)
	}
	want := http.StatusOK
	if errcode.GetErrorKind(errs) == errcode.KindProtocol {
		want = http.StatusUnprocessableEntity
	}
	require.Equal(t, want, w.Code, w.Body.String())
	out, err := json.Marshal(resp)
	require.NoError(t, err)
	return string(out)
}

// Timeout bounds how long Subscribe, and the helpers of the tests that read the responses
// of an operation, wait for them, so that a regression that never ends a response stream
// fails the test instead of blocking it.
const Timeout = time.Minute

// MaxResponses is the number of responses that Subscribe, and the helpers that read the
// responses of an operation, read at most. A stream that sends more fails the test.
const MaxResponses = 100

// Read calls handler until it returns nil, and passes each response it returns to each
// before it asks for the next. It fails the test when ctx ends first, or when handler
// returns more than MaxResponses responses. handler runs on another goroutine, so that a
// handler that waits without watching ctx, as the handler of a query does for its
// deferred responses, does not block the test; a panic in handler is panicked again on
// the goroutine of the test.
func Read(
	ctx context.Context,
	t testing.TB,
	handler graphql.ResponseHandler,
	each func(*graphql.Response),
) {
	t.Helper()
	type result struct {
		resp     *graphql.Response
		panicked bool
		value    any
	}
	for range MaxResponses {
		// The buffer lets the goroutine end when the test has stopped waiting for it.
		results := make(chan result, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					results <- result{panicked: true, value: r}
				}
			}()
			results <- result{resp: handler(ctx)}
		}()
		var r result
		select {
		case r = <-results:
		case <-ctx.Done():
			t.Fatalf("the responses did not end in time: %v", ctx.Err())
		}
		if r.panicked {
			panic(r.value)
		}
		if r.resp == nil {
			require.NoError(t, ctx.Err(), "the responses did not end in time")
			return
		}
		each(r.resp)
	}
	t.Fatalf("more than %d responses", MaxResponses)
}

// NormalizeErrors removes the locations of errs and sorts them by message and then by
// path, so that they do not depend on the order in which concurrent fields failed.
func NormalizeErrors(errs gqlerror.List) {
	for _, err := range errs {
		err.Locations = nil
	}
	slices.SortStableFunc(errs, func(a, b *gqlerror.Error) int {
		return cmp.Or(cmp.Compare(a.Message, b.Message), ComparePaths(a.Path, b.Path))
	})
}

// ComparePaths orders paths element by element, with list indices compared as numbers
// and field names before indices.
func ComparePaths(a, b ast.Path) int {
	for i := range min(len(a), len(b)) {
		ai, aIsIndex := a[i].(ast.PathIndex)
		bi, bIsIndex := b[i].(ast.PathIndex)
		var c int
		switch {
		case aIsIndex && bIsIndex:
			c = cmp.Compare(ai, bi)
		case aIsIndex != bIsIndex:
			if aIsIndex {
				c = 1
			} else {
				c = -1
			}
		default:
			c = cmp.Compare(a[i].(ast.PathName), b[i].(ast.PathName))
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// Subscribe runs the subscription query on exec and returns its responses as a JSON
// array, without the locations of errors, or, when running it panics, the value of the
// panic as a string. It recovers every panic, so that a test can pin one that is a known
// bug, and an unexpected panic then shows only as a response that differs, without the
// stack of the panic.
func Subscribe(t testing.TB, exec *executor.Executor, query string) (res string) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			b, err := json.Marshal(fmt.Sprint("panic: ", r))
			require.NoError(t, err)
			res = string(b)
		}
	}()

	ctx, cancel := context.WithTimeout(t.Context(), Timeout)
	defer cancel()
	ctx = graphql.StartOperationTrace(ctx)
	opCtx, errs := exec.CreateOperationContext(ctx, &graphql.RawParams{Query: query})
	require.Empty(t, errs)
	handler, ctx := exec.DispatchOperation(ctx, opCtx)

	// The handler reuses the buffer of the data, so each response is encoded before the
	// next one is read.
	var responses []json.RawMessage
	Read(ctx, t, handler, func(resp *graphql.Response) {
		for _, err := range resp.Errors {
			err.Locations = nil
		}
		b, err := json.Marshal(resp)
		require.NoError(t, err)
		responses = append(responses, b)
	})
	b, err := json.Marshal(responses)
	require.NoError(t, err)
	return string(b)
}
