package tablecodegen

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/99designs/gqlgen/codegen"
)

// The lists of the generated code have a line for everything that the schema has a line for,
// in the same order, also for what they leave out: a type of another kind, the start of an
// extend type, or those of a schema file. Git merges two changes only if a line that neither
// changes is between them, so that the code generated for two changes merges where the changes
// of the schema do.

// tablePlaces is where the schema declares the types and their extensions.
type tablePlaces struct {
	// types are the types that the sources declare, whether or not the generated code uses
	// them, and the places of their extensions and of the files, in the order of the schema.
	types []*codegen.Object
	// all are types, the places of the directives that the sources declare, and those of the
	// types and directives that no source declares, such as String.
	all []*codegen.Object
	// undeclared holds the last of those.
	undeclared map[*codegen.Object]bool
	// extensions holds the names of the types whose extensions start with the field at the
	// key.
	extensions map[tablePosition]string
}

// The positions of the places before the first type of a file and after its last one. Both keep
// the types of the file apart from those of the files next to it.
const (
	tableFileStart = -1
	tableFileEnd   = math.MaxInt
)

// tablePosition identifies a field of the sources.
type tablePosition struct {
	src   *ast.Source
	start int
}

// tablePlaces returns the places of the schema. The objects and inputs in them are those of d.
func (d *Data) tablePlaces() (tablePlaces, error) {
	places := tablePlaces{
		undeclared: map[*codegen.Object]bool{},
		extensions: map[tablePosition]string{},
	}
	seen := map[string]bool{}
	for _, o := range slices.Concat(d.Objects, d.Inputs) {
		seen[o.Name] = true
		places.types = append(places.types, o)
	}
	add := func(def *ast.Definition) {
		if !seen[def.Name] {
			seen[def.Name] = true
			places.types = append(places.types, &codegen.Object{Definition: def})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(d.Interfaces)) {
		add(d.Interfaces[name].Definition)
	}
	for _, key := range slices.Sorted(maps.Keys(d.ReferencedTypes)) {
		def := d.ReferencedTypes[key].Definition
		if def != nil && len(d.info.selfMarshalers[def.Name]) > 0 {
			add(def)
		}
	}
	if d.Config == nil || d.Config.Schema == nil {
		places.all = places.types
		return places, nil
	}
	sources := slices.DeleteFunc(slices.Clone(d.Config.Sources), func(src *ast.Source) bool {
		return src.BuiltIn
	})
	for _, name := range slices.Sorted(maps.Keys(d.Config.Schema.Types)) {
		def := d.Config.Schema.Types[name]
		if def.Position != nil && slices.Contains(sources, def.Position.Src) {
			// The runtime builds the types of introspection, which no source declares.
			add(def)
		}
	}
	doc, err := parser.ParseSchemas(sources...)
	if err != nil {
		return places, fmt.Errorf("table mode: parsing the schema: %w", err)
	}
	for _, src := range sources {
		start := &ast.Position{Src: src, Start: tableFileStart}
		path := d.sourcePath(start)
		places.types = append(
			places.types,
			tablePlace(path, start),
			tablePlace("end of "+path, &ast.Position{Src: src, Start: tableFileEnd}),
		)
	}
	for _, ext := range doc.Extensions {
		places.types = append(places.types, tablePlace(tableExtension(ext.Name), ext.Position))
		if len(ext.Fields) > 0 {
			p := ext.Fields[0].Position
			places.extensions[tablePosition{p.Src, p.Start}] = ext.Name
		}
	}
	d.addMarshalerPlaces(&places, sources)
	return places, nil
}

// addMarshalerPlaces sets places.all and puts the places in their order: that of the schema in
// a file, with the files in slots. See tableSlotsOf.
func (d *Data) addMarshalerPlaces(places *tablePlaces, sources []*ast.Source) {
	paths := map[*codegen.Object]string{}
	declared := map[string]bool{}
	for _, o := range places.types {
		paths[o] = d.sourcePath(o.Position)
		declared[o.Name] = true
	}
	places.all = slices.Clone(places.types)
	for _, name := range slices.Sorted(maps.Keys(d.Config.Schema.Directives)) {
		def := d.Config.Schema.Directives[name]
		if def.Position != nil && slices.Contains(sources, def.Position.Src) {
			o := tablePlace(tableDirectivePlace(name), def.Position)
			paths[o] = d.sourcePath(def.Position)
			places.all = append(places.all, o)
			declared[o.Name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(d.marshaledNames())) {
		if !declared[name] {
			o := tablePlace(name, nil)
			paths[o] = name
			places.undeclared[o] = true
			places.all = append(places.all, o)
		}
	}
	slices.SortStableFunc(places.all, d.schemaOrder())

	slots := tableSlotsOf(places.all, func(o *codegen.Object) string { return paths[o] })
	places.all, places.types = nil, nil
	for _, slot := range slots {
		items := append([]*codegen.Object{tablePlace(slot.Name, nil)}, slot.Items...)
		places.all = append(places.all, items...)
		places.types = append(places.types, slices.DeleteFunc(
			items,
			func(o *codegen.Object) bool { return tableIsDirective(o) || places.undeclared[o] },
		)...)
	}
}

// marshaledNames returns the names of the places of all that the tables may have marshalers of,
// and of their directives. The sources may not declare some, such as String or a directive that
// a plugin adds.
func (d *Data) marshaledNames() map[string]bool {
	names := map[string]bool{}
	for _, t := range d.ReferencedTypes {
		names[t.Definition.Name] = true
	}
	for _, dir := range d.TableDirectiveDefs() {
		names[tableDirectivePlace(dir.Name)] = true
	}
	return names
}

// tablePlace returns the place called name, which is not that of a type.
func tablePlace(name string, p *ast.Position) *codegen.Object {
	return &codegen.Object{Definition: &ast.Definition{Name: name, Position: p}}
}

// tableExtension is the name of the place of an extension of the type called name, which is
// not a name of GraphQL.
func tableExtension(name string) string { return "extend " + name }

// TableIsPlace reports whether o is not a type but a place that tablePlaces added: the start of
// an extension or of a file.
func (d *Data) TableIsPlace(o *codegen.Object) bool { return o.Kind == "" }

// tableIsFile reports whether o is the place of a slot, or that where a file starts or ends.
func tableIsFile(o *codegen.Object) bool {
	return o.Kind == "" && (o.Position == nil ||
		o.Position.Start == tableFileStart || o.Position.Start == tableFileEnd)
}

// TableHasFields reports whether o is an object or an input, whose fields may have resolvers.
func (d *Data) TableHasFields(o *codegen.Object) bool {
	return o.Kind == ast.Object || o.Kind == ast.InputObject
}

// TableTypes returns the types of the schema and the places of tablePlaces, with the files in
// slots and in the order of each file.
func (d *Data) TableTypes() []*codegen.Object {
	return d.info.places.types
}

// TableDeclarations returns those of TableTypes that the generated file declares. The file of a
// schema file needs no place for it.
func (d *Data) TableDeclarations() []*codegen.Object {
	if d.file == "" {
		return d.TableTypes()
	}
	return slices.DeleteFunc(slices.Clone(d.TableTypes()), func(o *codegen.Object) bool {
		return tableIsFile(o) || filename(o.Position, d.Config) != d.file
	})
}

// TableWithExtensions returns o with a field for each place in its fields where an extension
// starts, which the lists of the fields leave out as they do others. See tableIsPlace.
func (d *Data) TableWithExtensions(o *codegen.Object) *codegen.Object {
	fields := d.withPlaces(o, o.Fields)
	if len(fields) == len(o.Fields) {
		return o
	}
	c := *o
	c.Fields = fields
	return &c
}

// withPlaces returns fields, those of o, with the places where extensions start. Many files
// usually add fields to an operation root, so its fields are in slots by file.
func (d *Data) withPlaces(o *codegen.Object, fields []*codegen.Field) []*codegen.Field {
	if !o.Root {
		return d.withExtensions(fields)
	}
	var res []*codegen.Field
	for _, slot := range tableSlotsOf(fields, func(f *codegen.Field) string {
		return d.sourcePath(f.Position)
	}) {
		res = append(res, &codegen.Field{
			FieldDefinition: &ast.FieldDefinition{Name: slot.Name},
			Object:          o,
		})
		res = append(res, d.withExtensions(slot.Items)...)
	}
	return res
}

func (d *Data) withExtensions(fields []*codegen.Field) []*codegen.Field {
	res := make([]*codegen.Field, 0, len(fields))
	for _, f := range fields {
		if p := f.Position; p != nil && f.Object != nil {
			if name := d.info.places.extensions[tablePosition{p.Src, p.Start}]; name != "" {
				res = append(res, &codegen.Field{
					FieldDefinition: &ast.FieldDefinition{Name: tableExtension(name), Position: p},
					Object:          f.Object,
				})
			}
		}
		res = append(res, f)
	}
	return res
}

// tableIsPlace reports whether f is not a field but a place that withPlaces added.
func tableIsPlace(f *codegen.Field) bool { return f.Type == nil }
