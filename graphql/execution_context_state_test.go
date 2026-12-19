package graphql

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

type (
	testResolverRoot   struct{}
	testDirectiveRoot  struct{}
	testComplexityRoot struct{}
)

func newTestExecutionContextState(
	opCtx *OperationContext,
	schemaData *ast.Schema,
	parsedSchema *ast.Schema,
	deferredResults chan DeferredResult,
) *ExecutionContextState[testResolverRoot, testDirectiveRoot, testComplexityRoot] {
	if opCtx == nil {
		opCtx = &OperationContext{}
	}
	if deferredResults == nil {
		deferredResults = make(chan DeferredResult, 1)
	}
	return NewExecutionContextState[testResolverRoot, testDirectiveRoot, testComplexityRoot](
		opCtx,
		&ExecutableSchemaState[testResolverRoot, testDirectiveRoot, testComplexityRoot]{
			SchemaData: schemaData,
		},
		parsedSchema,
		deferredResults,
	)
}

func receiveDeferredResult(t *testing.T, ch <-chan DeferredResult) DeferredResult {
	t.Helper()

	select {
	case res := <-ch:
		return res
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for deferred result")
		return DeferredResult{}
	}
}

func makeSchemaWithType(typeName string) *ast.Schema {
	query := &ast.Definition{Name: "Query", Kind: ast.Object}
	typ := &ast.Definition{Name: typeName, Kind: ast.Object}

	return &ast.Schema{
		Query: query,
		Types: map[string]*ast.Definition{
			"Query":  query,
			typeName: typ,
		},
		Directives: map[string]*ast.DirectiveDefinition{},
	}
}

func TestExecutionContextState_Schema(t *testing.T) {
	schemaData := makeSchemaWithType("SchemaDataType")
	parsedSchema := makeSchemaWithType("ParsedType")

	ec := newTestExecutionContextState(
		&OperationContext{},
		schemaData,
		parsedSchema,
		nil,
	)

	assert.Same(t, schemaData, ec.Schema())
}

func TestExecutionContextState_Schema_FallsBackToParsedSchema(t *testing.T) {
	parsedSchema := makeSchemaWithType("ParsedType")

	ec := newTestExecutionContextState(
		&OperationContext{},
		nil,
		parsedSchema,
		nil,
	)

	assert.Same(t, parsedSchema, ec.Schema())
}

func TestExecutionContextState_IntrospectionDisabled(t *testing.T) {
	ec := newTestExecutionContextState(
		&OperationContext{DisableIntrospection: true},
		nil,
		makeSchemaWithType("Foo"),
		nil,
	)

	schema, schemaErr := ec.IntrospectSchema()
	require.Error(t, schemaErr)
	require.EqualError(t, schemaErr, "introspection disabled")
	assert.Nil(t, schema)

	typ, typeErr := ec.IntrospectType("Foo")
	require.Error(t, typeErr)
	require.EqualError(t, typeErr, "introspection disabled")
	assert.Nil(t, typ)
}

func TestExecutionContextState_IntrospectType(t *testing.T) {
	ec := newTestExecutionContextState(
		&OperationContext{},
		nil,
		makeSchemaWithType("Foo"),
		nil,
	)

	typ, err := ec.IntrospectType("Foo")
	require.NoError(t, err)
	require.NotNil(t, typ)

	name := typ.Name()
	require.NotNil(t, name)
	assert.Equal(t, "Foo", *name)

	missing, missingErr := ec.IntrospectType("Missing")
	require.NoError(t, missingErr)
	assert.Nil(t, missing)
}

func TestExecutionContextState_ProcessDeferredGroup_IncrementsPendingAndPropagates(t *testing.T) {
	deferredResults := make(chan DeferredResult, 1)
	ec := newTestExecutionContextState(
		&OperationContext{},
		nil,
		makeSchemaWithType("Foo"),
		deferredResults,
	)

	ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, DefaultRecover)
	fieldSet := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
	fieldSet.Concurrently(0, func(ctx context.Context) Marshaler {
		return MarshalString("ok")
	})
	view := fieldSet.NewView()
	view.AddIndices(0)

	path := ast.Path{ast.PathName("query")}
	label := "group-1"

	ec.ProcessDeferredGroup(DeferredGroup{
		Defers: map[string]*FieldSetView{
			label: view,
		},
		Path:     path,
		FieldSet: fieldSet,
		Context:  ctx,
	})

	assert.Equal(t, int32(1), atomic.LoadInt32(&ec.PendingDeferred))

	result := receiveDeferredResult(t, deferredResults)
	assert.Equal(t, path, result.Path)
	assert.Equal(t, label, result.Label)
	assert.Same(t, view, result.Result)
	assert.Nil(t, result.Errors)
}

