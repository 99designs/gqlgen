package codegen

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

func TestNeedsVariableCoercion(t *testing.T) {
	t.Run("builtin types only", func(t *testing.T) {
		data := buildDataFromSchema(t, `
			type Query {
				hello(name: String, n: Int, f: Float, b: Boolean, id: ID): String
			}
		`, nil)
		require.False(t, data.NeedsVariableCoercion())
	})

	t.Run("custom scalar", func(t *testing.T) {
		data := buildDataFromSchema(t, `
			scalar Time
			type Query { now: Time }
		`, nil)
		require.True(t, data.NeedsVariableCoercion())
	})

	t.Run("input with UnmarshalGQL", func(t *testing.T) {
		data := buildDataFromSchema(t, `
			input Coordinates { lat: Float!, lng: Float! }
			type Query { locate(at: Coordinates!): Boolean }
		`, config.TypeMap{
			"Coordinates": {
				Model: config.StringList{
					"github.com/99designs/gqlgen/codegen/testserver/execbehavior.Coordinates",
				},
			},
		})
		require.True(t, data.NeedsVariableCoercion())
	})

	t.Run("Int bound to int32", func(t *testing.T) {
		data := buildDataFromSchema(t, `
			type Query { n(x: Int): Int }
		`, config.TypeMap{
			"Int": {
				Model: config.StringList{"github.com/99designs/gqlgen/graphql.Int32"},
			},
		})
		require.True(t, data.NeedsVariableCoercion())
	})

	t.Run("Int with custom unmarshal function", func(t *testing.T) {
		data := buildDataFromSchema(t, `
			type Query { n(x: Int): Int }
		`, config.TypeMap{
			"Int": {
				Model: config.StringList{
					"github.com/99designs/gqlgen/codegen/testdata/variablecoercion.MarshalStrictInt",
				},
			},
		})
		require.True(t, data.NeedsVariableCoercion())
	})

	t.Run("generated enums only", func(t *testing.T) {
		cfg, err := config.LoadConfig("testserver/benchmark/gqlgen.yml")
		require.NoError(t, err)
		require.NoError(t, cfg.LoadSchema())
		require.NoError(t, cfg.Init())
		data, err := BuildData(cfg)
		require.NoError(t, err)
		require.False(t, data.NeedsVariableCoercion())
	})

	t.Run("enum bound to custom UnmarshalGQL", func(t *testing.T) {
		data := buildDataFromSchema(t, `
			enum Status { OK }
			type Query { hello(s: Status): String }
		`, config.TypeMap{
			"Status": {
				Model: config.StringList{
					"github.com/99designs/gqlgen/codegen/testserver/execbehavior.ProbeEnum",
				},
			},
		})
		require.True(t, data.NeedsVariableCoercion())
	})

	t.Run("handwritten enum in the model package", func(t *testing.T) {
		cfg := config.DefaultConfig()
		cfg.Model.Filename = "testdata/variablecoercion/models.go"
		cfg.Model.Package = "variablecoercion"
		cfg.Sources = []*ast.Source{{Name: "schema.graphql", Input: `
			enum Status { OK }
			type Query { hello(s: Status): String }
		`}}
		cfg.Models["Status"] = config.TypeMapEntry{
			Model: config.StringList{
				"github.com/99designs/gqlgen/codegen/testdata/variablecoercion.Status",
			},
		}
		require.NoError(t, cfg.Init())
		data, err := BuildData(cfg)
		require.NoError(t, err)
		require.True(t, data.NeedsVariableCoercion())
	})
}

func buildDataFromSchema(t *testing.T, schema string, models config.TypeMap) *Data {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Sources = []*ast.Source{{Name: "schema.graphql", Input: schema}}
	maps.Copy(cfg.Models, models)
	require.NoError(t, cfg.Init())
	data, err := BuildData(cfg)
	require.NoError(t, err)
	return data
}
