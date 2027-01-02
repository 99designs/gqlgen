package rewrite

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/token"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/99designs/gqlgen/internal/code"
)

// fileNotice starts the comment that resolvergen writes below the package clause.
const fileNotice = "This file will be automatically regenerated based on the schema"

type Rewriter struct {
	pkg    *packages.Package
	files  map[string]string
	copied map[ast.Node]bool
}

// New parses the Go files of the package in dir. buildTags are the tags
// gqlgen generates with (go_build_tags); files they exclude are invisible to
// the rewriter, so New logs a warning naming them.
func New(dir string, buildTags ...string) (*Rewriter, error) {
	rewriters, err := NewAll([]string{dir}, buildTags...)
	if err != nil {
		return nil, err
	}
	return rewriters[0], nil
}

// NewAll is New for several directories. It returns the Rewriters in the same order, and loads all
// packages in one call because every packages.Load starts a go list process.
func NewAll(dirs []string, buildTags ...string) ([]*Rewriter, error) {
	importPaths := make([]string, len(dirs))
	for i, dir := range dirs {
		importPaths[i] = code.ImportPathForDir(dir)
		if importPaths[i] == "" {
			return nil, fmt.Errorf("import path not found for directory: %q", dir)
		}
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
	}, importPaths...)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]*packages.Package, len(pkgs))
	for _, pkg := range pkgs {
		byPath[pkg.PkgPath] = pkg
	}

	rewriters := make([]*Rewriter, len(dirs))
	for i, importPath := range importPaths {
		pkg := byPath[importPath]
		if pkg == nil {
			return nil, fmt.Errorf("package not found for importPath: %s", importPath)
		}
		warnIgnoredFiles(pkg)
		rewriters[i] = &Rewriter{
			pkg:    pkg,
			files:  map[string]string{},
			copied: map[ast.Node]bool{},
		}
	}
	return rewriters, nil
}

func warnIgnoredFiles(pkg *packages.Package) {
	// Code in an excluded file is never copied, so regenerating would replace
	// any resolvers it implements with stubs.
	var ignored []string
	for _, f := range pkg.IgnoredFiles {
		if strings.HasSuffix(f, ".go") {
			ignored = append(ignored, filepath.Base(f))
		}
	}
	if len(ignored) > 0 {
		log.Printf("warning: %s: build constraints exclude %s; "+
			"resolvers implemented there will not be preserved "+
			"(set go_build_tags to include them)",
			pkg.PkgPath, strings.Join(ignored, ", "))
	}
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

// SyntaxError returns the first syntax error in the package, or nil if there is none. The files
// with syntax errors are not complete in the other results of the Rewriter.
func (r *Rewriter) SyntaxError() error {
	for _, err := range r.pkg.Errors {
		if err.Kind == packages.ParseError {
			return err
		}
	}
	return nil
}

// PackageName returns the name of the package, or "" if the directory has no Go files.
func (r *Rewriter) PackageName() string {
	return r.pkg.Name
}

// GetStruct returns the declaration of the struct type, or nil if the package has no such struct.
func (r *Rewriter) GetStruct(name string) *ast.StructType {
	for _, f := range r.pkg.Syntax {
		for _, d := range f.Decls {
			gen, isGen := d.(*ast.GenDecl)
			if !isGen {
				continue
			}
			for _, spec := range gen.Specs {
				if spec, isTypeSpec := spec.(*ast.TypeSpec); isTypeSpec && spec.Name.Name == name {
					structType, _ := spec.Type.(*ast.StructType)
					return structType
				}
			}
		}
	}
	return nil
}

// MethodSource returns the source of the method from its func keyword to its closing brace, or
// "" if the package has no such method. Unlike GetPrevDecl it does not mark the method as copied.
func (r *Rewriter) MethodSource(structname, methodname string) string {
	d := r.findMethod(structname, methodname)
	if d == nil {
		return ""
	}
	return r.getSource(d.Pos(), d.End())
}

// MethodFilename returns the file that declares the method, or "" if the package has no such
// method. Unlike GetPrevDecl it does not mark the method as copied.
func (r *Rewriter) MethodFilename(structname, methodname string) string {
	d := r.findMethod(structname, methodname)
	if d == nil {
		return ""
	}
	return r.pkg.Fset.Position(d.Pos()).Filename
}

func (r *Rewriter) GetPrevDecl(structname, methodname string) *ast.FuncDecl {
	d := r.findMethod(structname, methodname)
	if d != nil {
		r.copied[d] = true
	}
	return d
}

func (r *Rewriter) findMethod(structname, methodname string) *ast.FuncDecl {
	for _, f := range r.pkg.Syntax {
		for _, d := range f.Decls {
			d, isFunc := d.(*ast.FuncDecl)
			if !isFunc {
				continue
			}
			if d.Name.Name != methodname {
				continue
			}
			if receiverName(d) != structname {
				continue
			}
			return d
		}
	}
	return nil
}

// GetMethodSignature returns the parameters and results of the named method
// exactly as written, from the opening parenthesis through the last result,
// including line breaks and comments. It returns "" when no such method exists.
func (r *Rewriter) GetMethodSignature(structname, methodname string) string {
	d := r.GetPrevDecl(structname, methodname)
	if d == nil {
		return ""
	}
	return r.getSource(d.Type.Params.Opening, d.Type.End())
}

// receiverName returns the name of the type that has the method, or "" for a function.
func receiverName(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return ""
	}
	recv := d.Recv.List[0].Type
	if star, isStar := recv.(*ast.StarExpr); isStar {
		recv = star.X
	}
	if ident, isIdent := recv.(*ast.Ident); isIdent {
		return ident.Name
	}
	return ""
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

// RenamedBody returns the body of fn as GetMethodBody does, with each package name in renames
// replaced by its new name where the body qualifies a name with that package.
func (r *Rewriter) RenamedBody(fn *ast.FuncDecl, renames map[string]string) string {
	start := fn.Body.Pos() + 1
	body := r.getSource(start, fn.Body.End()-1)
	base := r.pkg.Fset.Position(start).Offset

	var b strings.Builder
	last := 0
	for _, ref := range packageRefs(fn) {
		name, ok := renames[ref.Name]
		if !ok {
			continue
		}
		at := r.pkg.Fset.Position(ref.Pos()).Offset - base
		b.WriteString(body[last:at])
		b.WriteString(name)
		last = at + len(ref.Name)
	}
	b.WriteString(body[last:])
	return b.String()
}

// Idents returns the name of each identifier in node.
func Idents(node ast.Node) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			names[id.Name] = true
		}
		return true
	})
	return names
}

