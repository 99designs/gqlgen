package singlefile

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

const deferCancelSingleQuery = `{ deferSingle { id ... @defer { values } } }`

const deferCancelMultipleQuery = `{ deferMultiple { id ... @defer(label: "item") { values } } }`

const deferCancelNestedQuery = `query testNestedDeferCancel {
	deferSingle {
		id
		...ParentFragment @defer(label: "parent")
	}
}

fragment ParentFragment on DeferModel {
	...ChildFragment @defer(label: "child")
}

fragment ChildFragment on DeferModel {
	otherResolvedValue
}
`

func newDeferCancelSchema(
	entered chan struct{},
	release <-chan struct{},
) graphql.ExecutableSchema {
	resolvers := &Stub{}
	resolvers.QueryResolver.DeferSingle = func(ctx context.Context) (*DeferModel, error) {
		return &DeferModel{ID: "1", Name: "one"}, nil
	}
	resolvers.QueryResolver.DeferMultiple = func(ctx context.Context) ([]*DeferModel, error) {
		return []*DeferModel{
			{ID: "1", Name: "one"},
			{ID: "2", Name: "two"},
			{ID: "3", Name: "three"},
		}, nil
	}
	var valuesOnce sync.Once
	resolvers.DeferModelResolver.Values = func(
		ctx context.Context,
		obj *DeferModel,
	) ([]string, error) {
		if entered != nil {
			valuesOnce.Do(func() { close(entered) })
		}
		if release != nil {
			<-release
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return []string{"v-" + obj.ID}, nil
	}
	var otherOnce sync.Once
	resolvers.DeferModelResolver.OtherResolvedValue = func(
		ctx context.Context,
		obj *DeferModel,
	) (string, error) {
		if entered != nil {
			otherOnce.Do(func() { close(entered) })
		}
		if release != nil {
			<-release
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "other-" + obj.ID, nil
	}
	return NewExecutableSchema(Config{Resolvers: resolvers})
}

func TestDeferCancelWhileWaiting(t *testing.T) {
	t.Parallel()

	t.Run("returns nil immediately when context is cancelled while waiting", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			exec := executor.New(newDeferCancelSchema(entered, release))
			ctx, cancel := context.WithCancel(graphql.StartOperationTrace(context.Background()))
			defer cancel()

			opCtx, errs := exec.CreateOperationContext(
				ctx,
				&graphql.RawParams{Query: deferCancelSingleQuery},
			)
			require.Empty(t, errs)
			responses, ctx := exec.DispatchOperation(ctx, opCtx)

			first := responses(ctx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)
			<-entered

			var second *graphql.Response
			returned := make(chan struct{})
			go func() {
				second = responses(ctx)
				close(returned)
			}()

			// Wait until responses(ctx) is durably blocked waiting for the deferred result.
			synctest.Wait()
			cancel()

			// The response handler must return nil even before the deferred resolver completes.
			select {
			case <-returned:
			case <-time.After(time.Second):
				close(release)
				t.Fatal("response handler blocked after context cancellation")
			}
			assert.Nil(t, second)

			// Unblock the deferred resolver; synctest.Test verifies the background sender
			// goroutine exits cleanly without leaking.
			close(release)
			synctest.Wait()
		})
	})

	t.Run("does not hang when sender races with cancellation", func(t *testing.T) {
		t.Parallel()

		for range 40 {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				exec := executor.New(newDeferCancelSchema(nil, release))
				ctx, cancel := context.WithCancel(
					graphql.StartOperationTrace(context.Background()),
				)
				defer cancel()

				opCtx, errs := exec.CreateOperationContext(
					ctx,
					&graphql.RawParams{Query: deferCancelSingleQuery},
				)
				require.Empty(t, errs)
				responses, ctx := exec.DispatchOperation(ctx, opCtx)

				first := responses(ctx)
				require.NotNil(t, first)
				require.NotNil(t, first.HasNext)
				require.True(t, *first.HasNext)

				returned := make(chan struct{})
				go func() {
					responses(ctx)
					close(returned)
				}()

				synctest.Wait()
				cancel()
				close(release)

				select {
				case <-returned:
				case <-time.After(time.Second):
					t.Fatal("response handler deadlocked when sender dropped deferred result")
				}
				synctest.Wait()
			})
		}
	})
}

