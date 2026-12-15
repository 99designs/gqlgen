package execbehavior

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIntWidths(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.IntWidths = func(ctx context.Context, in IntWidthsInput) (*IntWidths, error) {
		// 1<<40 does not fit in an int32, so the list marshals int64 values.
		out := &IntWidths{Narrow: in.Narrow, Optional: &in.Narrow, List: []int64{1 << 40}}
		if in.Wide != nil {
			out.Wide = *in.Wide
		}
		for _, v := range in.List {
			out.List = append(out.List, int64(v))
		}
		return out, nil
	}
	srv := newServer(resolvers, DirectiveRoot{})

	t.Run("values", func(t *testing.T) {
		got := post(t, srv, `{
			intWidths(input: { narrow: 7, wide: 9007199254740991, list: [2, 3] }) {
				narrow wide optional list
			}
		}`)
		require.JSONEq(t, `{"data":{"intWidths":{
			"narrow":7,"wide":9007199254740991,"optional":7,"list":[1099511627776,2,3]}}}`, got)
	})

	// The validation of gqlgen accepts any 64-bit integer for an Int, as Int may be bound
	// to int64 (see the FIXME on Int in codegen/config), so the unmarshaler of int32 is
	// what rejects these values.
	t.Run("literal out of the range of int32", func(t *testing.T) {
		got := post(t, srv, `{ intWidths(input: { narrow: 2147483648 }) { narrow } }`)
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"2147483648 overflows signed 32-bit integer","path":["intWidths","input","narrow"]}]}`, got)
	})

	t.Run("variable out of the range of int32", func(t *testing.T) {
		got := postVars(t, srv, `query($n: Int!) { intWidths(input: { narrow: $n }) { narrow } }`,
			map[string]any{"n": 2147483648})
		// KNOWN BUG: a variable that the unmarshaler of int32 rejects fails only the field
		// that uses it, as for a custom scalar.
		// Expected: a request error and no data, because the spec coerces the values of
		// the variables before it executes the operation, and fails the request when one
		// cannot be coerced.
		// Issue: https://github.com/99designs/gqlgen/issues/4460
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"2147483648 overflows signed 32-bit integer","path":["intWidths","input","narrow"]}]}`, got)
	})

	t.Run("list element out of the range of int32", func(t *testing.T) {
		got := postVars(t, srv, `query($i: IntWidthsInput!) { intWidths(input: $i) { narrow } }`,
			map[string]any{"i": map[string]any{"narrow": 1, "list": []any{1, -2147483649}}})
		// KNOWN BUG: as for the variable above.
		// Expected: a request error and no data, as above.
		// Issue: https://github.com/99designs/gqlgen/issues/4460
		require.JSONEq(t, `{"data":null,"errors":[
			{"message":"-2147483649 overflows signed 32-bit integer","path":["intWidths","input","list",1]}]}`, got)
	})
}
