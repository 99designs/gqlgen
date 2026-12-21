package batchresolver

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

type gqlError struct {
	Message string `json:"message"`
	Path    []any  `json:"path"`
}

func newTestClient(r *Resolver) *client.Client {
	srv := handler.New(NewExecutableSchema(Config{Resolvers: r}))
	srv.AddTransport(transport.POST{})
	return client.New(srv)
}

func marshalJSON(t *testing.T, v any) string {
	t.Helper()
	blob, err := json.Marshal(v)
	require.NoError(t, err)
	return string(blob)
}

func requireErrorJSON(t *testing.T, err error, expected string) {
	t.Helper()
	require.Error(t, err)
	actual := normalizeErrorJSON(t, err.Error())
	expectedNorm := normalizeErrorJSON(t, expected)
	require.Equal(t, expectedNorm, actual)
}

func normalizeErrorJSON(t *testing.T, jsonStr string) string {
	t.Helper()
	if jsonStr == "" {
		return ""
	}
	var list []gqlError
	require.NoError(t, json.Unmarshal([]byte(jsonStr), &list))
	sort.Slice(list, func(i, j int) bool {
		return errorKey(t, list[i]) < errorKey(t, list[j])
	})
	blob, err := json.Marshal(list)
	require.NoError(t, err)
	return string(blob)
}

func errorKey(t *testing.T, err gqlError) string {
	t.Helper()
	blob, marshalErr := json.Marshal(err.Path)
	require.NoError(t, marshalErr)
	return err.Message + "|" + string(blob)
}

