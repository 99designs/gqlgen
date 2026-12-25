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

// ImportSection is a part of an import block below a comment line, apart from the other
// imports. The line is there without imports too, so that Git merges what two branches add to
// different sections.
type ImportSection struct {
	Comment string
	Paths   []string
}

// withSections returns the import specs, with those of the paths of the sections in the
// sections at the end.
func (s *Imports) withSections(sections []ImportSection) string {
	if len(sections) == 0 {
		return s.String()
	}
	rest := &Imports{}
	byPath := map[string][]*Import{}
	for _, section := range sections {
		for _, importPath := range section.Paths {
			byPath[importPath] = nil
		}
	}
	for _, imp := range s.imports {
		if _, ok := byPath[imp.Path]; ok {
			byPath[imp.Path] = append(byPath[imp.Path], imp)
		} else {
			rest.imports = append(rest.imports, imp)
		}
	}
	var sb strings.Builder
	sb.WriteString(rest.String() + "\n")
	for _, section := range sections {
		sb.WriteString("\n// " + section.Comment)
		// goimports sorts imports on consecutive lines, and then moves the lines around them:
		// the comment and the empty lines keep each import in its place.
		sep := "\n"
		for _, importPath := range section.Paths {
			for _, imp := range byPath[importPath] {
				sb.WriteString(sep + imp.String())
				sep = "\n\n"
			}
		}
	}
	sb.WriteString("\n")
	return sb.String()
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

	for _, existing := range s.imports {
		if existing.Alias != alias {
			continue
		}
		if existing.Path == path {
			return "", nil
		}
		if alias != "_" && alias != "." {
			return "", errors.New("ambient import collides on an alias")
		}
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
		if imp.Path == importPath && imp.Alias != "_" && imp.Alias != "." {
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
