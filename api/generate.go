package api

import (
	"fmt"
	"regexp"
	"syscall"

	"github.com/vektah/gqlparser/v2/ast"
	"golang.org/x/tools/imports"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/internal/code"
	"github.com/99designs/gqlgen/plugin"
	"github.com/99designs/gqlgen/plugin/federation"
	"github.com/99designs/gqlgen/plugin/modelgen"
	"github.com/99designs/gqlgen/plugin/resolvergen"
)

// federationLinkRegex grabs the major version from the link to the federation spec, which can be one
// of several @link directives, e.g. @link(url: "https://specs.apollo.dev/federation/v2.7")
var federationLinkRegex = regexp.MustCompile(
	`url\s*:\s*"https://specs\.apollo\.dev/federation/v(\d+)`,
)

// federationVersion returns 2 if one of the sources links to federation v2, and 1 otherwise.
func federationVersion(sources []*ast.Source) int {
	for _, source := range sources {
		matches := federationLinkRegex.FindStringSubmatch(source.Input)
		if matches != nil && matches[1] == "2" {
			return 2
		}
	}
	return 1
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
	_ = syscall.Unlink(cfg.Exec.Filename)
	if cfg.Model.IsDefined() {
		_ = syscall.Unlink(cfg.Model.Filename)
	}

	plugins := []plugin.Plugin{}
	if cfg.Model.IsDefined() {
		plugins = append(plugins, modelgen.New())
	}
	plugins = append(plugins, resolvergen.New())
	if cfg.Federation.IsDefined() {
		if cfg.Federation.Version == 0 { // default to using the user's choice of version, but if unset, try to sort out which federation version to use
			cfg.Federation.Version = federationVersion(cfg.Sources)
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

	// Merge again now that the generated models have been injected into the typemap
	dataPlugins := make([]any, len(plugins))
	for index := range plugins {
		dataPlugins[index] = plugins[index]
	}
	data, err := codegen.BuildData(cfg, dataPlugins...)
	if err != nil {
		return fmt.Errorf("merging type systems failed: %w", err)
	}

	for _, p := range plugins {
		if mut, ok := p.(plugin.CodeGenerator); ok {
			err := mut.GenerateCode(data)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name(), err)
			}
		}
	}

	// Use incremental generation if options provided, otherwise full generation
	if incrementalOpts != nil {
		if err = codegen.GenerateCodeIncremental(data, *incrementalOpts); err != nil {
			return fmt.Errorf("generating core failed: %w", err)
		}
	} else {
		if err = codegen.GenerateCode(data); err != nil {
			return fmt.Errorf("generating core failed: %w", err)
		}
	}

	if !cfg.SkipModTidy {
		if err = cfg.Packages.ModTidy(); err != nil {
			return fmt.Errorf("tidy failed: %w", err)
		}
	}
	if !cfg.SkipValidation {
		if err := validate(cfg); err != nil {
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
func validate(cfg *config.Config) error {
	dirs := []string{cfg.Exec.Dir()}
	if cfg.Model.IsDefined() {
		dirs = append(dirs, cfg.Model.Dir())
	}
	if cfg.Resolver.IsDefined() {
		dirs = append(dirs, cfg.Resolver.Dir())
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
