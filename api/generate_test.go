package api

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/plugin"
)

func cleanup(workDir string) {
	_ = os.Remove(filepath.Join(workDir, "server.go"))
	_ = os.Remove(filepath.Join(workDir, "graph", "generated.go"))
	_ = os.Remove(filepath.Join(workDir, "graph", "resolver.go"))
	_ = os.Remove(filepath.Join(workDir, "graph", "federation.go"))
	_ = os.Remove(filepath.Join(workDir, "graph", "schema.resolvers.go"))
	_ = os.Remove(filepath.Join(workDir, "graph", "model", "models_gen.go"))
	// follow-schema layout emits one exec file per schema file instead of a single one.
	// Deliberately narrow: a *.resolvers.go glob would delete committed fixture files.
	matches, _ := filepath.Glob(filepath.Join(workDir, "graph", "*.generated.go"))
	for _, f := range matches {
		_ = os.Remove(f)
	}
}

func TestGenerate(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	tests := []struct {
		name    string
		workDir string
		// wantExec maps a snippet to the exact number of times it must appear in the
		// generated exec file. Generate compiles its own output (see
		// TestGenerateValidatesOutput), so these only pin down details that would
		// compile either way — in particular that a type registers its batch parents
		// exactly once, not once per enclosing list.
		wantExec map[string]int
		// execFile overrides which generated file wantExec is checked against, relative
		// to workDir. Needed for follow-schema, which has no single exec filename.
		execFile string
	}{
		{
			name:    "default",
			workDir: filepath.Join(wd, "testdata", "default"),
		},
		{
			name:    "federation2",
			workDir: filepath.Join(wd, "testdata", "federation2"),
		},
		{
			name:    "worker_limit",
			workDir: filepath.Join(wd, "testdata", "workerlimit"),
		},
		{
			// resolver.batch applies to every eligible type, so both schema types must
			// still register parents. Guards against the per-type filter over-filtering.
			name:    "batchresolver_global",
			workDir: filepath.Join(wd, "testdata", "batchresolver_global"),
			wantExec: map[string]int{
				// User.posts is the schema's only batch resolver, so User is the only
				// type that needs parents registered.
				`graphql.WithBatchParents(ctx, "User", v, nil)`: 1,
				// Post is marshaled as a list but resolves nothing through a batch
				// resolver, so it must not register.
				`graphql.WithBatchParents(ctx, "Post", v, nil)`: 0,
				// TypeSupportsBatchResolver rejects any type prefixed "__", so even a
				// global resolver.batch leaves introspection unbatched. Registering
				// parents for it was always dead work.
				`graphql.WithBatchParentValues(ctx, "__Directive", v)`: 0,
			},
		},
		{
			// omit_slice_element_pointers makes User.posts a []model.Post, so the
			// batch parents for Post must be normalised to []*model.Post. Without
			// that, the generated type assertion fails at runtime and every parent
			// silently falls back to a single-parent resolver call.
			name:    "batchresolver_value_slices",
			workDir: filepath.Join(wd, "testdata", "batchresolver_valueslices"),
			wantExec: map[string]int{
				`graphql.WithBatchParentValues(ctx, "Post", v)`: 1,
				// Only types that actually have a batch field register parents. The
				// introspection types never do unless resolver.batch is set globally,
				// so they must not pay for Post's batch resolver.
				`graphql.WithBatchParentValues(ctx, "__Directive", v)`: 0,
				`graphql.WithBatchParentValues(ctx, "__Type", v)`:      0,
			},
		},
		{
			// Cat is declared in a different schema file from the Animal interface, so
			// under follow-schema the Data instance rendering Animal's marshaler holds
			// only Dog. Both implementors must still be collected: dropping Cat is
			// silent, turning its batch resolver back into an N+1.
			name:     "batchresolver_follow_schema",
			workDir:  filepath.Join(wd, "testdata", "batchresolver_followschema"),
			execFile: filepath.Join("graph", "a_animal.generated.go"),
			wantExec: map[string]int{
				`graphql.WithBatchParents(ctx, "Dog", batchItemsDog, batchIdxMapDog)`: 1,
				`graphql.WithBatchParents(ctx, "Cat", batchItemsCat, batchIdxMapCat)`: 1,
			},
		},
		{
			// Only the innermost list registers batch parents. Before the guard on
			// nested lists this failed to compile for the interface case, and
			// registered a [][]Thing under "Thing" for the object case.
			name:    "batchresolver_nested_list",
			workDir: filepath.Join(wd, "testdata", "batchresolver_nestedlist"),
			wantExec: map[string]int{
				`graphql.WithBatchParents(ctx, "Thing", v, nil)`:                      1,
				`graphql.WithBatchParents(ctx, "Dog", batchItemsDog, batchIdxMapDog)`: 1,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(func() {
				cleanup(tt.workDir)
				t.Chdir(wd)
			})
			t.Chdir(tt.workDir)
			cfg, err := config.LoadConfigFromDefaultLocations()
			require.NoError(t, err, "failed to load config")
			err = Generate(cfg)
			require.NoError(t, err, "failed to generate code")

			if tt.wantExec == nil {
				return
			}
			execPath := cfg.Exec.Filename
			if tt.execFile != "" {
				execPath = tt.execFile
			}
			exec, err := os.ReadFile(execPath)
			require.NoError(t, err, "failed to read generated exec file")
			for snippet, want := range tt.wantExec {
				require.Equal(t, want, strings.Count(string(exec), snippet),
					"unexpected number of occurrences of %s", snippet)
			}
		})
	}
}

