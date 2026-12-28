package graphql

import (
	"context"
	"errors"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

type ErrorPresenterFunc func(ctx context.Context, err error) *gqlerror.Error

func DefaultErrorPresenter(ctx context.Context, err error) *gqlerror.Error {
	if err == nil {
		return nil
	}
	if gqlErr, ok := errors.AsType[*gqlerror.Error](err); ok {
		return gqlErr
	}
	return gqlerror.WrapPath(GetPath(ctx), err)
}

func ErrorOnPath(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if gqlErr, ok := errors.AsType[*gqlerror.Error](err); ok {
		if gqlErr.Path != nil {
			return err
		}
		if _, ok := err.(*gqlerror.Error); ok {
			cloned := *gqlErr
			cloned.Path = GetPath(ctx)
			return &cloned
		}
		cloned := *gqlErr
		cloned.Path = GetPath(ctx)
		// Keep wrappers around the error (e.g. annotations) without mutating the shared gqlerror.
		return withGqlError{err: err, gqlErr: &cloned}
	}
	return gqlerror.WrapPath(GetPath(ctx), err)
}

func AddFieldLocationToError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}

	fc := GetFieldContext(ctx)
	if fc == nil || fc.Field.Position == nil {
		return err
	}
	pos := fc.Field.Position
	if pos.Line == 0 {
		return err
	}

	loc := gqlerror.Location{Line: pos.Line, Column: pos.Column}

	if gqlErr, ok := errors.AsType[*gqlerror.Error](err); ok {
		cloned := *gqlErr
		if cloned.Locations == nil {
			cloned.Locations = []gqlerror.Location{loc}
		}
		if cloned.Path == nil {
			cloned.Path = GetPath(ctx)
		}
		if _, ok := err.(*gqlerror.Error); ok {
			return &cloned
		}
		return withGqlError{err: err, gqlErr: &cloned}
	}

	// Wrap non-gqlerror errors
	wrapped := gqlerror.WrapPath(GetPath(ctx), err)
	wrapped.Locations = []gqlerror.Location{loc}
	return wrapped
}

type withGqlError struct {
	err    error
	gqlErr *gqlerror.Error
}

func (e withGqlError) Error() string {
	return e.err.Error()
}

func (e withGqlError) Unwrap() error {
	return e.err
}

func (e withGqlError) As(target any) bool {
	if p, ok := target.(**gqlerror.Error); ok {
		*p = e.gqlErr
		return true
	}
	return false
}

func (e withGqlError) Is(target error) bool {
	return e.err == target || e.gqlErr == target
}
