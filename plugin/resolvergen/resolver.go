package resolvergen

import (
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
	"github.com/99designs/gqlgen/graphql"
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

	rewriter, err := rewrite.New(data.Config.Resolver.Dir())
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
					o,
					f,
					rewriter.GetPrevDecl(structName, f.GoFieldName),
					comment,
					implementation,
					nil,
				}
				file.Resolvers = append(file.Resolvers, &resolver)
			} else {
				resolver := Resolver{o, f, nil, "", `panic("not implemented")`, nil}
				file.Resolvers = append(file.Resolvers, &resolver)
			}
		}
	}

	if fileExists(data.Config.Resolver.Filename) {
		file.name = data.Config.Resolver.Filename
		file.imports = rewriter.ExistingImports(file.name)
		file.RemainingSource = rewriter.RemainingSource(file.name)
	}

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
				if err := pkgs.addMovedImports(
					file,
					rewriter,
					movedFrom,
					structName,
					f.GoFieldName,
				); err != nil {
					return err
				}
			}
			// TODO(steve): Why do we need to trimLeft "\" here? Some bazel thing?
			comment := strings.TrimSpace(
				strings.TrimLeft(rewriter.GetMethodComment(structName, f.GoFieldName), `\`),
			)
			implementation := strings.TrimSpace(rewriter.GetMethodBody(structName, f.GoFieldName))
			resolver := Resolver{
				o,
				f,
				rewriter.GetPrevDecl(structName, f.GoFieldName),
				comment,
				implementation,
				nil,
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
				if declaredIn[pkg] || !pkg.rewriter.HasUncopiedMethods(structName) {
					pkg.rewriter.MarkStructCopied(structName)
					pkg.rewriter.GetMethodBody(data.Config.Resolver.Type, caser.String(o.Name))
				}
			}
		}
	}

	var allImports []string
	for _, file := range files {
		file.imports = file.pkg.rewriter.ExistingImports(file.name)
		file.RemainingSource = file.pkg.rewriter.RemainingSource(file.name)

		for _, i := range file.imports {
			allImports = append(allImports, i.ImportPath)
		}
		for _, i := range file.movedImports {
			allImports = append(allImports, i.ImportPath)
		}
	}
	data.Config.Packages.LoadAllNames(
		allImports...) // Preload all names in one Load call for performance reasons

	var withoutMoved map[string]string
	if data.Config.Resolver.PackagePerDirectory {
		if files[strings.ToLower(directoryResolvers.name)] != nil {
			return fmt.Errorf(
				"package_per_directory generates %s, rename the schema file with that name",
				directoryResolvers.name,
			)
		}
		for _, file := range files {
			if err := pkgs.mergeMovedImports(file); err != nil {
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
	movedImports    []movedImport
	RemainingSource string
}

func (f *File) Imports() string {
	for _, imp := range f.imports {
		if imp.Alias == "" {
			_, _ = templates.CurrentImports.Reserve(imp.ImportPath)
		} else {
			_, _ = templates.CurrentImports.Reserve(imp.ImportPath, imp.Alias)
		}
	}
	return ""
}

type Resolver struct {
	Object               *codegen.Object
	Field                *codegen.Field
	PrevDecl             *ast.FuncDecl
	Comment              string
	ImplementationStr    string
	ImplementationRender func(prevImplementation string, r *codegen.Field) string
}

func (r *Resolver) Implementation() string {
	if r.ImplementationRender != nil {
		// use custom implementation
		return r.ImplementationRender(r.ImplementationStr, r.Field)
	}
	// if not implementation was previously used, use default implementation
	if r.ImplementationStr == "" {
		// use default implementation, if no implementation was previously used
		return fmt.Sprintf(
			"panic(fmt.Errorf(\"not implemented: %v - %v\"))",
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
