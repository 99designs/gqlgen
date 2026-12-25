package tablecodegen

import (
	"embed"
	"slices"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/templates"
)

//go:embed directories.gotpl
var directoryTemplate string

//go:embed table_.gotpl
var directoryTemplates embed.FS

var directoryTemplateFS = executorFS{directoryTemplates, []string{"generated!.gotpl"}}

// directoryData is the data of the package of resolver interfaces of a schema directory.
type directoryData struct {
	Name  string
	Types []*codegen.Object
}

// GenerateResolverInterfaces is codegen.GenerateResolverInterfaces in table mode, whose lists
// have the lines of tablePlaces, so that Git merges what two branches add to a directory.
func GenerateResolverInterfaces(d *Data) error {
	if len(d.ResolverDirectories) == 0 {
		return codegen.GenerateResolverInterfaces(d.Data)
	}
	root := &Data{Data: copyData(d.Data), shared: d.shared}
	var err error
	if root.info, err = newTableInfo(root); err != nil {
		return err
	}
	return codegen.GenerateResolverInterfacesWith(
		d.Data,
		func(dir *codegen.ResolverDirectory, opts *templates.Options) {
			opts.Data = directoryData{Name: dir.Name, Types: root.directoryTypes(dir.Name)}
			opts.Template = directoryTemplate
			opts.TemplateFS = directoryTemplateFS
		},
	)
}

// directoryTypes returns those of TableTypes that the schema directory declares or has
// resolvers of, and the operation roots, with only the fields that the directory declares. It leaves out the rest, as a
// change of another directory must not change the package of this one, which would compile its
// resolvers again.
func (d *Data) directoryTypes(directory string) []*codegen.Object {
	declares := func(p *ast.Position) bool {
		return p != nil && p.Src != nil && d.Config.SchemaDirectory(p.Src.Name) == directory
	}
	var res []*codegen.Object
	for _, o := range d.TableTypes() {
		isSlot := o.Kind == "" && o.Position == nil
		if !isSlot && !o.Root && !declares(o.Position) && !o.HasResolversIn(directory) {
			continue
		}
		c := *o
		c.Fields = slices.DeleteFunc(slices.Clone(o.Fields), func(f *codegen.Field) bool {
			return !declares(f.Position)
		})
		res = append(res, d.TableWithExtensions(&c))
	}
	return res
}