// PackageIdents returns the name of each identifier in the files of the package.
func (r *Rewriter) PackageIdents() map[string]bool {
	names := map[string]bool{}
	for _, f := range r.pkg.Syntax {
		maps.Copy(names, Idents(f))
	}
	return names
}

func (r *Rewriter) MarkStructCopied(name string) {
	for _, f := range r.pkg.Syntax {
		for _, d := range f.Decls {
			d, isGen := d.(*ast.GenDecl)
			if !isGen {
				continue
			}
			for _, spec := range d.Specs {
				if spec, isTypeSpec := spec.(*ast.TypeSpec); isTypeSpec && spec.Name.Name == name {
					r.copied[spec] = true
				}
			}
		}
	}
}

// MarkConstructorCopied marks the generated method that returns the struct. Another method with
// the same name belongs to the user.
func (r *Rewriter) MarkConstructorCopied(receiver, name, structname string) {
	for _, f := range r.pkg.Syntax {
		for _, d := range f.Decls {
			d, isFunc := d.(*ast.FuncDecl)
			if !isFunc || d.Body == nil || d.Name.Name != name || receiverName(d) != receiver {
				continue
			}
			body := strings.TrimSpace(r.getSource(d.Body.Pos()+1, d.Body.End()-1))
			if body == "return &"+structname+"{r}" {
				r.copied[d] = true
			}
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

// packageRefs returns the identifiers in the body of fn that qualify a name with a package, in the
// order of the source.
func packageRefs(fn *ast.FuncDecl) []*ast.Ident {
	var refs []*ast.Ident
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			// Obj is set for a variable or a type of the same name.
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Obj == nil {
				refs = append(refs, pkg)
			}
		}
		return true
	})
	return refs
}

// BodyImports returns the imports that the body of fn refers to and the file that fn is in.
func (r *Rewriter) BodyImports(fn *ast.FuncDecl, pkgs *code.Packages) ([]Import, string) {
	used := map[string]bool{}
	for _, ref := range packageRefs(fn) {
		used[ref.Name] = true
	}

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
			if d, isGen := d.(*ast.GenDecl); isGen && d.Tok == token.IMPORT {
				continue
			}

			if left := r.getSourceWithout(span{d.Pos(), d.End()}, r.copiedSpans(d)); left != "" {
				buf.WriteString(left)
				buf.WriteString("\n")
			}
		}

		return strings.TrimSpace(buf.String())
	}
	return ""
}

