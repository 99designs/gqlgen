package api

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
	"golang.org/x/tools/imports"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/internal/code"
	"github.com/99designs/gqlgen/plugin"
	"github.com/99designs/gqlgen/plugin/federation"
	"github.com/99designs/gqlgen/plugin/modelgen"
	"github.com/99designs/gqlgen/plugin/resolvergen"
)

var errTableDisabled = errors.New(
	"exec.mode: table requires gqlgen built with -tags gqlgen_table; run go run -tags gqlgen_table github.com/99designs/gqlgen",
)

// federationLinkPrefix starts the url that links a schema to the federation spec, followed by
// its version, e.g. https://specs.apollo.dev/federation/v2.7.
const federationLinkPrefix = "https://specs.apollo.dev/federation/v"

// federationVersion returns 2 if one of the sources links to federation 2 or later, and 1
// otherwise. It returns an error if a source is not valid GraphQL.
//
// The sources are parsed rather than searched as text, so that a url in a comment, a
// description or another directive's argument is not mistaken for a link. Per the link spec
// (https://specs.apollo.dev/link/v1.0), @link is only valid on the schema.
func federationVersion(sources []*ast.Source) (int, error) {
	for _, source := range sources {
		doc, err := parser.ParseSchema(source)
		if err != nil {
			return 0, err
		}
		for _, schema := range slices.Concat(doc.Schema, doc.SchemaExtension) {
			for _, link := range schema.Directives.ForNames("link") {
				url := link.Arguments.ForName("url")
				if url == nil ||
					(url.Value.Kind != ast.StringValue && url.Value.Kind != ast.BlockValue) {
					continue
				}
				if major, ok := federationMajorVersion(url.Value.Raw); ok && major >= 2 {
					return 2, nil
				}
			}
		}
	}
	return 1, nil
}

// federationMajorVersion returns the major version of the federation spec that url links to,
// or false if url does not link to it.
func federationMajorVersion(url string) (int, bool) {
	version, ok := strings.CutPrefix(url, federationLinkPrefix)
	if !ok {
		return 0, false
	}
	majorText, _, _ := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorText)
	if err != nil {
		return 0, false
	}
	return major, true
}

// Generate generates GraphQL code based on the provided config.
func Generate(cfg *config.Config, option ...Option) error {
	return generate(cfg, nil, option...)
}

// GenerateIncremental generates code only for schemas affected by changes.
// changedSchemas should contain paths to schema files that have changed
// (e.g., from git diff). If empty, performs full generation.
// Use verbose to enable detailed logging of what's being regenerated.
func GenerateIncremental(
	cfg *config.Config,
	changedSchemas []string,
	verbose bool,
	option ...Option,
) error {
	return generate(cfg, &codegen.IncrementalOptions{
		ChangedSchemas: changedSchemas,
		Verbose:        verbose,
	}, option...)
}

