package api

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/config"
)

// newPackagePerDirectoryProject makes the working directory a module with all its resolvers in one
// package and package_per_directory on.
func newPackagePerDirectoryProject(t *testing.T) {
	t.Helper()
	repo, err := filepath.Abs("..")
	require.NoError(t, err)
	goMod, err := os.ReadFile(filepath.Join(repo, "go.mod"))
	require.NoError(t, err)
	goSum, err := os.ReadFile(filepath.Join(repo, "go.sum"))
	require.NoError(t, err)

	root := t.TempDir()
	require.NoError(t, os.CopyFS(root, os.DirFS("testdata/package_per_directory")))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte(
		strings.Replace(
			string(goMod),
			"module github.com/99designs/gqlgen",
			"module example.com/app",
			1,
		)+
			"\nrequire github.com/99designs/gqlgen v0.0.0\n"+
			"\nreplace github.com/99designs/gqlgen => "+filepath.ToSlash(
			repo,
		)+"\n",
	), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.sum"), goSum, 0o644))
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Chdir(root)
}

// TestGeneratePackagePerDirectory turns package_per_directory on in a project that has all its
// resolvers in one package, and then renames a schema directory. The server has to give the same
// answer after each step.
func TestGeneratePackagePerDirectory(t *testing.T) {
	const want = `{"users":[` +
		`{"name":"ANN","todos":[{"text":"ann-1","owner":{"name":"ANN"}}]},` +
		`{"name":"BOB","todos":[{"text":"bob-1","owner":{"name":"BOB"}}]}],"version":"v1"}`

	newPackagePerDirectoryProject(t)

	generateAndQuery := func(t *testing.T) {
		t.Helper()
		cfg, err := config.LoadConfigFromDefaultLocations()
		require.NoError(t, err)
		require.NoError(t, Generate(cfg))
		got, err := exec.Command("go", "run", ".").CombinedOutput()
		require.NoError(t, err, string(got))
		require.JSONEq(t, want, string(got))
	}

	generateAndQuery(t)
	require.NoFileExists(t, "graph/todo.resolvers.go", "all of its code moved to graph/todo")
	left, err := os.ReadFile("graph/user.resolvers.go")
	require.NoError(t, err)
	require.Contains(t, string(left), "userCache struct{ hits int }", "user code must stay")
	require.Contains(t, string(left), "started = stdtime.Now()", "user code must stay")
	require.NotContains(t, string(left), "userResolver")
	moved, err := os.ReadFile("graph/user/user.resolvers.go")
	require.NoError(t, err)
	require.Contains(t, string(moved), "// Users lists everybody.")

	deps, err := exec.Command("go", "list", "-deps", "./graph/user", "./graph/todo").
		CombinedOutput()
	require.NoError(t, err, string(deps))
	require.NotContains(t, string(deps), "example.com/app/graph/generated")

	require.NoError(t, os.Rename("graph/schema/todo", "graph/schema/go-tasks"))
	require.NoError(t, os.Mkdir("graph/go-tasks", 0o755))
	require.NoError(t, os.WriteFile("graph/go-tasks/doc.go", []byte("package tasks\n"), 0o644))
	generateAndQuery(t)
	require.NoFileExists(t, "graph/todo/todo.resolvers.go")

	require.NoError(t, os.Rename("graph/schema/go-tasks", "graph/schema/tasks"))
	generateAndQuery(t)
	require.NoFileExists(t, "graph/go-tasks/todo.resolvers.go")
}

// TestGeneratePackagePerDirectoryKeepsHelpers has helper methods with the names of GraphQL types that
// the directory package does not resolve.
func TestGeneratePackagePerDirectoryKeepsHelpers(t *testing.T) {
	newPackagePerDirectoryProject(t)
	generate := func() error {
		cfg, err := config.LoadConfigFromDefaultLocations()
		require.NoError(t, err)
		return Generate(cfg)
	}
	appendTo := func(filename, content string) {
		old, err := os.ReadFile(filename)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filename, append(old, content...), 0o644))
	}
	require.NoError(t, generate())

	appendTo("graph/user/resolver.go", `
// Todo is a helper.
func (r *Resolver) Todo() string { return "x" }
`)
	require.NoError(t, os.WriteFile("graph/todo/helpers.go", []byte(`package todo

// Query is a helper.
func (r *Resolver) Query() string { return "x" }
`), 0o644))
	want := map[string]string{}
	for _, filename := range []string{"graph/user/resolver.go", "graph/todo/helpers.go"} {
		content, err := os.ReadFile(filename)
		require.NoError(t, err)
		want[filename] = string(content)
	}
	requireHelpers := func() {
		t.Helper()
		for filename, content := range want {
			got, err := os.ReadFile(filename)
			require.NoError(t, err)
			require.Equal(t, content, string(got))
		}
	}
	require.NoError(t, generate())
	requireHelpers()

	appendTo("graph/schema/user/user.graphqls", `
extend type Todo {
  note: String! @goField(forceResolver: true)
}
`)
	for range 2 {
		require.ErrorContains(t, generate(), "Resolver.Todo already declared")
		requireHelpers()
	}
}

