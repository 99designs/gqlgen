package codegen

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

func TestObjectInvalidsIncrement(t *testing.T) {
	// non-concurrent: all fields are non-resolver, non-method-with-context
	sequential := &Object{Definition: &ast.Definition{Name: "Query"}}
	sequential.Fields = []*Field{
		{FieldDefinition: &ast.FieldDefinition{Name: "foo"}, Object: sequential},
	}
	assert.Equal(t, "out.Invalids++", sequential.InvalidsIncrement("out"))
	assert.Equal(t, "fs.Invalids++", sequential.InvalidsIncrement("fs"))

	// concurrent: at least one resolver field
	obj := &Object{Definition: &ast.Definition{Name: "User"}}
	obj.Fields = []*Field{
		{
			FieldDefinition: &ast.FieldDefinition{Name: "name"},
			IsResolver:      true,
			Object:          obj,
		},
	}
	assert.Equal(t, "atomic.AddUint32(&out.Invalids, 1)", obj.InvalidsIncrement("out"))
	assert.Equal(t, "atomic.AddUint32(&fs.Invalids, 1)", obj.InvalidsIncrement("fs"))
}

func TestObjectInvalidsIncrement_DisableConcurrency(t *testing.T) {
	// DisableConcurrency=true makes IsConcurrent() false even with resolver fields
	obj := &Object{
		Definition:         &ast.Definition{Name: "Mutation"},
		DisableConcurrency: true,
	}
	obj.Fields = []*Field{
		{
			FieldDefinition: &ast.FieldDefinition{Name: "createUser"},
			IsResolver:      true,
			Object:          obj,
		},
	}
	assert.Equal(t, "out.Invalids++", obj.InvalidsIncrement("out"))
}

func TestMarkRootsUsedAsFieldType(t *testing.T) {
	cases := map[string]struct {
		refTypes []string
		want     map[string]bool
	}{
		"no root referenced": {
			refTypes: []string{"User"},
			want:     map[string]bool{"Query": false, "Mutation": false, "Subscription": false},
		},
		"query referenced": {
			refTypes: []string{"Query"},
			want:     map[string]bool{"Query": true, "Mutation": false, "Subscription": false},
		},
		"mutation referenced": {
			refTypes: []string{"Mutation"},
			want:     map[string]bool{"Query": false, "Mutation": true, "Subscription": false},
		},
		"subscription stream is never marked": {
			refTypes: []string{"Subscription"},
			want:     map[string]bool{"Query": false, "Mutation": false, "Subscription": false},
		},
		"name match is case-sensitive": {
			refTypes: []string{"query"},
			want:     map[string]bool{"Query": false, "Mutation": false, "Subscription": false},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			objects := Objects{
				{Definition: &ast.Definition{Name: "Query"}, Root: true},
				{Definition: &ast.Definition{Name: "Mutation"}, Root: true},
				{Definition: &ast.Definition{Name: "Subscription"}, Root: true, Stream: true},
				{Definition: &ast.Definition{Name: "User"}},
			}
			refs := map[string]*config.TypeReference{}
			for _, typeName := range tc.refTypes {
				refs[typeName] = &config.TypeReference{
					Definition: &ast.Definition{Name: typeName},
					IsRoot:     typeName != "User",
				}
			}

			markRootsUsedAsFieldType(objects, refs)

			for objName, want := range tc.want {
				assert.Equal(t, want, objects.ByName(objName).UsedAsFieldType, objName)
			}
			assert.False(t, objects.ByName("User").UsedAsFieldType)
		})
	}
}
