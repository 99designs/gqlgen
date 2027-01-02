//go:build !race

// See compile_test.go for why the tests that run the generator do not build with -race.

package tablemode_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/plugin"
)

// schemaFiles is a schema with a file for each kind of definition and extension, alone in it.
// Nothing else uses those of the unused files, for which the functions mode writes no file
// where it needs no code.
var schemaFiles = map[string]string{
	"base.graphql": `directive @mark on SCALAR | OBJECT | INTERFACE | UNION | ENUM | INPUT_OBJECT
type Query {
  t(in: In): T
  s: S
  e: E
  u: U
  i: I
}
type T implements I { id: ID }
type T2 { id: ID }
scalar S
enum E { A }
union U = T
interface I { id: ID }
input In { id: ID }
`,
	"comment.graphql": "# This file declares nothing.\n",

	"unused_scalar.graphql":    "scalar UnusedScalar\n",
	"unused_enum.graphql":      "enum UnusedEnum { A }\n",
	"unused_union.graphql":     "union UnusedUnion = T\n",
	"unused_interface.graphql": "interface UnusedInterface { id: ID }\n",
	"unused_input.graphql":     "input UnusedInput { id: ID }\n",
	"unused_type.graphql":      "type UnusedType { id: ID }\n",

	"directive.graphql":           "directive @plain on FIELD_DEFINITION\n",
	"directive_args.graphql":      "directive @args(e: [E!]!) on FIELD_DEFINITION\n",
	"directive_query.graphql":     "directive @onField(e: [E!]!) on FIELD\n",
	"directive_generator.graphql": "directive @generatorOnly(e: [E!]!) on FIELD_DEFINITION\n",

	"extend_query.graphql":     "extend type Query { more: Int }\n",
	"extend_type.graphql":      "extend type T { more: Int }\n",
	"extend_input.graphql":     "extend input In { more: Int }\n",
	"extend_enum.graphql":      "extend enum E { B }\n",
	"extend_union.graphql":     "extend union U = T2\n",
	"extend_interface.graphql": "extend interface I @mark\n",
	"extend_scalar.graphql":    "extend scalar S @mark\n",
	"extend_no_fields.graphql": "extend type T2 @mark\n",
}

// writeSchemaFiles writes schemaFiles and a config for them to a directory of the module, and
// returns the path of the config.
func writeSchemaFiles(t *testing.T, layout config.ExecLayout) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	//nolint:usetesting // Go loads the generated package from the module.
	dir, err := os.MkdirTemp(wd, "_schema-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })
	for name, content := range schemaFiles {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	configPath := filepath.Join(dir, "gqlgen.yml")
	require.NoError(t, os.WriteFile(configPath, []byte(`schema: ["*.graphql"]
exec:
  layout: `+string(layout)+`
  dir: graph
  filename: graph/generated.go
  package: graph
directives:
  generatorOnly:
    skip_runtime: true
`), 0o600))
	return configPath
}

// TestSchemaFilesCompile type-checks the code of a schema with a file for each kind of
// definition. In the follow-schema layout, table mode writes a file for each schema file,
// whatever it declares: the root file calls a function of the files that declare or extend a
// type, and a file that is not written may be left from an earlier generation.
func TestSchemaFilesCompile(t *testing.T) {
	for _, layout := range []config.ExecLayout{
		config.ExecLayoutFollowSchema, config.ExecLayoutSingleFile,
	} {
		t.Run(string(layout), func(t *testing.T) {
			dir := generateDir(t, writeSchemaFiles(t, layout))
			require.Empty(t, typeErrors(t, dir), "exec mode %s", execMode)
			if execMode != "table" || layout != config.ExecLayoutFollowSchema {
				return
			}
			for _, name := range slices.Sorted(maps.Keys(schemaFiles)) {
				require.FileExists(t,
					filepath.Join(dir, strings.TrimSuffix(name, ".graphql")+".generated.go"))
			}
		})
	}
}

// TestSchemaFilesReplaceEarlierGeneration generates the code over that of the functions mode
// for a config without skip_runtime, which has a function for the arguments of the directive
// that calls an unmarshaler as the functions mode declares it.
func TestSchemaFilesReplaceEarlierGeneration(t *testing.T) {
	configPath := writeSchemaFiles(t, config.ExecLayoutFollowSchema)
	dir, err := generateWith(t, configPath, func(cfg *config.Config, _ *[]plugin.Plugin) {
		cfg.Exec.Mode = "functions"
		cfg.Directives["generatorOnly"] = config.DirectiveConfig{}
	})
	require.NoError(t, err)
	earlier, err := os.ReadFile(filepath.Join(dir, "directive_generator.generated.go"))
	require.NoError(t, err)
	require.Contains(t, string(earlier), "dir_generatorOnly_args")
	require.Empty(t, typeErrors(t, dir), "the earlier generation")

	_, err = generateWith(t, configPath, func(cfg *config.Config, _ *[]plugin.Plugin) {
		cfg.Exec.DirName = dir
		cfg.Model.Filename = filepath.Join(dir, "models-gen.go")
	})
	require.NoError(t, err)
	require.Empty(t, typeErrors(t, dir), "exec mode %s", execMode)
}
