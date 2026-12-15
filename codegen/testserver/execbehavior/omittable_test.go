package execbehavior

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/graphql"
)

// describeOmittable tells whether an omittable value is absent, null or set.
func describeOmittable[T any](v graphql.Omittable[*T]) string {
	value, set := v.ValueOK()
	switch {
	case !set:
		return "absent"
	case value == nil:
		return "null"
	default:
		return fmt.Sprint(*value)
	}
}

func TestOmittableInputFields(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Omittable = func(ctx context.Context, input OmittableInput) (string, error) {
		list := "absent"
		if value, set := input.List.ValueOK(); set {
			list = "[" + strings.Join(value, ",") + "]"
			if value == nil {
				list = "null"
			}
		}
		text, count := describeOmittable(input.Text), describeOmittable(input.Count)
		return fmt.Sprintf("text=%s count=%s list=%s", text, count, list), nil
	}
	srv := newServer(resolvers, DirectiveRoot{})

	// Variables that are absent or null behave like the literals.
	withVariable := `query($text: String) { omittable(input: {text: $text}) }`
	for name, tc := range map[string]struct {
		query     string
		variables map[string]any
		want      string
	}{
		"absent": {
			query: `{ omittable(input: {}) }`,
			want:  "text=absent count=absent list=absent",
		},
		"null": {
			query: `{ omittable(input: {text: null, count: null, list: null}) }`,
			want:  "text=null count=null list=null",
		},
		"set": {
			query: `{ omittable(input: {text: "a", count: 2, list: ["x", "y"]}) }`,
			want:  "text=a count=2 list=[x,y]",
		},
		"zero values": {
			query: `{ omittable(input: {count: 0, list: []}) }`,
			want:  "text=absent count=0 list=[]",
		},
		"absent variable": {
			query: withVariable,
			want:  "text=absent count=absent list=absent",
		},
		"null variable": {
			query:     withVariable,
			variables: map[string]any{"text": nil},
			want:      "text=null count=absent list=absent",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := postVars(t, srv, tc.query, tc.variables)
			require.JSONEq(t, `{"data":{"omittable":"`+tc.want+`"}}`, got)
		})
	}
}