// The task is scheduled with Concurrently and keeps its own Invalids count,
// as code generated before ResolveConcurrently does. Its payload must still
// null, or that code would silently stop bubbling deferred non-null errors.
// Remove with the compatibility fallback in FieldSetView.payloadInvalid.
func TestExecutionContextState_ProcessDeferredGroup_NullsOnInvalidAndIsolatesErrors(t *testing.T) {
	deferredResults := make(chan DeferredResult, 1)
	ec := newTestExecutionContextState(
		&OperationContext{},
		nil,
		makeSchemaWithType("Foo"),
		deferredResults,
	)

	ctx := WithResponseContext(context.Background(), DefaultErrorPresenter, DefaultRecover)
	AddError(ctx, errors.New("parent error"))

	fieldSet := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
	fieldSet.Concurrently(0, func(ctx context.Context) Marshaler {
		AddError(ctx, errors.New("deferred error"))
		atomic.AddUint32(&fieldSet.Invalids, 1)
		return MarshalString("ignored")
	})

	view := fieldSet.NewView()
	view.AddIndices(0)
	ec.ProcessDeferredGroup(DeferredGroup{
		Path:     ast.Path{ast.PathName("query")},
		Defers:   map[string]*FieldSetView{"group-2": view},
		FieldSet: fieldSet,
		Context:  ctx,
	})

	result := receiveDeferredResult(t, deferredResults)
	assert.Same(t, Null, result.Result)

	require.Len(t, result.Errors, 1)
	assert.Equal(t, "deferred error", result.Errors[0].Message)

	parentErrors := GetErrors(ctx)
	require.Len(t, parentErrors, 1)
	assert.Equal(t, "parent error", parentErrors[0].Message)
}

// Each @defer label is its own incremental payload, so an invalid non-null
// field under one label nulls that label's payload and no other. The valid
// label is delivered after the invalid one, the order in which a count shared
// by the whole group would null both.
func TestExecutionContextState_ProcessDeferredGroup_NullsOnlyTheInvalidLabel(t *testing.T) {
	t.Parallel()

	ctx, oc := newResolveConcurrentlyTestContext()
	deferredResults := make(chan DeferredResult, 2)
	ec := newTestExecutionContextState(oc, nil, makeSchemaWithType("Foo"), deferredResults)

	out := NewFieldSet([]CollectedField{
		collectedField("valid", "labelA"),
		collectedField("invalid", "labelB"),
	})
	deferred := NewDeferredGroup(ctx)
	release := make(chan struct{})
	out.ResolveConcurrently(oc, &deferred, 0, true, true, func(context.Context) Marshaler {
		<-release
		return MarshalString("ok")
	})
	out.ResolveConcurrently(oc, &deferred, 1, true, true,
		func(context.Context) Marshaler { return Null })

	ec.ProcessDeferredGroup(deferred)

	invalid := receiveDeferredResult(t, deferredResults)
	close(release)
	valid := receiveDeferredResult(t, deferredResults)

	assert.Equal(t, "labelB", invalid.Label)
	assert.Same(t, Null, invalid.Result, "the invalid label's payload is null")

	assert.Equal(t, "labelA", valid.Label)
	var b bytes.Buffer
	valid.Result.MarshalGQL(&b)
	assert.JSONEq(t, `{"valid":"ok"}`, b.String(), "the valid label's payload is delivered")
}

