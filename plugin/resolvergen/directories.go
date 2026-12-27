package resolvergen

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
	"github.com/99designs/gqlgen/internal/code"
	"github.com/99designs/gqlgen/internal/imports"
	"github.com/99designs/gqlgen/internal/rewrite"
)

const (
	// directoryResolversType is the struct that holds the resolver of each directory package.
	// The root resolver has to embed it.
	directoryResolversType = "DirectoryResolvers"
	directoryResolversFile = "directory_resolvers.go"
)

// importableDirectory matches the directory names that the go command accepts in an import path.
var importableDirectory = regexp.MustCompile(`^[\w.~+-]+$`)

// resolverPackage is a Go package that resolvers are generated into.
type resolverPackage struct {
	dir      string
	name     string
	rewriter *rewrite.Rewriter
	// field is the field of DirectoryResolvers that holds the resolver of this package. It is
	// empty for the root package.
	field string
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
	objects codegen.Objects,
) (*resolverPackages, error) {
	root := &resolverPackage{dir: cfg.Resolver.Dir(), name: cfg.Resolver.Package}
	p := &resolverPackages{
		cfg:         cfg,
		root:        root,
		byDirectory: map[string]*resolverPackage{},
		all:         []*resolverPackage{root},
	}
	if cfg.Resolver.PackagePerDirectory {
		rootPath := code.ImportPathForDir(root.dir)
		for _, o := range objects {
			for _, f := range o.Fields {
				if !f.IsResolver {
					continue
				}
				directory := cfg.SchemaDirectory(f.Position.Src.Name)
				if directory == "" {
					continue
				}
				dir := filepath.Join(root.dir, directory)
				if usesPackage(o, f, rootPath) {
					return nil, fmt.Errorf(
						"package_per_directory cannot generate %s.%s into %s, because it uses a "+
							"type of the root resolver package, which has to import %[3]s. "+
							"Move the type to another package",
						o.Name, f.Name, dir,
					)
				}
				p.byDirectory[directory] = &resolverPackage{dir: dir}
			}
		}
		for _, directory := range slices.Sorted(maps.Keys(p.byDirectory)) {
			p.all = append(p.all, p.byDirectory[directory])
		}
	}

	if err := loadRewriters(p.all, cfg.GoBuildTags); err != nil {
		return nil, err
	}

	filename := filepath.Join(root.dir, directoryResolversFile)
	content, err := os.ReadFile(filename)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	isGenerated := bytes.HasPrefix(content, []byte(templates.GeneratedCodeHeader))
	if !cfg.Resolver.PackagePerDirectory {
		if isGenerated {
			return nil, fmt.Errorf(
				"package_per_directory is off, but %s still calls the directory packages, "+
					"and generate does not move resolvers back. See \"Turning it off\" in the docs",
				filename,
			)
		}
		return p, nil
	}
	if err == nil && !isGenerated {
		return nil, fmt.Errorf(
			"package_per_directory generates %s, move the code that is in it now",
			filename,
		)
	}

	p.former = p.formerPackages()
	if err := loadRewriters(p.former, cfg.GoBuildTags); err != nil {
		return nil, err
	}
	for _, pkg := range p.sources() {
		if err := pkg.rewriter.SyntaxError(); err != nil {
			return nil, fmt.Errorf("package_per_directory cannot move resolvers: %w", err)
		}
	}
	root.rewriter.Ignore(directoryResolversFile)
	resolver := root.rewriter.GetStruct(cfg.Resolver.Type)
	if resolver != nil && !embeds(resolver, directoryResolversType) {
		return nil, fmt.Errorf(
			"package_per_directory needs the generated %[2]s in the root resolver, "+
				"change it to `type %[1]s struct { %[2]s }` in %[3]s",
			cfg.Resolver.Type, directoryResolversType, cfg.Resolver.Filename,
		)
	}
	return p, p.nameDirectoryPackages()
}

// usesPackage reports whether the signature of the resolver has a type from the package.
func usesPackage(o *codegen.Object, f *codegen.Field, importPath string) bool {
	signature := []types.Type{f.TypeReference.GO}
	if !o.Root {
		signature = append(signature, o.Reference())
	}
	for _, arg := range f.Args {
		signature = append(signature, arg.TypeReference.GO)
	}
	isUsed := false
	for _, t := range signature {
		types.TypeString(t, func(pkg *types.Package) string {
			isUsed = isUsed || pkg.Path() == importPath
			return ""
		})
	}
	inline := codegen.GetInlineArgsMetadata(o.Name, f.Name)
	return isUsed || inline != nil && strings.Contains(inline.GoType, importPath+".")
}

