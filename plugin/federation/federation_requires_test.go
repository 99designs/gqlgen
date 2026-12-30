package federation_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/api"
	"github.com/99designs/gqlgen/codegen/config"
)

// TestExplicitRequiresImportNames generates federation.requires.go when it imports its own package
// named fmt, and a new populator needs the standard one.
func TestExplicitRequiresImportNames(t *testing.T) {
	requiresFile := "testdata/explicitrequires/generated/federation.requires.go"
	original, err := os.ReadFile(requiresFile)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.WriteFile(requiresFile, original, 0o644)) })
	fixture, err := os.ReadFile("testdata/explicitrequires/import_names.requires.go.txt")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(requiresFile, fixture, 0o644))

	cfg, err := config.LoadConfig("testdata/explicitrequires/gqlgen.yml")
	require.NoError(t, err)
	require.NoError(t, api.Generate(cfg))

	b, err := os.ReadFile(requiresFile)
	require.NoError(t, err)
	for _, line := range []string{
		`	fmt1 "fmt"`,
		`	"github.com/99designs/gqlgen/plugin/resolvergen/testdata/import_names/fmt"`,
		`	return fmt.Error("own fmt")`,
		`	panic(fmt1.Errorf("not implemented: PopulatePlanetRequiresRequires"))`,
	} {
		require.Contains(t, string(b), line+"\n")
	}
}
