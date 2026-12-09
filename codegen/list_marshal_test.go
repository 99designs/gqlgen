package codegen

import (
	"go/types"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

func TestData_ListMarshalFunc(t *testing.T) {
	plain := blockTestObject("Plain", false)
	addField(plain, "id", "ID", false)
	resolved := blockTestObject("Resolved", false)
	addField(resolved, "computed", "ID", true)

	tests := []struct {
		name       string
		sequential bool
		elem       string
		want       string
	}{
		{"option off, non-blocking element", false, "Plain", "MarshalSliceConcurrently"},
		{"option off, blocking element", false, "Resolved", "MarshalSliceConcurrently"},
		{"option on, non-blocking element", true, "Plain", "MarshalSlice"},
		{"option on, blocking element", true, "Resolved", "MarshalSliceConcurrently"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Exec.SequentialListMarshaling = tt.sequential
			d := &Data{Config: cfg, Objects: Objects{plain, resolved}}
			elem := &config.TypeReference{
				Definition: &ast.Definition{Name: tt.elem, Kind: ast.Object},
			}
			assert.Equal(t, tt.want, d.ListMarshalFunc(elem))
		})
	}
}

// blockTestObject builds an object whose fields are described by (fieldName ->
// return type name). A field is a plain inline getter unless marked resolver.
func blockTestObject(name string, disableConcurrency bool) *Object {
	return &Object{
		Definition:         &ast.Definition{Name: name},
		DisableConcurrency: disableConcurrency,
	}
}

func addField(obj *Object, name, returnType string, resolver bool) {
	f := &Field{
		FieldDefinition: &ast.FieldDefinition{Name: name},
		Object:          obj,
		IsResolver:      resolver,
	}
	if returnType != "" {
		kind := ast.Object
		if returnType == "ID" {
			kind = ast.Scalar
		}
		f.TypeReference = &config.TypeReference{
			Definition: &ast.Definition{Name: returnType, Kind: kind},
		}
	}
	obj.Fields = append(obj.Fields, f)
}

