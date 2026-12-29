package graphql

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

type RecoverFunc func(ctx context.Context, err any) (userMessage error)

func DefaultRecover(ctx context.Context, err any) error {
	fmt.Fprintln(os.Stderr, err)
	fmt.Fprintln(os.Stderr)
	debug.PrintStack()

	return gqlerror.Errorf("internal system error")
}

// recoveredError returns the error to report for the recovered panic r: the error carried by a
// panic of [CollectFields], or what recoverFunc makes of any other panic.
func recoveredError(ctx context.Context, r any, recoverFunc RecoverFunc) error {
	if collectErr, ok := r.(collectError); ok {
		return collectErr.err
	}
	return recoverFunc(ctx, r)
}