// CheckMovable returns an error if the code in the file cannot move to another file, because it
// depends on a cgo preamble, on a dot import or on a build constraint.
func (r *Rewriter) CheckMovable(filename string) error {
	for _, f := range r.pkg.Syntax {
		if r.pkg.Fset.Position(f.Pos()).Filename != filename {
			continue
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"C"` {
				return fmt.Errorf("%s uses cgo", filename)
			}
			if imp.Name != nil && imp.Name.Name == "." {
				return fmt.Errorf("%s has a dot import", filename)
			}
		}
		for _, group := range f.Comments {
			for _, comment := range group.List {
				if comment.Pos() < f.Package &&
					(constraint.IsGoBuild(comment.Text) || constraint.IsPlusBuild(comment.Text)) {
					return fmt.Errorf("%s has a build constraint", filename)
				}
			}
		}
	}
	return nil
}

// HasUncopiedMethods reports whether the package has a method of the struct that was not copied.
func (r *Rewriter) HasUncopiedMethods(structname string) bool {
	for _, f := range r.pkg.Syntax {
		for _, d := range f.Decls {
			if d, isFunc := d.(*ast.FuncDecl); isFunc && !r.copied[d] &&
				receiverName(d) == structname {
				return true
			}
		}
	}
	return false
}

// CopiedFiles returns the files that declare something that was copied.
func (r *Rewriter) CopiedFiles() []string {
	var filenames []string
	for _, f := range r.pkg.Syntax {
		if slices.ContainsFunc(
			f.Decls,
			func(d ast.Decl) bool { return len(r.copiedSpans(d)) > 0 },
		) {
			filenames = append(filenames, r.pkg.Fset.Position(f.Pos()).Filename)
		}
	}
	return filenames
}

// UncopiedFile returns the source of the file without the declarations that were copied. It
// returns "" if nothing is left that a user wrote: only the package clause, the notice from gqlgen
// and imports that have no effect without other code.
func (r *Rewriter) UncopiedFile(filename string) string {
	for _, f := range r.pkg.Syntax {
		if r.pkg.Fset.Position(f.Pos()).Filename != filename {
			continue
		}
		var copied []span
		hasUserCode := false
		for _, d := range f.Decls {
			if gen, isGen := d.(*ast.GenDecl); isGen && gen.Tok == token.IMPORT {
				hasUserCode = hasUserCode || slices.ContainsFunc(gen.Specs, isBlankImport)
				continue
			}
			spans := r.copiedSpans(d)
			copied = append(copied, spans...)
			left := r.getSourceWithout(span{d.Pos(), d.End()}, spans)
			hasUserCode = hasUserCode || strings.TrimSpace(left) != ""
		}
		for _, group := range f.Comments {
			isCopied := slices.ContainsFunc(copied, func(s span) bool {
				return s.start <= group.Pos() && group.End() <= s.end
			})
			hasUserCode = hasUserCode ||
				!isCopied && !strings.HasPrefix(group.Text(), fileNotice)
		}
		if !hasUserCode {
			return ""
		}
		return r.getSourceWithout(span{f.FileStart, f.FileEnd}, copied)
	}
	return ""
}

func isBlankImport(spec ast.Spec) bool {
	imp, isImport := spec.(*ast.ImportSpec)
	return isImport && imp.Name != nil && imp.Name.Name == "_"
}

type span struct {
	start, end token.Pos
}

// copiedSpans returns the parts of the declaration that were copied, with their doc comments.
// Resolver types are copied one by one, because users add their own types next to them.
func (r *Rewriter) copiedSpans(d ast.Decl) []span {
	withDoc := func(node ast.Node, doc *ast.CommentGroup) span {
		if doc != nil {
			return span{doc.Pos(), node.End()}
		}
		return span{node.Pos(), node.End()}
	}

	switch d := d.(type) {
	case *ast.FuncDecl:
		if r.copied[d] {
			return []span{withDoc(d, d.Doc)}
		}
	case *ast.GenDecl:
		var spans []span
		for _, spec := range d.Specs {
			if spec, isTypeSpec := spec.(*ast.TypeSpec); isTypeSpec && r.copied[spec] {
				spans = append(spans, withDoc(spec, spec.Doc))
			}
		}
		if len(spans) > 0 && len(spans) == len(d.Specs) {
			return []span{withDoc(d, d.Doc)}
		}
		return spans
	}
	return nil
}

func (r *Rewriter) getSourceWithout(s span, removed []span) string {
	var src strings.Builder
	pos := s.start
	for _, rem := range removed {
		if rem.start > pos {
			src.WriteString(r.getSource(pos, rem.start))
		}
		pos = max(pos, rem.end)
	}
	src.WriteString(r.getSource(pos, s.end))
	return src.String()
}

type Import struct {
	Alias      string
	ImportPath string
}
