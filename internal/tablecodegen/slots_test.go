package tablecodegen

import (
	"fmt"
	"go/types"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/graphql/tableimpl"
)

// A new file moves no other, and the lines of the slots do not depend on the files.
func TestTableSlotsOf(t *testing.T) {
	slotOf := func(paths ...string) map[string]string {
		slots := tableSlotsOf(paths, func(path string) string { return path })
		require.Len(t, slots, tableSlots)
		res := map[string]string{}
		for i, slot := range slots {
			require.Equal(t, fmt.Sprintf("slot %02d", i), slot.Name)
			for _, path := range slot.Items {
				res[path] = slot.Name
			}
		}
		return res
	}
	slots := slotOf("a.graphql", "order_create.graphql", "order_delete.graphql")
	require.Len(t, slots, 3)
	require.NotEqual(t, slots["order_create.graphql"], slots["order_delete.graphql"])
	require.Equal(t, slots["a.graphql"], slotOf("a.graphql")["a.graphql"])

	type item struct{ path, name string }
	for _, slot := range tableSlotsOf(
		[]item{{"a", "2"}, {"b", "x"}, {"a", "1"}},
		func(i item) string { return i.path },
	) {
		if len(slot.Items) > 0 && slot.Items[0].path == "a" {
			require.Equal(t, []item{{"a", "2"}, {"a", "1"}}, slot.Items)
		}
	}
}

// tableimpl.SortSources puts the sources of the generated code in the order of the config, on
// which the order of the fields of a type depends.
func TestTableSourceSlots(t *testing.T) {
	want := []string{
		"b/order/create.graphql",
		"b/order-list.graphql",
		"a.graphql",
		"a.graphql",
		"z.graphql",
		"c.graphql",
	}
	d := &Data{Data: &codegen.Data{}}
	for _, path := range want {
		d.AugmentedSources = append(
			d.AugmentedSources,
			codegen.AugmentedSource{RelativePath: path},
		)
	}
	var generated []tableimpl.SchemaSource
	for _, slot := range d.TableSources() {
		for _, src := range slot.Items {
			generated = append(generated, tableimpl.SchemaSource{
				Source: &ast.Source{Name: src.RelativePath},
				Run:    src.Run,
			})
		}
	}
	var got []string
	for _, src := range tableimpl.SortSources(generated...) {
		got = append(got, src.Name)
	}
	require.Equal(t, want, got)
}

// The tables have a field for a directive that the sources do not declare, such as those that
// the federation plugin adds, and for the lists of a type that they do not declare.
func TestTableMarshalersUndeclared(t *testing.T) {
	src := &ast.Source{Name: "a.graphql", Input: `
		directive @declared on FIELD_DEFINITION
		type Query { a: [String!]! }
	`}
	builtin := &ast.Source{
		Name:    "builtin.graphql",
		Input:   "directive @added on FIELD_DEFINITION",
		BuiltIn: true,
	}
	schema, err := gqlparser.LoadSchema(src, builtin)
	require.NoError(t, err)
	directives := map[string]*codegen.Directive{}
	for _, name := range []string{"declared", "added"} {
		directives[name] = &codegen.Directive{
			DirectiveDefinition: schema.Directives[name],
			Name:                name,
		}
	}
	d := newData(&codegen.Data{
		Config:        &config.Config{Schema: schema, Sources: []*ast.Source{src, builtin}},
		Schema:        schema,
		AllDirectives: directives,
	})
	fields := map[string]string{}
	for _, m := range d.TableMarshalers() {
		for _, f := range m.Fields {
			fields[f.Name] = m.Name
		}
	}
	require.Equal(t, map[string]string{
		"directiveDeclared": "@declared",
		"directiveAdded":    "",
	}, fields)
}

// A statement comes after those that set what it refers to, wherever the type of a list and
// that of its elements are in the slots.
func TestTableInitChunksOrder(t *testing.T) {
	refs := map[string]*config.TypeReference{}
	add := func(typ *ast.Type, def *ast.Definition, goType types.Type) {
		ref := &config.TypeReference{
			Definition: def, GQL: typ, GO: goType, IsMarshaler: true,
			Target: goType,
		}
		refs[ref.UniquenessKey()] = ref
	}
	str := types.Typ[types.String]
	for i := range 8 {
		name := fmt.Sprintf("Type%d", i)
		def := &ast.Definition{Kind: ast.Scalar, Name: name}
		elem := ast.NonNullNamedType(name, nil)
		list := ast.NonNullListType(elem, nil)
		add(elem, def, str)
		add(list, def, types.NewSlice(str))
		add(ast.NonNullListType(list, nil), def, types.NewSlice(types.NewSlice(str)))
	}
	schema := &ast.Schema{}
	d := newData(&codegen.Data{
		Config:          &config.Config{Schema: schema},
		ReferencedTypes: refs,
	})

	// The tables hold what the code of plugins calls, also where the runtime could derive it.
	d.shared.pluginCalls = map[string]callForms{}
	for _, ref := range refs {
		d.shared.pluginCalls[ref.MarshalFunc()] = callForms{}
		d.shared.pluginCalls[ref.UnmarshalFunc()] = callForms{}
	}
	info, err := newTableInfo(d)
	require.NoError(t, err)
	d.info = info

	set, references := map[string]bool{}, 0
	assignment := regexp.MustCompile(`^t\.([\pL\d_]+) = `)
	reference := regexp.MustCompile(`\bt\.((?:un)?marshal[\pL\d_]+)`)
	for _, chunk := range d.TableInitChunks() {
		for _, line := range chunk.Lines {
			name := assignment.FindStringSubmatch(line)
			if name == nil {
				continue
			}
			for _, ref := range reference.FindAllStringSubmatch(line[len(name[0]):], -1) {
				require.True(t, set[ref[1]], "%s refers to %s", line, ref[1])
				references++
			}
			set[name[1]] = true
		}
	}
	require.Len(t, set, 2*len(refs))
	require.Positive(t, references)
}
