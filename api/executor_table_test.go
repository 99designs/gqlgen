//go:build gqlgen_table

package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/config"
)

var tableExecLayouts = map[string]config.ExecConfig{
	"single file": {
		Filename: "graph/generated/generated.go",
		Package:  "generated",
	},
	"follow schema": {
		Layout:  config.ExecLayoutFollowSchema,
		DirName: "graph/generated",
		Package: "generated",
	},
}

// generateTable generates the project in the working directory in table mode.
func generateTable(t *testing.T, exe config.ExecConfig) {
	t.Helper()
	cfg, err := config.LoadConfigFromDefaultLocations()
	require.NoError(t, err)
	cfg.Exec = exe
	cfg.Exec.Mode = "table"
	require.NoError(t, cfg.Exec.Check())
	require.NoError(t, Generate(cfg))
}

// TestGeneratePackagePerDirectoryTable checks that table mode calls the resolvers of the
// directory packages in both layouts: those of fields, a batch resolver, and the resolver of an input
// field, which only has to compile, as Generate validates.
func TestGeneratePackagePerDirectoryTable(t *testing.T) {
	for name, exe := range tableExecLayouts {
		t.Run(name, func(t *testing.T) {
			newPackagePerDirectoryProject(t)
			for filename, change := range map[string][2]string{
				"graph/schema/schema.graphqls": {
					"on FIELD_DEFINITION", "on FIELD_DEFINITION | INPUT_FIELD_DEFINITION",
				},
				"graph/schema/user/user.graphqls": {
					"users: [User!]!", "users(filter: UserFilter): [User!]!",
				},
			} {
				old, err := os.ReadFile(filename)
				require.NoError(t, err)
				edited := strings.Replace(string(old), change[0], change[1], 1)
				if strings.Contains(edited, "UserFilter") {
					edited += "\ninput UserFilter {\n  name: String @goField(forceResolver: true)\n}\n"
				}
				require.NoError(t, os.WriteFile(filename, []byte(edited), 0o644))
			}

			generateTable(t, exe)

			got, err := exec.Command("go", "run", ".").CombinedOutput()
			require.NoError(t, err, string(got))
			require.JSONEq(t, `{"users":[`+
				`{"name":"ANN","todos":[{"text":"ann-1","owner":{"name":"ANN"}}]},`+
				`{"name":"BOB","todos":[{"text":"bob-1","owner":{"name":"BOB"}}]}],"version":"v1"}`,
				string(got))
		})
	}
}

// TestMergePackagePerDirectoryTable merges the code generated for two branches that each change
// the schema, as Git does, and compares it with that of the merged schema. The names of new
// directories and files are not in the same slot, see tableSlots in internal/tablecodegen, where
// they would conflict.
func TestMergePackagePerDirectoryTable(t *testing.T) {
	type schema map[string]string // the content of the schema files by their paths
	query := func(name string) string {
		return "extend type Query {\n  " + name + ": String!\n}\n"
	}
	object := func(name string) string {
		return "type " + name + " {\n  name: String! @goField(forceResolver: true)\n}\n"
	}
	const executor = ""
	const shopResolvers = "graph/generated/shop/resolvers.generated.go"
	shop := schema{
		"shop/a.graphqls": object("Cow"),
		"shop/b.graphqls": object("Mouse"),
	}
	tests := map[string]struct {
		base, a, b schema
		files      []string
	}{
		"new directories next to each other by name": {
			a:     schema{"fox/fox.graphqls": query("fox")},
			b:     schema{"hen/hen.graphqls": query("hen")},
			files: []string{executor},
		},
		// gofmt must not align the fields of the other directories with the long name.
		"a new directory with a longer name than the others": {
			a:     schema{"ant/ant.graphqls": query("ant")},
			b:     schema{"organization/organization.graphqls": query("organization")},
			files: []string{executor},
		},
		"new types in two files of a directory": {
			base:  shop,
			a:     schema{"shop/a.graphqls": object("Cow") + object("Fox")},
			b:     schema{"shop/b.graphqls": object("Mouse") + object("Hen")},
			files: []string{executor, shopResolvers},
		},
		"new files in a directory": {
			base:  shop,
			a:     schema{"shop/f.graphqls": object("Fox")},
			b:     schema{"shop/h.graphqls": object("Hen")},
			files: []string{executor, shopResolvers},
		},
		"the first fields of Query in a directory": {
			base:  shop,
			a:     schema{"shop/a.graphqls": object("Cow") + query("cow")},
			b:     schema{"shop/b.graphqls": object("Mouse") + query("mouse")},
			files: []string{executor, shopResolvers},
		},
	}
	for layout, exe := range tableExecLayouts {
		for name, tt := range tests {
			t.Run(layout+"/"+name, func(t *testing.T) {
				wd, err := os.Getwd()
				require.NoError(t, err)
				generate := func(schemas ...schema) (dir string) {
					t.Chdir(wd)
					newPackagePerDirectoryProject(t)
					for _, files := range schemas {
						for name, content := range files {
							path := filepath.Join("graph/schema", name)
							require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
							require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
						}
					}
					generateTable(t, exe)
					dir, err := os.Getwd()
					require.NoError(t, err)
					return dir
				}
				base := generate(tt.base)
				a := generate(tt.base, tt.a)
				b := generate(tt.base, tt.b)
				want := generate(tt.base, tt.a, tt.b)

				for _, file := range tt.files {
					if file == executor {
						file = "graph/generated/generated.go"
						if exe.Layout == config.ExecLayoutFollowSchema {
							file = "graph/generated/root_.generated.go"
						}
					}
					got, err := exec.Command("git", "merge-file", "-p", filepath.Join(a, file),
						filepath.Join(base, file), filepath.Join(b, file)).Output()
					require.NoError(t, err, string(got))
					code, err := os.ReadFile(filepath.Join(want, file))
					require.NoError(t, err)
					require.Equal(t, string(code), string(got))
				}
			})
		}
	}
}

// TestPackagePerDirectoryTableUnchanged checks that a change of a schema directory leaves the
// resolver interfaces of another one as they are, as Go would compile its resolvers again.
func TestPackagePerDirectoryTableUnchanged(t *testing.T) {
	newPackagePerDirectoryProject(t)
	write := func(name, content string) {
		path := filepath.Join("graph/schema", name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	generate := func() string {
		generateTable(t, tableExecLayouts["single file"])
		code, err := os.ReadFile("graph/generated/shop/resolvers.generated.go")
		require.NoError(t, err)
		return string(code)
	}
	write("shop/shop.graphqls", "extend type Query {\n  shop: String!\n}\n")
	want := generate()
	write("fox/fox.graphqls",
		"type Fox {\n  name: String!\n}\n\nextend type Query {\n  fox: Fox!\n}\n")
	require.Equal(t, want, generate())
}