func TestExecutionContextState_ProcessDeferredGroup_ErrorsFollowTheirFields(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, oc := newResolveConcurrentlyTestContext()
		ec := newTestExecutionContextState(oc, nil, makeSchemaWithType("Foo"), nil)
		ec.BindDeferred(t.Context())
		out := NewFieldSet([]CollectedField{
			collectedField("slow", "a"),
			collectedField("shared", "a", "b"),
		})
		deferred := NewDeferredGroup(ctx)

		// Report slow's error first, but keep its label pending until b delivers
		// the shared field. Neither error may appear with the other field.
		reported := make(chan struct{})
		release := make(chan struct{})
		out.ResolveConcurrently(oc, &deferred, 0, true, false, func(ctx context.Context) Marshaler {
			AddError(ctx, errors.New("slow failed"))
			close(reported)
			<-release
			return Null
		})
		out.ResolveConcurrently(oc, &deferred, 1, true, false, func(ctx context.Context) Marshaler {
			<-reported
			AddError(ctx, errors.New("shared failed"))
			return Null
		})
		ec.ProcessDeferredGroup(deferred)

		first, ok := ec.NextDeferredResult(t.Context())
		close(release)
		require.True(t, ok)
		second, ok := ec.NextDeferredResult(t.Context())
		require.True(t, ok)

		var b bytes.Buffer
		require.Equal(t, "b", first.Label)
		first.Result.MarshalGQL(&b)
		assert.JSONEq(t, `{"shared":null}`, b.String())
		require.Len(t, first.Errors, 1)
		assert.Equal(t, "shared failed", first.Errors[0].Message)

		b.Reset()
		require.Equal(t, "a", second.Label)
		second.Result.MarshalGQL(&b)
		assert.JSONEq(t, `{"slow":null}`, b.String())
		require.Len(t, second.Errors, 1)
		assert.Equal(t, "slow failed", second.Errors[0].Message)
	})
}

func TestExecutionContextState_NextDeferredResult_ReturnsFalseWhenNonePending(t *testing.T) {
	t.Parallel()

	ec := newTestExecutionContextState(
		&OperationContext{},
		nil,
		makeSchemaWithType("Foo"),
		make(chan DeferredResult),
	)
	ec.BindDeferred(context.Background())

	res, ok := ec.NextDeferredResult(context.Background())
	assert.False(t, ok)
	assert.Equal(t, DeferredResult{}, res)
}

func TestExecutionContextState_NextDeferredResult_PanicsWithoutBindDeferred(t *testing.T) {
	t.Parallel()

	ec := newTestExecutionContextState(
		&OperationContext{},
		nil,
		makeSchemaWithType("Foo"),
		make(chan DeferredResult),
	)

	assert.PanicsWithValue(t, "graphql: NextDeferredResult called before BindDeferred", func() {
		ec.NextDeferredResult(context.Background())
	})
}

func TestExecutionContextState_NextDeferredResult_CancelBeforeAndDuringWait(t *testing.T) {
	t.Parallel()

	t.Run("cancelled before receive unblocks sender", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(context.Background())

			release := make(chan struct{})
			groupCtx := WithResponseContext(
				context.Background(),
				DefaultErrorPresenter,
				DefaultRecover,
			)
			fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			fs.Concurrently(0, func(ctx context.Context) Marshaler {
				<-release
				return MarshalString("ok")
			})
			view := fs.NewView()
			view.AddIndices(0)

			ec.ProcessDeferredGroup(DeferredGroup{
				Defers:   map[string]*FieldSetView{"g1": view},
				FieldSet: fs,
				Context:  groupCtx,
			})

			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			_, ok := ec.NextDeferredResult(ctx)
			assert.False(t, ok)

			// Releasing the field with no receiver must not leak the background goroutine.
			close(release)
			synctest.Wait()
		})
	})

	t.Run("cancelled while waiting unblocks both receiver and sender", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(context.Background())

			release := make(chan struct{})
			groupCtx := WithResponseContext(
				context.Background(),
				DefaultErrorPresenter,
				DefaultRecover,
			)
			fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			fs.Concurrently(0, func(ctx context.Context) Marshaler {
				<-release
				return MarshalString("ok")
			})
			view := fs.NewView()
			view.AddIndices(0)

			ec.ProcessDeferredGroup(DeferredGroup{
				Defers:   map[string]*FieldSetView{"g1": view},
				FieldSet: fs,
				Context:  groupCtx,
			})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			done := make(chan bool, 1)
			go func() {
				_, ok := ec.NextDeferredResult(ctx)
				done <- ok
			}()

			synctest.Wait()
			cancel()

			assert.False(t, <-done)

			// The cancelled wait dropped nothing: a later call with a live
			// context receives the result once the field resolves.
			close(release)
			res, ok := ec.NextDeferredResult(context.Background())
			require.True(t, ok)
			assert.Equal(t, "g1", res.Label)
			synctest.Wait()
		})
	})
}