func TestData_MarshalElementCanBlock(t *testing.T) {
	// Getter: only inline getters, never blocks.
	getter := blockTestObject("Getter", false)
	addField(getter, "id", "ID", false)

	// Resolver: has a resolver field, so its marshaler dispatches and blocks.
	resolver := blockTestObject("Resolver", false)
	addField(resolver, "computed", "ID", true)

	// Transitive: only inline getters, but one points at Resolver, so resolving it
	// inline marshals a blocking type.
	transitive := blockTestObject("Transitive", false)
	addField(transitive, "child", "Resolver", false)

	// Mutation-style object: a resolver field, but concurrency disabled, so it never
	// dispatches a goroutine.
	noConcurrency := blockTestObject("NoConcurrency", true)
	addField(noConcurrency, "computed", "ID", true)

	// Directive: only inline getters, but one field runs a directive
	// implementation, which is user code and may block.
	directive := blockTestObject("Directive", false)
	addField(directive, "id", "ID", false)
	directive.Fields[0].Directives = []*Directive{{
		DirectiveDefinition: &ast.DirectiveDefinition{
			Name:      "auth",
			Locations: []ast.DirectiveLocation{ast.LocationFieldDefinition},
		},
		Name: "auth",
	}}

	// CompileTimeDirective: a directive with SkipRuntime (like @goField) never
	// runs at request time, so it does not block.
	compileTime := blockTestObject("CompileTimeDirective", false)
	addField(compileTime, "id", "ID", false)
	compileTime.Fields[0].Directives = []*Directive{{
		DirectiveDefinition: &ast.DirectiveDefinition{
			Name:      "goField",
			Locations: []ast.DirectiveLocation{ast.LocationFieldDefinition},
		},
		Name:            "goField",
		DirectiveConfig: config.DirectiveConfig{SkipRuntime: true},
	}}

	// Cycle of pure getters must terminate and report non-blocking.
	cycleA := blockTestObject("CycleA", false)
	cycleB := blockTestObject("CycleB", false)
	addField(cycleA, "b", "CycleB", false)
	addField(cycleB, "a", "CycleA", false)

	unknownChild := blockTestObject("UnknownChild", false)
	addField(unknownChild, "child", "Missing", false)
	unknownType := blockTestObject("UnknownType", false)
	addField(unknownType, "child", "", false)

	d := Data{
		Objects: Objects{
			getter,
			resolver,
			transitive,
			noConcurrency,
			directive,
			compileTime,
			cycleA,
			cycleB,
			unknownChild,
			unknownType,
		},
		Interfaces: map[string]*Interface{
			// Blocks because one implementor (Resolver) blocks.
			"Node": {
				Definition: &ast.Definition{Name: "Node"},
				Implementors: []InterfaceImplementor{
					{Definition: &ast.Definition{Name: "Getter"}},
					{Definition: &ast.Definition{Name: "Resolver"}},
				},
			},
			"UnknownImpl": {
				Definition: &ast.Definition{Name: "UnknownImpl"},
				Implementors: []InterfaceImplementor{
					{Definition: &ast.Definition{Name: "Missing"}},
				},
			},
			// All implementors are pure getters.
			"Inert": {
				Definition:   &ast.Definition{Name: "Inert"},
				Implementors: []InterfaceImplementor{{Definition: &ast.Definition{Name: "Getter"}}},
			},
			// Two steps: Transitive only blocks through its child field, and this
			// interface only blocks through Transitive.
			"Deep": {
				Definition: &ast.Definition{Name: "Deep"},
				Implementors: []InterfaceImplementor{
					{Definition: &ast.Definition{Name: "Transitive"}},
				},
			},
			// Unions are stored in Interfaces too; one blocking member blocks the union.
			"Choice": {
				Definition: &ast.Definition{Name: "Choice", Kind: ast.Union},
				Implementors: []InterfaceImplementor{
					{Definition: &ast.Definition{Name: "Getter"}},
					{Definition: &ast.Definition{Name: "Resolver"}},
				},
			},
			"InertChoice": {
				Definition: &ast.Definition{Name: "InertChoice", Kind: ast.Union},
				Implementors: []InterfaceImplementor{
					{Definition: &ast.Definition{Name: "Getter"}},
					{Definition: &ast.Definition{Name: "CycleA"}},
				},
			},
		},
	}

	ref := func(name string) *config.TypeReference {
		return &config.TypeReference{Definition: &ast.Definition{Name: name}}
	}
	kindRef := func(name string, kind ast.DefinitionKind) *config.TypeReference {
		return &config.TypeReference{Definition: &ast.Definition{Name: name, Kind: kind}}
	}

	cases := map[string]struct {
		elem *config.TypeReference
		want bool
	}{
		"pure getter object":              {elem: ref("Getter"), want: false},
		"object with resolver field":      {elem: ref("Resolver"), want: true},
		"transitively blocking object":    {elem: ref("Transitive"), want: true},
		"resolver with concurrency off":   {elem: ref("NoConcurrency"), want: false},
		"getter cycle terminates":         {elem: ref("CycleA"), want: false},
		"field with runtime directive":    {elem: ref("Directive"), want: true},
		"compile-time directive only":     {elem: ref("CompileTimeDirective"), want: false},
		"interface with blocking impl":    {elem: ref("Node"), want: true},
		"interface with only getter impl": {elem: ref("Inert"), want: false},
		"interface blocking in two steps": {elem: ref("Deep"), want: true},
		"union with blocking member":      {elem: kindRef("Choice", ast.Union), want: true},
		"union of getters only":           {elem: kindRef("InertChoice", ast.Union), want: false},
		// The template passes $type.Elem; for [[T]] that is [T], whose Definition
		// is still T, so the innermost named type decides.
		"list of lists of resolver": {elem: listOfListsElem("Resolver"), want: true},
		"list of lists of getter":   {elem: listOfListsElem("Getter"), want: false},
		"unknown child type":        {elem: ref("UnknownChild"), want: true},
		"missing child type":        {elem: ref("UnknownType"), want: true},
		"unknown implementor":       {elem: ref("UnknownImpl"), want: true},
		"scalar type":               {elem: kindRef("String", ast.Scalar), want: false},
		"enum type":                 {elem: kindRef("Color", ast.Enum), want: false},
		"unanalysed object is conservative": {
			elem: kindRef("Missing", ast.Object),
			want: true,
		},
		"nil element is conservative": {elem: nil, want: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, d.MarshalElementCanBlock(tc.elem))
		})
	}
}