func TestDeferCancelOverHTTP(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		transport graphql.Transport
		accept    string
	}{
		{
			name:      "multipart/mixed",
			transport: transport.MultipartMixed{},
			accept:    "multipart/mixed",
		},
		{
			name:      "SSE",
			transport: transport.SSE{},
			accept:    "text/event-stream",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for range 20 {
				synctest.Test(t, func(t *testing.T) {
					entered, release := make(chan struct{}), make(chan struct{})
					srv := handler.New(newDeferCancelSchema(entered, release))
					srv.AddTransport(tc.transport)

					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()

					body := `{"query":"` + deferCancelSingleQuery + `"}`
					req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).
						WithContext(ctx)
					req.Header.Set("Accept", tc.accept)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					done := make(chan struct{})
					go func() {
						srv.ServeHTTP(w, req)
						close(done)
					}()

					<-entered
					synctest.Wait()
					cancel()
					close(release)

					select {
					case <-done:
					case <-time.After(time.Second):
						t.Fatal("ServeHTTP deadlocked after client cancelled request context")
					}
					synctest.Wait()
				})
			}
		})
	}
}

func TestDeferAroundResponsesCancelsDerivedContext(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name             string
		query            string
		expectedDeferred int
	}{
		{
			name:             "single defer",
			query:            deferCancelSingleQuery,
			expectedDeferred: 1,
		},
		{
			name:             "multiple concurrent defer groups",
			query:            deferCancelMultipleQuery,
			expectedDeferred: 3,
		},
		{
			name:             "nested deferred fragments",
			query:            deferCancelNestedQuery,
			expectedDeferred: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			for range 40 {
				synctest.Test(t, func(t *testing.T) {
					exec := executor.New(newDeferCancelSchema(nil, nil))
					exec.AroundResponses(
						func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
							ctx, cancel := context.WithCancel(ctx)
							defer cancel()
							return next(ctx)
						},
					)

					ctx := graphql.StartOperationTrace(context.Background())
					opCtx, errs := exec.CreateOperationContext(
						ctx,
						&graphql.RawParams{Query: tc.query},
					)
					require.Empty(t, errs)
					responses, ctx := exec.DispatchOperation(ctx, opCtx)

					first := responses(ctx)
					require.NotNil(t, first)
					require.NotNil(t, first.HasNext)
					require.True(t, *first.HasNext)

					var got []*graphql.Response
					done := make(chan struct{})
					go func() {
						for {
							resp := responses(ctx)
							if resp == nil {
								break
							}
							got = append(got, resp)
						}
						close(done)
					}()

					select {
					case <-done:
					case <-time.After(time.Second):
						t.Fatal("handler deadlocked after AroundResponses cancelled context")
					}

					require.Len(t, got, tc.expectedDeferred)
					for i, resp := range got {
						// The middleware's cancel must not reach the deferred resolvers.
						assert.Empty(t, resp.Errors)
						require.NotNil(t, resp.HasNext)
						assert.Equal(t, i < len(got)-1, *resp.HasNext)
					}
					synctest.Wait()
				})
			}
		})
	}
}