func TestExecutionContextState_BindDeferred_IgnoresCancelledGroupContext(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		opCtx, opCancel := context.WithCancel(context.Background())
		defer opCancel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		ec.BindDeferred(opCtx)

		groupCtx, cancelGroup := context.WithCancel(
			WithResponseContext(opCtx, DefaultErrorPresenter, DefaultRecover),
		)
		release := make(chan struct{})
		fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
		fs.Concurrently(0, func(ctx context.Context) Marshaler {
			<-release
			return MarshalString("ok")
		})
		view := fs.NewView()
		view.AddIndices(0)

		ec.ProcessDeferredGroup(DeferredGroup{
			Defers:   map[string]*FieldSetView{"lbl": view},
			FieldSet: fs,
			Context:  groupCtx,
		})

		// Cancel the per-response/group context before the deferred field completes,
		// simulating an AroundResponses middleware that cancels its derived context.
		cancelGroup()
		close(release)

		res, ok := ec.NextDeferredResult(opCtx)
		require.True(t, ok)
		assert.Equal(t, "lbl", res.Label)
		assert.False(t, ec.HasNextDeferred())

		_, ok = ec.NextDeferredResult(opCtx)
		assert.False(t, ok)
		synctest.Wait()
	})
}

func TestExecutionContextState_NextDeferredResult_ReturnsFalseWhenOperationEnds(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		opCtx, opCancel := context.WithCancel(context.Background())
		defer opCancel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		ec.BindDeferred(opCtx)

		release := make(chan struct{})
		groupCtx := WithResponseContext(opCtx, DefaultErrorPresenter, DefaultRecover)
		fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
		fs.Concurrently(0, func(ctx context.Context) Marshaler {
			<-release
			return MarshalString("ok")
		})
		view := fs.NewView()
		view.AddIndices(0)

		ec.ProcessDeferredGroup(DeferredGroup{
			Defers:   map[string]*FieldSetView{"lbl": view},
			FieldSet: fs,
			Context:  groupCtx,
		})

		done := make(chan bool, 1)
		go func() {
			// Even if the caller passes context.Background(), cancelling the bound
			// operation context must wake NextDeferredResult.
			_, ok := ec.NextDeferredResult(context.Background())
			done <- ok
		}()

		synctest.Wait()
		opCancel()

		assert.False(t, <-done)
		close(release)
		synctest.Wait()
	})
}