// listOfListsElem returns the element reference the list template sees for a
// [[name]] field: TypeReference.Elem() of the outer list.
func listOfListsElem(name string) *config.TypeReference {
	inner := types.NewSlice(types.NewPointer(types.NewStruct(nil, nil)))
	outer := &config.TypeReference{
		Definition: &ast.Definition{Name: name, Kind: ast.Object},
		GQL:        ast.ListType(ast.ListType(ast.NamedType(name, nil), nil), nil),
		GO:         types.NewSlice(inner),
	}
	return outer.Elem()
}

// runtimeDirective returns a directive with the given locations that runs at
// request time unless skipRuntime is set.
func runtimeDirective(name string, skipRuntime bool, locs ...ast.DirectiveLocation) *Directive {
	return &Directive{
		DirectiveDefinition: &ast.DirectiveDefinition{Name: name, Locations: locs},
		Name:                name,
		DirectiveConfig:     config.DirectiveConfig{SkipRuntime: skipRuntime},
	}
}

// inputRef returns a reference to the named input object type.
func inputRef(name string) *config.TypeReference {
	return &config.TypeReference{Definition: &ast.Definition{Name: name, Kind: ast.InputObject}}
}

// TestData_MarshalElementCanBlock_QueryFieldDirective covers directives a query
// applies to a field. _fieldMiddleware runs them on plain fields too, so once
// the schema declares one that runs at request time, no object is safe to
// marshal sequentially.
func TestData_MarshalElementCanBlock_QueryFieldDirective(t *testing.T) {
	newData := func(dirs DirectiveList) *Data {
		getter := blockTestObject("Getter", false)
		addField(getter, "id", "ID", false)
		return &Data{AllDirectives: dirs, Objects: Objects{getter}}
	}
	getterRef := &config.TypeReference{
		Definition: &ast.Definition{Name: "Getter", Kind: ast.Object},
	}
	stringRef := &config.TypeReference{
		Definition: &ast.Definition{Name: "String", Kind: ast.Scalar},
	}

	runtime := newData(DirectiveList{
		"logged": runtimeDirective("logged", false, ast.LocationField),
	})
	assert.True(t, runtime.MarshalElementCanBlock(getterRef), "runtime FIELD directive")
	assert.False(t, runtime.MarshalElementCanBlock(stringRef), "scalars have no fields")

	builtIn := newData(DirectiveList{
		"skip": runtimeDirective("skip", true, ast.LocationField, ast.LocationInlineFragment),
	})
	assert.False(t, builtIn.MarshalElementCanBlock(getterRef), "SkipRuntime FIELD directive")

	definitionOnly := newData(DirectiveList{
		"auth": runtimeDirective("auth", false, ast.LocationFieldDefinition),
	})
	assert.False(t, definitionOnly.MarshalElementCanBlock(getterRef), "FIELD_DEFINITION directive")
}

