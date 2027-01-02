package codegen

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestField_ResolverGetter(t *testing.T) {
	todo := &ResolverDirectory{Name: "todo", Field: "Todo"}
	tests := map[string]struct {
		object         *Object
		directory      *ResolverDirectory
		wantGetter     string
		wantInvocation string
	}{
		"root package": {
			object:         &Object{Definition: &ast.Definition{Name: "user", Kind: ast.Object}},
			wantGetter:     "User()",
			wantInvocation: "User().Todos(ctx, obj)",
		},
		"schema directory": {
			object:         &Object{Definition: &ast.Definition{Name: "user", Kind: ast.Object}},
			directory:      todo,
			wantGetter:     "Todo.User()",
			wantInvocation: "Todo.User().Todos(ctx, obj)",
		},
		"input in a schema directory": {
			object: &Object{
				Definition: &ast.Definition{Name: "TodoInput", Kind: ast.InputObject},
			},
			directory:      todo,
			wantGetter:     "Todo.TodoInput()",
			wantInvocation: "Todo.TodoInput().Todos(ctx, &it, data)",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := &Field{
				FieldDefinition: &ast.FieldDefinition{Name: "todos"},
				GoFieldName:     "Todos",
				IsResolver:      true,
				Object:          tt.object,
				Directory:       tt.directory,
			}
			require.Equal(t, tt.wantGetter, f.ResolverGetter())
			require.Equal(t, tt.wantInvocation, f.ShortInvocation())
		})
	}
}

func TestObject_HasResolversIn(t *testing.T) {
	todo := &ResolverDirectory{Name: "todo", Field: "Todo"}
	o := &Object{Fields: []*Field{
		{FieldDefinition: &ast.FieldDefinition{Name: "name"}},
		{FieldDefinition: &ast.FieldDefinition{Name: "todos"}, IsResolver: true, Directory: todo},
	}}
	tests := map[string]struct {
		schemaDirectory string
		want            bool
	}{
		"directory with a resolver": {schemaDirectory: "todo", want: true},
		"root package without one":  {schemaDirectory: "", want: false},
		"other directory":           {schemaDirectory: "user", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tt.want, o.HasResolversIn(tt.schemaDirectory))
		})
	}
}