func TestExecutionContextState_BindDeferred_DeferredFieldContext(t *testing.T) {
	t.Parallel()

	t.Run("stays live when the group context is cancelled", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(context.Background())

			groupCtx, cancelGroup := context.WithCancel(
				WithResponseContext(context.Background(), DefaultErrorPresenter, DefaultRecover),
			)
			release := make(chan struct{})
			var fieldErr error
			fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			fs.Concurrently(0, func(ctx context.Context) Marshaler {
				<-release
				fieldErr = ctx.Err()
				return MarshalString("ok")
			})
			view := fs.NewView()
			view.AddIndices(0)

			ec.ProcessDeferredGroup(DeferredGroup{
				Defers:   map[string]*FieldSetView{"lbl": view},
				FieldSet: fs,
				Context:  groupCtx,
			})

			cancelGroup()
			close(release)

			_, ok := ec.NextDeferredResult(context.Background())
			require.True(t, ok)
			assert.NoError(t, fieldErr)
		})
	})

	t.Run("is cancelled with the operation's cause", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			errClientGone := errors.New("client gone")
			opCtx, cancelOp := context.WithCancelCause(context.Background())
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(opCtx)

			release := make(chan struct{})
			var fieldCause error
			fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			fs.Concurrently(0, func(ctx context.Context) Marshaler {
				<-release
				fieldCause = context.Cause(ctx)
				return MarshalString("ok")
			})
			view := fs.NewView()
			view.AddIndices(0)

			ec.ProcessDeferredGroup(DeferredGroup{
				Defers:   map[string]*FieldSetView{"lbl": view},
				FieldSet: fs,
				Context:  WithResponseContext(opCtx, DefaultErrorPresenter, DefaultRecover),
			})

			cancelOp(errClientGone)
			synctest.Wait() // context.AfterFunc cancels on its own goroutine
			close(release)
			synctest.Wait()

			assert.ErrorIs(t, fieldCause, errClientGone)
		})
	})

	t.Run("carries the operation's deadline", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			deadline := time.Now().Add(time.Minute)
			opCtx, cancelOp := context.WithDeadline(context.Background(), deadline)
			defer cancelOp()
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(opCtx)

			var fieldDeadline time.Time
			fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			fs.Concurrently(0, func(ctx context.Context) Marshaler {
				fieldDeadline, _ = ctx.Deadline()
				return MarshalString("ok")
			})
			view := fs.NewView()
			view.AddIndices(0)

			// A group context without the deadline, as when a response
			// middleware detaches or replaces the operation context.
			ec.ProcessDeferredGroup(DeferredGroup{
				Defers:   map[string]*FieldSetView{"lbl": view},
				FieldSet: fs,
				Context: WithResponseContext(
					context.Background(),
					DefaultErrorPresenter,
					DefaultRecover,
				),
			})

			_, ok := ec.NextDeferredResult(opCtx)
			require.True(t, ok)
			assert.True(t, deadline.Equal(fieldDeadline))
		})
	})
}

func TestExecutionContextState_HasNextDeferred(t *testing.T) {
	t.Parallel()

	t.Run("reads PendingDeferred without BindDeferred", func(t *testing.T) {
		t.Parallel()

		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			make(chan DeferredResult),
		)
		assert.False(t, ec.HasNextDeferred())

		atomic.StoreInt32(&ec.PendingDeferred, 1)
		assert.True(t, ec.HasNextDeferred())
	})

	t.Run("counts a group until its result is taken", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(context.Background())

			release := make(chan struct{})
			fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
			fs.Concurrently(0, func(ctx context.Context) Marshaler {
				<-release
				return MarshalString("ok")
			})
			view := fs.NewView()
			view.AddIndices(0)

			ec.ProcessDeferredGroup(DeferredGroup{
				Defers:   map[string]*FieldSetView{"lbl": view},
				FieldSet: fs,
				Context: WithResponseContext(
					context.Background(),
					DefaultErrorPresenter,
					DefaultRecover,
				),
			})
			assert.True(t, ec.HasNextDeferred(), "pending before the result arrives")

			close(release)
			synctest.Wait()
			assert.True(t, ec.HasNextDeferred(), "pending until the result is taken")

			_, ok := ec.NextDeferredResult(context.Background())
			require.True(t, ok)
			assert.False(t, ec.HasNextDeferred())
		})
	})

	t.Run("counts a nested group before its parent is taken", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			ec := newTestExecutionContextState(
				&OperationContext{},
				nil,
				makeSchemaWithType("Foo"),
				make(chan DeferredResult),
			)
			ec.BindDeferred(context.Background())

			child := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "child"}}})
			child.Concurrently(0, func(ctx context.Context) Marshaler {
				return MarshalString("child")
			})
			childView := child.NewView()
			childView.AddIndices(0)

			// The parent's field registers the nested group while it resolves,
			// as generated code does for a @defer inside a deferred fragment.
			parent := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "parent"}}})
			parent.Concurrently(0, func(ctx context.Context) Marshaler {
				ec.ProcessDeferredGroup(DeferredGroup{
					Defers:   map[string]*FieldSetView{"child": childView},
					FieldSet: child,
					Context:  ctx,
				})
				return MarshalString("parent")
			})
			parentView := parent.NewView()
			parentView.AddIndices(0)

			ec.ProcessDeferredGroup(DeferredGroup{
				Defers:   map[string]*FieldSetView{"parent": parentView},
				FieldSet: parent,
				Context: WithResponseContext(
					context.Background(),
					DefaultErrorPresenter,
					DefaultRecover,
				),
			})
			synctest.Wait()

			labels := make([]string, 0, 2)
			for range 2 {
				res, ok := ec.NextDeferredResult(context.Background())
				require.True(t, ok)
				labels = append(labels, res.Label)
				if res.Label == "parent" {
					assert.True(t, ec.HasNextDeferred(), "the nested group is still pending")
				}
			}
			assert.ElementsMatch(t, []string{"parent", "child"}, labels)
			assert.False(t, ec.HasNextDeferred())
		})
	})
}

