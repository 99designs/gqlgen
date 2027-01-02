package tablecodegen

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
	"github.com/99designs/gqlgen/graphql/tableimpl"
)

// tableSlots is the number of places that a list for several schema files has for them. Two
// branches that add a file each conflict only when both files are at the same place with
// none between them: at most about one pair in 32, and fewer the more files there are. Each
// place costs a line in each list.
const tableSlots = 32

// TableSlot is a place of a list for several schema files. The generated code has a line with
// its name, whatever the place holds, which keeps apart what two branches add to the places
// around it.
type TableSlot[T any] struct {
	Name  string
	Items []T
}

// tableSlotsOf puts items in slots by a hash of the paths of their files. The paths
// themselves would put order_create.graphql and order_delete.graphql, which two branches add,
// next to each other. The items of one path stay in their order.
func tableSlotsOf[T any](items []T, path func(T) string) []TableSlot[T] {
	type hashed struct {
		item T
		hash [sha256.Size]byte
	}
	list := make([]hashed, len(items))
	for i, item := range items {
		list[i] = hashed{item, sha256.Sum256([]byte(path(item)))}
	}
	slices.SortStableFunc(list, func(a, b hashed) int {
		return bytes.Compare(a.hash[:], b.hash[:])
	})
	slots := make([]TableSlot[T], tableSlots)
	for i := range slots {
		slots[i].Name = fmt.Sprintf("slot %02d", i)
	}
	for _, h := range list {
		slot := &slots[int(h.hash[0])*tableSlots/256]
		slot.Items = append(slot.Items, h.item)
	}
	return slots
}

// sourcePath returns the path of the schema file of p relative to the generated code, which
// does not depend on where gqlgen runs, or "" for what no schema file declares.
func (d *Data) sourcePath(p *ast.Position) string {
	if p == nil || p.Src == nil {
		return ""
	}
	if path, ok := d.info.sourcePaths[p.Src]; ok {
		return path
	}
	return p.Src.Name
}

// sourcePaths returns the paths of sourcePath for the sources of the config.
func (d *Data) sourcePaths() map[*ast.Source]string {
	paths := map[*ast.Source]string{}
	if d.Config != nil && len(d.AugmentedSources) == len(d.Config.Sources) {
		for i, src := range d.Config.Sources {
			paths[src] = d.AugmentedSources[i].RelativePath
		}
	}
	return paths
}

// TableSource is a schema file that the generated code loads.
type TableSource struct {
	codegen.AugmentedSource
	// Run is its tableimpl.SchemaSource.Run.
	Run int
}

// TableSources returns the schema files in slots. tableimpl.SortSources restores their order.
func (d *Data) TableSources() []TableSlot[TableSource] {
	sources := make([]TableSource, len(d.AugmentedSources))
	for i, src := range d.AugmentedSources {
		sources[i].AugmentedSource = src
		if i > 0 {
			sources[i].Run = sources[i-1].Run
			if tableimpl.CompareSourceNames(sources[i-1].RelativePath, src.RelativePath) > 0 {
				sources[i].Run++
			}
		}
	}
	return tableSlotsOf(sources, func(src TableSource) string { return src.RelativePath })
}

// TableDirectiveSlots returns the directives of the DirectiveRoot in slots by their files.
func (d *Data) TableDirectiveSlots() []TableSlot[*codegen.Directive] {
	directives := slices.SortedFunc(
		maps.Values(d.UserDirectives()),
		func(a, b *codegen.Directive) int {
			return cmp.Or(
				cmp.Compare(positionStart(a.Position), positionStart(b.Position)),
				cmp.Compare(a.Name, b.Name),
			)
		},
	)
	return tableSlotsOf(directives, func(dir *codegen.Directive) string {
		return d.sourcePath(dir.Position)
	})
}

// TableResolverDirectories returns the schema directories of package_per_directory in slots, or
// nil when there are none.
func (d *Data) TableResolverDirectories() []TableSlot[*codegen.ResolverDirectory] {
	if len(d.ResolverDirectories) == 0 {
		return nil
	}
	return tableSlotsOf(d.ResolverDirectories, func(dir *codegen.ResolverDirectory) string {
		return dir.Name
	})
}

// resolverDirectoryImports returns the imports of TableResolverDirectories in the same slots.
func (d *Data) resolverDirectoryImports() []templates.ImportSection {
	slots := d.TableResolverDirectories()
	sections := make([]templates.ImportSection, len(slots))
	for i, slot := range slots {
		sections[i].Comment = slot.Name
		for _, dir := range slot.Items {
			sections[i].Paths = append(sections[i].Paths, dir.ImportPath)
		}
	}
	return sections
}

// TableInitCall is what newTables runs for a generated file: it initializes Directive, or calls
// Func, which builds the tables of the file.
type TableInitCall struct {
	Directive *codegen.Directive
	Func      string
	file      string
}

// TableInitCalls returns what newTables runs for each generated file, in slots.
func (d *Data) TableInitCalls() []TableSlot[TableInitCall] {
	var calls []TableInitCall
	for _, dir := range d.TableDirectiveDefs() {
		calls = append(calls, TableInitCall{
			Directive: dir,
			file:      filename(dir.Position, d.Config),
		})
	}
	for _, file := range slices.Sorted(maps.Keys(d.info.groupsByFile)) {
		calls = append(calls, TableInitCall{Func: d.info.groupsByFile[file][0].Func, file: file})
	}
	return tableSlotsOf(calls, func(call TableInitCall) string { return call.file })
}