// TestData_MarshalElementCanBlock_Arguments covers user code that runs while a
// field's arguments are coerced, once per list element.
func TestData_MarshalElementCanBlock_Arguments(t *testing.T) {
	newInput := func(name string) *Object {
		return &Object{Definition: &ast.Definition{Name: name, Kind: ast.InputObject}}
	}
	addInputField := func(input *Object, name string, ref *config.TypeReference) *Field {
		f := &Field{
			FieldDefinition: &ast.FieldDefinition{Name: name},
			Object:          input,
			TypeReference:   ref,
		}
		input.Fields = append(input.Fields, f)
		return f
	}

	plain := newInput("Plain")
	addInputField(
		plain,
		"s",
		&config.TypeReference{Definition: &ast.Definition{Name: "String", Kind: ast.Scalar}},
	)

	resolved := newInput("Resolved")
	addInputField(resolved, "s", nil).IsResolver = true

	fieldDirective := newInput("FieldDirective")
	addInputField(fieldDirective, "s", nil).Directives = []*Directive{
		runtimeDirective("trim", false, ast.LocationInputFieldDefinition),
	}

	objectDirective := newInput("ObjectDirective")
	objectDirective.Directives = []*Directive{
		runtimeDirective("oneOfCheck", false, ast.LocationInputObject),
	}

	nested := newInput("Nested")
	addInputField(nested, "inner", inputRef("Resolved"))

	// CycleA -> CycleB -> CycleA, and only CycleA has a resolver field. CycleB
	// blocks through CycleA even when the analysis reaches CycleB first.
	cycleB := newInput("CycleB")
	addInputField(cycleB, "a", inputRef("CycleA"))
	cycleA := newInput("CycleA")
	addInputField(cycleA, "b", inputRef("CycleB"))
	addInputField(cycleA, "s", nil).IsResolver = true

	plainCycleA := newInput("PlainCycleA")
	plainCycleB := newInput("PlainCycleB")
	addInputField(plainCycleA, "b", inputRef("PlainCycleB"))
	addInputField(plainCycleB, "a", inputRef("PlainCycleA"))

	listOf := func(ref *config.TypeReference) *config.TypeReference {
		return &config.TypeReference{
			Definition: ref.Definition,
			GQL:        ast.ListType(ast.NamedType(ref.Definition.Name, nil), nil),
		}
	}

	cases := map[string]struct {
		arg  *FieldArgument
		want bool
	}{
		"scalar argument": {arg: &FieldArgument{
			ArgumentDefinition: &ast.ArgumentDefinition{Name: "x"},
			TypeReference: &config.TypeReference{
				Definition: &ast.Definition{Name: "Int", Kind: ast.Scalar},
			},
		}, want: false},
		"argument directive": {arg: &FieldArgument{
			ArgumentDefinition: &ast.ArgumentDefinition{Name: "x"},
			TypeReference: &config.TypeReference{
				Definition: &ast.Definition{Name: "Int", Kind: ast.Scalar},
			},
			Directives: []*Directive{
				runtimeDirective("range", false, ast.LocationArgumentDefinition),
			},
		}, want: true},
		"compile-time argument directive": {arg: &FieldArgument{
			ArgumentDefinition: &ast.ArgumentDefinition{Name: "x"},
			TypeReference: &config.TypeReference{
				Definition: &ast.Definition{Name: "Int", Kind: ast.Scalar},
			},
			Directives: []*Directive{
				runtimeDirective("doc", true, ast.LocationArgumentDefinition),
			},
		}, want: false},
		"plain input": {
			arg:  &FieldArgument{TypeReference: inputRef("Plain")},
			want: false,
		},
		"input field resolver": {
			arg:  &FieldArgument{TypeReference: inputRef("Resolved")},
			want: true,
		},
		"input field directive": {
			arg:  &FieldArgument{TypeReference: inputRef("FieldDirective")},
			want: true,
		},
		"input object directive": {
			arg:  &FieldArgument{TypeReference: inputRef("ObjectDirective")},
			want: true,
		},
		"nested input resolver": {
			arg:  &FieldArgument{TypeReference: inputRef("Nested")},
			want: true,
		},
		"list of blocking input": {
			arg:  &FieldArgument{TypeReference: listOf(inputRef("Resolved"))},
			want: true,
		},
		"blocker reached via cycle": {
			arg:  &FieldArgument{TypeReference: inputRef("CycleB")},
			want: true,
		},
		"plain input cycle": {
			arg:  &FieldArgument{TypeReference: inputRef("PlainCycleA")},
			want: false,
		},
		"unknown input": {
			arg:  &FieldArgument{TypeReference: inputRef("Missing")},
			want: true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			getter := blockTestObject("Getter", false)
			addField(getter, "id", "ID", false)
			getter.Fields[0].Args = []*FieldArgument{tc.arg}
			d := &Data{
				Objects: Objects{getter},
				Inputs: Objects{
					plain, resolved, fieldDirective, objectDirective, nested,
					cycleB, cycleA, plainCycleA, plainCycleB,
				},
			}
			ref := &config.TypeReference{
				Definition: &ast.Definition{Name: "Getter", Kind: ast.Object},
			}
			assert.Equal(t, tc.want, d.MarshalElementCanBlock(ref))
		})
	}
}