func TestBatchResolver_Parity_NoError(t *testing.T) {
	resolver := &Resolver{
		users:         []*User{{}, {}},
		profiles:      []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrIdx: -1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
			NullableNonBatch *struct {
				ID string `json:"id"`
			} `json:"nullableNonBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } nullableNonBatch { id } } }`, &resp)
	require.NoError(t, err)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":{"id":"p1"},"nullableNonBatch":{"id":"p1"}},{"nullableBatch":{"id":"p2"},"nullableNonBatch":{"id":"p2"}}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Parity_WithArgs(t *testing.T) {
	resolver := &Resolver{
		users:         []*User{{}, {}},
		profiles:      []*Profile{{ID: "p1"}, {ID: "p2"}, {ID: "p3"}},
		profileErrIdx: -1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatchWithArg *struct {
				ID string `json:"id"`
			} `json:"nullableBatchWithArg"`
			NullableNonBatchWithArg *struct {
				ID string `json:"id"`
			} `json:"nullableNonBatchWithArg"`
		} `json:"users"`
	}

	err := c.Post(`
query {
  users {
    nullableBatchWithArg(offset: 1) { id }
    nullableNonBatchWithArg(offset: 1) { id }
  }
}`, &resp)
	require.NoError(t, err)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatchWithArg":{"id":"p2"},"nullableNonBatchWithArg":{"id":"p2"}},{"nullableBatchWithArg":{"id":"p3"},"nullableNonBatchWithArg":{"id":"p3"}}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Parity_Error(t *testing.T) {
	resolver := &Resolver{
		users:         []*User{{}, {}},
		profiles:      []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrIdx: 1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
			NullableNonBatch *struct {
				ID string `json:"id"`
			} `json:"nullableNonBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } nullableNonBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"profile error at index 1","path":["users",1,"nullableBatch"]},
		{"message":"profile error at index 1","path":["users",1,"nullableNonBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":{"id":"p1"},"nullableNonBatch":{"id":"p1"}},{"nullableBatch":null,"nullableNonBatch":null}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Parity_GqlErrorList(t *testing.T) {
	resolver := &Resolver{
		users:              []*User{{}, {}},
		profiles:           []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrListIdxs: map[int]struct{}{0: {}},
		profileErrIdx:      -1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
			NullableNonBatch *struct {
				ID string `json:"id"`
			} `json:"nullableNonBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } nullableNonBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"profile list error 1 at index 0","path":["users",0,"nullableBatch"]},
		{"message":"profile list error 2 at index 0","path":["users",0,"nullableBatch"]},
		{"message":"profile list error 1 at index 0","path":["users",0,"nullableNonBatch"]},
		{"message":"profile list error 2 at index 0","path":["users",0,"nullableNonBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":null,"nullableNonBatch":null},{"nullableBatch":{"id":"p2"},"nullableNonBatch":{"id":"p2"}}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Parity_GqlErrorPathNil(t *testing.T) {
	resolver := &Resolver{
		users:                   []*User{{}, {}},
		profiles:                []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileGqlErrNoPathIdxs: map[int]struct{}{0: {}},
		profileErrIdx:           -1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
			NullableNonBatch *struct {
				ID string `json:"id"`
			} `json:"nullableNonBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } nullableNonBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"profile gqlerror path nil at index 0","path":["users",0,"nullableBatch"]},
		{"message":"profile gqlerror path nil at index 0","path":["users",0,"nullableNonBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":null,"nullableNonBatch":null},{"nullableBatch":{"id":"p2"},"nullableNonBatch":{"id":"p2"}}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Parity_GqlErrorPathSet(t *testing.T) {
	resolver := &Resolver{
		users:                 []*User{{}, {}},
		profiles:              []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileGqlErrPathIdxs: map[int]struct{}{0: {}},
		profileErrIdx:         -1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
			NullableNonBatch *struct {
				ID string `json:"id"`
			} `json:"nullableNonBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } nullableNonBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"profile gqlerror path set at index 0","path":["custom",0]},
		{"message":"profile gqlerror path set at index 0","path":["custom",0]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":null,"nullableNonBatch":null},{"nullableBatch":{"id":"p2"},"nullableNonBatch":{"id":"p2"}}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Parity_PartialResponseWithErrValue(t *testing.T) {
	resolver := &Resolver{
		users:                   []*User{{}, {}},
		profiles:                []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrWithValueIdxs: map[int]struct{}{0: {}},
		profileErrIdx:           -1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
			NullableNonBatch *struct {
				ID string `json:"id"`
			} `json:"nullableNonBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } nullableNonBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"profile error with value at index 0","path":["users",0,"nullableBatch"]},
		{"message":"profile error with value at index 0","path":["users",0,"nullableNonBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":null,"nullableNonBatch":null},{"nullableBatch":{"id":"p2"},"nullableNonBatch":{"id":"p2"}}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Parity_NonNullPropagation(t *testing.T) {
	resolver := &Resolver{
		users:         []*User{{}, {}},
		profiles:      []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrIdx: 0,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NonNullableBatch *struct {
				ID string `json:"id"`
			} `json:"nonNullableBatch"`
			NonNullableNonBatch *struct {
				ID string `json:"id"`
			} `json:"nonNullableNonBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nonNullableBatch { id } nonNullableNonBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"profile error at index 0","path":["users",0,"nonNullableBatch"]},
		{"message":"profile error at index 0","path":["users",0,"nonNullableNonBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":null}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_InvalidLen_AddsErrorPerParent(t *testing.T) {
	resolver := &Resolver{
		users:           []*User{{}, {}},
		profiles:        []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrIdx:   -1,
		profileWrongLen: true,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"index 0: batch resolver User.nullableBatch returned 1 results for 2 parents","path":["users",0,"nullableBatch"]},
		{"message":"index 1: batch resolver User.nullableBatch returned 1 results for 2 parents","path":["users",1,"nullableBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":null},{"nullableBatch":null}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_BatchErrors_ErrLenMismatch_AddsErrorPerParent(t *testing.T) {
	cases := []struct {
		name   string
		errLen int
	}{
		{name: "len1", errLen: 1},
		{name: "len0", errLen: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolver := &Resolver{
				users:             []*User{{}, {}},
				profiles:          []*Profile{{ID: "p1"}, {ID: "p2"}},
				profileErrIdx:     -1,
				batchErrsWrongLen: true,
				batchErrsLen:      tc.errLen,
			}

			c := newTestClient(resolver)
			var resp struct {
				Users []struct {
					NullableBatch *struct {
						ID string `json:"id"`
					} `json:"nullableBatch"`
				} `json:"users"`
			}

			err := c.Post(`query { users { nullableBatch { id } } }`, &resp)
			requireErrorJSON(t, err, fmt.Sprintf(`[
				{"message":"index 0: batch resolver User.nullableBatch returned %d errors for 2 parents","path":["users",0,"nullableBatch"]},
				{"message":"index 1: batch resolver User.nullableBatch returned %d errors for 2 parents","path":["users",1,"nullableBatch"]}
			]`, tc.errLen, tc.errLen))
			require.JSONEq(
				t,
				`{"users":[{"nullableBatch":null},{"nullableBatch":null}]}`,
				marshalJSON(t, resp),
			)
		})
	}
}

func TestBatchResolver_BatchErrors_ResultLenMismatch_AddsErrorPerParent(t *testing.T) {
	resolver := &Resolver{
		users:                []*User{{}, {}},
		profiles:             []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrIdx:        -1,
		batchResultsWrongLen: true,
		batchResultsLen:      1,
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"index 0: batch resolver User.nullableBatch returned 1 results for 2 parents","path":["users",0,"nullableBatch"]},
		{"message":"index 1: batch resolver User.nullableBatch returned 1 results for 2 parents","path":["users",1,"nullableBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":null},{"nullableBatch":null}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchDirectiveConfig(t *testing.T) {
	cfg, err := config.LoadConfig("gqlgen.yml")
	require.NoError(t, err)
	require.NoError(t, cfg.Init())

	userFields := cfg.Models["User"].Fields

	// YAML-configured fields
	require.True(t, *userFields["nullableBatch"].Batch)
	require.True(t, *userFields["nullableBatchWithArg"].Batch)
	require.True(t, *userFields["nonNullableBatch"].Batch)

	require.False(t, *userFields["nullableNonBatch"].Batch)
	require.False(t, *userFields["nullableNonBatchWithArg"].Batch)
	require.False(t, *userFields["nonNullableNonBatch"].Batch)

	// Directive-configured fields
	require.True(t, *userFields["directiveNullableBatch"].Batch)
	require.True(t, *userFields["directiveNullableBatchWithArg"].Batch)
	require.True(t, *userFields["directiveNonNullableBatch"].Batch)

	require.Nil(t, userFields["directiveNullableNonBatch"].Batch)
	require.Nil(t, userFields["directiveNullableNonBatchWithArg"].Batch)
	require.Nil(t, userFields["directiveNonNullableNonBatch"].Batch)
}

func TestBatchResolver_BatchErrors_ListPerIndex_AddsMultipleErrors(t *testing.T) {
	resolver := &Resolver{
		users:            []*User{{}, {}},
		profiles:         []*Profile{{ID: "p1"}, {ID: "p2"}},
		profileErrIdx:    -1,
		batchErrListIdxs: map[int]struct{}{0: {}},
	}

	c := newTestClient(resolver)
	var resp struct {
		Users []struct {
			NullableBatch *struct {
				ID string `json:"id"`
			} `json:"nullableBatch"`
		} `json:"users"`
	}

	err := c.Post(`query { users { nullableBatch { id } } }`, &resp)
	requireErrorJSON(t, err, `[
		{"message":"batch list error 1 at index 0","path":["users",0,"nullableBatch"]},
		{"message":"batch list error 2 at index 0","path":["users",0,"nullableBatch"]}
	]`)
	require.JSONEq(
		t,
		`{"users":[{"nullableBatch":null},{"nullableBatch":{"id":"p2"}}]}`,
		marshalJSON(t, resp),
	)
}

func TestBatchResolver_Nested_CallCount(t *testing.T) {
	const n = 10
	users := make([]*User, n)
	profiles := make([]*Profile, n)
	images := make([]*Image, n)
	for i := range n {
		users[i] = &User{}
		profiles[i] = &Profile{ID: fmt.Sprintf("p%d", i)}
		images[i] = &Image{URL: fmt.Sprintf("https://img/%d", i)}
	}
	resolver := &Resolver{
		users:         users,
		profiles:      profiles,
		images:        images,
		profileErrIdx: -1,
	}
	client := newTestClient(resolver)

	type graphqlResp struct {
		Users []struct {
			Profile *struct {
				ID    string `json:"id"`
				Cover *struct {
					URL string `json:"url"`
				} `json:"cover"`
			} `json:"profile"`
		} `json:"users"`
	}

	assertData := func(t *testing.T, resp graphqlResp, label string) {
		t.Helper()
		require.Len(t, resp.Users, n)
		for i, u := range resp.Users {
			require.NotNil(t, u.Profile, "%s user %d profile nil", label, i)
			require.Equal(t, fmt.Sprintf("p%d", i), u.Profile.ID)
			require.NotNil(t, u.Profile.Cover, "%s user %d cover nil", label, i)
			require.Equal(t, fmt.Sprintf("https://img/%d", i), u.Profile.Cover.URL)
		}
	}

	// --- Batch path ---

	var batchResp graphqlResp
	err := client.Post(`query {
		users {
			profile: profileBatch {
				id
				cover: coverBatch {
					url
				}
			}
		}
	}`, &batchResp)
	require.NoError(t, err)
	assertData(t, batchResp, "batch")
	require.Equal(
		t,
		int32(1),
		resolver.profileBatchCalls.Load(),
		"profileBatch should be called once for all users",
	)
	require.Equal(
		t,
		int32(1),
		resolver.coverBatchCalls.Load(),
		"coverBatch should be called once for all profiles",
	)

	// --- Non-batch path ---
	var nonBatchResp graphqlResp
	err = client.Post(`query {
		users {
			profile: profileNonBatch {
				id
				cover: coverNonBatch {
					url
				}
			}
		}
	}`, &nonBatchResp)
	require.NoError(t, err)
	assertData(t, nonBatchResp, "non-batch")
	require.Equal(
		t,
		int32(n),
		resolver.profileNonBatchCalls.Load(),
		"profileNonBatch should be called once per user",
	)
	require.Equal(
		t,
		int32(n),
		resolver.coverNonBatchCalls.Load(),
		"coverNonBatch should be called once per profile",
	)

	// --- Verify both paths produce identical data ---
	require.Equal(
		t,
		marshalJSON(t, batchResp),
		marshalJSON(t, nonBatchResp),
		"batch and non-batch should return identical data",
	)
}

// postNested runs query and returns its data and its errors in a form that compares equal
// between the batch and non-batch paths.
func postNested(t *testing.T, c *client.Client, query string) (string, string) {
	t.Helper()
	var resp map[string]any
	err := c.Post(query, &resp)
	errs := ""
	if err != nil {
		errs = normalizeErrorJSON(t, err.Error())
	}
	return marshalJSON(t, resp), errs
}

func TestBatchResolver_Nested_Parity_NilAndErrors(t *testing.T) {
	shared := &Profile{ID: "p0"}
	resolver := &Resolver{
		users: []*User{{}, {}, {}, {}, {}},
		// User 1 shares user 0's profile, user 2 has none, user 3 gets a profile with an
		// error, and the cover of user 4's profile fails.
		profiles: []*Profile{shared, shared, nil, {ID: "p3"}, {ID: "p4"}},
		images: []*Image{
			{URL: "https://img/0"},
			{URL: "https://img/1"},
			{URL: "https://img/2"},
			{URL: "https://img/3"},
			{URL: "https://img/4"},
		},
		profileErrIdx:           -1,
		profileErrWithValueIdxs: map[int]struct{}{3: {}},
		imageErrIdxs:            map[int]struct{}{4: {}},
	}
	c := newTestClient(resolver)

	batchData, batchErrs := postNested(t, c, `query {
		users { profile: nullableBatch { id cover: coverBatch { url } } }
	}`)
	nonBatchData, nonBatchErrs := postNested(t, c, `query {
		users { profile: nullableNonBatch { id cover: coverNonBatch { url } } }
	}`)

	require.JSONEq(t, `{"users":[
		{"profile":{"id":"p0","cover":{"url":"https://img/0"}}},
		{"profile":{"id":"p0","cover":{"url":"https://img/0"}}},
		{"profile":null},
		{"profile":null},
		{"profile":{"id":"p4","cover":null}}
	]}`, batchData)
	require.Equal(t, normalizeErrorJSON(t, `[
		{"message":"profile error with value at index 3","path":["users",3,"profile"]},
		{"message":"image error at index 4","path":["users",4,"profile","cover"]}
	]`), batchErrs)
	require.Equal(t, nonBatchData, batchData)
	require.Equal(t, nonBatchErrs, batchErrs)

	require.Equal(t, int32(1), resolver.coverBatchCalls.Load())
	// The nil profile and the profile with an error are not parents of coverBatch.
	require.Equal(t, int32(3), resolver.coverBatchSize.Load())
}

func TestBatchResolver_Nested_Chain_CallCount(t *testing.T) {
	const n = 10
	users := make([]*User, n)
	profiles := make([]*Profile, n)
	images := make([]*Image, n)
	for i := range n {
		users[i] = &User{}
		profiles[i] = &Profile{ID: fmt.Sprintf("p%d", i)}
		images[i] = &Image{URL: fmt.Sprintf("https://img/%d", i)}
	}
	resolver := &Resolver{
		users:         users,
		profiles:      profiles,
		images:        images,
		profileErrIdx: -1,
	}
	c := newTestClient(resolver)

	batchData, batchErrs := postNested(t, c, `query {
		users { profile: profileBatch { friend: friendBatch { id cover: coverBatch { url } } } }
	}`)
	nonBatchData, nonBatchErrs := postNested(t, c, `query {
		users { profile: profileNonBatch { friend: friendNonBatch { id cover: coverNonBatch { url } } } }
	}`)

	require.Empty(t, batchErrs)
	require.Equal(t, nonBatchErrs, batchErrs)
	require.Equal(t, nonBatchData, batchData)
	require.Equal(t, int32(1), resolver.profileBatchCalls.Load())
	require.Equal(t, int32(1), resolver.friendBatchCalls.Load())
	require.Equal(t, int32(1), resolver.coverBatchCalls.Load())
}

func TestBatchResolver_Nested_NonBatchIntermediate_Parity(t *testing.T) {
	resolver := &Resolver{
		users:    []*User{{}, {}, {}},
		profiles: []*Profile{{ID: "p0"}, {ID: "p1"}, {ID: "p2"}},
		images: []*Image{
			{URL: "https://img/0"},
			{URL: "https://img/1"},
			{URL: "https://img/2"},
		},
		profileErrIdx: -1,
	}
	c := newTestClient(resolver)

	// The friend is not a batch result, so its cover must not be taken from the batch of
	// profiles that the friend's parent belongs to.
	batchData, batchErrs := postNested(t, c, `query {
		users { profile: profileBatch { friend: friendNonBatch { id cover: coverBatch { url } } } }
	}`)
	nonBatchData, nonBatchErrs := postNested(t, c, `query {
		users { profile: profileNonBatch { friend: friendNonBatch { id cover: coverNonBatch { url } } } }
	}`)

	require.JSONEq(t, `{"users":[
		{"profile":{"friend":{"id":"p1","cover":{"url":"https://img/1"}}}},
		{"profile":{"friend":{"id":"p2","cover":{"url":"https://img/2"}}}},
		{"profile":{"friend":{"id":"p0","cover":{"url":"https://img/0"}}}}
	]}`, batchData)
	require.Empty(t, batchErrs)
	require.Equal(t, nonBatchErrs, batchErrs)
	require.Equal(t, nonBatchData, batchData)
}

func TestBatchResolver_Nested_SameTypeFromTwoFields_CallCount(t *testing.T) {
	resolver := &Resolver{
		users:    []*User{{}, {}},
		profiles: []*Profile{{ID: "p0"}, {ID: "p1"}, {ID: "p2"}},
		images: []*Image{
			{URL: "https://img/0"},
			{URL: "https://img/1"},
			{URL: "https://img/2"},
		},
		profileErrIdx: -1,
	}
	c := newTestClient(resolver)

	// Both fields return profiles of the same users, so a shared group would hand one
	// field's covers to the other.
	batchData, batchErrs := postNested(t, c, `query {
		users {
			own: profileBatch { id cover: coverBatch { url } }
			same: profileBatch { id cover: coverBatch { url } }
			next: nullableBatchWithArg(offset: 1) { id cover: coverBatch { url } }
		}
	}`)
	nonBatchData, nonBatchErrs := postNested(t, c, `query {
		users {
			own: profileNonBatch { id cover: coverNonBatch { url } }
			same: profileNonBatch { id cover: coverNonBatch { url } }
			next: nullableNonBatchWithArg(offset: 1) { id cover: coverNonBatch { url } }
		}
	}`)

	require.JSONEq(t, `{"users":[
		{
			"own":{"id":"p0","cover":{"url":"https://img/0"}},
			"same":{"id":"p0","cover":{"url":"https://img/0"}},
			"next":{"id":"p1","cover":{"url":"https://img/1"}}
		},
		{
			"own":{"id":"p1","cover":{"url":"https://img/1"}},
			"same":{"id":"p1","cover":{"url":"https://img/1"}},
			"next":{"id":"p2","cover":{"url":"https://img/2"}}
		}
	]}`, batchData)
	require.Empty(t, batchErrs)
	require.Equal(t, nonBatchErrs, batchErrs)
	require.Equal(t, nonBatchData, batchData)
	// One call for each response key that returns profiles.
	require.Equal(t, int32(3), resolver.coverBatchCalls.Load())
}

func TestBatchResolver_ValueSliceParents_CallCount(t *testing.T) {
	resolver := &Resolver{
		users:              []*User{{}},
		connectionProfiles: []*Profile{{ID: "p1"}, {ID: "p2"}, {ID: "p3"}},
	}
	c := newTestClient(resolver)

	var resp struct {
		Users []struct {
			Connection struct {
				Edges []struct {
					Node struct {
						ID string `json:"id"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"connection"`
		} `json:"users"`
	}
	require.NoError(t, c.Post(
		`query { users { connection: profileConnectionNonBatch { edges { node { id } } } } }`,
		&resp,
	))
	require.Len(t, resp.Users[0].Connection.Edges, 3)
	require.Equal(t, int32(1), resolver.profileEdgeNodeBatchCalls.Load())
	require.Equal(t, int32(3), resolver.profileEdgeNodeBatchSize.Load())

	// The call count alone only proves the parents were batched. Each edge must also
	// receive its own node: a batch that resolves in the wrong order, or that hands
	// every parent the same result, still batches correctly.
	ids := make([]string, len(resp.Users[0].Connection.Edges))
	for i, edge := range resp.Users[0].Connection.Edges {
		ids[i] = edge.Node.ID
	}
	require.Equal(t, []string{"p1", "p2", "p3"}, ids)
}

func TestBatchResolver_Nested_Connection_CallCount(t *testing.T) {
	const n = 10
	users := make([]*User, n)
	profiles := make([]*Profile, n)
	images := make([]*Image, n)
	for i := range n {
		users[i] = &User{}
		profiles[i] = &Profile{ID: fmt.Sprintf("p%d", i)}
		images[i] = &Image{URL: fmt.Sprintf("https://img/%d", i)}
	}
	resolver := &Resolver{
		users:         users,
		profiles:      profiles,
		images:        images,
		profileErrIdx: -1,
	}
	client := newTestClient(resolver)

	type graphqlResp struct {
		Users []struct {
			Conn *struct {
				Edges []struct {
					Node *struct {
						ID    string `json:"id"`
						Cover *struct {
							URL string `json:"url"`
						} `json:"cover"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"conn"`
		} `json:"users"`
	}

	assertData := func(t *testing.T, resp graphqlResp, label string) {
		t.Helper()
		require.Len(t, resp.Users, n)
		for i, u := range resp.Users {
			require.NotNil(t, u.Conn, "%s user %d connection nil", label, i)
			require.Len(t, u.Conn.Edges, 1, "%s user %d edges", label, i)
			node := u.Conn.Edges[0].Node
			require.NotNil(t, node, "%s user %d node nil", label, i)
			require.Equal(t, fmt.Sprintf("p%d", i), node.ID)
			require.NotNil(t, node.Cover, "%s user %d cover nil", label, i)
			require.Equal(t, fmt.Sprintf("https://img/%d", i), node.Cover.URL)
		}
	}

	// --- Batch path ---

	var batchResp graphqlResp
	err := client.Post(`query {
		users {
			conn: profileConnectionBatch {
				edges {
					node {
						id
						cover: coverBatch { url }
					}
				}
			}
		}
	}`, &batchResp)
	require.NoError(t, err)
	assertData(t, batchResp, "batch")
	require.Equal(
		t,
		int32(1),
		resolver.profileConnectionBatchCalls.Load(),
		"profileConnectionBatch should be called once for all users",
	)
	// TODO: coverBatch is called once per connection because the edges of each
	// connection are batched separately. This should be 1 once nested batching
	// propagates through non-batched intermediate types.
	require.Equal(
		t,
		int32(n),
		resolver.coverBatchCalls.Load(),
		"coverBatch called once per connection (edges not batched across connections)",
	)

	// --- Non-batch path ---

	var nonBatchResp graphqlResp
	err = client.Post(`query {
		users {
			conn: profileConnectionNonBatch {
				edges {
					node {
						id
						cover: coverNonBatch { url }
					}
				}
			}
		}
	}`, &nonBatchResp)
	require.NoError(t, err)
	assertData(t, nonBatchResp, "non-batch")
	require.Equal(
		t,
		int32(n),
		resolver.profileConnectionNonBatchCalls.Load(),
		"profileConnectionNonBatch should be called once per user",
	)
	require.Equal(
		t,
		int32(n),
		resolver.coverNonBatchCalls.Load(),
		"coverNonBatch should be called once per profile",
	)

	// --- Verify both paths produce identical data ---
	require.Equal(
		t,
		marshalJSON(t, batchResp),
		marshalJSON(t, nonBatchResp),
		"batch and non-batch should return identical data",
	)
}

func BenchmarkBatchResolver_SingleLevel(b *testing.B) {
	const n = 100
	users := make([]*User, n)
	profiles := make([]*Profile, n)
	for i := range n {
		users[i] = &User{}
		profiles[i] = &Profile{ID: fmt.Sprintf("p%d", i)}
	}

	b.Run("batch", func(b *testing.B) {
		resolver := &Resolver{
			users:         users,
			profiles:      profiles,
			profileErrIdx: -1,
		}
		c := newTestClient(resolver)
		var resp json.RawMessage
		for b.Loop() {
			_ = c.Post(`query { users { nullableBatch { id } } }`, &resp)
		}
	})

	b.Run("non-batch", func(b *testing.B) {
		resolver := &Resolver{
			users:         users,
			profiles:      profiles,
			profileErrIdx: -1,
		}
		c := newTestClient(resolver)
		var resp json.RawMessage
		for b.Loop() {
			_ = c.Post(`query { users { nullableNonBatch { id } } }`, &resp)
		}
	})
}

func TestBatchResolver_InterfaceSingleType_CallCount(t *testing.T) {
	resolver := &Resolver{
		animals: []Animal{
			&Cat{ID: "cat1"},
			&Cat{ID: "cat2"},
			&Cat{ID: "cat3"},
		},
	}

	c := newTestClient(resolver)
	var resp struct {
		Animals []struct {
			ID        string `json:"id"`
			BatchProp string `json:"batchProp"`
		} `json:"animals"`
	}

	err := c.Post(`query { animals { id batchProp } }`, &resp)
	require.NoError(t, err)
	require.Len(t, resp.Animals, 3)
	require.JSONEq(
		t,
		`{"animals":[
			{"id":"cat1","batchProp":"catBatchProp:cat1"},
			{"id":"cat2","batchProp":"catBatchProp:cat2"},
			{"id":"cat3","batchProp":"catBatchProp:cat3"}
		]}`,
		marshalJSON(t, resp),
	)

	// The batch resolver should be called ONCE with all 3 cats, not 3 times with 1 cat each.
	require.Equal(
		t,
		int32(1),
		resolver.catBatchPropCalls.Load(),
		"Cat.BatchProp should be called once for all cats (batch), not once per cat",
	)
}

func TestBatchResolver_InterfaceSingleType_MixedPointerAndValue_CallCount(t *testing.T) {
	resolver := &Resolver{
		animals: []Animal{
			Cat{ID: "cat1"},
			&Cat{ID: "cat2"},
			Cat{ID: "cat3"},
		},
	}

	c := newTestClient(resolver)
	var resp struct {
		Animals []struct {
			ID        string `json:"id"`
			BatchProp string `json:"batchProp"`
		} `json:"animals"`
	}

	err := c.Post(`query { animals { id batchProp } }`, &resp)
	require.NoError(t, err)
	require.Len(t, resp.Animals, 3)
	require.JSONEq(
		t,
		`{"animals":[
			{"id":"cat1","batchProp":"catBatchProp:cat1"},
			{"id":"cat2","batchProp":"catBatchProp:cat2"},
			{"id":"cat3","batchProp":"catBatchProp:cat3"}
		]}`,
		marshalJSON(t, resp),
	)

	require.Equal(
		t,
		int32(1),
		resolver.catBatchPropCalls.Load(),
		"Cat.BatchProp should be called once for cats regardless of pointer/value form",
	)
}

func TestBatchResolver_InterfaceMixedTypes_CallCount(t *testing.T) {
	resolver := &Resolver{
		animals: []Animal{
			&Dog{ID: "dog1"},
			&Cat{ID: "cat1"},
			&Dog{ID: "dog2"},
			&Pig{ID: "pig1"},
			&Cat{ID: "cat2"},
			&Pig{ID: "pig2"},
		},
	}

	c := newTestClient(resolver)
	var resp struct {
		Animals []struct {
			ID        string `json:"id"`
			BatchProp string `json:"batchProp"`
		} `json:"animals"`
	}

	err := c.Post(`query { animals { id batchProp } }`, &resp)
	require.NoError(t, err)
	require.Len(t, resp.Animals, 6)

	// Verify data correctness
	require.Equal(t, "dog1", resp.Animals[0].ID)
	require.Equal(t, "dogBatchProp:dog1", resp.Animals[0].BatchProp)
	require.Equal(t, "cat1", resp.Animals[1].ID)
	require.Equal(t, "catBatchProp:cat1", resp.Animals[1].BatchProp)
	require.Equal(t, "dog2", resp.Animals[2].ID)
	require.Equal(t, "dogBatchProp:dog2", resp.Animals[2].BatchProp)
	require.Equal(t, "pig1", resp.Animals[3].ID)
	require.Equal(t, "pigBatchProp:pig1", resp.Animals[3].BatchProp)
	require.Equal(t, "cat2", resp.Animals[4].ID)
	require.Equal(t, "catBatchProp:cat2", resp.Animals[4].BatchProp)
	require.Equal(t, "pig2", resp.Animals[5].ID)
	require.Equal(t, "pigBatchProp:pig2", resp.Animals[5].BatchProp)

	// Each concrete type's batch resolver should be called exactly once.
	require.Equal(
		t,
		int32(1),
		resolver.dogBatchPropCalls.Load(),
		"Dog.BatchProp should be called once for all dogs",
	)
	require.Equal(
		t,
		int32(1),
		resolver.catBatchPropCalls.Load(),
		"Cat.BatchProp should be called once for all cats",
	)
	require.Equal(
		t,
		int32(1),
		resolver.pigBatchPropCalls.Load(),
		"Pig.BatchProp should be called once for all pigs",
	)
}

func TestBatchResolver_MultipleInterfaces_CallCount(t *testing.T) {
	resolver := &Resolver{
		pets: []Pet{
			&DomesticCat{ID: "dc1", Name: "Tama"},
			&DomesticCat{ID: "dc2", Name: "Mii"},
			&DomesticCat{ID: "dc3", Name: "Kuro"},
		},
	}

	c := newTestClient(resolver)
	var resp struct {
		Pets []struct {
			Name      string `json:"name"`
			BatchName string `json:"batchName"`
		} `json:"pets"`
	}

	err := c.Post(`query { pets { name batchName } }`, &resp)
	require.NoError(t, err)
	require.Len(t, resp.Pets, 3)
	require.JSONEq(
		t,
		`{"pets":[
			{"name":"Tama","batchName":"domesticCatBatchName:Tama"},
			{"name":"Mii","batchName":"domesticCatBatchName:Mii"},
			{"name":"Kuro","batchName":"domesticCatBatchName:Kuro"}
		]}`,
		marshalJSON(t, resp),
	)

	require.Equal(
		t,
		int32(1),
		resolver.domesticCatBatchNameCalls.Load(),
		"DomesticCat.BatchName should be called once for all domestic cats",
	)
}

func TestBatchResolver_MultipleInterfaces_MixedPointerAndValue_CallCount(t *testing.T) {
	resolver := &Resolver{
		pets: []Pet{
			DomesticCat{ID: "dc1", Name: "Tama"},
			&DomesticCat{ID: "dc2", Name: "Mii"},
			DomesticCat{ID: "dc3", Name: "Kuro"},
		},
	}

	c := newTestClient(resolver)
	var resp struct {
		Pets []struct {
			Name      string `json:"name"`
			BatchName string `json:"batchName"`
		} `json:"pets"`
	}

	err := c.Post(`query { pets { name batchName } }`, &resp)
	require.NoError(t, err)
	require.Len(t, resp.Pets, 3)
	require.JSONEq(
		t,
		`{"pets":[
			{"name":"Tama","batchName":"domesticCatBatchName:Tama"},
			{"name":"Mii","batchName":"domesticCatBatchName:Mii"},
			{"name":"Kuro","batchName":"domesticCatBatchName:Kuro"}
		]}`,
		marshalJSON(t, resp),
	)

	require.Equal(
		t,
		int32(1),
		resolver.domesticCatBatchNameCalls.Load(),
		"DomesticCat.BatchName should be called once regardless of pointer/value form",
	)
}

func TestBatchResolver_InterfaceMixed_WithMultipleInterfaces_CallCount(t *testing.T) {
	resolver := &Resolver{
		animals: []Animal{
			&Cat{ID: "cat1"},
			&DomesticCat{ID: "dc1", Name: "Tama"},
			&Cat{ID: "cat2"},
			&DomesticCat{ID: "dc2", Name: "Mii"},
		},
	}

	c := newTestClient(resolver)
	var resp struct {
		Animals []struct {
			ID        string `json:"id"`
			BatchProp string `json:"batchProp"`
		} `json:"animals"`
	}

	err := c.Post(`query { animals { id batchProp } }`, &resp)
	require.NoError(t, err)
	require.Len(t, resp.Animals, 4)

	require.Equal(t, "cat1", resp.Animals[0].ID)
	require.Equal(t, "catBatchProp:cat1", resp.Animals[0].BatchProp)
	require.Equal(t, "dc1", resp.Animals[1].ID)
	require.Equal(t, "domesticCatBatchProp:dc1", resp.Animals[1].BatchProp)
	require.Equal(t, "cat2", resp.Animals[2].ID)
	require.Equal(t, "catBatchProp:cat2", resp.Animals[2].BatchProp)
	require.Equal(t, "dc2", resp.Animals[3].ID)
	require.Equal(t, "domesticCatBatchProp:dc2", resp.Animals[3].BatchProp)

	require.Equal(
		t,
		int32(1),
		resolver.catBatchPropCalls.Load(),
		"Cat.BatchProp should be called once for all cats",
	)
	require.Equal(
		t,
		int32(1),
		resolver.domesticCatBatchPropCalls.Load(),
		"DomesticCat.BatchProp should be called once for all domestic cats",
	)
}

func BenchmarkBatchResolver_Nested(b *testing.B) {
	const n = 100
	users := make([]*User, n)
	profiles := make([]*Profile, n)
	images := make([]*Image, n)
	for i := range n {
		users[i] = &User{}
		profiles[i] = &Profile{ID: fmt.Sprintf("p%d", i)}
		images[i] = &Image{URL: fmt.Sprintf("https://img/%d", i)}
	}

	b.Run("batch", func(b *testing.B) {
		resolver := &Resolver{
			users:         users,
			profiles:      profiles,
			images:        images,
			profileErrIdx: -1,
		}
		c := newTestClient(resolver)
		var resp json.RawMessage
		for b.Loop() {
			_ = c.Post(`query {
				users {
					profile: profileBatch {
						id
						cover: coverBatch { url }
					}
				}
			}`, &resp)
		}
	})

	b.Run("non-batch", func(b *testing.B) {
		resolver := &Resolver{
			users:         users,
			profiles:      profiles,
			images:        images,
			profileErrIdx: -1,
		}
		c := newTestClient(resolver)
		var resp json.RawMessage
		for b.Loop() {
			_ = c.Post(`query {
				users {
					profile: profileNonBatch {
						id
						cover: coverNonBatch { url }
					}
				}
			}`, &resp)
		}
	})
}