func TestFederationVersion(t *testing.T) {
	const federation = `@link(url: "https://specs.apollo.dev/federation/v2.9", import: ["@key"])`

	tests := []struct {
		name    string
		sources []string
		want    int
	}{
		{"no link", []string{`type Query { a: Int }`}, 1},
		{"federation 2", []string{`extend schema ` + federation}, 2},
		{"url after import", []string{`extend schema @link(import: ["@key"],
			url: "https://specs.apollo.dev/federation/v2.0")`}, 2},
		{"in another source", []string{`type Query { a: Int }`, `extend schema ` + federation}, 2},
		{"link without version after it", []string{`extend schema ` + federation + `
			@link(url: "https://example.com", import: ["@owner"])
			@composeDirective(name: "@owner")`}, 2},
		{"link with other version after it", []string{`extend schema ` + federation + `
			@link(url: "https://example.com/owner/v1.0", import: ["@owner"])
			@composeDirective(name: "@owner")`}, 2},
		{
			"only another link",
			[]string{`extend schema @link(url: "https://example.com/owner/v2.0")`},
			1,
		},
		{
			"federation 1",
			[]string{`extend schema @link(url: "https://specs.apollo.dev/federation/v1.0")`},
			1,
		},
		{
			"newer major version",
			[]string{`extend schema @link(url: "https://specs.apollo.dev/federation/v3.0")`},
			2,
		},
		{
			"unparsable version",
			[]string{`extend schema @link(url: "https://specs.apollo.dev/federation/vX.0")`},
			1,
		},
		{"schema definition", []string{`schema ` + federation + ` { query: Query }
			type Query { a: Int }`}, 2},
		{
			"block string url",
			[]string{`extend schema @link(url: """https://specs.apollo.dev/federation/v2.7""")`},
			2,
		},
		{"federation 1 before federation 2", []string{
			`extend schema @link(url: "https://specs.apollo.dev/federation/v1.0")`,
			`extend schema ` + federation,
		}, 2},
		// Only an @link on the schema links a spec; the sources below merely mention the url.
		{"in a comment", []string{`# extend schema ` + federation + `
			type Query { a: Int }`}, 1},
		{"in a description", []string{`"""
			extend schema ` + federation + `
			"""
			type Query { a: Int }`}, 1},
		{"commented out before the link", []string{`
			# extend schema @link(url: "https://specs.apollo.dev/federation/v1.0")
			extend schema ` + federation}, 2},
		{"url argument of another directive", []string{`
			type Query { a: Int @doc(url: "https://specs.apollo.dev/federation/v2.0") }`}, 1},
		{"link on a type", []string{`type Query ` + federation + ` { a: Int }`}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sources []*ast.Source
			for _, input := range tt.sources {
				sources = append(sources, &ast.Source{Input: input})
			}
			got, err := federationVersion(sources)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestFederationVersionInvalidSchema(t *testing.T) {
	sources := []*ast.Source{
		{Name: "valid.graphql", Input: `type Query { a: Int }`},
		{Name: "invalid.graphql", Input: `extend schema @link(url: `},
	}

	_, err := federationVersion(sources)
	require.ErrorContains(t, err, "invalid.graphql")
}

// TestGenerateValidatesOutput pins the fact that Generate compiles what it generates.
//
// The fixture's package contains a file that deliberately does not compile. Validation
// once built an import-path pattern, whose "..." wildcard skips testdata directories, so
// it matched no packages and reported success without compiling anything — leaving every
// fixture in this directory unchecked. If that regresses, this test fails.
func TestGenerateValidatesOutput(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)

	workDir := filepath.Join(wd, "testdata", "validation_catches_errors")
	t.Cleanup(func() {
		cleanup(workDir)
		t.Chdir(wd)
	})
	t.Chdir(workDir)

	cfg, err := config.LoadConfigFromDefaultLocations()
	require.NoError(t, err, "failed to load config")

	err = Generate(cfg)
	require.Error(t, err, "generation should fail when the generated package does not compile")
	require.Contains(t, err.Error(), "validation failed")
	require.Contains(t, err.Error(), "ThisTypeDoesNotExist")
}

// TestGenerateValidatesWithBuildTags checks that validation builds the packages with the
// go_build_tags they were loaded with: the bound model only exists with the configured tag.
func TestGenerateValidatesWithBuildTags(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)

	workDir := filepath.Join(wd, "testdata", "validation_uses_build_tags")
	t.Cleanup(func() {
		cleanup(workDir)
		t.Chdir(wd)
	})
	t.Chdir(workDir)

	cfg, err := config.LoadConfigFromDefaultLocations()
	require.NoError(t, err, "failed to load config")

	require.NoError(t, Generate(cfg))
}

// TestValidateModules covers output packages wherever the module graph puts them: in the main
// module, in replaced, nested and go.work modules, and beneath testdata, where a "..." pattern
// would match nothing and let validation pass having built nothing.
func TestValidateModules(t *testing.T) {
	const brokenModel = "package model\n\nvar _ ThisTypeDoesNotExist\n"
	const replaceShared = "require example.com/shared v0.0.0\n\n" +
		"replace example.com/shared => ../shared\n"
	const workspace = "go 1.21\n\nuse (\n\t./main\n\t./shared\n)\n"

	tests := []struct {
		name string
		// files are written below a temporary root, on top of a main module in main/ and
		// a second module, example.com/shared, in shared/. Validation runs in main/.
		files map[string]string
		// modelFile is the model filename, relative to main/.
		modelFile string
		// vendor runs go mod vendor in main/ before validation.
		vendor bool
		// tags are the go_build_tags that validation builds with.
		tags []string
		// wantErr is a substring of the expected error, or empty if validation must pass.
		wantErr string
	}{
		{
			name: "replaced module",
			files: map[string]string{
				"main/go.mod":           "module example.com/main\n\ngo 1.21\n\n" + replaceShared,
				"shared/model/model.go": "package model\n",
			},
			modelFile: "../shared/model/models_gen.go",
		},
		{
			// Validation must not pass by building nothing for the other module.
			name: "replaced module does not compile",
			files: map[string]string{
				"main/go.mod":           "module example.com/main\n\ngo 1.21\n\n" + replaceShared,
				"shared/model/model.go": brokenModel,
			},
			modelFile: "../shared/model/models_gen.go",
			wantErr:   "ThisTypeDoesNotExist",
		},
		{
			// An import path pattern would skip testdata and pass having built nothing.
			name: "replaced module testdata does not compile",
			files: map[string]string{
				"main/go.mod":                    "module example.com/main\n\ngo 1.21\n\n" + replaceShared,
				"shared/testdata/model/model.go": brokenModel,
			},
			modelFile: "../shared/testdata/model/models_gen.go",
			wantErr:   "ThisTypeDoesNotExist",
		},
		{
			// Validation builds the packages gqlgen wrote, not user packages beneath them.
			name: "subpackage beneath output is not built",
			files: map[string]string{
				"main/go.mod":                      "module example.com/main\n\ngo 1.21\n\n" + replaceShared,
				"shared/testdata/model/model.go":   "package model\n",
				"shared/testdata/model/sub/sub.go": "package sub\n\nvar _ ThisTypeDoesNotExist\n",
			},
			modelFile: "../shared/testdata/model/models_gen.go",
		},
		{
			// go build must see go_build_tags: the broken file only builds with the tag.
			name: "build tags reach go build",
			files: map[string]string{
				"main/go.mod":                     "module example.com/main\n\ngo 1.21\n\n" + replaceShared,
				"shared/testdata/model/model.go":  "package model\n",
				"shared/testdata/model/tagged.go": "//go:build gqlgen_test\n\n" + brokenModel,
			},
			modelFile: "../shared/testdata/model/models_gen.go",
			tags:      []string{"gqlgen_test"},
			wantErr:   "ThisTypeDoesNotExist",
		},
		{
			// The counterpart of the case above: without the tag the broken file is excluded.
			name: "build tags absent",
			files: map[string]string{
				"main/go.mod":                     "module example.com/main\n\ngo 1.21\n\n" + replaceShared,
				"shared/testdata/model/model.go":  "package model\n",
				"shared/testdata/model/tagged.go": "//go:build gqlgen_test\n\n" + brokenModel,
			},
			modelFile: "../shared/testdata/model/models_gen.go",
		},
		{
			// go mod vendor copies only the packages that the main module imports, so model/sub
			// is missing from vendor/ and building it would fail.
			name: "vendored replaced module",
			files: map[string]string{
				"main/go.mod": "module example.com/main\n\ngo 1.21\n\n" + replaceShared,
				"main/main.go": "package main\n\nimport _ \"example.com/shared/model\"\n\n" +
					"func main() {}\n",
				"shared/model/model.go":   "package model\n",
				"shared/model/sub/sub.go": "package sub\n",
			},
			modelFile: "../shared/model/models_gen.go",
			vendor:    true,
		},
		{
			// A go.mod below the main module starts another module, even though its
			// directory is inside the main module's.
			name: "nested module",
			files: map[string]string{
				"main/go.mod": "module example.com/main\n\ngo 1.21\n\n" +
					"require example.com/nested v0.0.0\n\n" +
					"replace example.com/nested => ./nested\n",
				"main/nested/go.mod":         "module example.com/nested\n\ngo 1.21\n",
				"main/nested/model/model.go": "package model\n",
			},
			modelFile: "nested/model/models_gen.go",
		},
		{
			name: "workspace module",
			files: map[string]string{
				"go.work":               workspace,
				"shared/model/model.go": "package model\n",
			},
			modelFile: "../shared/model/models_gen.go",
		},
		{
			// An import path pattern would skip testdata and pass having built nothing.
			name: "main module testdata does not compile",
			files: map[string]string{
				"main/testdata/model/model.go": brokenModel,
			},
			modelFile: "testdata/model/models_gen.go",
			wantErr:   "ThisTypeDoesNotExist",
		},
		{
			// go build treats an empty import path as the working directory, which would
			// build the wrong package.
			name: "output outside any module",
			files: map[string]string{
				"loose/model/model.go": "package model\n",
			},
			modelFile: "../loose/model/models_gen.go",
			wantErr:   "neither a Go module nor GOPATH",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			files := map[string]string{
				"main/go.mod":         "module example.com/main\n\ngo 1.21\n",
				"main/graph/graph.go": "package graph\n",
				"shared/go.mod":       "module example.com/shared\n\ngo 1.21\n",
			}
			maps.Copy(files, tt.files)
			for name, content := range files {
				path := filepath.Join(root, filepath.FromSlash(name))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
			}
			// Pin workspace mode, so that a go.work above the temporary root cannot leak in.
			// validate runs go build with this process's environment, hence t.Setenv.
			gowork := "off"
			if _, ok := files["go.work"]; ok {
				gowork = filepath.Join(root, "go.work")
			}
			t.Setenv("GOWORK", gowork)
			t.Chdir(filepath.Join(root, "main"))
			if tt.vendor {
				out, err := exec.Command("go", "mod", "vendor").CombinedOutput()
				require.NoError(t, err, string(out))
			}

			cfg := &config.Config{
				Exec: config.ExecConfig{
					Layout:   config.ExecLayoutSingleFile,
					Filename: "graph/generated.go",
				},
				// Config loading makes filenames absolute and slash separated, so on Windows
				// this exercises a drive letter path.
				Model: config.PackageConfig{
					Filename: filepath.ToSlash(
						filepath.Join(root, "main", filepath.FromSlash(tt.modelFile)),
					),
				},
				GoBuildTags: tt.tags,
			}
			err := validate(cfg, nil)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

type testSchemaMutator struct {
	name        string
	shouldError bool
}

func (t *testSchemaMutator) Name() string {
	return t.name
}

func (t *testSchemaMutator) MutateSchema(schema *ast.Schema) error {
	if t.shouldError {
		return errors.New("deliberate schema mutation error")
	}
	schema.Types["TestType"] = &ast.Definition{
		Kind: ast.Object,
		Name: "TestType",
		Fields: ast.FieldList{
			{
				Name: "id",
				Type: ast.NamedType("ID", nil),
			},
		},
	}
	return nil
}

func TestGenerateWithSchemaMutator(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)

	tests := []struct {
		name        string
		mutator     *testSchemaMutator
		shouldError bool
	}{
		{
			name:        "successful schema mutation",
			mutator:     &testSchemaMutator{name: "test-mutator", shouldError: false},
			shouldError: false,
		},
		{
			name:        "failed schema mutation",
			mutator:     &testSchemaMutator{name: "error-mutator", shouldError: true},
			shouldError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir := filepath.Join(wd, "testdata", "default")
			t.Cleanup(func() {
				cleanup(workDir)
				t.Chdir(wd)
			})

			t.Chdir(workDir)

			cfg, err := config.LoadConfigFromDefaultLocations()
			require.NoError(t, err)

			err = Generate(cfg, AddPlugin(tt.mutator))
			if tt.shouldError {
				require.Error(t, err)
				require.Contains(t, err.Error(), "deliberate schema mutation error")
			} else {
				require.NoError(t, err)
				require.Contains(t, cfg.Schema.Types, "TestType")
				require.Equal(t, ast.Object, cfg.Schema.Types["TestType"].Kind)
			}
		})
	}
}

// TestPerformanceOptionsWithAutobind tests that the three working performance
// optimization options (fast_validation, skip_import_grouping, use_buffer_pooling)
// work correctly with autobind and @goModel type mappings.
//
// This test validates that enabling these options doesn't cause:
// 1. Import cycles due to incorrect type detection
// 2. Missing or incorrect type mappings
// 3. Code generation failures
//
// The test scenario mirrors a common production pattern:
// - external package has LocationInfo type (mapped via @goModel)
// - model package (autobind) has Connection type referencing LocationInfo
// - external package imports model package (creating potential cycle)
func TestPerformanceOptionsWithAutobind(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)

	workDir := filepath.Join(wd, "testdata", "perf_options")
	t.Cleanup(func() {
		cleanup(workDir)
		t.Chdir(wd)
	})

	t.Chdir(workDir)

	cfg, err := config.LoadConfigFromDefaultLocations()
	require.NoError(t, err, "failed to load config")

	// Verify all three performance options are enabled
	require.True(t, cfg.GetFastValidation(), "fast_validation should be enabled")
	require.True(t, cfg.GetSkipImportGrouping(), "skip_import_grouping should be enabled")
	require.True(t, cfg.GetUseBufferPooling(), "use_buffer_pooling should be enabled")

	// Generate code with all optimization options enabled
	err = Generate(cfg)
	require.NoError(t, err, "generation failed with performance options enabled")

	// Read the generated models file to verify correctness
	modelsPath := filepath.Join(workDir, "graph", "model", "models_gen.go")
	content, err := os.ReadFile(modelsPath)
	require.NoError(t, err, "failed to read generated models file")

	contentStr := string(content)

	// The generated file should NOT import the external package directly.
	// If it does, it means optimization options broke autobind detection.
	require.NotContains(
		t,
		contentStr,
		`"github.com/99designs/gqlgen/api/testdata/perf_options/external"`,
		"models_gen.go should not import external package - this would cause an import cycle",
	)

	// Verify that Connection and Session types are NOT regenerated
	// (they should be used from the autobind package)
	require.NotContains(t, contentStr, "type Connection struct",
		"Connection should not be regenerated - it's in the autobind package")
	require.NotContains(t, contentStr, "type Session struct",
		"Session should not be regenerated - it's in the autobind package")

	// Verify the generated code includes expected content
	require.Contains(t, contentStr, "package model",
		"generated file should be in model package")
}

// TestPerformanceOptionsIndividually tests each performance option in isolation
// to ensure they don't interfere with correct code generation.
func TestPerformanceOptionsIndividually(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)

	tests := []struct {
		name               string
		fastValidation     bool
		skipImportGrouping bool
		useBufferPooling   bool
	}{
		{
			name:               "fast_validation_only",
			fastValidation:     true,
			skipImportGrouping: false,
			useBufferPooling:   false,
		},
		{
			name:               "skip_import_grouping_only",
			fastValidation:     false,
			skipImportGrouping: true,
			useBufferPooling:   false,
		},
		{
			name:               "use_buffer_pooling_only",
			fastValidation:     false,
			skipImportGrouping: false,
			useBufferPooling:   true,
		},
		{
			name:               "all_options_enabled",
			fastValidation:     true,
			skipImportGrouping: true,
			useBufferPooling:   true,
		},
		{
			name:               "no_options_enabled",
			fastValidation:     false,
			skipImportGrouping: false,
			useBufferPooling:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir := filepath.Join(wd, "testdata", "default")
			t.Cleanup(func() {
				cleanup(workDir)
				t.Chdir(wd)
			})

			t.Chdir(workDir)

			cfg, err := config.LoadConfigFromDefaultLocations()
			require.NoError(t, err, "failed to load config")

			// Override performance options for this test
			cfg.FastValidation = &tt.fastValidation
			cfg.SkipImportGrouping = &tt.skipImportGrouping
			cfg.UseBufferPooling = &tt.useBufferPooling

			// Generate code
			err = Generate(cfg)
			require.NoError(t, err, "generation failed with %s", tt.name)

			// Verify generated file exists and is valid
			modelsPath := filepath.Join(workDir, "graph", "model", "models_gen.go")
			content, err := os.ReadFile(modelsPath)
			require.NoError(t, err, "failed to read generated models file")
			require.Contains(t, string(content), "package model")
		})
	}
}

func TestInvalidExecModePreservesOutput(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{
		{"invalid", "invalid exec.mode"},
		{"table", "go run -tags gqlgen_table"},
	} {
		if tc.mode == "table" && tableEnabled {
			continue
		}
		for _, viaOption := range []bool{false, true} {
			cfg := config.DefaultConfig()
			dir := t.TempDir()
			cfg.Exec.Filename = filepath.Join(dir, "generated.go")
			cfg.Model.Filename = filepath.Join(dir, "models.go")
			outputs := []string{cfg.Exec.Filename, cfg.Model.Filename}
			for _, path := range outputs {
				require.NoError(t, os.WriteFile(path, []byte("existing"), 0o600))
			}
			var opts []Option
			if viaOption {
				opts = append(
					opts,
					func(c *config.Config, _ *[]plugin.Plugin) { c.Exec.Mode = tc.mode },
				)
			} else {
				cfg.Exec.Mode = tc.mode
			}
			require.ErrorContains(t, Generate(cfg, opts...), tc.want)
			for _, path := range outputs {
				b, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, "existing", string(b))
			}
		}
	}
}
