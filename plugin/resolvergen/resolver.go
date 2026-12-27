package resolvergen

import (
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/internal/code"
	"github.com/99designs/gqlgen/internal/rewrite"
	"github.com/99designs/gqlgen/plugin"
)

//go:embed resolver.gotpl
var resolverTemplate string

func New() plugin.Plugin {
	return &Plugin{}
}

type Plugin struct{}

var _ plugin.CodeGenerator = &Plugin{}

func (m *Plugin) Name() string {
	return "resolvergen"
}

func (m *Plugin) GenerateCode(data *codegen.Data) error {
	if !data.Config.Resolver.IsDefined() {
		return nil
	}

	switch data.Config.Resolver.Layout {
	case config.LayoutSingleFile:
		return m.generateSingleFile(data)
	case config.LayoutFollowSchema:

		return m.generatePerSchema(data)
	}

	return nil
}

func (m *Plugin) generateSingleFile(data *codegen.Data) error {
	file := File{}

	if fileExists(data.Config.Resolver.Filename) &&
		data.Config.Resolver.PreserveResolver {
		// file already exists and config says not to update resolver
		// so just return
		return nil
	}

	rewriter, err := rewrite.New(data.Config.Resolver.Dir(), data.Config.GoBuildTags...)
	if err != nil {
		return err
	}

	for _, o := range data.Objects {
		if o.HasResolvers() {
			caser := cases.Title(language.English, cases.NoLower)
			rewriter.MarkStructCopied(
				templates.LcFirst(o.Name) + templates.UcFirst(data.Config.Resolver.Type),
			)
			rewriter.GetMethodBody(data.Config.Resolver.Type, caser.String(o.Name))

			file.Objects = append(file.Objects, o)
		}

		for _, f := range o.Fields {
			if !f.IsResolver {
				continue
			}

			structName := templates.LcFirst(o.Name) + templates.UcFirst(data.Config.Resolver.Type)
			comment := strings.TrimSpace(
				strings.TrimLeft(rewriter.GetMethodComment(structName, f.GoFieldName), `\`),
			)
			implementation := strings.TrimSpace(rewriter.GetMethodBody(structName, f.GoFieldName))
			if implementation != "" {
				resolver := Resolver{
					Object:            o,
					Field:             f,
					PrevDecl:          rewriter.GetPrevDecl(structName, f.GoFieldName),
					Comment:           comment,
					ImplementationStr: implementation,
					prevSignature:     rewriter.GetMethodSignature(structName, f.GoFieldName),
				}
				file.Resolvers = append(file.Resolvers, &resolver)
			} else {
				resolver := Resolver{
					Object:            o,
					Field:             f,
					ImplementationStr: `panic("not implemented")`,
				}
				file.Resolvers = append(file.Resolvers, &resolver)
			}
		}
	}

	file.name = data.Config.Resolver.Filename
	file.imports = rewriter.ExistingImports(file.name)
	file.resolverImports = file.bodyImports(rewriter, data.Config.Packages)
	file.RemainingSource = rewriter.RemainingSource(file.name)

	resolverBuild := &ResolverBuild{
		File:                  &file,
		PackageName:           data.Config.Resolver.Package,
		ResolverType:          data.Config.Resolver.Type,
		HasRoot:               true,
		OmitTemplateComment:   data.Config.Resolver.OmitTemplateComment,
		OmitResolverEmbedding: data.Config.Resolver.OmitResolverEmbedding,
	}

	newResolverTemplate := resolverTemplate
	if data.Config.Resolver.ResolverTemplate != "" {
		newResolverTemplate = readResolverTemplate(data.Config.Resolver.ResolverTemplate)
	}

	fileNotice := `// THIS CODE WILL BE UPDATED WITH SCHEMA CHANGES. PREVIOUS IMPLEMENTATION FOR SCHEMA CHANGES WILL BE KEPT IN THE COMMENT SECTION. IMPLEMENTATION FOR UNCHANGED SCHEMA WILL BE KEPT.`
	if data.Config.Resolver.PreserveResolver {
		fileNotice = `// THIS CODE IS A STARTING POINT ONLY. IT WILL NOT BE UPDATED WITH SCHEMA CHANGES.`
	}

	return templates.Render(templates.Options{
		PackageName:  data.Config.Resolver.Package,
		FileNotice:   fileNotice,
		Filename:     data.Config.Resolver.Filename,
		Data:         resolverBuild,
		Packages:     data.Config.Packages,
		Template:     newResolverTemplate,
		PruneOptions: data.Config.GetPruneOptions(),
	})
}

func (m *Plugin) generatePerSchema(data *codegen.Data) error {
	objects := make(codegen.Objects, len(data.Objects)+len(data.Inputs))
	copy(objects, data.Objects)
	copy(objects[len(data.Objects):], data.Inputs)

	pkgs, err := newResolverPackages(data.Config, objects)
	if err != nil {
		return err
	}

	files := map[string]*File{}
	fileFor := func(source string) *File {
		pkg := pkgs.forSource(source)
		fnCase := gqlToResolverName(pkg.dir, source, data.Config.Resolver.FilenameTemplate)
		fn := strings.ToLower(fnCase)
		if files[fn] == nil {
			files[fn] = &File{
				name: fnCase,
				pkg:  pkg,
			}
		}
		return files[fn]
	}
	directoryResolvers := &File{
		name: filepath.Join(pkgs.root.dir, directoryResolversFile),
		pkg:  pkgs.root,
	}

	var allImports []string
	for _, o := range objects {
		structName := templates.LcFirst(o.Name) + templates.UcFirst(data.Config.Resolver.Type)
		if o.HasResolvers() {
			rootFile := directoryResolvers
			if pkgs.isRootSource(o.Position.Src.Name) {
				rootFile = fileFor(o.Position.Src.Name)
			}
			rootFile.Objects = append(rootFile.Objects, o)
		}
		declaredIn := map[*resolverPackage]bool{pkgs.root: true}
		for _, f := range o.Fields {
			if !f.IsResolver {
				continue
			}
			file := fileFor(f.Position.Src.Name)
			previous, movedFrom := pkgs.implementation(file, structName, f.GoFieldName)
			rewriter := previous.rewriter
			if movedFrom != "" {
				if err := rewriter.CheckMovable(movedFrom); err != nil {
					return fmt.Errorf("package_per_directory cannot move resolvers: %w", err)
				}
				if file.movedFrom == nil {
					file.movedFrom = map[*ast.FuncDecl]*rewrite.Rewriter{}
				}
				file.movedFrom[rewriter.GetPrevDecl(structName, f.GoFieldName)] = rewriter
				for _, i := range rewriter.ExistingImports(movedFrom) {
					allImports = append(allImports, i.ImportPath)
				}
			}
			// TODO(steve): Why do we need to trimLeft "\" here? Some bazel thing?
			comment := strings.TrimSpace(
				strings.TrimLeft(rewriter.GetMethodComment(structName, f.GoFieldName), `\`),
			)
			implementation := strings.TrimSpace(rewriter.GetMethodBody(structName, f.GoFieldName))
			resolver := Resolver{
				Object:            o,
				Field:             f,
				PrevDecl:          rewriter.GetPrevDecl(structName, f.GoFieldName),
				Comment:           comment,
				ImplementationStr: implementation,
				prevSignature:     rewriter.GetMethodSignature(structName, f.GoFieldName),
			}
			var implExists bool
			for _, p := range data.Plugins {
				rImpl, ok := p.(plugin.ResolverImplementer)
				if !ok {
					continue
				}
				if implExists {
					return errors.New("multiple plugins implement ResolverImplementer")
				}
				implExists = true
				resolver.ImplementationRender = rImpl.Implement
			}
			file.Resolvers = append(file.Resolvers, &resolver)

			if file.pkg != pkgs.root {
				directoryResolvers.Resolvers = append(
					directoryResolvers.Resolvers,
					pkgs.forward(file.pkg, o, f),
				)
			}
			if !declaredIn[file.pkg] {
				declaredIn[file.pkg] = true
				if pkgs.forSource(o.Position.Src.Name) == file.pkg {
					file = fileFor(o.Position.Src.Name)
				}
				file.Objects = append(file.Objects, file.pkg.localObject(o, structName))
			}
		}
		if o.HasResolvers() {
			caser := cases.Title(language.English, cases.NoLower)
			for _, pkg := range pkgs.sources() {
				// Methods that stay in a package without a new declaration still need the old one.
				if !declaredIn[pkg] && pkg.rewriter.HasUncopiedMethods(structName) {
					continue
				}
				if data.Config.Resolver.PackagePerDirectory {
					pkg.rewriter.MarkConstructorCopied(
						data.Config.Resolver.Type,
						templates.UcFirst(o.Name),
						structName,
					)
					continue
				}
				pkg.rewriter.MarkStructCopied(structName)
				pkg.rewriter.GetMethodBody(data.Config.Resolver.Type, caser.String(o.Name))
			}
		}
	}

	for _, file := range files {
		file.imports = file.pkg.rewriter.ExistingImports(file.name)
		file.RemainingSource = file.pkg.rewriter.RemainingSource(file.name)

		for _, i := range file.imports {
			allImports = append(allImports, i.ImportPath)
		}
	}
	data.Config.Packages.LoadAllNames(
		allImports...) // Preload all names in one Load call for performance reasons
	for _, file := range files {
		file.resolverImports = file.bodyImports(file.pkg.rewriter, data.Config.Packages)
	}

	var withoutMoved map[string]string
	if data.Config.Resolver.PackagePerDirectory {
		if files[strings.ToLower(directoryResolvers.name)] != nil {
			return fmt.Errorf(
				"package_per_directory generates %s, rename the schema file with that name",
				directoryResolvers.name,
			)
		}
		for _, file := range files {
			if err := pkgs.checkMovedImports(file); err != nil {
				return err
			}
		}
		withoutMoved, err = pkgs.withoutMoved(func(filename string) bool {
			return files[strings.ToLower(filename)] != nil
		})
		if err != nil {
			return err
		}
	}

	newResolverTemplate := resolverTemplate
	if data.Config.Resolver.ResolverTemplate != "" {
		newResolverTemplate = readResolverTemplate(data.Config.Resolver.ResolverTemplate)
	}

	for _, file := range files {
		if fileExists(file.name) &&
			data.Config.Resolver.PreserveResolver {
			// file already exists and config says not to update resolver
			continue
		}
		resolverBuild := &ResolverBuild{
			File:                  file,
			PackageName:           file.pkg.name,
			ResolverType:          data.Config.Resolver.Type,
			OmitTemplateComment:   data.Config.Resolver.OmitTemplateComment,
			OmitResolverEmbedding: data.Config.Resolver.OmitResolverEmbedding,
		}

		var fileNotice strings.Builder
		if !data.Config.OmitGQLGenFileNotice {
			fileNotice.WriteString(`
			// This file will be automatically regenerated based on the schema, any resolver
			// implementations
			// will be copied through when generating and any unknown code will be moved to the end.
			// Code generated by github.com/99designs/gqlgen`,
			)
			if !data.Config.OmitGQLGenVersionInFileNotice {
				fileNotice.WriteString(` version `)
				fileNotice.WriteString(graphql.Version)
			}
		}

		err := templates.Render(templates.Options{
			PackageName:  file.pkg.name,
			FileNotice:   fileNotice.String(),
			Filename:     file.name,
			Data:         resolverBuild,
			Packages:     data.Config.Packages,
			Template:     newResolverTemplate,
			PruneOptions: data.Config.GetPruneOptions(),
		})
		if err != nil {
			return err
		}
	}

	if data.Config.Resolver.PackagePerDirectory {
		if err := writeOrRemove(withoutMoved); err != nil {
			return err
		}
		if err := pkgs.generateRoot(directoryResolvers); err != nil {
			return err
		}
	}

	for _, pkg := range pkgs.all {
		filename := filepath.Join(pkg.dir, filepath.Base(data.Config.Resolver.Filename))
		resolverTypeTemplate := `type {{.}} struct {}`
		if pkg == pkgs.root {
			filename = data.Config.Resolver.Filename
			if data.Config.Resolver.PackagePerDirectory {
				resolverTypeTemplate = `type {{.}} struct { ` + directoryResolversType + ` }`
			}
		}
		if fileExists(filename) || data.Config.Resolver.PackagePerDirectory &&
			pkg.rewriter.GetStruct(data.Config.Resolver.Type) != nil {
			continue
		}
		err := templates.Render(templates.Options{
			PackageName: pkg.name,
			FileNotice: `
				// This file will not be regenerated automatically.
				//
				// It serves as dependency injection for your app, add any dependencies you require
				// here.`,
			Template:     resolverTypeTemplate,
			Filename:     filename,
			Data:         data.Config.Resolver.Type,
			Packages:     data.Config.Packages,
			PruneOptions: data.Config.GetPruneOptions(),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type ResolverBuild struct {
	*File
	HasRoot               bool
	PackageName           string
	ResolverType          string
	OmitTemplateComment   bool
	OmitResolverEmbedding bool
}

// ResolverTypeDeclarations renders the unexported per-object resolver
// implementation types — e.g. "queryResolver struct{ *Resolver }", or
// "queryResolver struct{ r *Resolver }" when the root resolver is held in a
// named field rather than embedded.
//
// When more than one type is declared they are emitted as a single grouped
// "type ( ... )" block: gofumpt requires adjacent single-line type
// declarations to be grouped, so producing the group (already column-aligned)
// here keeps the generated file gofumpt-compliant without relying on a
// gofmt/gofumpt pass over the codegen output. A lone type is emitted as a
// single declaration, and the empty string is returned when there are no
// resolver objects.
func (b *ResolverBuild) ResolverTypeDeclarations() string {
	if len(b.Objects) == 0 {
		return ""
	}

	names := make([]string, len(b.Objects))
	width := 0
	for i, o := range b.Objects {
		names[i] = templates.LcFirst(o.Name) + templates.UcFirst(b.ResolverType)
		width = max(width, len(names[i]))
	}

	if len(names) == 1 {
		return fmt.Sprintf("type %s %s", names[0], b.resolverStructType())
	}

	var sb strings.Builder
	sb.WriteString("type (\n")
	for _, name := range names {
		fmt.Fprintf(&sb, "\t%-*s %s\n", width, name, b.resolverStructType())
	}
	sb.WriteString(")")
	return sb.String()
}

// resolverStructType renders the struct body shared by every per-object
// resolver type: the root resolver embedded, or held in a named "r" field when
// Resolver.OmitResolverEmbedding is set.
func (b *ResolverBuild) resolverStructType() string {
	if b.OmitResolverEmbedding {
		return fmt.Sprintf("struct{ r *%s }", b.ResolverType)
	}
	return fmt.Sprintf("struct{ *%s }", b.ResolverType)
}

type File struct {
	name string
	pkg  *resolverPackage
	// These are separated because the type definition of the resolver object may live in a
	// different file from the resolver method implementations, for example when extending a type in
	// a different graphql schema file
	Objects         []*codegen.Object
	Resolvers       []*Resolver
	imports         []rewrite.Import
	resolverImports []rewrite.Import
	movedImports    []rewrite.Import
	// movedFrom has the package of each resolver that package_per_directory moves here.
	movedFrom       map[*ast.FuncDecl]*rewrite.Rewriter
	RemainingSource string
}

var defaultImports = []string{
	"context",
	"fmt",
	"io",
	"strconv",
	"time",
	"sync",
	"errors",
	"bytes",
	"github.com/vektah/gqlparser/v2",
	"github.com/vektah/gqlparser/v2/ast",
	"github.com/99designs/gqlgen/graphql",
	"github.com/99designs/gqlgen/graphql/introspection",
}

// bodyImports returns the imports that the resolver bodies use, as signatures are generated again.
// A resolver that moves here from another file brings its own. When this file already uses the name
// of one of them for another package, the import gets another name and the body is changed to use
// it.
func (f *File) bodyImports(rewriter *rewrite.Rewriter, pkgs *code.Packages) []rewrite.Import {
	var own []rewrite.Import
	var moved []movedResolver
	var movedFrom []*Resolver
	for _, r := range f.Resolvers {
		if r.PrevDecl == nil {
			continue
		}
		from := cmp.Or(f.movedFrom[r.PrevDecl], rewriter)
		imps, filename := from.BodyImports(r.PrevDecl, pkgs)
		if from == rewriter && filepath.Base(filename) == filepath.Base(f.name) {
			own = append(own, imps...)
		} else {
			moved = append(moved, movedResolver{imports: imps, names: rewrite.Idents(r.PrevDecl)})
			movedFrom = append(movedFrom, r)
			f.movedImports = append(f.movedImports, imps...)
		}
	}

	claimed, renames := claimImports(own, moved, rewriter.PackageIdents())
	for i, r := range movedFrom {
		if renames[i] != nil {
			from := cmp.Or(f.movedFrom[r.PrevDecl], rewriter)
			r.ImplementationStr = strings.TrimSpace(from.RenamedBody(r.PrevDecl, renames[i]))
		}
	}
	return rewrite.SortedImports(claimed, pkgs)
}

// movedResolver is a resolver that moves here from another file.
type movedResolver struct {
	imports []rewrite.Import // the imports its body uses
	names   map[string]bool  // the identifiers of its declaration
}

// claimImports returns one import for each name that the bodies use. The resolvers of the file keep
// their names before moved ones, and the first moved resolver keeps a name before later ones. When
// a moved resolver's import loses its name to another package, the import gets the name that the
// file already uses for its package, or a new name that is not taken, not claimed and not used by
// the resolver. renames[i] maps the old names of moved[i] to the new ones.
func claimImports(
	own []rewrite.Import,
	moved []movedResolver,
	taken map[string]bool,
) (claimed []rewrite.Import, renames []map[string]string) {
	paths := map[string]string{} // name → import path
	claim := func(imp rewrite.Import) bool {
		if path, ok := paths[imp.Alias]; ok {
			return path == imp.ImportPath
		}
		paths[imp.Alias] = imp.ImportPath
		claimed = append(claimed, imp)
		return true
	}

	for _, imp := range own {
		claim(imp)
	}
	renames = make([]map[string]string, len(moved))
	for i, r := range moved {
		for _, imp := range r.imports {
			if claim(imp) {
				continue
			}
			name := claimedName(paths, imp.ImportPath, r.names)
			if name == "" {
				name = freeName(imp.Alias, paths, taken, r.names)
				claim(rewrite.Import{Alias: name, ImportPath: imp.ImportPath})
			}
			if renames[i] == nil {
				renames[i] = map[string]string{}
			}
			renames[i][imp.Alias] = name
		}
	}
	return claimed, renames
}

// claimedName returns the name claimed for path that the resolver doesn't use, or "".
func claimedName(paths map[string]string, path string, used map[string]bool) string {
	var names []string
	for name, p := range paths {
		if p == path && !used[name] {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return slices.Min(names)
}

// freeName returns the first of alias1, alias2, ... that is not claimed, taken or used, as
// templates.Imports.Lookup numbers a name.
func freeName(alias string, paths map[string]string, taken, used map[string]bool) string {
	for i := 1; ; i++ {
		name := alias + strconv.Itoa(i)
		if _, ok := paths[name]; !ok && !taken[name] && !used[name] {
			return name
		}
	}
}

func (f *File) Imports() string {
	reserveImports(f.resolverImports)
	reserveImports(f.imports)
	return ""
}

// ImportsWithDefaults doesn't let an import that no resolver uses take the name of a default one.
// Pruning removes the unused ones.
func (f *File) ImportsWithDefaults() string {
	reserveImports(f.resolverImports)
	for _, path := range defaultImports {
		// Reserve fails only when a resolver body uses this name for another package. The body keeps
		// the name, and Lookup gives the default package another one if generated code needs it.
		_, _ = templates.CurrentImports.Reserve(path)
	}
	reserveImports(f.imports)
	return ""
}

// reserveImports skips an import whose name is already reserved for another package. Call it for
// resolver body imports first: an import of the file that clashes later is one that no body uses,
// and pruning would remove it.
func reserveImports(imports []rewrite.Import) {
	for _, imp := range imports {
		if imp.Alias == "" {
			_, _ = templates.CurrentImports.Reserve(imp.ImportPath)
		} else {
			_, _ = templates.CurrentImports.Reserve(imp.ImportPath, imp.Alias)
		}
	}
}

type Resolver struct {
	Object               *codegen.Object
	Field                *codegen.Field
	PrevDecl             *ast.FuncDecl
	Comment              string
	ImplementationStr    string
	ImplementationRender func(prevImplementation string, r *codegen.Field) string

	// prevSignature is the previous signature text, as GetMethodSignature
	// returns it; "" when there is no previous declaration.
	prevSignature string
}

// Signature returns the parameters and results of the resolver method. While
// the previous declaration still has the signature the schema requires, it
// returns the previous text, so line breaks and comments the user added
// survive regeneration. Call it during template rendering: the generated
// signature depends on the imports of the file being rendered.
func (r *Resolver) Signature() string {
	var generated string
	switch {
	case r.Field.IsBatch():
		generated = r.Field.ShortBatchResolverDeclaration()
	case r.PrevDecl != nil:
		generated = r.Field.ShortResolverSignature(r.PrevDecl.Type)
	default:
		generated = r.Field.ShortResolverDeclaration()
	}
	return reuseSignature(r.prevSignature, generated)
}

func (r *Resolver) Implementation() string {
	if r.ImplementationRender != nil {
		// use custom implementation
		return r.ImplementationRender(r.ImplementationStr, r.Field)
	}
	// if not implementation was previously used, use default implementation
	if r.ImplementationStr == "" {
		// use default implementation, if no implementation was previously used
		fmtPkg := "fmt"
		if templates.CurrentImports != nil {
			fmtPkg = templates.CurrentImports.Lookup("fmt")
		}
		return fmt.Sprintf(
			"panic(%s.Errorf(\"not implemented: %v - %v\"))",
			fmtPkg,
			r.Field.GoFieldName,
			r.Field.Name,
		)
	}
	// use previously used implementation
	return r.ImplementationStr
}

func gqlToResolverName(base, gqlname, filenameTmpl string) string {
	gqlname = filepath.Base(gqlname)
	ext := filepath.Ext(gqlname)
	if filenameTmpl == "" {
		filenameTmpl = "{name}.resolvers.go"
	}
	filename := strings.ReplaceAll(filenameTmpl, "{name}", strings.TrimSuffix(gqlname, ext))
	return filepath.Join(base, filename)
}

func readResolverTemplate(customResolverTemplate string) string {
	contentBytes, err := os.ReadFile(customResolverTemplate)
	if err != nil {
		panic(err)
	}
	return string(contentBytes)
}

func fileExists(fileName string) bool {
	if _, err := os.Stat(fileName); err == nil {
		return true
	}
	return false
}