func TestDeferCancelMultipleAndNested(t *testing.T) {
	t.Parallel()

	t.Run("multiple concurrent groups cancelled mid-stream", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			resolvers := &Stub{}
			resolvers.QueryResolver.DeferMultiple = func(
				ctx context.Context,
			) ([]*DeferModel, error) {
				return []*DeferModel{
					{ID: "1", Name: "one"},
					{ID: "2", Name: "two"},
					{ID: "3", Name: "three"},
				}, nil
			}
			resolvers.DeferModelResolver.Values = func(
				ctx context.Context,
				obj *DeferModel,
			) ([]string, error) {
				if obj.ID != "1" {
					<-release
				}
				return []string{"v-" + obj.ID}, nil
			}

			exec := executor.New(NewExecutableSchema(Config{Resolvers: resolvers}))
			ctx, cancel := context.WithCancel(graphql.StartOperationTrace(context.Background()))
			defer cancel()

			opCtx, errs := exec.CreateOperationContext(
				ctx,
				&graphql.RawParams{Query: deferCancelMultipleQuery},
			)
			require.Empty(t, errs)
			responses, ctx := exec.DispatchOperation(ctx, opCtx)

			first := responses(ctx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)

			// First deferred payload arrives normally.
			second := responses(ctx)
			require.NotNil(t, second)
			require.NotNil(t, second.HasNext)
			require.True(t, *second.HasNext)

			// Cancel while waiting for remaining concurrent groups.
			var third *graphql.Response
			returned := make(chan struct{})
			go func() {
				third = responses(ctx)
				close(returned)
			}()

			synctest.Wait()
			cancel()

			select {
			case <-returned:
			case <-time.After(time.Second):
				close(release)
				t.Fatal("response handler blocked after mid-stream cancellation")
			}
			assert.Nil(t, third)

			close(release)
			synctest.Wait()
		})
	})

	t.Run("nested defer cancelled while waiting", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			exec := executor.New(newDeferCancelSchema(entered, release))
			ctx, cancel := context.WithCancel(graphql.StartOperationTrace(context.Background()))
			defer cancel()

			opCtx, errs := exec.CreateOperationContext(
				ctx,
				&graphql.RawParams{Query: deferCancelNestedQuery},
			)
			require.Empty(t, errs)
			responses, ctx := exec.DispatchOperation(ctx, opCtx)

			first := responses(ctx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)
			<-entered

			var second *graphql.Response
			returned := make(chan struct{})
			go func() {
				second = responses(ctx)
				close(returned)
			}()

			synctest.Wait()
			cancel()

			select {
			case <-returned:
			case <-time.After(time.Second):
				close(release)
				t.Fatal("response handler blocked on nested defer cancellation")
			}
			assert.Nil(t, second)

			close(release)
			synctest.Wait()
		})
	})

	t.Run("per-response context cancelled while waiting unblocks senders", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			exec := executor.New(newDeferCancelSchema(entered, release))

			opBaseCtx := graphql.StartOperationTrace(context.Background())
			opCtx, errs := exec.CreateOperationContext(
				opBaseCtx,
				&graphql.RawParams{Query: deferCancelSingleQuery},
			)
			require.Empty(t, errs)
			responses, opExecCtx := exec.DispatchOperation(opBaseCtx, opCtx)

			first := responses(opExecCtx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)
			<-entered

			callCtx, cancelCall := context.WithCancel(opExecCtx)
			defer cancelCall()

			var second *graphql.Response
			returned := make(chan struct{})
			go func() {
				second = responses(callCtx)
				close(returned)
			}()

			synctest.Wait()
			cancelCall()

			select {
			case <-returned:
			case <-time.After(time.Second):
				close(release)
				t.Fatal("response handler blocked after per-response context cancellation")
			}
			assert.Nil(t, second)

			// Once the stream has ended, later calls must also return nil instead of blocking.
			assert.Nil(t, responses(opExecCtx))

			// Even though opBaseCtx was never cancelled, releasing the resolver must not
			// leak the sender goroutine.
			close(release)
			synctest.Wait()
		})
	})

	t.Run("per-response context cancelled between calls unblocks senders", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			exec := executor.New(newDeferCancelSchema(entered, release))

			opBaseCtx := graphql.StartOperationTrace(context.Background())
			opCtx, errs := exec.CreateOperationContext(
				opBaseCtx,
				&graphql.RawParams{Query: deferCancelSingleQuery},
			)
			require.Empty(t, errs)
			responses, opExecCtx := exec.DispatchOperation(opBaseCtx, opCtx)

			callCtx, cancelCall := context.WithCancel(opExecCtx)
			defer cancelCall()

			first := responses(callCtx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)
			<-entered

			cancelCall()

			assert.Nil(t, responses(callCtx))

			close(release)
			synctest.Wait()

			assert.Nil(t, responses(opExecCtx))
		})
	})

	t.Run("per-response context cancelled between calls with ready sender", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			exec := executor.New(newDeferCancelSchema(nil, nil))

			opBaseCtx := graphql.StartOperationTrace(context.Background())
			opCtx, errs := exec.CreateOperationContext(
				opBaseCtx,
				&graphql.RawParams{Query: deferCancelSingleQuery},
			)
			require.Empty(t, errs)
			responses, opExecCtx := exec.DispatchOperation(opBaseCtx, opCtx)

			callCtx, cancelCall := context.WithCancel(opExecCtx)
			defer cancelCall()

			first := responses(callCtx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)

			// Wait until the deferred resolver has finished and is blocked trying to send.
			synctest.Wait()
			cancelCall()

			assert.Nil(t, responses(callCtx))
			synctest.Wait()

			assert.Nil(t, responses(opExecCtx))
		})
	})

	t.Run("multiple groups cancelled between calls with per-response context", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			resolvers := &Stub{}
			resolvers.QueryResolver.DeferMultiple = func(
				ctx context.Context,
			) ([]*DeferModel, error) {
				return []*DeferModel{
					{ID: "1", Name: "one"},
					{ID: "2", Name: "two"},
					{ID: "3", Name: "three"},
				}, nil
			}
			resolvers.DeferModelResolver.Values = func(
				ctx context.Context,
				obj *DeferModel,
			) ([]string, error) {
				if obj.ID != "1" {
					<-release
				}
				return []string{"v-" + obj.ID}, nil
			}

			exec := executor.New(NewExecutableSchema(Config{Resolvers: resolvers}))
			opBaseCtx := graphql.StartOperationTrace(context.Background())
			opCtx, errs := exec.CreateOperationContext(
				opBaseCtx,
				&graphql.RawParams{Query: deferCancelMultipleQuery},
			)
			require.Empty(t, errs)
			responses, opExecCtx := exec.DispatchOperation(opBaseCtx, opCtx)

			callCtx, cancelCall := context.WithCancel(opExecCtx)
			defer cancelCall()

			first := responses(callCtx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)

			second := responses(callCtx)
			require.NotNil(t, second)
			require.NotNil(t, second.HasNext)
			require.True(t, *second.HasNext)

			cancelCall()

			assert.Nil(t, responses(callCtx))

			close(release)
			synctest.Wait()

			assert.Nil(t, responses(opExecCtx))
		})
	})

	t.Run("nested defer cancelled between calls with per-response context", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			exec := executor.New(newDeferCancelSchema(entered, release))

			opBaseCtx := graphql.StartOperationTrace(context.Background())
			opCtx, errs := exec.CreateOperationContext(
				opBaseCtx,
				&graphql.RawParams{Query: deferCancelNestedQuery},
			)
			require.Empty(t, errs)
			responses, opExecCtx := exec.DispatchOperation(opBaseCtx, opCtx)

			callCtx, cancelCall := context.WithCancel(opExecCtx)
			defer cancelCall()

			first := responses(callCtx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)
			<-entered

			cancelCall()

			assert.Nil(t, responses(callCtx))

			close(release)
			synctest.Wait()

			assert.Nil(t, responses(opExecCtx))
		})
	})

	t.Run("AroundResponses returning nil mid-stream unblocks senders", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			exec := executor.New(newDeferCancelSchema(entered, release))
			calls := 0
			exec.AroundResponses(
				func(ctx context.Context, next graphql.ResponseHandler) *graphql.Response {
					calls++
					if calls > 1 {
						return nil
					}
					return next(ctx)
				},
			)

			opBaseCtx := graphql.StartOperationTrace(context.Background())
			opCtx, errs := exec.CreateOperationContext(
				opBaseCtx,
				&graphql.RawParams{Query: deferCancelSingleQuery},
			)
			require.Empty(t, errs)
			responses, opExecCtx := exec.DispatchOperation(opBaseCtx, opCtx)

			first := responses(opExecCtx)
			require.NotNil(t, first)
			require.NotNil(t, first.HasNext)
			require.True(t, *first.HasNext)
			<-entered

			assert.Nil(t, responses(opExecCtx))

			close(release)
			synctest.Wait()
		})
	})
}
