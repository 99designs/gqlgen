package codegen

import (
	"go/types"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/config"
)

// Node's type switch gets cases for its object types only. Captioned, an
// interface implementing Node, gets none: a Post is matched by its own cases.
// Under an empty Node a *model.Captioned case would not compile (#4442), and
// under a non-empty Node the Go interface model.Captioned does not satisfy it.
// Photo, an object bound to a Go interface, is passed as it is, without a
// pointer case.
func TestInterfaceImplementorsAreObjectTypes(t *testing.T) {
	cases := map[string]struct {
		configFile string
	}{
		"empty Go interface": {
			configFile: "testdata/interfaceimplements/empty_node.yml",
		},
		"non-empty Go interface": {
			configFile: "testdata/interfaceimplements/marked_node.yml",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, err := config.LoadConfig(tc.configFile)
			require.NoError(t, err)
			require.NoError(t, cfg.LoadSchema())
			require.NoError(t, cfg.Init())

			data, err := BuildData(cfg)
			require.NoError(t, err)

			node := data.Interfaces["Node"]
			require.NotNil(t, node)

			// type switch case -> whether the case passes &obj
			takeRef := map[string]bool{}
			for _, impl := range node.Implementors {
				takeRef[types.TypeString(impl.Type, (*types.Package).Name)] = impl.TakeRef
			}
			require.Equal(t, map[string]bool{
				"model.Post":  true,
				"*model.Post": false,
				"model.Photo": false,
			}, takeRef)
		})
	}
}
