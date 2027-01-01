package graphql_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/graphql"
)

// fieldContext returns ctx positioned at a top-level field called name whose
// selection starts at line:1 of the query. As in a real resolver, the path
// comes from the field's alias.
func fieldContext(ctx context.Context, name string, line int) context.Context {
	return graphql.WithFieldContext(ctx, &graphql.FieldContext{
		Field: graphql.CollectedField{
			Field: &ast.Field{
				Name:     name,
				Alias:    name,
				Position: &ast.Position{Line: line, Column: 1},
			},
		},
	})
}

// annotation is an application error wrapped around a *gqlerror.Error, as in
// issue #2286. Presenters must still be able to find it.
type annotation struct{ err error }

func (a *annotation) Error() string { return "annotated: " + a.err.Error() }
func (a *annotation) Unwrap() error { return a.err }

// TestSharedGqlErrorIsNotModified adds one *gqlerror.Error from several fields
// at once with AddError, as resolveField reports a resolver's error, and checks
// that each field's response error has its own path and location while the
// shared error is left untouched. Run with -race.
func TestSharedGqlErrorIsNotModified(t *testing.T) {
	presenters := map[string]graphql.ErrorPresenterFunc{
		"default presenter": graphql.DefaultErrorPresenter,
		"presenter that edits the default result": func(
			ctx context.Context, err error,
		) *gqlerror.Error {
			presented := graphql.DefaultErrorPresenter(ctx, err)
			presented.Message = "presented"
			if presented.Extensions == nil {
				presented.Extensions = map[string]any{}
			}
			presented.Extensions["code"] = "FORBIDDEN"
			return presented
		},
		"presenter that returns the resolver's error": func(
			_ context.Context, err error,
		) *gqlerror.Error {
			gqlErr, _ := errors.AsType[*gqlerror.Error](err)
			return gqlErr
		},
	}
	errorShapes := map[string]struct {
		shared   func() *gqlerror.Error
		returned func(shared *gqlerror.Error) error
		wantPath func(field string) ast.Path
	}{
		"bare error": {
			shared:   func() *gqlerror.Error { return &gqlerror.Error{Message: "forbidden"} },
			returned: func(shared *gqlerror.Error) error { return shared },
			wantPath: func(field string) ast.Path { return ast.Path{ast.PathName(field)} },
		},
		"wrapped error": {
			shared: func() *gqlerror.Error { return &gqlerror.Error{Message: "forbidden"} },
			returned: func(shared *gqlerror.Error) error {
				return fmt.Errorf("loading: %w", shared)
			},
			wantPath: func(field string) ast.Path { return ast.Path{ast.PathName(field)} },
		},
		"error with a preset path": {
			shared: func() *gqlerror.Error {
				return &gqlerror.Error{Message: "forbidden", Path: ast.Path{ast.PathName("preset")}}
			},
			returned: func(shared *gqlerror.Error) error { return shared },
			wantPath: func(string) ast.Path { return ast.Path{ast.PathName("preset")} },
		},
		"error with extensions": {
			shared: func() *gqlerror.Error {
				return &gqlerror.Error{Message: "forbidden", Extensions: map[string]any{"a": 1}}
			},
			returned: func(shared *gqlerror.Error) error { return shared },
			wantPath: func(field string) ast.Path { return ast.Path{ast.PathName(field)} },
		},
	}

	for presenterName, presenter := range presenters {
		for shapeName, shape := range errorShapes {
			t.Run(presenterName+"/"+shapeName, func(t *testing.T) {
				shared := shape.shared()
				before := *shared
				beforeExtensions := fmt.Sprint(shared.Extensions)

				fields := []string{"alpha", "beta", "gamma", "delta"}
				var wg sync.WaitGroup
				got := make([]gqlerror.List, len(fields))
				for i, field := range fields {
					wg.Go(func() {
						ctx := graphql.WithResponseContext(
							context.Background(), presenter, graphql.DefaultRecover)
						ctx = fieldContext(ctx, field, i+1)
						graphql.AddError(ctx, shape.returned(shared))
						got[i] = graphql.GetErrors(ctx)
					})
				}
				wg.Wait()

				for i, field := range fields {
					require.Len(t, got[i], 1, field)
					assert.Equal(t, shape.wantPath(field), got[i][0].Path, field)
					assert.Equal(t, []gqlerror.Location{{Line: i + 1, Column: 1}},
						got[i][0].Locations, field)
					assert.NotSame(t, shared, got[i][0], field)
				}
				assert.Equal(t, before.Path, shared.Path, "shared error's path changed")
				assert.Equal(t, before.Locations, shared.Locations,
					"shared error's locations changed")
				assert.Equal(t, before.Message, shared.Message, "shared error's message changed")
				assert.Equal(t, beforeExtensions, fmt.Sprint(shared.Extensions),
					"shared error's extensions changed")
			})
		}
	}
}