func TestExecutionContextState_ProcessDeferredGroup_ConcurrentFirstGroups(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ec := newTestExecutionContextState(
			&OperationContext{},
			nil,
			makeSchemaWithType("Foo"),
			nil,
		)
		ec.BindDeferred(context.Background())
		assert.False(t, ec.HasNextDeferred(), "nothing is pending before a group registers")

		// Concurrent resolvers can register the first groups at once; they
		// must all land in the same queue.
		const groups = 64
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range groups {
			wg.Go(func() {
				fs := NewFieldSet([]CollectedField{{Field: &ast.Field{Alias: "value"}}})
				fs.Concurrently(0, func(ctx context.Context) Marshaler {
					return MarshalString("ok")
				})
				view := fs.NewView()
				view.AddIndices(0)
				<-start
				ec.ProcessDeferredGroup(DeferredGroup{
					Defers:   map[string]*FieldSetView{strconv.Itoa(i): view},
					FieldSet: fs,
					Context: WithResponseContext(
						context.Background(),
						DefaultErrorPresenter,
						DefaultRecover,
					),
				})
			})
		}
		synctest.Wait() // every goroutine is parked on start
		close(start)
		wg.Wait()

		labels := make([]string, 0, groups)
		for range groups {
			res, ok := ec.NextDeferredResult(context.Background())
			require.True(t, ok)
			labels = append(labels, res.Label)
		}
		assert.Len(t, labels, groups)
		assert.False(t, ec.HasNextDeferred())
	})
}

// NewDeferredGroup records no path, so the path a payload is placed at is
// derived from the group's Context.
func TestExecutionContextState_ProcessDeferredGroup_DerivesPathFromContext(t *testing.T) {
	t.Parallel()

	ctx, oc := newResolveConcurrentlyTestContext()
	ctx = WithFieldContext(ctx, &FieldContext{Field: collectedField("todos")})
	deferredResults := make(chan DeferredResult, 1)
	ec := newTestExecutionContextState(oc, nil, makeSchemaWithType("Foo"), deferredResults)

	out := NewFieldSet([]CollectedField{collectedField("name", "label")})
	deferred := NewDeferredGroup(ctx)
	out.ResolveConcurrently(oc, &deferred, 0, true, true, marshalString("bob"))

	ec.ProcessDeferredGroup(deferred)

	res := receiveDeferredResult(t, deferredResults)
	assert.Equal(t, "label", res.Label)
	assert.Equal(t, ast.Path{ast.PathName("todos")}, res.Path)
}

// A field selected by two @defer fragments with the same label belongs to one
// payload, and that payload is sent. Its view counts the field once, so it
// completes when the field resolves rather than waiting for a second result.
func TestExecutionContextState_ProcessDeferredGroup_DeliversARepeatedLabelOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		fields := collectUserFields(t, `{ user { ... @defer { name } ... @defer { name } } }`)
		ctx, oc := newResolveConcurrentlyTestContext()
		deferredResults := make(chan DeferredResult, 1)
		ec := newTestExecutionContextState(oc, nil, makeSchemaWithType("Foo"), deferredResults)

		out := NewFieldSet(fields)
		deferred := NewDeferredGroup(ctx)
		out.ResolveConcurrently(oc, &deferred, 0, true, true, marshalString("bob"))
		ec.ProcessDeferredGroup(deferred)

		res := receiveDeferredResult(t, deferredResults)
		assert.Empty(t, res.Label)
		var b bytes.Buffer
		res.Result.MarshalGQL(&b)
		assert.JSONEq(t, `{"name":"bob"}`, b.String())
	})
}