func loadRewriters(pkgs []*resolverPackage, buildTags []string) error {
	if len(pkgs) == 0 {
		return nil
	}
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

func embeds(structType *ast.StructType, name string) bool {
	return slices.ContainsFunc(structType.Fields.List, func(f *ast.Field) bool {
		ident, isIdent := f.Type.(*ast.Ident)
		return len(f.Names) == 0 && isIdent && ident.Name == name
	})
}

// formerPackages finds the directory packages of the last generate in the struct that it wrote.
func (p *resolverPackages) formerPackages() []*resolverPackage {
	last := p.root.rewriter.GetStruct(directoryResolversType)
	if last == nil {
		return nil
	}
	packageNames := map[string]bool{}
	for _, field := range last.Fields.List {
		if selector, isSelector := field.Type.(*ast.SelectorExpr); isSelector {
			packageNames[types.ExprString(selector.X)] = true
		}
	}

	rootPath := code.ImportPathForDir(p.root.dir) + "/"
	fileImports := p.root.rewriter.ExistingImports(
		filepath.Join(p.root.dir, directoryResolversFile),
	)
	importPaths := make([]string, len(fileImports))
	for i, imp := range fileImports {
		importPaths[i] = imp.ImportPath
	}
	p.cfg.Packages.LoadAllNames(importPaths...)

	var former []*resolverPackage
	for _, imp := range fileImports {
		directory, isBelowRoot := strings.CutPrefix(imp.ImportPath, rootPath)
		if isBelowRoot && p.byDirectory[directory] == nil && packageNames[p.importName(imp)] {
			former = append(former, &resolverPackage{dir: filepath.Join(p.root.dir, directory)})
		}
	}
	return former
}

// importName returns the name that the file with the import uses for the package.
func (p *resolverPackages) importName(imp rewrite.Import) string {
	return cmp.Or(imp.Alias, p.cfg.Packages.NameForPackage(imp.ImportPath))
}

// sources returns every package that can have the current implementation of a resolver.
func (p *resolverPackages) sources() []*resolverPackage {
	return slices.Concat(p.all, p.former)
}

func (p *resolverPackages) nameDirectoryPackages() error {
	byField := map[string]*resolverPackage{}
	for _, pkg := range p.all[1:] {
		importPath := code.ImportPathForDir(pkg.dir)
		if importPath == p.cfg.Exec.ImportPath() || importPath == p.cfg.Model.ImportPath() {
			return fmt.Errorf(
				"package_per_directory cannot generate resolvers into %s, "+
					"because that is the exec or model package",
				pkg.dir,
			)
		}
		pkg.name = cmp.Or(
			pkg.rewriter.PackageName(),
			code.SanitizePackageName(filepath.Base(pkg.dir)),
		)
		pkg.field = templates.ToGo(pkg.name)
		if !token.IsIdentifier(pkg.name) || !token.IsExported(pkg.field) ||
			types.Universe.Lookup(pkg.name) != nil || pkg.name == "main" || pkg.name == "init" ||
			!importableDirectory.MatchString(filepath.Base(pkg.dir)) {
			return fmt.Errorf(
				"package_per_directory cannot use %q as the package name for the resolvers in %s, "+
					"rename the schema directory",
				pkg.name, pkg.dir,
			)
		}
		if other := byField[pkg.field]; other != nil {
			return fmt.Errorf(
				"package_per_directory needs a different name for %s or %s, both become %s.%s",
				other.dir, pkg.dir, directoryResolversType, pkg.field,
			)
		}
		byField[pkg.field] = pkg
	}
	return nil
}

// isRootSource reports whether the schema source belongs to the root package. Sources of a
// directory without resolvers do not, although there is no package for them.
func (p *resolverPackages) isRootSource(source string) bool {
	return !p.cfg.Resolver.PackagePerDirectory || p.cfg.SchemaDirectory(source) == ""
}

// forSource returns the package that holds the resolvers of the schema source.
func (p *resolverPackages) forSource(source string) *resolverPackage {
	if p.isRootSource(source) {
		return p.root
	}
	return p.byDirectory[p.cfg.SchemaDirectory(source)]
}

// implementation returns the package that has the implementation of a resolver now, and the file
// that it has to move out of. The package is not the one of the file if the schema was in another
// directory at the last generate, or if package_per_directory was off. movedFrom is empty if there
// is no implementation, or if it is in the file already.
func (p *resolverPackages) implementation(
	file *File,
	structName, method string,
) (pkg *resolverPackage, movedFrom string) {
	if !p.cfg.Resolver.PackagePerDirectory {
		return file.pkg, ""
	}
	for _, pkg := range append([]*resolverPackage{file.pkg}, p.sources()...) {
		filename := pkg.rewriter.MethodFilename(structName, method)
		if filename == "" {
			continue
		}
		if pkg == file.pkg && filepath.Base(filename) == filepath.Base(file.name) {
			return pkg, ""
		}
		return pkg, filename
	}
	return file.pkg, ""
}

// checkMovedImports returns an error if the file needs one name for two packages, or two names for
// one package, after resolvers moved into it. Only one of the imports could stay, so that calls
// would fail or go to the wrong package.
func (p *resolverPackages) checkMovedImports(file *File) error {
	if len(file.movedImports) == 0 {
		return nil
	}
	var fileImports []rewrite.Import
	for _, path := range defaultImports {
		fileImports = append(fileImports, rewrite.Import{ImportPath: path})
	}
	paths := map[string]string{}
	names := map[string]string{}
	for _, imp := range slices.Concat(fileImports, file.imports, file.movedImports) {
		name := p.importName(imp)
		if name == "_" || imp.ImportPath == code.ImportPathForDir(file.pkg.dir) {
			continue
		}
		if path, isUsed := paths[name]; isUsed && path != imp.ImportPath {
			return fmt.Errorf(
				"package_per_directory cannot move resolvers into %s, because it would import "+
					"both %s and %s as %s, change the imports first",
				file.name, path, imp.ImportPath, name,
			)
		}
		if other, isImported := names[imp.ImportPath]; isImported && other != name {
			return fmt.Errorf(
				"package_per_directory cannot move resolvers into %s, because it would import "+
					"%s as both %s and %s, change the imports first",
				file.name, imp.ImportPath, other, name,
			)
		}
		paths[name] = imp.ImportPath
		names[imp.ImportPath] = name
	}
	return nil
}

// localObject returns the object as a directory package declares it. The package implements only
// a part of the resolver interface and must not import the exec package, so its constructor
// returns its own type.
func (pkg *resolverPackage) localObject(o *codegen.Object, structName string) *codegen.Object {
	local := *o
	typeName := types.NewTypeName(
		token.NoPos,
		types.NewPackage(code.ImportPathForDir(pkg.dir), pkg.name),
		structName,
		nil,
	)
	local.ResolverInterface = types.NewPointer(types.NewNamed(typeName, nil, nil))
	return &local
}

// forward returns the root resolver that calls the resolver in the directory package.
func (p *resolverPackages) forward(
	pkg *resolverPackage,
	o *codegen.Object,
	f *codegen.Field,
) *Resolver {
	root := p.cfg.Resolver.Type
	if p.cfg.Resolver.OmitResolverEmbedding {
		root = "r"
	}
	return &Resolver{
		Object: o,
		Field:  f,
		ImplementationRender: func(string, *codegen.Field) string {
			signature := f.ShortResolverDeclaration()
			if f.IsBatch() {
				signature = f.ShortBatchResolverDeclaration()
			}
			return fmt.Sprintf("return r.%s.%s.%s.%s().%s(%s)",
				root, directoryResolversType, pkg.field,
				templates.UcFirst(o.Name), f.GoFieldName, strings.Join(paramNames(signature), ", "),
			)
		},
	}
}

func paramNames(signature string) []string {
	expr, err := parser.ParseExpr("func" + signature)
	if err != nil {
		panic(fmt.Errorf("resolver signature %q is not valid Go: %w", signature, err))
	}
	var names []string
	for _, param := range expr.(*ast.FuncType).Params.List {
		for _, name := range param.Names {
			names = append(names, name.Name)
		}
	}
	return names
}

// withoutMoved returns the new content of each file that resolvers move out of, or "" for a file
// with nothing left. Files that are generated again are not part of it.
func (p *resolverPackages) withoutMoved(
	isGenerated func(filename string) bool,
) (map[string]string, error) {
	contents := map[string]string{}
	for _, pkg := range p.sources() {
		for _, filename := range pkg.rewriter.CopiedFiles() {
			// The go command can spell the directory in another way, for example below a symlink.
			if isGenerated(filepath.Join(pkg.dir, filepath.Base(filename))) {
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

// generateRoot renders the file that connects the root package to the directory packages.
func (p *resolverPackages) generateRoot(file *File) error {
	importPaths := make([]string, 0, len(p.byDirectory))
	for _, pkg := range p.all[1:] {
		importPaths = append(importPaths, code.ImportPathForDir(pkg.dir))
	}
	p.cfg.Packages.LoadAllNames(importPaths...)

	return templates.Render(templates.Options{
		PackageName:     p.root.name,
		GeneratedHeader: true,
		Filename:        file.name,
		Data: &directoryResolversBuild{
			ResolverBuild: &ResolverBuild{
				File:                  file,
				PackageName:           p.root.name,
				ResolverType:          p.cfg.Resolver.Type,
				OmitTemplateComment:   true,
				OmitResolverEmbedding: p.cfg.Resolver.OmitResolverEmbedding,
			},
			packages: p.all[1:],
		},
		Packages:     p.cfg.Packages,
		Template:     resolverTemplate + "\n{{ .DirectoryResolvers }}",
		PruneOptions: p.cfg.GetPruneOptions(),
	})
}

type directoryResolversBuild struct {
	*ResolverBuild
	packages []*resolverPackage
}

// DirectoryResolvers renders the struct that the root resolver embeds. It holds values, so that
// a new schema directory works without a change in the code that creates the root resolver.
func (b *directoryResolversBuild) DirectoryResolvers() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "// %s holds the resolver of each schema directory.\n", directoryResolversType)
	fmt.Fprintf(&sb, "type %s struct {\n", directoryResolversType)
	for _, pkg := range b.packages {
		alias := templates.CurrentImports.Lookup(code.ImportPathForDir(pkg.dir))
		fmt.Fprintf(&sb, "\t%s %s.%s\n", pkg.field, alias, b.ResolverType)
	}
	sb.WriteString("}")
	return sb.String()
}
