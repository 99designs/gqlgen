package graphql

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

type ErrorPresenterFunc func(ctx context.Context, err error) *gqlerror.Error

// DefaultErrorPresenter converts err into the error sent to the client.
//
// When err wraps a *gqlerror.Error that lacks a Path or Locations recorded on
// err by ErrorOnPath or AddFieldLocationToError, DefaultErrorPresenter returns
// a copy with them filled in. The copy shares no memory with the original, so
// the caller may modify it. Otherwise it returns the *gqlerror.Error from err's
// chain, which may be shared: a presenter that modifies the result should copy
// it first. DefaultErrorPresenter itself never modifies err, so resolvers may
// return the same error value from many fields or requests at once. Any other
// error is wrapped in a new *gqlerror.Error at the current path.
func DefaultErrorPresenter(ctx context.Context, err error) *gqlerror.Error {
	if err == nil {
		return nil
	}
	gqlErr, ok := errors.AsType[*gqlerror.Error](err)
	if !ok {
		return gqlerror.WrapPath(GetPath(ctx), err)
	}

	occ := recorded(err)
	if !needsPosition(gqlErr, occ.path, occ.locations) {
		return gqlErr
	}
	return copyWithPosition(gqlErr, occ.path, occ.locations)
}

// ErrorOnPath records the current path as the place err occurred, for errors
// that do not already carry one. It never modifies err: when err wraps a
// *gqlerror.Error without a Path, ErrorOnPath returns err wrapped together
// with the path, and DefaultErrorPresenter applies the path to the error it
// returns. Wrapping keeps err's chain intact, so errors.Is and errors.As
// behave as they did for err. A gqlerror.List is returned as a new list in
// which elements without a Path are replaced by copies that have one. Any
// other error is wrapped in a new *gqlerror.Error at the current path.
func ErrorOnPath(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if list, ok := err.(gqlerror.List); ok {
		return positionList(list, GetPath(ctx), nil)
	}
	gqlErr, ok := errors.AsType[*gqlerror.Error](err)
	if !ok {
		return gqlerror.WrapPath(GetPath(ctx), err)
	}
	if gqlErr.Path != nil || recorded(err).path != nil {
		return err
	}
	path := GetPath(ctx)
	if path == nil {
		return err
	}
	return withOccurrence(err, path, nil)
}

// AddFieldLocationToError records the source location of the current field as
// the place a resolver error occurred, for errors that do not already carry
// one. Called from resolveField after a resolver returns an error, it ensures
// resolver errors include the locations field as required by the GraphQL spec
// (https://spec.graphql.org/October2021/#sec-Errors).
//
// Like ErrorOnPath, it never modifies err: a *gqlerror.Error inside err is
// left as is and the location is applied by DefaultErrorPresenter. A
// gqlerror.List is returned as a new list in which elements without Locations
// are replaced by copies that have them. Any other error is wrapped in a new
// *gqlerror.Error carrying the current path and the location.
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

	if list, ok := err.(gqlerror.List); ok {
		return positionList(list, nil, []gqlerror.Location{loc})
	}
	if gqlErr, ok := errors.AsType[*gqlerror.Error](err); ok {
		if gqlErr.Locations != nil || recorded(err).locations != nil {
			return err
		}
		return withOccurrence(err, nil, []gqlerror.Location{loc})
	}

	// Wrap non-gqlerror errors
	wrapped := gqlerror.WrapPath(GetPath(ctx), err)
	wrapped.Locations = []gqlerror.Location{loc}
	return wrapped
}

// occurrence records where in the response an error occurred without
// modifying the error. Resolvers may return one *gqlerror.Error from many
// fields or requests at once (a package-level sentinel, for example), so
// writing Path or Locations into it would leak one field's position into
// another and race between goroutines. DefaultErrorPresenter copies these
// onto the error it returns instead.
//
// occurrence deliberately has no As or Is method, so errors.As and errors.Is
// see err's chain exactly as the resolver returned it. An occurrence is never
// modified after it is built.
type occurrence struct {
	err       error
	path      ast.Path
	locations []gqlerror.Location
}

// Error returns err's text. When err is itself a *gqlerror.Error, whose text
// includes its position, the text is rendered with the recorded path and
// locations applied, so presenters and logs that use the text still see where
// the error occurred.
func (o occurrence) Error() string {
	if gqlErr, ok := o.err.(*gqlerror.Error); ok {
		return copyWithPosition(gqlErr, o.path, o.locations).Error()
	}
	return o.err.Error()
}

func (o occurrence) Unwrap() error { return o.err }

// needsPosition reports whether gqlErr lacks a path or locations that the
// caller has for it.
func needsPosition(gqlErr *gqlerror.Error, path ast.Path, locations []gqlerror.Location) bool {
	return (gqlErr.Path == nil && path != nil) || (gqlErr.Locations == nil && locations != nil)
}

// copyWithPosition returns a copy of gqlErr that shares no memory with it,
// with path and locations filling in any that gqlErr lacks.
func copyWithPosition(
	gqlErr *gqlerror.Error, path ast.Path, locations []gqlerror.Location,
) *gqlerror.Error {
	positioned := *gqlErr
	positioned.Path = slices.Clone(orElse(gqlErr.Path, path))
	positioned.Locations = slices.Clone(orElse(gqlErr.Locations, locations))
	positioned.Extensions = maps.Clone(gqlErr.Extensions)
	return &positioned
}

// recorded returns the outermost occurrence in err's chain, or a zero
// occurrence when there is none.
func recorded(err error) occurrence {
	if occ, ok := errors.AsType[*occurrence](err); ok {
		return *occ
	}
	return occurrence{}
}

// withOccurrence wraps err with path and locations, keeping any path or
// locations already recorded in err's chain. The new occurrence is outermost
// and complete, so DefaultErrorPresenter needs to look only at the first one.
// When err is itself an occurrence, the new one replaces it rather than
// wrapping it, so Error can still see a *gqlerror.Error directly underneath.
func withOccurrence(err error, path ast.Path, locations []gqlerror.Location) error {
	prev := recorded(err)
	if top, ok := err.(*occurrence); ok {
		err = top.err
	}
	return &occurrence{
		err:       err,
		path:      orElse(prev.path, path),
		locations: orElse(prev.locations, locations),
	}
}

// positionList returns a copy of list in which each element that lacks a path
// or locations it was given is replaced by a copy carrying them, as
// AddBatchError does. A list must stay a gqlerror.List because
// OperationContext.Error reports its elements as separate errors, so it cannot
// be wrapped in an occurrence. The elements of list are not modified.
func positionList(list gqlerror.List, path ast.Path, locations []gqlerror.Location) gqlerror.List {
	positioned := make(gqlerror.List, len(list))
	for i, item := range list {
		if item != nil && needsPosition(item, path, locations) {
			item = copyWithPosition(item, path, locations)
		}
		positioned[i] = item
	}
	return positioned
}

// orElse returns s, or fallback when s is nil. An empty non-nil s is kept: it
// was set on purpose.
func orElse[S ~[]E, E any](s, fallback S) S {
	if s != nil {
		return s
	}
	return fallback
}
