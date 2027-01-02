package graphql

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

type responseContext struct {
	errorPresenter ErrorPresenterFunc
	recover        RecoverFunc

	errors   gqlerror.List
	errorsMu sync.Mutex

	extensions   map[string]any
	extensionsMu sync.Mutex
}

const resultCtx key = "result_context"

func getResponseContext(ctx context.Context) *responseContext {
	val, ok := ctx.Value(resultCtx).(*responseContext)
	if !ok {
		panic("missing response context")
	}
	return val
}

func WithResponseContext(
	ctx context.Context,
	presenterFunc ErrorPresenterFunc,
	recoverFunc RecoverFunc,
) context.Context {
	return context.WithValue(ctx, resultCtx, &responseContext{
		errorPresenter: presenterFunc,
		recover:        recoverFunc,
	})
}

func WithFreshResponseContext(ctx context.Context) context.Context {
	e := getResponseContext(ctx)
	return context.WithValue(ctx, resultCtx, &responseContext{
		errorPresenter: e.errorPresenter,
		recover:        e.recover,
	})
}

// moveErrors moves the errors added with src to the response of dst, and reports whether
// there were any.
func moveErrors(dst, src context.Context) bool {
	to, _ := dst.Value(resultCtx).(*responseContext)
	from, _ := src.Value(resultCtx).(*responseContext)
	if to == nil || from == nil || to == from {
		return false
	}

	from.errorsMu.Lock()
	errs := from.errors
	from.errors = nil
	from.errorsMu.Unlock()

	to.errorsMu.Lock()
	defer to.errorsMu.Unlock()
	to.errors = append(to.errors, errs...)
	return len(errs) > 0
}

// withEventResponse returns eventCtx with the response of ctx, which takes over what was added
// with eventCtx. Otherwise events with a context from the resolver would share one response.
func withEventResponse(ctx, eventCtx context.Context) context.Context {
	moveErrors(ctx, eventCtx)
	if from, ok := eventCtx.Value(resultCtx).(*responseContext); ok {
		from.extensionsMu.Lock()
		defer from.extensionsMu.Unlock()
		to := getResponseContext(ctx)
		if to.extensions == nil {
			to.extensions = make(map[string]any, len(from.extensions))
		}
		maps.Copy(to.extensions, from.extensions)
	}
	return context.WithValue(eventCtx, resultCtx, ctx.Value(resultCtx))
}

// AddErrorf writes a formatted error to the client, first passing it through the error presenter.
func AddErrorf(ctx context.Context, format string, args ...any) {
	AddError(ctx, fmt.Errorf(format, args...))
}

// AddError sends an error to the client, first passing it through the error presenter.
// Inside a field, an error without a path or locations gets the field's path and
// source location.
func AddError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	c := getResponseContext(ctx)

	err = atField(ctx, err)
	presentedError := c.errorPresenter(ctx, err)
	if presentedError == nil {
		return
	}
	// A custom presenter may return the resolver's own *gqlerror.Error instead
	// of calling DefaultErrorPresenter. That error may be shared, and the path
	// and locations recorded for this field are not on it, so send a copy with
	// them applied instead.
	if gqlErr, ok := errors.AsType[*gqlerror.Error](err); ok && presentedError == gqlErr {
		presentedError = DefaultErrorPresenter(ctx, err)
	}

	c.errorsMu.Lock()
	defer c.errorsMu.Unlock()
	c.errors = append(c.errors, presentedError)
}

// Recover is [OperationContext.Recover] for the RecoverFunc of the response context in ctx.
func Recover(ctx context.Context, err any) (userMessage error) {
	c := getResponseContext(ctx)
	return ErrorOnPath(ctx, recoveredError(ctx, err, c.recover))
}

// HasFieldError returns true if the given field has already errored
func HasFieldError(ctx context.Context, rctx *FieldContext) bool {
	c := getResponseContext(ctx)

	c.errorsMu.Lock()
	defer c.errorsMu.Unlock()

	if len(c.errors) == 0 {
		return false
	}

	path := rctx.Path()
	for _, err := range c.errors {
		if equalPath(err.Path, path) {
			return true
		}
	}
	return false
}

// hasErrorWithin reports whether an error was recorded at path or at a position
// under it, such as a non-null child whose null was propagated up to path.
func hasErrorWithin(ctx context.Context, path ast.Path) bool {
	c := getResponseContext(ctx)

	c.errorsMu.Lock()
	defer c.errorsMu.Unlock()

	for _, err := range c.errors {
		if len(err.Path) >= len(path) && equalPath(err.Path[:len(path)], path) {
			return true
		}
	}
	return false
}

// GetFieldErrors returns a list of errors that occurred in the given field
func GetFieldErrors(ctx context.Context, rctx *FieldContext) gqlerror.List {
	c := getResponseContext(ctx)

	c.errorsMu.Lock()
	defer c.errorsMu.Unlock()

	if len(c.errors) == 0 {
		return nil
	}

	path := rctx.Path()
	var errs gqlerror.List
	for _, err := range c.errors {
		if equalPath(err.Path, path) {
			errs = append(errs, err)
		}
	}
	return errs
}

func GetErrors(ctx context.Context) gqlerror.List {
	resCtx := getResponseContext(ctx)
	resCtx.errorsMu.Lock()
	defer resCtx.errorsMu.Unlock()

	if len(resCtx.errors) == 0 {
		return nil
	}

	errs := resCtx.errors
	cpy := make(gqlerror.List, len(errs))
	for i := range errs {
		errCpy := *errs[i]
		cpy[i] = &errCpy
	}
	return cpy
}

// RegisterExtension allows you to add a new extension into the graphql response
func RegisterExtension(ctx context.Context, key string, value any) {
	c := getResponseContext(ctx)
	c.extensionsMu.Lock()
	defer c.extensionsMu.Unlock()

	if c.extensions == nil {
		c.extensions = make(map[string]any)
	}

	if _, ok := c.extensions[key]; ok {
		panic(fmt.Errorf("extension already registered for key %s", key))
	}

	c.extensions[key] = value
}

// GetExtensions returns any extensions registered in the current result context
func GetExtensions(ctx context.Context) map[string]any {
	ext := getResponseContext(ctx).extensions
	if ext == nil {
		return map[string]any{}
	}

	return ext
}

func GetExtension(ctx context.Context, name string) any {
	ext := getResponseContext(ctx).extensions
	if ext == nil {
		return nil
	}

	return ext[name]
}