// TestErrorPositionKeepsErrorIdentity checks that recording where an error
// occurred leaves errors.Is and errors.As working as they did on the
// resolver's error, so presenters can still match sentinels and find
// application annotations (#2286).
func TestErrorPositionKeepsErrorIdentity(t *testing.T) {
	sentinel := &gqlerror.Error{Message: "forbidden"}
	ctx := fieldContext(context.Background(), "alpha", 1)

	cases := map[string]struct {
		record func(error) error
		err    error
	}{
		"ErrorOnPath on the sentinel": {
			record: func(err error) error { return graphql.ErrorOnPath(ctx, err) },
			err:    sentinel,
		},
		"ErrorOnPath on an annotated sentinel": {
			record: func(err error) error { return graphql.ErrorOnPath(ctx, err) },
			err:    &annotation{err: sentinel},
		},
		"AddFieldLocationToError on the sentinel": {
			record: func(err error) error { return graphql.AddFieldLocationToError(ctx, err) },
			err:    sentinel,
		},
		"AddFieldLocationToError on an annotated sentinel": {
			record: func(err error) error { return graphql.AddFieldLocationToError(ctx, err) },
			err:    &annotation{err: sentinel},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := tc.record(tc.err)

			require.ErrorIs(t, got, sentinel)
			if _, annotated := tc.err.(*annotation); annotated {
				_, ok := errors.AsType[*annotation](got)
				assert.True(t, ok, "annotation lost")
			}
			assert.Nil(t, sentinel.Path)
			assert.Nil(t, sentinel.Locations)
		})
	}
}

// TestErrorOnPathKeepsArgumentPath checks that the path recorded where an
// error was created, such as an argument's path in generated code, wins over
// the field path that AddError later sees.
func TestErrorOnPathKeepsArgumentPath(t *testing.T) {
	sentinel := &gqlerror.Error{Message: "invalid"}
	ctx := graphql.WithResponseContext(
		context.Background(), graphql.DefaultErrorPresenter, graphql.DefaultRecover)
	ctx = fieldContext(ctx, "alpha", 1)
	argCtx := graphql.WithPathContext(ctx, graphql.NewPathWithField("id"))

	graphql.AddError(
		ctx,
		graphql.AddFieldLocationToError(ctx, graphql.ErrorOnPath(argCtx, sentinel)),
	)

	errs := graphql.GetErrors(ctx)
	require.Len(t, errs, 1)
	assert.Equal(t, ast.Path{ast.PathName("alpha"), ast.PathName("id")}, errs[0].Path)
	assert.Equal(t, []gqlerror.Location{{Line: 1, Column: 1}}, errs[0].Locations)
	assert.Nil(t, sentinel.Path)
}

// TestErrorOnPathErrorTextIncludesPosition checks that a presenter building
// its message from err.Error() still sees the position of a *gqlerror.Error.
func TestErrorOnPathErrorTextIncludesPosition(t *testing.T) {
	sentinel := &gqlerror.Error{Message: "forbidden"}
	ctx := fieldContext(context.Background(), "alpha", 3)

	got := graphql.ErrorOnPath(ctx, graphql.AddFieldLocationToError(ctx, sentinel))

	assert.Equal(t, "input:3:1: alpha forbidden", got.Error())
	assert.Equal(t, "input: forbidden", sentinel.Error())
}

// TestErrorListStaysAList checks that a gqlerror.List keeps its type, so
// OperationContext.Error still reports each element, and that each element
// gets the position without the resolver's elements being modified.
func TestErrorListStaysAList(t *testing.T) {
	ctx := fieldContext(context.Background(), "alpha", 2)

	cases := map[string]struct {
		record        func(error) error
		wantPath      ast.Path
		wantLocations []gqlerror.Location
	}{
		"ErrorOnPath": {
			record:   func(err error) error { return graphql.ErrorOnPath(ctx, err) },
			wantPath: ast.Path{ast.PathName("alpha")},
		},
		"AddFieldLocationToError": {
			record:        func(err error) error { return graphql.AddFieldLocationToError(ctx, err) },
			wantLocations: []gqlerror.Location{{Line: 2, Column: 1}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			first := &gqlerror.Error{Message: "first"}
			second := &gqlerror.Error{Message: "second"}

			got := tc.record(gqlerror.List{first, second})

			list, ok := got.(gqlerror.List)
			require.True(t, ok, "got %T, want gqlerror.List", got)
			require.Len(t, list, 2)
			for i, item := range list {
				assert.Equal(t, tc.wantPath, item.Path, i)
				assert.Equal(t, tc.wantLocations, item.Locations, i)
			}
			assert.Nil(t, first.Path)
			assert.Nil(t, first.Locations)
			assert.Nil(t, second.Path)
			assert.Nil(t, second.Locations)
		})
	}
}

