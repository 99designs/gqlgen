package resolvergen

import (
	"cmp"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
	"github.com/99designs/gqlgen/internal/imports"
	"github.com/99designs/gqlgen/internal/rewrite"
)

// resolverPackage is a Go package that resolvers are generated into.
type resolverPackage struct {
	dir      string
	name     string
	rewriter *rewrite.Rewriter
	// directory is the schema directory of the package, or nil for the root package.
	directory *codegen.ResolverDirectory
}

// resolverPackages maps schema files to the packages that hold their resolvers. Without
// package_per_directory that is always the root package.
type resolverPackages struct {
	cfg         *config.Config
	root        *resolverPackage
	byDirectory map[string]*resolverPackage
	all         []*resolverPackage
	// former has the packages of schema directories that had resolvers at the last generate but
	// have none now, for example because the directory has a new name.
	former []*resolverPackage
}

func newResolverPackages(
	cfg *config.Config,
	directories []*codegen.ResolverDirectory,
) (*resolverPackages, error) {
	root := &resolverPackage{dir: cfg.Resolver.Dir(), name: cfg.Resolver.Package}
	p := &resolverPackages{
		cfg:         cfg,
		root:        root,
		byDirectory: map[string]*resolverPackage{},
		all:         []*resolverPackage{root},
	}
	for _, directory := range directories {
		pkg := &resolverPackage{dir: directory.ResolverDir, directory: directory}
		p.byDirectory[directory.Name] = pkg
		p.all = append(p.all, pkg)
	}

	former, err := p.formerPackages()
	if err != nil {
		return nil, err
	}
	if !cfg.Resolver.PackagePerDirectory {
		if len(former) > 0 {
			return nil, fmt.Errorf(
				"package_per_directory is off, but %s still has resolvers of a schema directory, "+
					"and generate does not move resolvers back. See \"Turning it off\" in the docs",
				former[0].dir,
			)
		}
		if err := loadRewriters(p.all, cfg.GoBuildTags); err != nil {
			return nil, err
		}
		return p, nil
	}

	p.former = former
	if err := loadRewriters(p.sources(), cfg.GoBuildTags); err != nil {
		return nil, err
	}
	for _, pkg := range p.sources() {
		if err := pkg.rewriter.SyntaxError(); err != nil {
			return nil, fmt.Errorf("package_per_directory cannot move resolvers: %w", err)
		}
	}
	for _, pkg := range p.all[1:] {
		pkg.name = cmp.Or(pkg.rewriter.PackageName(), pkg.directory.Package)
	}
	return p, nil
}

func loadRewriters(pkgs []*resolverPackage, buildTags []string) error {
	dirs := make([]string, len(pkgs))
	for i, pkg := range pkgs {
		dirs[i] = pkg.dir
	}
	rewriters, err := rewrite.NewAll(dirs, buildTags...)
	if err != nil {
		return err
	}
	for i, pkg := range pkgs {
		pkg.rewriter = rewriters[i]
	}
	return nil
}

// formerPackages returns the packages directly below the root package that import a package of
// resolver interfaces, but are not the package of a current schema directory: the packages of
// directories that were renamed or lost their resolvers, or all of them when package_per_directory
// is off. It reads the imports in the source, so it does not depend on generated files.
func (p *resolverPackages) formerPackages() ([]*resolverPackage, error) {
	interfaces := p.cfg.Exec.ImportPath() + "/"
	current := map[string]bool{filepath.Clean(p.cfg.Exec.Dir()): true}
	for _, pkg := range p.all {
		current[filepath.Clean(pkg.dir)] = true
	}

	entries, err := os.ReadDir(p.root.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var former []*resolverPackage
	for _, entry := range entries {
		dir := filepath.Join(p.root.dir, entry.Name())
		if !entry.IsDir() || current[dir] {
			continue
		}
		importPaths, err := goImports(dir)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(importPaths, func(path string) bool {
			return strings.HasPrefix(path, interfaces)
		}) {
			former = append(former, &resolverPackage{dir: dir})
		}
	}
	return former, nil
}

// goImports returns the import paths of the Go files in the directory. A file whose imports do
// not parse adds the ones before the error: generate does not build that package, and the go
// command reports the error where it does.
func goImports(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var importPaths []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		file, _ := parser.ParseFile(fset, filepath.Join(dir, entry.Name()), nil, parser.ImportsOnly)
		if file == nil {
			continue
		}
		for _, imp := range file.Imports {
			if path, err := strconv.Unquote(imp.Path.Value); err == nil {
				importPaths = append(importPaths, path)
			}
		}
	}
	return importPaths, nil
}