// generate is the shared implementation for both Generate and GenerateIncremental.
// If incrementalOpts is nil, performs full generation. Otherwise, uses incremental generation.
func generate(
	cfg *config.Config,
	incrementalOpts *codegen.IncrementalOptions,
	option ...Option,
) error {
	plugins := []plugin.Plugin{}
	if cfg.Model.IsDefined() {
		plugins = append(plugins, modelgen.New())
	}
	plugins = append(plugins, resolvergen.New())
	if cfg.Federation.IsDefined() {
		if cfg.Federation.Version == 0 { // default to using the user's choice of version, but if unset, try to sort out which federation version to use
			version, err := federationVersion(cfg.Sources)
			if err != nil {
				return fmt.Errorf("failed to determine the federation version: %w", err)
			}
			cfg.Federation.Version = version
		}
		federationPlugin, err := federation.New(cfg.Federation.Version, cfg)
		if err != nil {
			return fmt.Errorf("failed to construct the Federation plugin: %w", err)
		}
		plugins = append([]plugin.Plugin{federationPlugin}, plugins...)
	}

	for _, o := range option {
		o(cfg, &plugins)
	}

	if err := cfg.Exec.CheckMode(); err != nil {
		return err
	}
	if cfg.Exec.Mode == "table" && !tableEnabled {
		return errTableDisabled
	}
	_ = syscall.Unlink(cfg.Exec.Filename)
	if cfg.Model.IsDefined() {
		_ = syscall.Unlink(cfg.Model.Filename)
	}

	// Options select the executor before loading packages. Plugins must not
	// change the selection after the output files have been removed.
	mode := cfg.Exec.Mode
	if cfg.LocalPrefix != "" {
		imports.LocalPrefix = cfg.LocalPrefix
	}

	for _, p := range plugins {
		//nolint:staticcheck // for backwards compatibility only
		if inj, ok := p.(plugin.EarlySourceInjector); ok {
			if s := inj.InjectSourceEarly(); s != nil {
				cfg.Sources = append(cfg.Sources, s)
			}
		}
		if inj, ok := p.(plugin.EarlySourcesInjector); ok {
			s, err := inj.InjectSourcesEarly()
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name(), err)
			}
			cfg.Sources = append(cfg.Sources, s...)
		}
	}

	if err := cfg.LoadSchema(); err != nil {
		return fmt.Errorf("failed to load schema: %w", err)
	}

	for _, p := range plugins {
		if inj, ok := p.(plugin.LateSourceInjector); ok {
			if s := inj.InjectSourceLate(cfg.Schema); s != nil {
				cfg.Sources = append(cfg.Sources, s)
			}
		}
		if inj, ok := p.(plugin.LateSourcesInjector); ok {
			s, err := inj.InjectSourcesLate(cfg.Schema)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name(), err)
			}
			cfg.Sources = append(cfg.Sources, s...)
		}
	}

	// LoadSchema again now we have everything
	if err := cfg.LoadSchema(); err != nil {
		return fmt.Errorf("failed to load schema: %w", err)
	}

	codegen.ClearInlineArgsMetadata()
	if err := codegen.ExpandInlineArguments(cfg.Schema); err != nil {
		return fmt.Errorf("failed to expand inline arguments: %w", err)
	}

	if err := cfg.Init(); err != nil {
		return fmt.Errorf("generating core failed: %w", err)
	}

	for _, p := range plugins {
		if mut, ok := p.(plugin.SchemaMutator); ok {
			err := mut.MutateSchema(cfg.Schema)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name(), err)
			}
		}
	}

	for _, p := range plugins {
		if mut, ok := p.(plugin.ConfigMutator); ok {
			err := mut.MutateConfig(cfg)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name(), err)
			}
		}
	}

	if cfg.Exec.Mode != mode {
		return fmt.Errorf(
			"a plugin changed exec.mode from %q to %q after executor selection",
			mode,
			cfg.Exec.Mode,
		)
	}

	// Merge again now that the generated models have been injected into the typemap
	dataPlugins := make([]any, len(plugins))
	for index := range plugins {
		dataPlugins[index] = plugins[index]
	}
	data, err := codegen.BuildData(cfg, dataPlugins...)
	if err != nil {
		return fmt.Errorf("merging type systems failed: %w", err)
	}
	executor, err := prepareExecutor(data)
	if err != nil {
		return fmt.Errorf("preparing the executor failed: %w", err)
	}

	// The resolver packages that plugins write import the packages of resolver interfaces.
	if err = executor.resolverInterfaces(); err != nil {
		return fmt.Errorf("generating resolver interfaces failed: %w", err)
	}

	for _, p := range plugins {
		if mut, ok := p.(plugin.CodeGenerator); ok {
			err := mut.GenerateCode(data)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name(), err)
			}
		}
	}

	if err = executor.code(incrementalOpts); err != nil {
		return fmt.Errorf("generating core failed: %w", err)
	}

	if !cfg.SkipModTidy {
		if err = cfg.Packages.ModTidy(); err != nil {
			return fmt.Errorf("tidy failed: %w", err)
		}
	}
	if !cfg.SkipValidation {
		if err := validate(cfg, data.ResolverDirectories); err != nil {
			return fmt.Errorf("validation failed: %w", err)
		}
	}

	return nil
}

// validate compiles every package that generate wrote (exec, model and resolver) with the
// configured go_build_tags, so that output which does not build fails generation.
//
// Each package is named by its import path rather than matched by a "..." pattern. The go
// command skips testdata directories when it expands an import path pattern, and refuses a
// file path pattern outside the main module, but it builds a named package wherever the module
// graph puts it: beneath testdata, or in a replaced, nested or go.work module. Import paths are
// slash separated on every OS, so no file system path reaches the go command, and go build is
// the only thing that evaluates build constraints.
//
// Packages beneath the output directories are not built: they are not gqlgen's output.
func validate(cfg *config.Config, resolverDirectories []*codegen.ResolverDirectory) error {
	dirs := []string{cfg.Exec.Dir()}
	if cfg.Model.IsDefined() {
		dirs = append(dirs, cfg.Model.Dir())
	}
	if cfg.Resolver.IsDefined() {
		dirs = append(dirs, cfg.Resolver.Dir())
	}
	// The root resolver package does not import the packages of schema directories.
	for _, dir := range resolverDirectories {
		dirs = append(dirs, dir.ResolverDir)
	}
	roots := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		importPath := code.ImportPathForDir(dir)
		// go build treats "" as the working directory, so it would build the wrong package.
		if importPath == "" {
			return fmt.Errorf("%s is in neither a Go module nor GOPATH", dir)
		}
		roots = append(roots, importPath)
	}

	// Use go build for validation instead of packages.Load with NeedTypes.
	// go build benefits from incremental compilation - only changed files
	// are recompiled. Since we use content-based file writing, unchanged
	// generated files keep their mtime, so go build skips them.
	//
	// FastValidation uses -gcflags="-N -l" to disable compiler
	// optimizations, making cold cache validation ~2x faster.
	return code.ValidateWithBuild(cfg.GetFastValidation(), cfg.GoBuildTags, roots...)
}

// executor generates the code that executes the schema.
type executor struct {
	// resolverInterfaces writes the packages of resolver interfaces of package_per_directory.
	resolverInterfaces func() error
	// code writes the executor, after the plugins generated their code: incrementally when it
	// is given the options of the incremental generation.
	code func(*codegen.IncrementalOptions) error
}

// prepareExecutor returns the executor of the configured mode for data.
func prepareExecutor(data *codegen.Data) (*executor, error) {
	if data.Config.Exec.Mode == "table" {
		return prepareTableExecutor(data)
	}
	return &executor{
		resolverInterfaces: func() error { return codegen.GenerateResolverInterfaces(data) },
		code: func(incrementalOpts *codegen.IncrementalOptions) error {
			if incrementalOpts != nil {
				return codegen.GenerateCodeIncremental(data, *incrementalOpts)
			}
			return codegen.GenerateCode(data)
		},
	}, nil
}