func TestGenerateAfterPackagePerDirectoryIsTurnedOff(t *testing.T) {
	newPackagePerDirectoryProject(t)
	cfg, err := config.LoadConfigFromDefaultLocations()
	require.NoError(t, err)
	require.NoError(t, Generate(cfg))

	cfg, err = config.LoadConfigFromDefaultLocations()
	require.NoError(t, err)
	cfg.Resolver.PackagePerDirectory = false
	require.ErrorContains(t, Generate(cfg), "generate does not move resolvers back")
	require.NoFileExists(t, "graph/todo.resolvers.go", "generate must stop before it writes")

	require.NoError(t, os.Remove("graph/directory_resolvers.go"))
	resolver, err := os.ReadFile("graph/resolver.go")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile("graph/resolver.go", []byte(
		strings.Replace(string(resolver), "DirectoryResolvers", "", 1),
	), 0o644))
	cfg, err = config.LoadConfigFromDefaultLocations()
	require.NoError(t, err)
	cfg.Resolver.PackagePerDirectory = false
	require.NoError(t, Generate(cfg))
	require.FileExists(t, "graph/todo.resolvers.go")
}

func TestGeneratePackagePerDirectoryRefusesToMove(t *testing.T) {
	tests := map[string]struct {
		filename     string
		replacements []string
		wantErr      string
	}{
		"import with a name that the template needs": {
			"graph/todo.resolvers.go",
			[]string{`str "strings"`, `time "strings"`, "str.Cut", "time.Cut"},
			"both time and strings as time",
		},
		"import with a second name": {
			"graph/todo.resolvers.go",
			[]string{`"fmt"`, `print "fmt"`, "fmt.Sprintf", "print.Sprintf"},
			"fmt as both fmt and print",
		},
		"dot import": {
			"graph/todo.resolvers.go",
			[]string{`str "strings"`, `. "strings"`, "str.Cut", "Cut"},
			"has a dot import",
		},
		"cgo": {
			"graph/todo.resolvers.go",
			[]string{"import (", "import \"C\"\n\nimport ("},
			"uses cgo",
		},
		"build constraint": {
			"graph/todo.resolvers.go",
			[]string{"package graph", "//go:build !never\n\npackage graph"},
			"has a build constraint",
		},
		"syntax error": {
			"graph/todo.resolvers.go",
			[]string{"import (", "import"},
			"todo.resolvers.go",
		},
		"type from the root resolver package": {
			"graph/schema/user/user.graphqls",
			[]string{"type User {", `directive @goModel(model: String) on OBJECT

type Local @goModel(model: "example.com/app/graph.Resolver") {
  id: Int!
}

extend type Query {
  locals: [Local!]!
}

type User {`},
			"uses a type of the root resolver package",
		},
		"file with the name of the generated file": {
			"graph/directory_resolvers.go",
			[]string{"", "package graph\n"},
			"move the code that is in it now",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			newPackagePerDirectoryProject(t)
			old, err := os.ReadFile(tt.filename)
			if !errors.Is(err, fs.ErrNotExist) {
				require.NoError(t, err)
			}
			edited := strings.NewReplacer(tt.replacements...).Replace(string(old))
			require.NoError(t, os.WriteFile(tt.filename, []byte(edited), 0o644))

			cfg, err := config.LoadConfigFromDefaultLocations()
			require.NoError(t, err)
			require.ErrorContains(t, Generate(cfg), tt.wantErr)

			got, err := os.ReadFile(tt.filename)
			require.NoError(t, err)
			require.Equal(t, edited, string(got))
			require.NoDirExists(t, "graph/todo")
			require.NoDirExists(t, "graph/user")
		})
	}
}
