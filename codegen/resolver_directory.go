package codegen

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
	"github.com/99designs/gqlgen/internal/code"
)

// importableDirectory matches the directory names that the go command accepts in an import path.
var importableDirectory = regexp.MustCompile(`^[\w.~+-]+$`)

// ResolverDirectory is a schema directory whose resolvers package_per_directory generates into a
// package of their own. It holds every name that the generated code uses for the directory, so
// that exec, the resolver packages and the server that connects them agree.
type ResolverDirectory struct {
	// Name is the directory below the schema root, for example "todo".
	Name string
	// Field is the field of the exec package's Resolvers struct that holds the directory's
	// resolver, for example "Todo".
	Field string
	// Package, Dir and ImportPath describe the package below the exec package that declares the
	// resolver interfaces of the directory.
	Package    string
	Dir        string
	ImportPath string
	// ResolverDir and ResolverImportPath describe the package below the resolver package that
	// implements them.
	ResolverDir        string
	ResolverImportPath string
}

// linkResolverDirectories returns the schema directories that have resolver fields, sorted by
// name. It modifies the objects: each of those fields gets its directory in Field.Directory. It
// returns nil if package_per_directory is off.
func linkResolverDirectories(cfg *config.Config, objects Objects) ([]*ResolverDirectory, error) {
	if !cfg.Resolver.PackagePerDirectory {
		return nil, nil
	}
	execPath := cfg.Exec.ImportPath()
	rootPath := cfg.Resolver.ImportPath()
	byName := map[string]*ResolverDirectory{}
	for _, o := range objects {
		for _, f := range o.Fields {
			if !f.IsResolver || f.Position == nil || f.Position.Src == nil {
				continue
			}
			name := cfg.SchemaDirectory(f.Position.Src.Name)
			if name == "" {
				continue
			}
			for _, importPath := range []string{execPath, rootPath} {
				if usesPackage(o, f, importPath) {
					return nil, fmt.Errorf(
						"package_per_directory cannot generate %s.%s into a package for %s, "+
							"because it uses a type of %s, which would import that package. "+
							"Move the type to another package",
						o.Name, f.Name, name, importPath,
					)
				}
			}
			if byName[name] == nil {
				byName[name] = newResolverDirectory(cfg, name, execPath, rootPath)
			}
			f.Directory = byName[name]
		}
	}

	dirs := slices.SortedFunc(maps.Values(byName), func(a, b *ResolverDirectory) int {
		return strings.Compare(a.Name, b.Name)
	})
	if err := checkResolverDirectories(cfg, dirs); err != nil {
		return nil, err
	}
	return dirs, nil
}

func newResolverDirectory(cfg *config.Config, name, execPath, rootPath string) *ResolverDirectory {
	pkg := code.SanitizePackageName(name)
	return &ResolverDirectory{
		Name:               name,
		Field:              templates.ToGo(pkg),
		Package:            pkg,
		Dir:                filepath.Join(cfg.Exec.Dir(), name),
		ImportPath:         path.Join(execPath, name),
		ResolverDir:        filepath.Join(cfg.Resolver.Dir(), name),
		ResolverImportPath: path.Join(rootPath, name),
	}
}

// checkResolverDirectories returns an error for a directory whose name cannot be a package or a
// field, or whose packages would be in the place of another package.
func checkResolverDirectories(cfg *config.Config, dirs []*ResolverDirectory) error {
	taken := map[string]string{
		cfg.Exec.ImportPath():     "the exec package",
		cfg.Resolver.ImportPath(): "the resolver package",
	}
	if cfg.Model.IsDefined() {
		taken[cfg.Model.ImportPath()] = "the model package"
	}
	if cfg.Federation.IsDefined() {
		taken[cfg.Federation.ImportPath()] = "the federation package"
	}
	fields := map[string]string{}
	for _, dir := range dirs {
		if !token.IsIdentifier(dir.Package) || !token.IsExported(dir.Field) ||
			types.Universe.Lookup(dir.Package) != nil || dir.Package == "main" ||
			dir.Package == "init" || !importableDirectory.MatchString(dir.Name) {
			return fmt.Errorf(
				"package_per_directory cannot use %q as a package name for the schema directory %s, "+
					"rename the directory",
				dir.Package,
				dir.Name,
			)
		}
		if other, isTaken := fields[dir.Field]; isTaken {
			return fmt.Errorf(
				"package_per_directory needs a different name for the schema directory %s or %s, "+
					"both become Resolvers.%s",
				other, dir.Name, dir.Field,
			)
		}
		fields[dir.Field] = dir.Name
		for _, importPath := range []string{dir.ImportPath, dir.ResolverImportPath} {
			if other, isTaken := taken[importPath]; isTaken {
				return fmt.Errorf(
					"package_per_directory cannot generate the schema directory %s into %s, "+
						"because that is %s",
					dir.Name, importPath, other,
				)
			}
			taken[importPath] = "the package of the schema directory " + dir.Name
		}
	}
	return nil
}

// usesPackage reports whether the signature of the resolver has a type from the package.
func usesPackage(o *Object, f *Field, importPath string) bool {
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
	inline := GetInlineArgsMetadata(o.Name, f.Name)
	return isUsed || inline != nil && strings.Contains(inline.GoType, importPath+".")
}

// SchemaDirectory returns the schema directory whose package has the resolver of the field, or ""
// if the resolver is in the root resolver package.
func (f *Field) SchemaDirectory() string {
	if f.Directory == nil {
		return ""
	}
	return f.Directory.Name
}

// ResolverGetter returns the expression that gets the resolver of the field's object from the
// exec package's resolvers, for example "User()", or "Todo.User()" for a field in a directory.
func (f *Field) ResolverGetter() string {
	getter := templates.UcFirst(f.Object.Name) + "()"
	if f.Directory == nil {
		return getter
	}
	return f.Directory.Field + "." + getter
}

// HasResolversIn reports whether the object has a resolver field in the schema directory, or in
// the root resolver package for "".
func (o *Object) HasResolversIn(schemaDirectory string) bool {
	return slices.ContainsFunc(o.Fields, func(f *Field) bool {
		return f.IsResolver && f.SchemaDirectory() == schemaDirectory
	})
}

// ResolversType returns the type that holds the resolvers in the exec package: the ResolverRoot
// interface, or the Resolvers struct when package_per_directory has directories.
func (d *Data) ResolversType() string {
	if len(d.ResolverDirectories) == 0 {
		return "ResolverRoot"
	}
	return "Resolvers"
}
