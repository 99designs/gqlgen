// Package httpresponse connects HTTP middleware to the single-result transport write path.
package httpresponse

import (
	"context"

	"github.com/99designs/gqlgen/graphql"
)

type observerKey struct{}

// Observer runs after a single result has been encoded and before the transport writes it.
// Streaming and request errors do not use this path.
type Observer interface {
	ObserveResponse(ctx context.Context, contentType string, status int, resp *graphql.Response)
}

func WithObserver(ctx context.Context, observer Observer) context.Context {
	return context.WithValue(ctx, observerKey{}, observer)
}

func GetObserver(ctx context.Context) Observer {
	observer, _ := ctx.Value(observerKey{}).(Observer)
	return observer
}