// TestDefaultErrorPresenterCopiesOnlyToAddPosition checks that an error with
// nothing to fill in is presented as is, so errors outside any field, such as
// validation errors, cost no copy.
func TestDefaultErrorPresenterCopiesOnlyToAddPosition(t *testing.T) {
	cases := map[string]struct {
		ctx      context.Context
		err      *gqlerror.Error
		wantSame bool
	}{
		"no field": {
			ctx:      context.Background(),
			err:      &gqlerror.Error{Message: "invalid"},
			wantSame: true,
		},
		"position already set": {
			ctx: fieldContext(context.Background(), "alpha", 1),
			err: &gqlerror.Error{
				Message:   "forbidden",
				Path:      ast.Path{ast.PathName("alpha")},
				Locations: []gqlerror.Location{{Line: 1, Column: 1}},
			},
			wantSame: true,
		},
		"position missing": {
			ctx:      fieldContext(context.Background(), "alpha", 1),
			err:      &gqlerror.Error{Message: "forbidden"},
			wantSame: false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			recorded := graphql.ErrorOnPath(tc.ctx, graphql.AddFieldLocationToError(tc.ctx, tc.err))

			presented := graphql.DefaultErrorPresenter(tc.ctx, recorded)

			assert.Equal(t, tc.wantSame, presented == tc.err)
		})
	}
}

// TestAddErrorRecordsFieldPosition checks that an error added inside a field
// gets the field's path and location, as graphql-js gives every field error,
// unless the error already has them, and that an error added outside a field
// gets neither.
func TestAddErrorRecordsFieldPosition(t *testing.T) {
	field := func(ctx context.Context) context.Context { return fieldContext(ctx, "alpha", 3) }
	at := []gqlerror.Location{{Line: 3, Column: 1}}
	for name, tc := range map[string]struct {
		ctx           func(context.Context) context.Context
		err           error
		wantPath      ast.Path
		wantLocations []gqlerror.Location
	}{
		"plain error": {
			ctx:           field,
			err:           errors.New("failed"),
			wantPath:      ast.Path{ast.PathName("alpha")},
			wantLocations: at,
		},
		"gqlerror": {
			ctx:           field,
			err:           &gqlerror.Error{Message: "failed"},
			wantPath:      ast.Path{ast.PathName("alpha")},
			wantLocations: at,
		},
		"gqlerror with its own position": {
			ctx: field,
			err: &gqlerror.Error{
				Message:   "failed",
				Path:      ast.Path{ast.PathName("own")},
				Locations: []gqlerror.Location{{Line: 9, Column: 9}},
			},
			wantPath:      ast.Path{ast.PathName("own")},
			wantLocations: []gqlerror.Location{{Line: 9, Column: 9}},
		},
		"element of a list": {
			ctx: func(ctx context.Context) context.Context {
				ctx = field(ctx)
				index := 2
				return graphql.WithFieldContext(ctx, &graphql.FieldContext{
					Parent: graphql.GetFieldContext(ctx),
					Index:  &index,
				})
			},
			err:           errors.New("failed"),
			wantPath:      ast.Path{ast.PathName("alpha"), ast.PathIndex(2)},
			wantLocations: at,
		},
		"field without a position": {
			ctx: func(ctx context.Context) context.Context {
				return graphql.WithFieldContext(ctx, &graphql.FieldContext{
					Field: graphql.CollectedField{Field: &ast.Field{Name: "alpha", Alias: "alpha"}},
				})
			},
			err:      errors.New("failed"),
			wantPath: ast.Path{ast.PathName("alpha")},
		},
		"outside a field": {
			ctx: func(ctx context.Context) context.Context { return ctx },
			err: errors.New("failed"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := graphql.WithResponseContext(
				context.Background(), graphql.DefaultErrorPresenter, graphql.DefaultRecover)
			ctx = tc.ctx(ctx)
			graphql.AddError(ctx, tc.err)
			errs := graphql.GetErrors(ctx)
			require.Len(t, errs, 1)
			assert.Equal(t, tc.wantPath, errs[0].Path)
			assert.Equal(t, tc.wantLocations, errs[0].Locations)
		})
	}
}
