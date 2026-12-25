package codegen

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
)

//go:embed api!.gotpl internal!.gotpl directives_.gotpl
var rootTemplateFS embed.FS

//go:embed args.gotpl field.gotpl input.gotpl interface.gotpl object.gotpl type.gotpl generated!.gotpl directives_.gotpl
var schemaTemplateFS embed.FS

//go:embed generated!.gotpl resolver_directory.gotpl
var resolverDirectoryTemplateFS embed.FS

//go:embed api!.gotpl internal!.gotpl args.gotpl field.gotpl input.gotpl interface.gotpl object.gotpl type.gotpl generated!.gotpl directives_.gotpl
var singleFileTemplateFS embed.FS

func GenerateCode(data *Data) error {
	if !data.Config.Exec.IsDefined() {
		return errors.New("missing exec config")
	}

	switch data.Config.Exec.Layout {
	case config.ExecLayoutSingleFile:
		return generateSingleFile(data)
	case config.ExecLayoutFollowSchema:
		return generatePerSchema(data)
	}

	return fmt.Errorf("unrecognized exec layout %s", data.Config.Exec.Layout)
}

func generateSingleFile(data *Data) error {
	return templates.Render(templates.Options{
		PackageName:     data.Config.Exec.Package,
		Filename:        data.Config.Exec.Filename,
		Data:            data,
		RegionTags:      true,
		GeneratedHeader: true,
		Packages:        data.Config.Packages,
		TemplateFS:      singleFileTemplateFS,
		PruneOptions:    data.Config.GetPruneOptions(),
	})
}