// TableMarshalers is a place of the lists of the marshalers and unmarshalers of the tables:
// those of a type, or the tableimpl.DirectiveDef of a directive.
type TableMarshalers struct {
	// Name is the line of the place, or "" for a type that the sources do not declare.
	Name string
	// Fields are the fields of the tables struct.
	Fields []TableField
	// statements set the fields and register them, in the order in which they must run: a
	// marshaler refers only to others of its type.
	statements []string
}

// TableMarshalers returns the places of the marshalers in the order of tablePlaces, for the
// changes of two branches to different types or files to merge.
func (d *Data) TableMarshalers() []*TableMarshalers {
	directives := map[string]*codegen.Directive{}
	for _, dir := range d.TableDirectiveDefs() {
		directives[tableDirectivePlace(dir.Name)] = dir
	}
	marshalers := d.marshalersByType()
	res := make([]*TableMarshalers, 0, len(d.info.places.all))
	for _, o := range d.info.places.all {
		m := &TableMarshalers{}
		if dir := directives[o.Name]; dir != nil {
			m.Fields = []TableField{{
				Name: d.TableDirectiveVar(dir),
				Type: "tableimpl.DirectiveDef[*executionContext]",
			}}
		} else if byType := marshalers[o.Name]; byType != nil {
			m = byType
		}
		if !d.info.places.undeclared[o] {
			m.Name = o.Name
		}
		res = append(res, m)
	}
	return res
}

// marshalersByType returns the marshalers, unmarshalers, tableimpl.Out and tableimpl.In of the
// tables by the name of their GraphQL type, that of the elements for a list.
func (d *Data) marshalersByType() map[string]*TableMarshalers {
	const ec = "*executionContext"
	res := map[string]*TableMarshalers{}
	of := func(t *config.TypeReference) *TableMarshalers {
		m := res[t.Definition.Name]
		if m == nil {
			m = &TableMarshalers{}
			res[t.Definition.Name] = m
		}
		return m
	}
	add := func(t *config.TypeReference, name, typ, expr string) {
		m := of(t)
		m.Fields = append(m.Fields, TableField{Name: name, Type: typ})
		m.statements = append(m.statements, "t."+name+" = "+expr)
	}
	for _, c := range d.tableCombinators() {
		var typ string
		switch {
		case c.Erased && c.Marshal:
			typ = "tableOut"
		case c.Erased:
			typ = "tableIn"
		case c.Marshal:
			typ = "tableimpl.OutFor[" + ec + ", " + tableType(c.Type.GO) + "]"
		default:
			typ = "tableimpl.InFor[" + ec + ", " + tableType(c.Type.GO) + "]"
		}
		add(c.Type, c.Name, typ, c.Expr)
	}
	for _, t := range d.tableOutTypes() {
		add(t, d.tableOutVar(t), "tableimpl.OutFor["+ec+", "+tableType(t.GO)+"]",
			"tableimpl.OutOf("+t.MarshalFunc()+")")
	}
	for _, t := range d.tableInTypes() {
		add(t, d.tableInVar(t), "tableimpl.InFor["+ec+", "+tableType(t.GO)+"]",
			"tableimpl.InOf("+t.UnmarshalFunc()+")")
	}
	for _, t := range d.info.registerOuts {
		m := of(t)
		m.statements = append(m.statements, fmt.Sprintf(
			"t.schema.RegisterOut(%q, %s)", t.GQL.String(), d.tableOutExpr(t),
		))
	}
	for _, t := range d.info.registerIns {
		m := of(t)
		m.statements = append(m.statements, fmt.Sprintf(
			"t.schema.RegisterIn(%q, %s)", t.GQL.String(), d.tableInExpr(t),
		))
	}
	return res
}

// tableDirectivePlace is the name of the place of the directive called name.
func tableDirectivePlace(name string) string { return "@" + name }

// tableIsDirective reports whether o is the place of a directive.
func tableIsDirective(o *codegen.Object) bool { return strings.HasPrefix(o.Name, "@") }

// TableWithReferences returns d with only the type references to o, for the functions that
// marshal and unmarshal the type to be next to what else the generated file has for it.
func (d *Data) TableWithReferences(o *codegen.Object) *Data {
	return d.withReferences(func(name string) bool { return name == o.Name })
}

// TableWithOtherReferences returns d with the type references that TableWithReferences returns
// for none of TableDeclarations, such as those to lists of String.
func (d *Data) TableWithOtherReferences() *Data {
	declared := map[string]bool{}
	for _, o := range d.TableDeclarations() {
		declared[o.Name] = true
	}
	return d.withReferences(func(name string) bool { return !declared[name] })
}

func (d *Data) withReferences(keep func(name string) bool) *Data {
	refs := map[string]*config.TypeReference{}
	for key, t := range d.ReferencedTypes {
		if keep(t.Definition.Name) {
			refs[key] = t
		}
	}
	data := *d.Data
	data.ReferencedTypes = refs
	c := *d
	c.Data = &data
	return &c
}
