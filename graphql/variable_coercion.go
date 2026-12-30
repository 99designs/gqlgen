package graphql

import "context"

type variableCoercionKey struct{}

// WithVariableCoercion marks ctx as the request-time pass that coerces variable
// values. Input unmarshalers skip field directives, field resolvers and
// INPUT_OBJECT directives during that pass, so those run once at execution.
func WithVariableCoercion(ctx context.Context) context.Context {
	return context.WithValue(ctx, variableCoercionKey{}, true)
}

// IsVariableCoercion reports whether ctx is the request-time variable coercion
// pass started by [WithVariableCoercion].
func IsVariableCoercion(ctx context.Context) bool {
	coercing, _ := ctx.Value(variableCoercionKey{}).(bool)
	return coercing
}
