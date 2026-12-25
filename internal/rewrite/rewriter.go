package rewrite

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/99designs/gqlgen/internal/code"
)

type Rewriter struct {
	pkg    *packages.Package
	files  map[string]string
	copied map[ast.Decl]bool
}

// New parses the Go files of the package in dir. buildTags are the tags
// gqlgen generates with (go_build_tags); files they exclude are invisible to
// the rewriter, so New logs a warning naming them.
func New(dir string, buildTags ...string) (*Rewriter, error) {
	importPath := code.ImportPathForDir(dir)
	if importPath == "" {
		return nil, fmt.Errorf("import path not found for directory: %q", dir)
	}
	var buildFlags []string
	if len(buildTags) > 0 {
		buildFlags = []string{"-tags", strings.Join(buildTags, ",")}
	}
	// The rewriter reads only Syntax and Fset. Requesting NeedTypes would make
	// go/packages run `go list -export -deps`, compiling every uncached
	// dependency of the resolver package. NeedFiles is required: with
	// NeedSyntax alone, go/packages returns no parsed files.
	pkgs, err := packages.Load(&packages.Config{
		Mode:       packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedSyntax,
		BuildFlags: buildFlags,
	}, importPath)
	if err != nil {
		return nil, err
	}
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("package not found for importPath: %s", importPath)
	}

	// Code in an excluded file is never copied, so regenerating would replace
	// any resolvers it implements with stubs.
	var ignored []string
	for _, f := range pkgs[0].IgnoredFiles {
		if strings.HasSuffix(f, ".go") {
			ignored = append(ignored, filepath.Base(f))
		}
	}
	if len(ignored) > 0 {
		log.Printf("warning: %s: build constraints exclude %s; "+
			"resolvers implemented there will not be preserved "+
			"(set go_build_tags to include them)",
			importPath, strings.Join(ignored, ", "))
	}

	return &Rewriter{
		pkg:    pkgs[0],
		files:  map[string]string{},
		copied: map[ast.Decl]bool{},
	}, nil
}

func (r *Rewriter) getSource(start, end token.Pos) string {
	startPos := r.pkg.Fset.Position(start)
	endPos := r.pkg.Fset.Position(end)

	if startPos.Filename != endPos.Filename {
		panic("cant get source spanning multiple files")
	}

	file := r.getFile(startPos.Filename)
	return file[startPos.Offset:endPos.Offset]
}

func (r *Rewriter) getFile(filename string) string {
	if _, ok := r.files[filename]; !ok {
		b, err := os.ReadFile(filename)
		if err != nil {
			panic(fmt.Errorf("unable to load file, already exists: %w", err))
		}

		r.files[filename] = string(b)
	}

	return r.files[filename]
}

func (r *Rewriter) GetPrevDecl(structname, methodname string) *ast.FuncDecl {
	for _, f := range r.pkg.Syntax {
		for _, d := range f.Decls {
			d, isFunc := d.(*ast.FuncDecl)
			if !isFunc {
				continue
			}
			if d.Name.Name != methodname {
				continue
			}
			if d.Recv == nil || len(d.Recv.List) == 0 {
				continue
			}
			recv := d.Recv.List[0].Type
			if star, isStar := recv.(*ast.StarExpr); isStar {
				recv = star.X
			}
			ident, ok := recv.(*ast.Ident)
			if !ok {
				continue
			}
			if ident.Name != structname {
				continue
			}
			r.copied[d] = true
			return d
		}
	}
	return nil
}

// PreserveSignature keeps a resolver's line breaks only while its signature
// still matches the schema. An empty file set lets gofmt ignore the old layout.
func (r *Rewriter) PreserveSignature(ft *ast.FuncType, generated string) string {
	params := ft.Params
	if r.pkg.Fset.Position(params.Opening).Line == r.pkg.Fset.Position(params.Closing).Line {
		return generated
	}

	var flat bytes.Buffer
	err := format.Node(&flat, token.NewFileSet(), ft)
	if err != nil || flat.String() != "func"+generated {
		return generated
	}
	return r.getSource(params.Opening, ft.End())
}

