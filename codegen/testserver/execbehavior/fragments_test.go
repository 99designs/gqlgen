package execbehavior

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFragmentsAndConditions has no schema of its own: it uses the interface and union of
// abstract_types.graphql.
func TestFragmentsAndConditions(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.Animals = func(ctx context.Context) ([]Animal, error) {
		return []Animal{&Dog{Name: "rex", Barks: true}, &Cat{Name: "tom", Lives: 9}}, nil
	}
	resolvers.QueryResolver.Pets = func(ctx context.Context) ([]Pet, error) {
		return []Pet{&Dog{Name: "rex", Barks: true}, &Cat{Name: "tom", Lives: 9}}, nil
	}
	srv := newServer(resolvers, DirectiveRoot{})
	srv.SetRecoverFunc(func(_ context.Context, err any) error {
		t.Errorf("no case panics, got %v", err)
		return errors.New("unexpected panic")
	})

	tests := []struct {
		name      string
		query     string
		variables map[string]any
		want      string
	}{
		{
			name: "named fragments on an interface and its implementors",
			query: `{ animals { ...AnimalFields } }
				fragment AnimalFields on Animal { __typename name ...DogFields ...CatFields }
				fragment DogFields on Dog { barks }
				fragment CatFields on Cat { lives }`,
			want: `{"data":{"animals":[
				{"__typename":"Dog","name":"rex","barks":true},
				{"__typename":"Cat","name":"tom","lives":9}
			]}}`,
		},
		{
			name:  "interface fragment on union members",
			query: `{ pets { ... on Animal { name } ... on Cat { lives } } }`,
			want:  `{"data":{"pets":[{"name":"rex"},{"name":"tom","lives":9}]}}`,
		},
		{
			name:  "same field selected twice is merged",
			query: `{ animals { name ... on Dog { name barks } ... on Animal { name } } }`,
			want:  `{"data":{"animals":[{"name":"rex","barks":true},{"name":"tom"}]}}`,
		},
		{
			name:  "aliases",
			query: `{ animals { first: name second: name ... on Dog { loud: barks } } }`,
			want: `{"data":{"animals":[
				{"first":"rex","second":"rex","loud":true},
				{"first":"tom","second":"tom"}
			]}}`,
		},
		{
			name: "skip and include with literals",
			query: `{ animals {
				name @skip(if: true)
				__typename @include(if: true)
				... on Dog @include(if: false) { barks }
				... on Cat @skip(if: false) { lives }
			} }`,
			want: `{"data":{"animals":[{"__typename":"Dog"},{"__typename":"Cat","lives":9}]}}`,
		},
		{
			name: "skip and include with variables",
			query: `query($skip: Boolean!, $include: Boolean!) { animals {
				name @skip(if: $skip)
				... DogFields @include(if: $include)
			} }
			fragment DogFields on Dog { barks }`,
			variables: map[string]any{"skip": false, "include": true},
			want:      `{"data":{"animals":[{"name":"rex","barks":true},{"name":"tom"}]}}`,
		},
		{
			name:      "a field both skipped and included is skipped",
			query:     `query($yes: Boolean!) { animals { name @skip(if: $yes) @include(if: $yes) __typename } }`,
			variables: map[string]any{"yes": true},
			want:      `{"data":{"animals":[{"__typename":"Dog"},{"__typename":"Cat"}]}}`,
		},
		{
			// A nullable variable with a default may be used in the if argument, which is
			// non-null, so validation accepts an explicit null and collecting the fields of
			// each object fails it, as in graphql-js.
			name:      "a null if variable fails each object whose fields use it",
			query:     `query($v: Boolean = true) { animals { name @include(if: $v) } }`,
			variables: map[string]any{"v": nil},
			want: `{"data":{"animals":[null,null]},"errors":[
				{"message":"Argument \"if\" of non-null type \"Boolean!\" must not be null.","path":["animals",0]},
				{"message":"Argument \"if\" of non-null type \"Boolean!\" must not be null.","path":["animals",1]}
			]}`,
		},
		{
			name:      "a null if variable under a type condition fails only the objects of that type",
			query:     `query($v: Boolean = true) { animals { name ... on Cat { lives @include(if: $v) } } }`,
			variables: map[string]any{"v": nil},
			want: `{"data":{"animals":[{"name":"rex"},null]},"errors":[
				{"message":"Argument \"if\" of non-null type \"Boolean!\" must not be null.","path":["animals",1]}
			]}`,
		},
		{
			name:      "a null if variable in the root selection set fails the operation",
			query:     `query($v: Boolean = true) { animals @include(if: $v) { name } }`,
			variables: map[string]any{"v": nil},
			want: `{"data":null,"errors":[
				{"message":"Argument \"if\" of non-null type \"Boolean!\" must not be null."}
			]}`,
		},
		{
			name:      "a null if variable under a skipped fragment is not evaluated",
			query:     `query($v: Boolean = true) { animals { name ... @skip(if: true) { __typename @include(if: $v) } } }`,
			variables: map[string]any{"v": nil},
			want:      `{"data":{"animals":[{"name":"rex"},{"name":"tom"}]}}`,
		},
		{
			name:  "an omitted if variable takes its default",
			query: `query($v: Boolean = false) { animals { name @include(if: $v) __typename } }`,
			want:  `{"data":{"animals":[{"__typename":"Dog"},{"__typename":"Cat"}]}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.JSONEq(t, tt.want, postVars(t, srv, tt.query, tt.variables))
		})
	}
}
