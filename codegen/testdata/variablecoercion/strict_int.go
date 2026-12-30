package variablecoercion

import "github.com/99designs/gqlgen/graphql"

// MarshalStrictInt marshals an Int with the default integer marshaler.
func MarshalStrictInt(i int) graphql.Marshaler {
	return graphql.MarshalInt(i)
}

// UnmarshalStrictInt rejects zero so a default Int binding can still need the
// generated variable-coercion walk.
func UnmarshalStrictInt(v any) (int, error) {
	i, err := graphql.UnmarshalInt(v)
	if err != nil {
		return 0, err
	}
	if i == 0 {
		return 0, errStrictIntZero
	}
	return i, nil
}

type strictIntError string

func (e strictIntError) Error() string { return string(e) }

const errStrictIntZero = strictIntError("strict int rejects zero")