func (r *Rewriter) GetMethodComment(structname, methodname string) string {
	d := r.GetPrevDecl(structname, methodname)
	if d != nil && d.Doc != nil {
		comments := make([]string, len(d.Doc.List))

		for i := range d.Doc.List {
			c := d.Doc.List[i].Text

			switch c[1] {
			case '/':
				//-style comment (no newline at the end)
				c = c[2:]
			case '*':
				/*-style comment */
				c = c[2 : len(c)-2]
			}

			comments[i] = c
		}

		return strings.Join(comments, "\n")
	}

	return ""
}

func (r *Rewriter) GetMethodBody(structname, methodname string) string {
	d := r.GetPrevDecl(structname, methodname)
	if d != nil {
		return r.getSource(d.Body.Pos()+1, d.Body.End()-1)
	}
	return ""
}

func (r *Rewriter) MarkStructCopied(name string) {
	for _, f := range r.pkg.Syntax {
		for _, d := range f.Decls {
			d, isGen := d.(*ast.GenDecl)
			if !isGen {
				continue
			}
			if d.Tok != token.TYPE || len(d.Specs) == 0 {
				continue
			}

			spec, isTypeSpec := d.Specs[0].(*ast.TypeSpec)
			if !isTypeSpec {
				continue
			}

			if spec.Name.Name != name {
				continue
			}

			r.copied[d] = true
		}
	}
}

func (r *Rewriter) ExistingImports(filename string) []Import {
	filename, err := filepath.Abs(filename)
	if err != nil {
		panic(err)
	}
	for _, f := range r.pkg.Syntax {
		pos := r.pkg.Fset.Position(f.Pos())

		if filename != pos.Filename {
			continue
		}

		var imps []Import
		for _, i := range f.Imports {
			name := ""
			if i.Name != nil {
				name = i.Name.Name
			}
			path, err := strconv.Unquote(i.Path.Value)
			if err != nil {
				panic(err)
			}
			imps = append(imps, Import{name, path})
		}
		return imps
	}
	return nil
}

// SortedImports returns a copy of imports with the package's own name before its aliases, and with
// an alias that equals the package name cleared. The first name of a package is used, so the order
// can't depend on the formatting of the file.
func SortedImports(imports []Import, pkgs *code.Packages) []Import {
	sorted := slices.Clone(imports)
	for i, imp := range sorted {
		if imp.Alias != "" && imp.Alias == pkgs.NameForPackage(imp.ImportPath) {
			sorted[i].Alias = ""
		}
	}
	slices.SortFunc(sorted, func(a, b Import) int {
		return cmp.Or(cmp.Compare(a.ImportPath, b.ImportPath), cmp.Compare(a.Alias, b.Alias))
	})
	return sorted
}

// BodyImports returns the imports that the body of fn refers to and the file that fn is in.
func (r *Rewriter) BodyImports(fn *ast.FuncDecl, pkgs *code.Packages) ([]Import, string) {
	used := map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			// Obj is set for a variable or a type of the same name.
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Obj == nil {
				used[pkg.Name] = true
			}
		}
		return true
	})

	filename := r.pkg.Fset.Position(fn.Pos()).Filename
	var imps []Import
	for _, imp := range r.ExistingImports(filename) {
		if imp.Alias == "" {
			imp.Alias = pkgs.NameForPackage(imp.ImportPath)
		}
		if used[imp.Alias] {
			imps = append(imps, imp)
		}
	}
	return imps, filename
}

func (r *Rewriter) RemainingSource(filename string) string {
	filename, err := filepath.Abs(filename)
	if err != nil {
		panic(err)
	}
	for _, f := range r.pkg.Syntax {
		pos := r.pkg.Fset.Position(f.Pos())

		if filename != pos.Filename {
			continue
		}

		var buf bytes.Buffer

		for _, d := range f.Decls {
			if r.copied[d] {
				continue
			}

			if d, isGen := d.(*ast.GenDecl); isGen && d.Tok == token.IMPORT {
				continue
			}

			buf.WriteString(r.getSource(d.Pos(), d.End()))
			buf.WriteString("\n")
		}

		return strings.TrimSpace(buf.String())
	}
	return ""
}

type Import struct {
	Alias      string
	ImportPath string
}