func generatePerSchema(data *Data) error {
	err := generateRootFile(data)
	if err != nil {
		return err
	}

	builds := map[string]*Data{}

	err = addObjects(data, &builds)
	if err != nil {
		return err
	}

	err = addInputs(data, &builds)
	if err != nil {
		return err
	}

	err = addInterfaces(data, &builds)
	if err != nil {
		return err
	}

	err = addReferencedTypes(data, &builds)
	if err != nil {
		return err
	}

	err = addDirectives(data, &builds)
	if err != nil {
		return err
	}

	for filename, build := range builds {
		if filename == "" {
			continue
		}

		dir := data.Config.Exec.DirName
		path := filepath.Join(dir, filename)

		err = templates.Render(templates.Options{
			PackageName:     data.Config.Exec.Package,
			Filename:        path,
			Data:            build,
			RegionTags:      true,
			GeneratedHeader: true,
			Packages:        data.Config.Packages,
			TemplateFS:      schemaTemplateFS,
			PruneOptions:    data.Config.GetPruneOptions(),
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func filename(p *ast.Position, config *config.Config) string {
	name := "common!"
	if p != nil && p.Src != nil {
		gqlname := filepath.Base(p.Src.Name)
		ext := filepath.Ext(p.Src.Name)
		name = strings.TrimSuffix(gqlname, ext)
	}

	filenameTempl := config.Exec.FilenameTemplate
	if filenameTempl == "" {
		filenameTempl = "{name}.generated.go"
	}

	return strings.ReplaceAll(filenameTempl, "{name}", name)
}

func addBuild(filename string, p *ast.Position, data *Data, builds *map[string]*Data) {
	buildConfig := *data.Config
	if p != nil {
		buildConfig.Sources = []*ast.Source{p.Src}
	}

	(*builds)[filename] = &Data{
		Config:           &buildConfig,
		QueryRoot:        data.QueryRoot,
		MutationRoot:     data.MutationRoot,
		SubscriptionRoot: data.SubscriptionRoot,
		AllDirectives:    data.AllDirectives,
		// Per-schema builds hold only the objects declared in their own file, so the
		// batch-field set has to come from the whole schema. Without this, an interface
		// whose implementors are spread across files would only register batch parents
		// for the implementors that happen to share the interface's file.
		allBatchFieldTypes: data.batchFieldTypes(),
	}
}

// Root file contains top-level definitions that should not be duplicated across the generated
// files for each schema file.
func generateRootFile(data *Data) error {
	dir := data.Config.Exec.DirName
	path := filepath.Join(dir, "root_.generated.go")

	return templates.Render(templates.Options{
		PackageName:     data.Config.Exec.Package,
		Filename:        path,
		Data:            data,
		RegionTags:      false,
		GeneratedHeader: true,
		Packages:        data.Config.Packages,
		TemplateFS:      rootTemplateFS,
		PruneOptions:    data.Config.GetPruneOptions(),
	})
}

func addObjects(data *Data, builds *map[string]*Data) error {
	for _, o := range data.Objects {
		filename := filename(o.Position, data.Config)
		if (*builds)[filename] == nil {
			addBuild(filename, o.Position, data, builds)
		}

		(*builds)[filename].Objects = append((*builds)[filename].Objects, o)
	}
	return nil
}

func addInputs(data *Data, builds *map[string]*Data) error {
	for _, in := range data.Inputs {
		filename := filename(in.Position, data.Config)
		if (*builds)[filename] == nil {
			addBuild(filename, in.Position, data, builds)
		}

		(*builds)[filename].Inputs = append((*builds)[filename].Inputs, in)
	}
	return nil
}

func addInterfaces(data *Data, builds *map[string]*Data) error {
	for k, inf := range data.Interfaces {
		filename := filename(inf.Position, data.Config)
		if (*builds)[filename] == nil {
			addBuild(filename, inf.Position, data, builds)
		}
		build := (*builds)[filename]

		if build.Interfaces == nil {
			build.Interfaces = map[string]*Interface{}
		}
		if build.Interfaces[k] != nil {
			return errors.New("conflicting interface keys")
		}

		build.Interfaces[k] = inf
	}
	return nil
}

// addDirectives ensures a per-schema build exists for every source file that
// declares directives with arguments. Without this, a .graphql file containing
// only directive declarations (no type definitions) would produce no generated
// file, leaving the dir_*_args argument-parsing functions undefined.
//
// No directive data is added to the build struct: Data.Args() calls
// Directives(), which is scoped to the build's Config.Sources, so it
// automatically picks up the right directive args for each per-schema file.
func addDirectives(data *Data, builds *map[string]*Data) error {
	for _, directive := range data.Directives() {
		if len(directive.Args) == 0 {
			continue
		}
		fname := filename(directive.Position, data.Config)
		if (*builds)[fname] == nil {
			addBuild(fname, directive.Position, data, builds)
		}
	}
	return nil
}

func addReferencedTypes(data *Data, builds *map[string]*Data) error {
	for k, rt := range data.ReferencedTypes {
		filename := filename(rt.Definition.Position, data.Config)
		if (*builds)[filename] == nil {
			addBuild(filename, rt.Definition.Position, data, builds)
		}
		build := (*builds)[filename]

		if build.ReferencedTypes == nil {
			build.ReferencedTypes = map[string]*config.TypeReference{}
		}
		if build.ReferencedTypes[k] != nil {
			return errors.New("conflicting referenced type keys")
		}

		build.ReferencedTypes[k] = rt
	}
	return nil
}

// resolverInterfacesFile is the file in the package of a schema directory that declares its
// resolver interfaces.
const resolverInterfacesFile = "resolvers.generated.go"

// GenerateResolverInterfaces writes the package of resolver interfaces for each schema directory
// of package_per_directory, and removes the ones of directories that have no resolvers now. It
// has to run before the plugins, because the resolver packages that resolvergen writes import
// these packages.
func GenerateResolverInterfaces(data *Data) error {
	return GenerateResolverInterfacesWith(
		data,
		func(dir *ResolverDirectory, opts *templates.Options) {
			build := *data
			build.SchemaDirectory = dir.Name
			opts.Data = &build
			opts.TemplateFS = resolverDirectoryTemplateFS
		},
	)
}

// GenerateResolverInterfacesWith is GenerateResolverInterfaces for an executor with templates of
// its own: setTemplate sets the template and the data of the options for a directory.
func GenerateResolverInterfacesWith(
	data *Data,
	setTemplate func(dir *ResolverDirectory, opts *templates.Options),
) error {
	if !data.Config.Resolver.PackagePerDirectory {
		return nil
	}
	current := map[string]bool{}
	for _, dir := range data.ResolverDirectories {
		filename := filepath.Join(dir.Dir, resolverInterfacesFile)
		if err := checkOnlyFile(dir.Dir, resolverInterfacesFile); err != nil {
			return fmt.Errorf(
				"package_per_directory cannot generate the resolver interfaces of the schema "+
					"directory %s: %w",
				dir.Name, err,
			)
		}
		opts := templates.Options{
			PackageName:     dir.Package,
			Filename:        filename,
			GeneratedHeader: true,
			Packages:        data.Config.Packages,
			PruneOptions:    data.Config.GetPruneOptions(),
		}
		setTemplate(dir, &opts)
		if err := templates.Render(opts); err != nil {
			return err
		}
		current[dir.Dir] = true
	}
	return removeStaleResolverInterfaces(data.Config.Exec.Dir(), current)
}

// checkOnlyFile returns an error if the directory has a Go file other than the named one, because
// a generated package would then be mixed with code that gqlgen did not write.
func checkOnlyFile(dir, name string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != name && strings.HasSuffix(entry.Name(), ".go") {
			return fmt.Errorf("%s has %s, which gqlgen did not generate", dir, entry.Name())
		}
	}
	return nil
}

// removeStaleResolverInterfaces removes the generated resolver interfaces in the directories below
// execDir that are not current, and each directory that is empty then.
func removeStaleResolverInterfaces(execDir string, current map[string]bool) error {
	entries, err := os.ReadDir(execDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		dir := filepath.Join(execDir, entry.Name())
		if !entry.IsDir() || current[dir] {
			continue
		}
		filename := filepath.Join(dir, resolverInterfacesFile)
		content, err := os.ReadFile(filename)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !bytes.HasPrefix(content, []byte(templates.GeneratedCodeHeader)) {
			continue
		}
		if err := os.Remove(filename); err != nil {
			return err
		}
		left, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(left) == 0 {
			if err := os.Remove(dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// ExecutorTemplates returns the executor templates for reuse by other generators.
func ExecutorTemplates() fs.FS { return singleFileTemplateFS }
