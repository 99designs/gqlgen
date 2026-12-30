package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestGenerateReportsLostImport runs the real command, because main discards the log.
func TestGenerateReportsLostImport(t *testing.T) {
	const dir = "testdata/lost_import"
	require.NoError(t, os.MkdirAll(dir, 0o755))
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	generate := func() string {
		cmd := exec.Command("go", "run", "github.com/99designs/gqlgen", "generate")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return string(out)
	}
	const config = `schema: ["*.graphqls"]
exec: {filename: generated.go, package: graph}
model: {filename: models_gen.go, package: graph}
skip_mod_tidy: true
resolver: {layout: follow-schema, dir: ., package: graph`

	write("old.graphqls", `type Query { kept: String! }`)
	write("new.graphqls", `extend type Query { added: String! moved: String! }`)
	write("old.resolvers.go", `package graph

import (
	"context"
	random "math/rand"
)

func (r *queryResolver) Kept(ctx context.Context) (string, error)  { return "", nil }
func (r *queryResolver) Moved(ctx context.Context) (string, error) { random.Perm(1); return "", nil }
func (r *Resolver) Query() QueryResolver                           { return &queryResolver{r} }

type queryResolver struct{ *Resolver }
`)
	write("new.resolvers.go", `package graph

import (
	"context"
	random "math/rand/v2"
)

func (r *queryResolver) Added(ctx context.Context) (string, error) { random.Perm(1); return "", nil }
`)

	write("gqlgen.yml", config+", preserve_resolver: true}\n")
	require.NotContains(t, generate(), "resolvergen:", "no resolver moves")

	write("gqlgen.yml", config+"}\n")
	require.Equal(t, 1, strings.Count(generate(), `resolvergen: Query.Moved moved from `+
		`old.resolvers.go to new.resolvers.go, where random is "math/rand/v2" instead of "math/rand"`))
	require.NotContains(t, generate(), "resolvergen:", "it moved in the last run")
}