// sources returns every package that can have the current implementation of a resolver.
func (p *resolverPackages) sources() []*resolverPackage {
	return slices.Concat(p.all, p.former)
}

// forField returns the package that holds the resolver of the field.
func (p *resolverPackages) forField(f *codegen.Field) *resolverPackage {
	return p.forDirectory(f.SchemaDirectory())
}

// forSource returns the package that holds the resolvers of the schema source, or nil for a
// schema directory without resolvers.
func (p *resolverPackages) forSource(source string) *resolverPackage {
	if !p.cfg.Resolver.PackagePerDirectory {
		return p.root
	}
	return p.forDirectory(p.cfg.SchemaDirectory(source))
}

func (p *resolverPackages) forDirectory(schemaDirectory string) *resolverPackage {
	if schemaDirectory == "" {
		return p.root
	}
	return p.byDirectory[schemaDirectory]
}

// implementation returns the package that has the implementation of a resolver now, and the file
// that it has to move out of. The package is not the one of the file if the schema was in another
// directory at the last generate, or if package_per_directory was off. movedFrom is empty if there
// is no implementation, or if it is in the file already.
//
// A copy that an interrupted generate left in another package is marked as copied, so that it is
// removed, if it is the same as the implementation; otherwise the user has to choose one.
func (p *resolverPackages) implementation(
	file *File,
	structName, method string,
) (pkg *resolverPackage, movedFrom string, err error) {
	if !p.cfg.Resolver.PackagePerDirectory {
		return file.pkg, "", nil
	}
	var found []*resolverPackage
	for _, pkg := range append([]*resolverPackage{file.pkg}, p.sources()...) {
		if !slices.Contains(found, pkg) && pkg.rewriter.MethodFilename(structName, method) != "" {
			found = append(found, pkg)
		}
	}
	if len(found) == 0 {
		return file.pkg, "", nil
	}
	pkg = found[0]
	for _, other := range found[1:] {
		if other.rewriter.MethodSource(structName, method) !=
			pkg.rewriter.MethodSource(structName, method) {
			return nil, "", fmt.Errorf(
				"package_per_directory found %s.%s in both %s and %s, delete one of them",
				structName, method, pkg.dir, other.dir,
			)
		}
		other.rewriter.GetPrevDecl(structName, method)
	}
	filename := pkg.rewriter.MethodFilename(structName, method)
	if pkg == file.pkg && filepath.Base(filename) == filepath.Base(file.name) {
		return pkg, "", nil
	}
	return pkg, filename, nil
}

// object returns the object as the package declares it. A package of a schema directory
// implements the resolver interface of the directory.
func (pkg *resolverPackage) object(o *codegen.Object) *codegen.Object {
	if pkg.directory == nil {
		return o
	}
	local := *o
	typeName := types.NewTypeName(
		token.NoPos,
		types.NewPackage(pkg.directory.ImportPath, pkg.directory.Package),
		templates.UcFirst(o.Name)+"Resolver",
		nil,
	)
	local.ResolverInterface = types.NewNamed(typeName, nil, nil)
	return &local
}

// withoutMoved returns the new content of each file that resolvers move out of, or "" for a file
// with nothing left. Files that are rendered again are not part of it.
func (p *resolverPackages) withoutMoved(
	isRendered func(filename string) bool,
) (map[string]string, error) {
	contents := map[string]string{}
	for _, pkg := range p.sources() {
		for _, filename := range pkg.rewriter.CopiedFiles() {
			// The go command can spell the directory in another way, for example below a symlink.
			if isRendered(filepath.Join(pkg.dir, filepath.Base(filename))) {
				continue
			}
			src := pkg.rewriter.UncopiedFile(filename)
			if src == "" {
				contents[filename] = ""
				continue
			}
			pruned, err := imports.Prune(
				filename,
				[]byte(src),
				p.cfg.Packages,
				p.cfg.GetPruneOptions(),
			)
			if err != nil {
				return nil, fmt.Errorf("package_per_directory cannot move resolvers: %w", err)
			}
			contents[filename] = string(pruned)
		}
	}
	return contents, nil
}

func writeOrRemove(contents map[string]string) error {
	for filename, content := range contents {
		if content == "" {
			if err := os.Remove(filename); err != nil {
				return err
			}
			continue
		}
		if err := os.WriteFile(filename, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
