package federation

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/99designs/gqlgen/plugin/federation/testdata/entityresolver"
	entityresolvergenerated "github.com/99designs/gqlgen/plugin/federation/testdata/entityresolver/generated"
	"github.com/99designs/gqlgen/plugin/federation/testdata/explicitrequires"
	explicitrequiresgenerated "github.com/99designs/gqlgen/plugin/federation/testdata/explicitrequires/generated"
	"github.com/99designs/gqlgen/plugin/federation/testdata/perentityexplicitrequires"
	perentitygenerated "github.com/99designs/gqlgen/plugin/federation/testdata/perentityexplicitrequires/generated"
)

// TestMissingEntityWithRequires checks that an entity with @requires fields that
// its resolver did not find is null, without an error, and that the entities
// requested with it are still resolved.
func TestMissingEntityWithRequires(t *testing.T) {
	defaultRequires := entityresolvergenerated.NewExecutableSchema(
		entityresolvergenerated.Config{Resolvers: &entityresolver.Resolver{}})
	explicitRequires := explicitrequiresgenerated.NewExecutableSchema(
		explicitrequiresgenerated.Config{Resolvers: &explicitrequires.Resolver{}})
	perEntity := perentitygenerated.NewExecutableSchema(
		perentitygenerated.Config{Resolvers: &perentityexplicitrequires.Resolver{}})

	for _, tc := range []struct {
		name     string
		schema   graphql.ExecutableSchema
		typeName string
		required string
	}{
		{"default", defaultRequires, "PlanetRequires", "diameter"},
		{"default multi", defaultRequires, "MultiHelloRequires", "key1"},
		{"explicit", explicitRequires, "PlanetRequires", "diameter"},
		{"explicit multi", explicitRequires, "MultiHelloRequires", "key1"},
		{"per entity", perEntity, "Planet", "diameter"},
		{"per entity multi", perEntity, "MultiPlanet", "diameter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := handler.New(tc.schema)
			srv.AddTransport(transport.POST{})

			required := map[string]any{"diameter": 12, "key1": "a"}[tc.required]
			representation := func(name string) map[string]any {
				return map[string]any{
					"__typename": tc.typeName, "name": name, tc.required: required,
				}
			}
			resp, err := client.New(srv).RawPost(
				entityQuery([]string{tc.typeName + " {name, " + tc.required + "}"}),
				client.Var("representations", []map[string]any{
					representation("first"), representation("missing"), representation("last"),
				}),
			)
			require.NoError(t, err)
			require.Empty(t, string(resp.Errors))

			got, err := json.Marshal(resp.Data)
			require.NoError(t, err)
			want, err := json.Marshal(map[string]any{"_entities": []any{
				map[string]any{"name": "first", tc.required: required},
				nil,
				map[string]any{"name": "last", tc.required: required},
			}})
			require.NoError(t, err)
			require.JSONEq(t, string(want), string(got))
		})
	}
}

// TestEntityRequiresError checks that when the @requires data of one entity
// can't be delivered, that entity is null with an error at its index, and the
// entities requested with it are still resolved, whether its resolver takes a
// batch or a single entity.
func TestEntityRequiresError(t *testing.T) {
	defaultRequires := entityresolvergenerated.NewExecutableSchema(
		entityresolvergenerated.Config{Resolvers: &entityresolver.Resolver{}})
	perEntity := perentitygenerated.NewExecutableSchema(
		perentitygenerated.Config{Resolvers: &perentityexplicitrequires.Resolver{}})

	for _, tc := range []struct {
		name     string
		schema   graphql.ExecutableSchema
		typeName string
		required string
		good     any
		bad      any // fails to unmarshal, or makes Populate<Entity>Requires fail
	}{
		{"single default", defaultRequires, "PlanetRequires", "diameter", 12, map[string]any{"bad": true}},
		{"default", defaultRequires, "MultiHelloRequires", "key1", "a", map[string]any{"bad": true}},
		{"explicit per entity", perEntity, "MultiPlanet", "diameter", 12, 1.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := handler.New(tc.schema)
			srv.AddTransport(transport.POST{})

			representation := func(name string, required any) map[string]any {
				return map[string]any{
					"__typename": tc.typeName,
					"name":       name,
					tc.required:  required,
				}
			}
			resp, err := client.New(srv).RawPost(
				entityQuery([]string{tc.typeName + " {name, " + tc.required + "}"}),
				client.Var("representations", []map[string]any{
					representation("first", tc.good),
					representation("bad", tc.bad),
					representation("last", tc.good),
				}),
			)
			require.NoError(t, err)

			var errs []struct{ Path []any }
			require.NoError(t, json.Unmarshal(resp.Errors, &errs), string(resp.Errors))
			require.Len(t, errs, 1, string(resp.Errors))
			require.Equal(t, []any{"_entities", float64(1)}, errs[0].Path)

			got, err := json.Marshal(resp.Data)
			require.NoError(t, err)
			want, err := json.Marshal(map[string]any{"_entities": []any{
				map[string]any{"name": "first", tc.required: tc.good},
				nil,
				map[string]any{"name": "last", tc.required: tc.good},
			}})
			require.NoError(t, err)
			require.JSONEq(t, string(want), string(got))
		})
	}
}
