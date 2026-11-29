// Package scalars holds the marshalers that the rebound schema binds String and Boolean
// to. They differ from those of the graphql package, so that a value or an argument of
// introspection that the others marshal or unmarshal gives another response.
package scalars

import (
	"strings"

	"github.com/99designs/gqlgen/graphql"
)

// MarshalString writes s in brackets.
func MarshalString(s string) graphql.Marshaler {
	return graphql.MarshalString("[" + s + "]")
}

// UnmarshalString reads a string, without the brackets that MarshalString writes.
func UnmarshalString(v any) (string, error) {
	s, err := graphql.UnmarshalString(v)
	return strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"), err
}

// MarshalBoolean writes b as yes or no.
func MarshalBoolean(b bool) graphql.Marshaler {
	if b {
		return graphql.MarshalString("yes")
	}
	return graphql.MarshalString("no")
}

// UnmarshalBoolean reads a Boolean as its opposite.
func UnmarshalBoolean(v any) (bool, error) {
	b, err := graphql.UnmarshalBoolean(v)
	return !b, err
}
