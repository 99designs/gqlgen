package templates

import (
	"errors"
	"fmt"
	"go/types"
	"path"
	"strconv"
	"strings"
	"unicode"

	"github.com/99designs/gqlgen/internal/code"
)

type Import struct {
	Name  string
	Path  string
	Alias string
}

type Imports struct {
	imports  []*Import
	destDir  string
	packages *code.Packages
}

var AnyType = types.Universe.Lookup("any").Type()

func (i *Import) String() string {
	// An alias equal to the package name never changes what compiles; it only
	// tells readers the name when the path doesn't. Follow goimports, so the
	// output matches what editors produce for the same import.
	if i.Alias == i.Name && i.Alias == assumedPackageName(i.Path) {
		return strconv.Quote(i.Path)
	}

	return i.Alias + " " + strconv.Quote(i.Path)
}

// assumedPackageName returns the package name a reader would guess from
// importPath: the last element, skipping a "vN" major version, without a
// "go-" prefix, and cut at the first character that can't be in an
// identifier. So "example.com/go-foo/v2" and "gopkg.in/yaml.v3" give "foo"
// and "yaml".
//
// It ports golang.org/x/tools/internal/imports.ImportPathToAssumedName,
// which can't be imported from outside x/tools.
func assumedPackageName(importPath string) string {
	base := path.Base(importPath)
	if strings.HasPrefix(base, "v") {
		if _, err := strconv.Atoi(base[1:]); err == nil {
			if dir := path.Dir(importPath); dir != "." {
				base = path.Base(dir)
			}
		}
	}
	base = strings.TrimPrefix(base, "go-")
	if i := strings.IndexFunc(base, notIdentifier); i >= 0 {
		base = base[:i]
	}
	return base
}

// notIdentifier reports whether r can't appear in a Go identifier.
func notIdentifier(r rune) bool {
	return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func (s *Imports) String() string {
	res := ""
	var resSb35 strings.Builder
	for i, imp := range s.imports {
		if i != 0 {
			resSb35.WriteString("\n")
		}
		resSb35.WriteString(imp.String())
	}
	res += resSb35.String()
	return res
}

func (s *Imports) Reserve(path string, aliases ...string) (string, error) {
	if path == "" {
		panic("empty ambient import")
	}

	// if we are referencing our own package we don't need an import
	if code.ImportPathForDir(s.destDir) == path {
		return "", nil
	}

	name := s.packages.NameForPackage(path)
	var alias string
	if len(aliases) != 1 {
		alias = name
	} else {
		alias = aliases[0]
	}

	if existing := s.findByPath(path); existing != nil {
		if existing.Alias == alias {
			return "", nil
		}
		return "", errors.New("ambient import already exists")
	}

	if alias := s.findByAlias(alias); alias != nil {
		return "", errors.New("ambient import collides on an alias")
	}

	s.imports = append(s.imports, &Import{
		Name:  name,
		Path:  path,
		Alias: alias,
	})

	return "", nil
}

func (s *Imports) Lookup(path string) string {
	if path == "" {
		return ""
	}

	path = code.NormalizeVendor(path)

	// if we are referencing our own package we don't need an import
	if code.ImportPathForDir(s.destDir) == path {
		return ""
	}

	if existing := s.findByPath(path); existing != nil {
		return existing.Alias
	}

	imp := &Import{
		Name: s.packages.NameForPackage(path),
		Path: path,
	}
	s.imports = append(s.imports, imp)

	alias := imp.Name
	i := 1
	for s.findByAlias(alias) != nil {
		alias = imp.Name + strconv.Itoa(i)
		i++
		if i > 1000 {
			panic(fmt.Errorf("too many collisions, last attempt was %s", alias))
		}
	}
	imp.Alias = alias

	return imp.Alias
}

func (s *Imports) LookupType(t types.Type) string {
	if iface, ok := types.Unalias(t).(*types.Interface); ok && iface.Empty() {
		t = AnyType
	}
	return types.TypeString(t, func(i *types.Package) string {
		return s.Lookup(i.Path())
	})
}

func (s Imports) findByPath(importPath string) *Import {
	for _, imp := range s.imports {
		if imp.Path == importPath {
			return imp
		}
	}
	return nil
}

func (s Imports) findByAlias(alias string) *Import {
	for _, imp := range s.imports {
		if imp.Alias == alias {
			return imp
		}
	}
	return nil
}
