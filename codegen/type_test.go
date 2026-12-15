package codegen

import (
	"go/types"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

func TestBuildTypes(t *testing.T) {
	pkg := types.NewPackage("example.com/app", "app")
	user := types.NewNamed(types.NewTypeName(0, pkg, "User", nil), types.Typ[types.String], nil)
	userAlias := types.NewAlias(types.NewTypeName(0, pkg, "Person", nil), user)
	intMap := types.NewMap(types.Typ[types.String], types.Typ[types.Int])
	boolMap := types.NewMap(types.Typ[types.String], types.Typ[types.Bool])

	ref := func(def string, gql *ast.Type, goType types.Type) *config.TypeReference {
		return &config.TypeReference{
			Definition: &ast.Definition{Name: def, Kind: ast.Scalar},
			GQL:        gql,
			GO:         goType,
		}
	}

	cases := map[string]struct {
		refs    []*config.TypeReference
		keys    int
		errorIs string
	}{
		"same reference twice": {
			refs: []*config.TypeReference{
				ref("User", ast.NonNullNamedType("User", nil), user),
				ref("User", ast.NonNullNamedType("User", nil), user),
			},
			keys: 1,
		},
		"alias and its target": {
			refs: []*config.TypeReference{
				ref("User", ast.NonNullNamedType("User", nil), user),
				ref("User", ast.NonNullNamedType("User", nil), userAlias),
			},
			keys: 1,
		},
		"slice adds its element": {
			refs: []*config.TypeReference{
				ref(
					"User",
					ast.NonNullListType(ast.NonNullNamedType("User", nil), nil),
					types.NewSlice(user),
				),
			},
			keys: 2,
		},
		"different Go types under one key": {
			refs: []*config.TypeReference{
				ref("Map", ast.NonNullNamedType("Map", nil), intMap),
				ref("Map", ast.NonNullNamedType("Map", nil), boolMap),
			},
			errorIs: "Map! is bound to Go types map[string]int and map[string]bool",
		},
		"different GraphQL types under one key": {
			refs: []*config.TypeReference{
				ref("User", ast.NonNullListType(ast.NonNullNamedType("User", nil), nil), user),
				ref(
					"User",
					ast.NonNullListType(
						ast.NonNullListType(ast.NonNullNamedType("User", nil), nil),
						nil,
					),
					user,
				),
			},
			errorIs: "non-unique key",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			b := &builder{Binder: &config.Binder{References: tc.refs}}
			got, err := b.buildTypes()
			if tc.errorIs != "" {
				require.ErrorContains(t, err, tc.errorIs)
				return
			}
			require.NoError(t, err)
			require.Len(t, got, tc.keys)
		})
	}
}