// TestData_MarshalElementCanBlock_SplitSchema covers follow-schema layout, where
// each .graphql file gets its own Data holding only that file's types. Both
// interfaces are declared in a.graphql, but some implementors live in
// b.graphql. The build for a.graphql must use the schema-wide result addBuild
// shares: Node stays concurrent because its implementor in b.graphql has a
// resolver, and Inert is marshalled sequentially because its implementor in
// b.graphql is a plain object. On its own, a.graphql cannot see b.graphql's
// implementors and treats both interfaces as blocking.
func TestData_MarshalElementCanBlock_SplitSchema(t *testing.T) {
	srcA := &ast.Source{Name: "a.graphql"}
	srcB := &ast.Source{Name: "b.graphql"}

	getter := blockTestObject("Getter", false)
	getter.Position = &ast.Position{Src: srcA}
	addField(getter, "id", "ID", false)

	resolver := blockTestObject("Resolver", false)
	resolver.Position = &ast.Position{Src: srcB}
	addField(resolver, "computed", "ID", true)

	remoteGetter := blockTestObject("RemoteGetter", false)
	remoteGetter.Position = &ast.Position{Src: srcB}
	addField(remoteGetter, "id", "ID", false)

	node := &Interface{
		Definition: &ast.Definition{Name: "Node", Position: &ast.Position{Src: srcA}},
		Implementors: []InterfaceImplementor{
			{Definition: &ast.Definition{Name: "Getter"}},
			{Definition: &ast.Definition{Name: "Resolver"}},
		},
	}
	inert := &Interface{
		Definition: &ast.Definition{Name: "Inert", Position: &ast.Position{Src: srcA}},
		Implementors: []InterfaceImplementor{
			{Definition: &ast.Definition{Name: "Getter"}},
			{Definition: &ast.Definition{Name: "RemoteGetter"}},
		},
	}

	full := &Data{
		Config:     &config.Config{Exec: config.ExecConfig{SequentialListMarshaling: true}},
		Objects:    Objects{getter, resolver, remoteGetter},
		Interfaces: map[string]*Interface{"Node": node, "Inert": inert},
	}
	builds := map[string]*Data{}
	require.NoError(t, addObjects(full, &builds))
	require.NoError(t, addInterfaces(full, &builds))

	fileA := builds[filename(&ast.Position{Src: srcA}, full.Config)]
	require.NotNil(t, fileA)
	require.Len(t, fileA.Objects, 1, "a.graphql build should hold only Getter")

	nodeRef := &config.TypeReference{Definition: &ast.Definition{Name: "Node", Kind: ast.Interface}}
	inertRef := &config.TypeReference{
		Definition: &ast.Definition{Name: "Inert", Kind: ast.Interface},
	}
	assert.True(t, fileA.MarshalElementCanBlock(nodeRef))
	assert.False(t, fileA.MarshalElementCanBlock(inertRef))

	// Without the schema-wide result, the file-local analysis cannot see the
	// implementors in b.graphql and conservatively reports both as blocking.
	isolated := &Data{Objects: fileA.Objects, Interfaces: fileA.Interfaces}
	assert.True(t, isolated.MarshalElementCanBlock(nodeRef))
	assert.True(t, isolated.MarshalElementCanBlock(inertRef))
}
