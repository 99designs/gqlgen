package federation

//go:generate go run ../../testdata/gqlgen.go -config testdata/entityinterfaces/interface.yml

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/plugin/federation/fieldset"
)

func TestNew(t *testing.T) {
	t.Parallel()

	t.Run("success_no_options", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Options: map[string]bool{},
			},
		}
		plugin, err := New(1, cfg)
		require.NoError(t, err)
		assert.NotNil(t, plugin)
	})

	t.Run("success_computed", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Version: 2,
				Options: map[string]bool{
					"computed_requires": true,
				},
			},
			CallArgumentDirectivesWithNull: true,
		}
		plugin, err := New(1, cfg)
		require.NoError(t, err)
		assert.NotNil(t, plugin)
	})

	t.Run("error_computed_verion_1", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Version: 1,
				Options: map[string]bool{
					"computed_requires": true,
				},
			},
			CallArgumentDirectivesWithNull: true,
		}
		plugin, err := New(1, cfg)
		require.Error(t, err)
		assert.Nil(t, plugin)
	})

	t.Run("error_computed_CallArgumentDirectivesWithNull_is_false", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Version: 2,
				Options: map[string]bool{
					"computed_requires": true,
				},
			},
			CallArgumentDirectivesWithNull: false,
		}
		plugin, err := New(1, cfg)
		require.Error(t, err)
		assert.Nil(t, plugin)
	})

	t.Run("error_both_explicit_and_computed_set", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Version: 2,
				Options: map[string]bool{
					"explicit_requires": true,
					"computed_requires": true,
				},
			},
		}

		plugin, err := New(1, cfg)
		require.Error(t, err)
		assert.Nil(t, plugin)
	})

	t.Run("success_preloaded", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Version: 2,
				Options: map[string]bool{
					"preloaded_requires": true,
				},
			},
		}
		plugin, err := New(1, cfg)
		require.NoError(t, err)
		require.NotNil(t, plugin)
		assert.True(t, plugin.PackageOptions.PreloadedRequires)
	})

	t.Run("error_preloaded_with_explicit_requires", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Version: 2,
				Options: map[string]bool{
					"preloaded_requires": true,
					"explicit_requires":  true,
				},
			},
		}
		plugin, err := New(1, cfg)
		require.Error(t, err)
		assert.Nil(t, plugin)
	})

	t.Run("error_preloaded_with_computed_requires", func(t *testing.T) {
		cfg := &config.Config{
			Federation: config.PackageConfig{
				Version: 2,
				Options: map[string]bool{
					"preloaded_requires": true,
					"computed_requires":  true,
				},
			},
			CallArgumentDirectivesWithNull: true,
		}
		plugin, err := New(1, cfg)
		require.Error(t, err)
		assert.Nil(t, plugin)
	})
}

func TestAssignKeyFieldGoNames(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		fields [][]string
		want   []string
	}{
		"no collision keeps plain names": {
			fields: [][]string{{"id"}, {"name"}},
			want:   []string{"ID", "Name"},
		},
		"flat vs nested collision is suffixed": {
			fields: [][]string{{"id"}, {"i", "d"}},
			want:   []string{"ID", "ID2"},
		},
		"three-way collision increments": {
			fields: [][]string{{"id"}, {"i", "d"}, {"i", "d"}},
			want:   []string{"ID", "ID2", "ID3"},
		},
		"collision after an unrelated field": {
			fields: [][]string{{"name"}, {"id"}, {"i", "d"}},
			want:   []string{"Name", "ID", "ID2"},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			keyFields := make([]*KeyField, len(tc.fields))
			for i, f := range tc.fields {
				keyFields[i] = &KeyField{Field: fieldset.Field(f)}
			}

			assignKeyFieldGoNames(keyFields)

			got := make([]string, len(keyFields))
			seen := make(map[string]bool, len(keyFields))
			for i, kf := range keyFields {
				got[i] = kf.GoName
				assert.False(
					t,
					seen[kf.GoName],
					"names must be unique, got duplicate %q",
					kf.GoName,
				)
				seen[kf.GoName] = true
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidateComputedFields(t *testing.T) {
	t.Parallel()

	field := func(name string, dirs ...string) *ast.FieldDefinition {
		fd := &ast.FieldDefinition{Name: name}
		for _, d := range dirs {
			fd.Directives = append(fd.Directives, &ast.Directive{Name: d})
		}
		return fd
	}
	def := func(fields ...*ast.FieldDefinition) *ast.Definition {
		return &ast.Definition{Name: "T", Fields: fields}
	}

	cases := map[string]struct {
		def         *ast.Definition
		strategy    RequiresStrategy
		wantErr     bool
		errContains string
	}{
		"no @computedRequires is fine": {
			def:      def(field("a", dirNameRequires)),
			strategy: RequiresDefault,
		},
		"@computedRequires on a @requires field is fine": {
			def:      def(field("a", dirNameRequires, dirNameComputedRequires)),
			strategy: RequiresDefault,
		},
		"@computedRequires without @requires is rejected": {
			def:         def(field("a", dirNameComputedRequires)),
			strategy:    RequiresDefault,
			wantErr:     true,
			errContains: "only applies to @requires fields",
		},
		"@computedRequires with the explicit strategy is rejected": {
			def:         def(field("a", dirNameRequires, dirNameComputedRequires)),
			strategy:    RequiresExplicit,
			wantErr:     true,
			errContains: "cannot be combined with the explicit",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := validateComputedFields(tc.def, tc.strategy)
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.errContains)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestResolveRequiresStrategy(t *testing.T) {
	t.Parallel()

	entityResolverDef := func(args ...*ast.Argument) *ast.Definition {
		return &ast.Definition{
			Name: "T",
			Directives: ast.DirectiveList{
				{Name: dirNameEntityResolver, Arguments: ast.ArgumentList(args)},
			},
		}
	}
	requiresArg := func(v string) *ast.Argument {
		return &ast.Argument{
			Name:  "requires",
			Value: &ast.Value{Raw: v, Kind: ast.StringValue},
		}
	}

	cases := map[string]struct {
		def         *ast.Definition
		multi       bool
		perEntity   bool
		pkg         PackageOptions
		want        RequiresStrategy
		wantErr     bool
		errContains string
	}{
		"no directive falls back to default": {
			def:  &ast.Definition{Name: "T"},
			want: RequiresDefault,
		},
		"no directive falls back to package computed": {
			def:  &ast.Definition{Name: "T"},
			pkg:  PackageOptions{ComputedRequires: true},
			want: RequiresComputed,
		},
		"directive overrides package default": {
			def:  entityResolverDef(requiresArg("explicit")),
			pkg:  PackageOptions{ComputedRequires: true},
			want: RequiresExplicit,
		},
		"directive computed is rejected, pointing at the package option": {
			def:         entityResolverDef(requiresArg("computed")),
			wantErr:     true,
			errContains: optionComputedRequires,
		},
		"directive preloaded on multi": {
			def:   entityResolverDef(requiresArg("preloaded")),
			multi: true,
			want:  RequiresPreloaded,
		},
		"preloaded without multi is an error": {
			def:         entityResolverDef(requiresArg("preloaded")),
			multi:       false,
			wantErr:     true,
			errContains: `@entityResolver(requires: "preloaded") requires multi: true`,
		},
		"preloaded from the package option names the option": {
			def:         &ast.Definition{Name: "T"},
			pkg:         PackageOptions{PreloadedRequires: true},
			wantErr:     true,
			errContains: "the preloaded_requires option requires multi: true",
		},
		"preloaded per entity needs no multi": {
			def:       entityResolverDef(requiresArg("preloaded")),
			perEntity: true,
			want:      RequiresPreloaded,
		},
		"unknown strategy is an error": {
			def:     entityResolverDef(requiresArg("bogus")),
			wantErr: true,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := &Federation{PackageOptions: tc.pkg}
			got, err := f.resolveRequiresStrategy(tc.def, tc.multi, tc.perEntity)
			if tc.wantErr {
				require.Error(t, err)
				if tc.errContains != "" {
					assert.Contains(t, err.Error(), tc.errContains)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestWithEntities(t *testing.T) {
	f, cfg := load(t, "testdata/allthethings/gqlgen.yml")

	require.Equal(
		t,
		[]string{
			"ExternalExtension",
			"Hello",
			"MoreNesting",
			"MultiHelloMultiKey",
			"NestedKey",
			"VeryNestedKey",
			"World",
		},
		cfg.Schema.Types["_Entity"].Types,
	)

	require.Len(t, cfg.Schema.Types["Entity"].Fields, 8)

	require.Equal(t, "findExternalExtensionByUpc", cfg.Schema.Types["Entity"].Fields[0].Name)
	require.Equal(t, "findHelloByName", cfg.Schema.Types["Entity"].Fields[1].Name)
	// missing on purpose: all @external fields:
	// require.Equal(t, "findMoreNestingByID", cfg.Schema.Types["Entity"].Fields[2].Name)
	require.Equal(t, "findManyMultiHelloMultiKeyByNames", cfg.Schema.Types["Entity"].Fields[2].Name)
	require.Equal(t, "findManyMultiHelloMultiKeyByKey2s", cfg.Schema.Types["Entity"].Fields[3].Name)
	require.Equal(t, "findNestedKeyByIDAndHelloName", cfg.Schema.Types["Entity"].Fields[4].Name)
	require.Equal(
		t,
		"findVeryNestedKeyByIDAndHelloNameAndWorldFooAndWorldBarAndMoreWorldFoo",
		cfg.Schema.Types["Entity"].Fields[5].Name,
	)
	require.Equal(t, "findWorldByFoo", cfg.Schema.Types["Entity"].Fields[6].Name)
	require.Equal(t, "findWorldByBar", cfg.Schema.Types["Entity"].Fields[7].Name)

	require.NoError(t, f.MutateConfig(cfg))

	require.Len(t, f.Entities, 7)

	require.Equal(t, "ExternalExtension", f.Entities[0].Name)
	require.Len(t, f.Entities[0].Resolvers, 1)
	require.Len(t, f.Entities[0].Resolvers[0].KeyFields, 1)
	require.Equal(t, "upc", f.Entities[0].Resolvers[0].KeyFields[0].Definition.Name)
	require.Equal(t, "String", f.Entities[0].Resolvers[0].KeyFields[0].Definition.Type.Name())

	require.Equal(t, "Hello", f.Entities[1].Name)
	require.Len(t, f.Entities[1].Resolvers, 1)
	require.Len(t, f.Entities[1].Resolvers[0].KeyFields, 1)
	require.Equal(t, "name", f.Entities[1].Resolvers[0].KeyFields[0].Definition.Name)
	require.Equal(t, "String", f.Entities[1].Resolvers[0].KeyFields[0].Definition.Type.Name())

	require.Equal(t, "MoreNesting", f.Entities[2].Name)
	require.Empty(t, f.Entities[2].Resolvers)

	require.Equal(t, "MultiHelloMultiKey", f.Entities[3].Name)
	require.Len(t, f.Entities[3].Resolvers, 2)
	require.Len(t, f.Entities[3].Resolvers[0].KeyFields, 1)
	require.Len(t, f.Entities[3].Resolvers[1].KeyFields, 1)
	require.Equal(t, "name", f.Entities[3].Resolvers[0].KeyFields[0].Definition.Name)
	require.Equal(t, "String", f.Entities[3].Resolvers[0].KeyFields[0].Definition.Type.Name())
	require.Equal(t, "key2", f.Entities[3].Resolvers[1].KeyFields[0].Definition.Name)
	require.Equal(t, "String", f.Entities[3].Resolvers[1].KeyFields[0].Definition.Type.Name())

	require.Equal(t, "NestedKey", f.Entities[4].Name)
	require.Len(t, f.Entities[4].Resolvers, 1)
	require.Len(t, f.Entities[4].Resolvers[0].KeyFields, 2)
	require.Equal(t, "id", f.Entities[4].Resolvers[0].KeyFields[0].Definition.Name)
	require.Equal(t, "String", f.Entities[4].Resolvers[0].KeyFields[0].Definition.Type.Name())
	require.Equal(t, "helloName", f.Entities[4].Resolvers[0].KeyFields[1].Definition.Name)
	require.Equal(t, "String", f.Entities[4].Resolvers[0].KeyFields[1].Definition.Type.Name())

	require.Equal(t, "VeryNestedKey", f.Entities[5].Name)
	require.Len(t, f.Entities[5].Resolvers, 1)
	require.Len(t, f.Entities[5].Resolvers[0].KeyFields, 5)
	require.Equal(t, "id", f.Entities[5].Resolvers[0].KeyFields[0].Definition.Name)
	require.Equal(t, "String", f.Entities[5].Resolvers[0].KeyFields[0].Definition.Type.Name())
	require.Equal(t, "helloName", f.Entities[5].Resolvers[0].KeyFields[1].Definition.Name)
	require.Equal(t, "String", f.Entities[5].Resolvers[0].KeyFields[1].Definition.Type.Name())
	require.Equal(t, "worldFoo", f.Entities[5].Resolvers[0].KeyFields[2].Definition.Name)
	require.Equal(t, "String", f.Entities[5].Resolvers[0].KeyFields[2].Definition.Type.Name())
	require.Equal(t, "worldBar", f.Entities[5].Resolvers[0].KeyFields[3].Definition.Name)
	require.Equal(t, "Int", f.Entities[5].Resolvers[0].KeyFields[3].Definition.Type.Name())
	require.Equal(t, "moreWorldFoo", f.Entities[5].Resolvers[0].KeyFields[4].Definition.Name)
	require.Equal(t, "String", f.Entities[5].Resolvers[0].KeyFields[4].Definition.Type.Name())

	require.Len(t, f.Entities[5].Requires, 2)
	require.Equal(t, "id", f.Entities[5].Requires[0].Name)
	require.Equal(t, "helloSecondary", f.Entities[5].Requires[1].Name)

	require.Equal(t, "World", f.Entities[6].Name)
	require.Len(t, f.Entities[6].Resolvers, 2)
	require.Len(t, f.Entities[6].Resolvers[0].KeyFields, 1)
	require.Equal(t, "foo", f.Entities[6].Resolvers[0].KeyFields[0].Definition.Name)
	require.Equal(t, "String", f.Entities[6].Resolvers[0].KeyFields[0].Definition.Type.Name())
	require.Len(t, f.Entities[6].Resolvers[1].KeyFields, 1)
	require.Equal(t, "bar", f.Entities[6].Resolvers[1].KeyFields[0].Definition.Name)
	require.Equal(t, "Int", f.Entities[6].Resolvers[1].KeyFields[0].Definition.Type.Name())
}

func TestNoEntities(t *testing.T) {
	f, cfg := load(t, "testdata/entities/nokey.yml")

	err := f.MutateConfig(cfg)
	require.NoError(t, err)
	require.Empty(t, f.Entities)
}

func TestUnusedInterfaceKeyDirective(t *testing.T) {
	f, cfg := load(t, "testdata/interfaces/unused_key.yml")

	err := f.MutateConfig(cfg)
	require.NoError(t, err)
	require.Empty(t, f.Entities)
}

func TestInterfaceKeyDirective(t *testing.T) {
	f, cfg := load(t, "testdata/interfaces/key.yml")

	err := f.MutateConfig(cfg)
	require.NoError(t, err)
	require.Len(t, cfg.Schema.Types["_Entity"].Types, 1)
	require.Len(t, f.Entities, 2)
}

func TestInterfaceExtendsDirective(t *testing.T) {
	require.Panics(t, func() {
		load(t, "testdata/interfaces/extends.yml")
	})
}

func TestEntityInterfaces(t *testing.T) {
	f, cfg := load(t, "testdata/entityinterfaces/interface.yml")
	err := f.MutateConfig(cfg)

	require.NoError(t, err)
	require.Len(t, f.Entities[0].Resolvers, 1)
	require.Equal(t, "Hello", f.Entities[0].Name)
	require.NotEmpty(t, f.Entities[1].Resolvers)
}

func TestCodeGeneration(t *testing.T) {
	f, cfg := load(t, "testdata/allthethings/gqlgen.yml")

	require.Len(t, cfg.Schema.Types["_Entity"].Types, 7)
	require.Len(t, f.Entities, 7)

	require.NoError(t, f.MutateConfig(cfg))

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)
	require.NoError(t, f.GenerateCode(data))
}

func TestCodeGenerationFederation2(t *testing.T) {
	f, cfg := load(t, "testdata/federation2/federation2.yml")
	err := f.MutateConfig(cfg)

	require.NoError(t, err)
	require.Equal(t, "ExternalExtension", f.Entities[0].Name)
	require.Len(t, f.Entities[0].Resolvers, 1)
	require.Equal(t, "Hello", f.Entities[1].Name)
	require.Empty(t, f.Entities[1].Resolvers)
	require.Equal(t, "World", f.Entities[2].Name)
	require.Empty(t, f.Entities[2].Resolvers)

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)
	require.NoError(t, f.GenerateCode(data))
}

// This test is to ensure that the input arguments are not
// changed when cfg.OmitSliceElementPointers is false OR true
func TestMultiWithOmitSliceElemPointersCfg(t *testing.T) {
	staticRepsString := "reps: [HelloByNamesInput]!"
	t.Run("OmitSliceElementPointers true", func(t *testing.T) {
		f, cfg := load(t, "testdata/multi/multi.yml")
		cfg.OmitSliceElementPointers = true
		err := f.MutateConfig(cfg)
		require.NoError(t, err)
		require.Len(t, cfg.Schema.Types["_Entity"].Types, 1)
		require.Len(t, f.Entities, 1)

		entityGraphqlGenerated := false
		for _, source := range cfg.Sources {
			if source.Name != "federation/entity.graphql" {
				continue
			}
			entityGraphqlGenerated = true
			require.Contains(t, source.Input, staticRepsString)
		}
		require.True(t, entityGraphqlGenerated)
	})

	t.Run("OmitSliceElementPointers false", func(t *testing.T) {
		f, cfg := load(t, "testdata/multi/multi.yml")
		cfg.OmitSliceElementPointers = false
		err := f.MutateConfig(cfg)
		require.NoError(t, err)
		require.Len(t, cfg.Schema.Types["_Entity"].Types, 1)
		require.Len(t, f.Entities, 1)

		entityGraphqlGenerated := false
		for _, source := range cfg.Sources {
			if source.Name != "federation/entity.graphql" {
				continue
			}
			entityGraphqlGenerated = true
			require.Contains(t, source.Input, staticRepsString)
		}
		require.True(t, entityGraphqlGenerated)
	})
}

func TestRequiresSelection(t *testing.T) {
	// The resolver directive and the @requires field vary; the rest of the
	// schema gives the selections a union, an interface and objects.
	schema := func(resolver, field string) string {
		return `
			type Person @key(fields: "id") ` + resolver + ` {
				id: ID!
				gender: Gender @external
				pet: Pet @external
				home: Home @external
				` + field + `
			}
			union Gender = Male | Female
			type Male { description: String }
			type Female { description: String }
			interface Pet { name: String }
			type Dog implements Pet { name: String }
			type Home { city: String }`
	}
	cases := map[string]struct {
		resolver string
		field    string
		err      string // part of the error; "" for none
	}{
		"default through an inline fragment": {
			field: `greeting: String @requires(fields: "gender { ... on Male { description } }")`,
			err: `entity "Person" field "greeting": ` +
				`@requires(fields: "gender { ... on Male { description } }") ` +
				`selects description inside an inline fragment on Male; the default strategy`,
		},
		"default selecting __typename": {
			field: `greeting: String @requires(fields: "gender { __typename }")`,
			err: `entity "Person" field "greeting": @requires(fields: "gender { __typename }") ` +
				`selects __typename; the default strategy`,
		},
		"default through an interface": {
			field: `greeting: String @requires(fields: "pet { name }")`,
			err: `entity "Person" field "greeting": @requires(fields: "pet { name }") ` +
				`selects name through interface Pet; the default strategy`,
		},
		"default selecting no field": {
			field: `greeting: String @requires(fields: "home { street }")`,
			err: `entity "Person" field "greeting": @requires(fields: "home { street }") ` +
				`selects street, which is not a field of Home; the default strategy`,
		},
		"preloaded through an inline fragment": {
			resolver: `@entityResolver(multi: true, requires: "preloaded")`,
			field:    `greeting: String @requires(fields: "gender { ... on Female { description } }")`,
			err: `entity "Person" field "greeting": ` +
				`@requires(fields: "gender { ... on Female { description } }") ` +
				`selects description inside an inline fragment on Female; the preloaded strategy`,
		},
		"invalid field set": {
			field: `greeting: String @requires(fields: "home { city")`,
			err:   `entity "Person" field "greeting": @requires: invalid field set "home { city"`,
		},
		"default through objects": {
			field: `greeting: String @requires(fields: "home { city }")`,
		},
		"explicit reads any selection": {
			resolver: `@entityResolver(requires: "explicit")`,
			field: `greeting: String @requires(fields: ` +
				`"gender { __typename ... on Male { description } } pet { name }")`,
		},
		"computed field reads any selection": {
			field: `greeting: String @computedRequires @requires(fields: ` +
				`"gender { __typename ... on Male { description } } pet { name }")`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := injectFederation(
				t,
				schema(tc.resolver, tc.field),
				func(cfg *config.Config) {
					// Computed @requires needs it; the other strategies ignore it.
					cfg.CallArgumentDirectivesWithNull = true
				},
			)
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
}

// keySelectionSchema declares entity P with key and extra, inside the schema
// TestKeySelection and TestKeySelectionFederation1 share.
func keySelectionSchema(key, external string) string {
	return fmt.Sprintf(`
		type P implements Node & Friendly @key(fields: %s) {
			id: ID!%[2]s
			friend: Dog%[2]s
			count(x: Int): Int%[2]s
			tags: [String!]%[2]s
			pet: Pet%[2]s
			pets: [Pet!]%[2]s
			owner: Owner%[2]s
			home: Home%[2]s
			homes: [Home!]%[2]s
		}
		interface Node { id: ID! }
		interface Friendly { friend: Pet }
		interface Place { city: String }
		interface Pet { name: String }
		type Dog implements Pet { name: String }
		union Owner = Dog
		union Keyed = P | Dog
		type Home implements Place { city: String pet: Pet }`,
		key, external)
}

func TestKeySelection(t *testing.T) {
	// Each key runs on every path that reads @key: resolvers are built, the
	// entity is not resolvable, and either of those with every field
	// @external, which returns before building resolvers.
	shapes := map[string]struct {
		resolvable string
		external   string
	}{
		"resolvable":      {},
		"not resolvable":  {resolvable: ", resolvable: false"},
		"external fields": {external: " @external"},
		"external fields, not resolvable": {
			resolvable: ", resolvable: false",
			external:   " @external",
		},
	}
	const abstract = "a key field cannot have an interface or union type"
	cases := map[string]struct {
		fields string
		err    string // part of the error; "" for none
	}{
		"alias": {
			fields: "a: id",
			err:    `@key on "P": invalid field set "a: id": alias "a" is not allowed`,
		},
		"fragment spread": {
			fields: "...F",
			err:    `@key on "P": invalid field set "...F": fragment spread "F" is not allowed`,
		},
		"directive": {
			fields: "id @skip(if: true)",
			err: `@key on "P": invalid field set "id @skip(if: true)": ` +
				`directive @skip is not allowed`,
		},
		"unclosed brace": {
			fields: "home { city",
			err:    `@key on "P": invalid field set "home { city"`,
		},
		"stray brace": {
			fields: "id }",
			err:    `@key on "P": invalid field set "id }"`,
		},
		"undefined field": {
			fields: "nope",
			err:    `@key(fields: "nope") on "P": Cannot query field "nope" on type "P".`,
		},
		"inline fragment narrowing a field's type": {
			fields: "home { ... on Dog { name } }",
			err: `@key(fields: "home { ... on Dog { name } }") on "P": ` +
				`Fragment cannot be spread here as objects of type "Home" can never be of type "Dog".`,
		},
		"inline fragment on an interface the entity does not implement": {
			fields: "... on Place { id }",
			err: `@key(fields: "... on Place { id }") on "P": ` +
				`Cannot query field "id" on type "Place".`,
		},
		"inline fragment on an interface without the field": {
			fields: "... on Node { tags }",
			err: `@key(fields: "... on Node { tags }") on "P": ` +
				`Cannot query field "tags" on type "Node".`,
		},
		"interface field of an inline fragment": {
			fields: "... on Friendly { friend { name } }",
			err: `@key(fields: "... on Friendly { friend { name } }") on "P" selects friend.name: ` +
				`Friendly.friend has interface type Pet; ` + abstract,
		},
		"__typename through an interface": {
			fields: "id pet { __typename }",
			err: `@key(fields: "id pet { __typename }") on "P" selects pet.__typename: ` +
				`P.pet has interface type Pet; ` + abstract,
		},
		"__typename of a scalar": {
			fields: "id { __typename }",
			err: `@key(fields: "id { __typename }") on "P": ` +
				`Field "id" must not have a selection since type "ID" has no subfields.`,
		},
		"__typename passed arguments": {
			fields: "__typename(x: 1) id",
			err: `@key(fields: "__typename(x: 1) id") on "P": ` +
				`Unknown argument "x" on field "P.__typename".`,
		},
		"field passed arguments it does not define": {
			fields: "id(x: 1)",
			err:    `@key(fields: "id(x: 1)") on "P": Unknown argument "x" on field "P.id".`,
		},
		"field that takes arguments": {
			fields: "count",
			err: `@key(fields: "count") on "P" selects count: ` +
				`P.count takes arguments; a key field cannot`,
		},
		"interface field": {
			fields: "pet { name }",
			err: `@key(fields: "pet { name }") on "P" selects pet.name: ` +
				`P.pet has interface type Pet; ` + abstract,
		},
		"nested interface field": {
			fields: "home { pet { name } }",
			err: `@key(fields: "home { pet { name } }") on "P" selects home.pet.name: ` +
				`Home.pet has interface type Pet; ` + abstract,
		},
		"list of interfaces": {
			fields: "pets { name }",
			err: `@key(fields: "pets { name }") on "P" selects pets.name: ` +
				`P.pets has interface type [Pet!]; ` + abstract,
		},
		"field through a list": {
			fields: "homes { city }",
			err: `@key(fields: "homes { city }") on "P" selects homes.city: ` +
				`P.homes has list type [Home!]; gqlgen cannot look up a key field through a list`,
		},
		"union field": {
			fields: "owner { __typename }",
			err: `@key(fields: "owner { __typename }") on "P" selects owner.__typename: ` +
				`P.owner has union type Owner; ` + abstract,
		},
		"object field without its fields": {
			fields: "home",
			err: `@key(fields: "home") on "P": ` +
				`Field "home" of type "Home" must have a selection of subfields.`,
		},
		"nested inline fragment on an interface the entity does not implement": {
			fields: "... on Place { ... on Node { id } }",
			err: `@key(fields: "... on Place { ... on Node { id } }") on "P": ` +
				`Fragment cannot be spread here as objects of type "Place" can never be of type "Node".`,
		},
		"nested inline fragment on another type": {
			fields: "... on Dog { ... on Node { id } }",
			err: `@key(fields: "... on Dog { ... on Node { id } }") on "P": ` +
				`Fragment cannot be spread here as objects of type "Dog" can never be of type "Node".`,
		},
		"inline fragment on a union with the entity": {
			fields: "... on Keyed { id }",
			err: `@key(fields: "... on Keyed { id }") on "P": ` +
				`Cannot query field "id" on type "Keyed".`,
		},
		"inline fragment on a union with the entity, inside the entity": {
			fields: "... on Keyed { ... on P { id } }",
			err: `@key(fields: "... on Keyed { ... on P { id } }") on "P" selects id: ` +
				`id is inside an inline fragment on Keyed; a key selects fields of P itself`,
		},
		"field":                               {fields: "id"},
		"nested field":                        {fields: "home { city }"},
		"list field":                          {fields: "tags"},
		"inline fragment on the entity":       {fields: "... on P { id }"},
		"inline fragment on a field's type":   {fields: "home { ... on Home { city } }"},
		"inline fragment without a condition": {fields: "... { id }"},
		"inline fragment on an interface":     {fields: "... on Node { id }"},
		"inline fragment on an interface of a field's type": {
			fields: "home { ... on Place { city } }",
		},
		"__typename":                       {fields: "__typename id"},
		"__typename of a field":            {fields: "home { __typename city }"},
		"__typename in an inline fragment": {fields: "... on Node { __typename id }"},
	}
	for shapeName, shape := range shapes {
		for name, tc := range cases {
			t.Run(shapeName+"/"+name, func(t *testing.T) {
				key := fmt.Sprintf("%q%s", tc.fields, shape.resolvable)
				_, _, err := injectFederation(t, keySelectionSchema(key, shape.external), nil)
				if tc.err == "" {
					require.NoError(t, err)
					return
				}
				require.ErrorContains(t, err, "schema.graphql:")
				require.ErrorContains(t, err, tc.err)
			})
		}
	}
}

func TestKeySelectionFederation1(t *testing.T) {
	// Federation 1 composition checks only a key's top-level fields for an
	// interface or union type.
	cases := map[string]struct {
		fields string
		err    string // part of the error; "" for none
	}{
		"interface field": {
			fields: "pet { name }",
			err: `@key(fields: "pet { name }") on "P" selects pet.name: ` +
				`P.pet has interface type Pet; a key field cannot have an interface or union type`,
		},
		"union field": {
			fields: "owner { __typename }",
			err: `@key(fields: "owner { __typename }") on "P" selects owner.__typename: ` +
				`P.owner has union type Owner; a key field cannot have an interface or union type`,
		},
		"nested interface field": {fields: "home { pet { name } }"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := injectFederation(
				t,
				keySelectionSchema(fmt.Sprintf("%q", tc.fields), ""),
				func(cfg *config.Config) { cfg.Federation.Version = 1 },
			)
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
}

func TestKeyFields(t *testing.T) {
	// __typename is not a key field, and an inline fragment adds nothing to one.
	for key, want := range map[string][]string{
		"__typename id":                  {"id: ID!"},
		"id home { city __typename }":    {"id: ID!", "homeCity: String"},
		"... on Node { id }":             {"id: ID!"},
		"home { ... on Place { city } }": {"homeCity: String"},
	} {
		t.Run(key, func(t *testing.T) {
			f, _, err := injectFederation(t, keySelectionSchema(fmt.Sprintf("%q", key), ""), nil)
			require.NoError(t, err)
			require.Len(t, f.Entities, 1)
			require.Len(t, f.Entities[0].Resolvers, 1)
			var got []string
			for _, field := range f.Entities[0].Resolvers[0].KeyFields {
				got = append(got, field.Definition.Name+": "+field.Definition.Type.String())
			}
			require.Equal(t, want, got)
		})
	}
}

func TestKeyFieldTypeFromEntity(t *testing.T) {
	// A key field selected through an interface has the type the entity gives
	// it, which can be narrower than the interface's.
	cases := map[string]struct {
		key  string
		want []string
	}{
		"interface field": {key: "... on N { id }", want: []string{"id: ID!"}},
		"nested interface field": {
			key:  "home { ... on Place { city } }",
			want: []string{"homeCity: String!"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, _, err := injectFederation(t, fmt.Sprintf(`
				type E implements N @key(fields: %q) { id: ID! home: Home }
				interface N { id: ID }
				interface Place { city: String }
				type Home implements Place { city: String! }`, tc.key), nil)
			require.NoError(t, err)
			require.Len(t, f.Entities, 1)
			require.Len(t, f.Entities[0].Resolvers, 1)
			var got []string
			for _, field := range f.Entities[0].Resolvers[0].KeyFields {
				got = append(got, field.Definition.Name+": "+field.Definition.Type.String())
			}
			require.Equal(t, tc.want, got)
		})
	}
}

func TestKeyWithoutFields(t *testing.T) {
	// A resolver needs a value to look the entity up by; an entity without
	// resolvers does not.
	_, _, err := injectFederation(t, keySelectionSchema(`"__typename"`, ""), nil)
	require.ErrorContains(t, err, "schema.graphql:")
	require.ErrorContains(t, err,
		`@key(fields: "__typename") on "P" selects no field to look P up by`)

	_, _, err = injectFederation(t, keySelectionSchema(`"__typename", resolvable: false`, ""), nil)
	require.NoError(t, err)
	_, _, err = injectFederation(t, keySelectionSchema(`"__typename"`, " @external"), nil)
	require.NoError(t, err)
}

func TestKeyResolvable(t *testing.T) {
	// resolvable belongs to each @key: only a key the router can resolve by
	// gets a resolver, whatever the order of the keys.
	cases := map[string]struct {
		keys   string // @key directives on P
		fields string
		want   []string // P's resolver names
	}{
		"every key resolvable": {
			keys:   `@key(fields: "id") @key(fields: "sku")`,
			fields: "id: ID! sku: String!",
			want:   []string{"findPByID", "findPBySku"},
		},
		"a resolvable key after one that is not": {
			keys:   `@key(fields: "id", resolvable: false) @key(fields: "sku")`,
			fields: "id: ID! sku: String! @external",
			want:   []string{"findPBySku"},
		},
		"a resolvable key before one that is not": {
			keys:   `@key(fields: "sku") @key(fields: "id", resolvable: false)`,
			fields: "id: ID! sku: String! @external",
			want:   []string{"findPBySku"},
		},
		"a resolvable key sharing a field with one that is not": {
			keys:   `@key(fields: "id sku", resolvable: false) @key(fields: "id")`,
			fields: "id: ID! sku: String!",
			want:   []string{"findPByID"},
		},
		"no resolvable key": {
			keys:   `@key(fields: "id", resolvable: false) @key(fields: "sku", resolvable: false)`,
			fields: "id: ID! sku: String!",
		},
		"no resolvable key, with a field of this subgraph": {
			keys:   `@key(fields: "id", resolvable: false)`,
			fields: "id: ID! name: String",
		},
		"every field external": {
			keys:   `@key(fields: "id")`,
			fields: "id: ID! @external",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, _, err := injectFederation(t, "type P "+tc.keys+" { "+tc.fields+" }", nil)
			require.NoError(t, err)
			require.Len(t, f.Entities, 1)
			var got []string
			for _, resolver := range f.Entities[0].Resolvers {
				got = append(got, resolver.ResolverName)
			}
			require.Equal(t, tc.want, got)
		})
	}
}

func TestHandlesRequiresArgumentCorrectlyIfNoSpace(t *testing.T) {
	requiresFieldSet := fieldset.New("foo bar baz(limit:4)", nil)
	assert.Len(t, requiresFieldSet, 3)
	assert.Equal(t, "Foo", requiresFieldSet[0].ToGo())
	assert.Equal(t, "Bar", requiresFieldSet[1].ToGo())
	// Arguments select a value; they are not part of the field's name.
	assert.Equal(t, "Baz", requiresFieldSet[2].ToGo())
}

func TestHandlesArgumentGeneration(t *testing.T) {
	e := &Entity{
		Name:      "",
		Def:       nil,
		Resolvers: nil,
		Requires:  nil,
	}

	raw := "foo bar baz(limit:4)"
	requiresFieldSet := fieldset.New(raw, nil)
	for _, field := range requiresFieldSet {
		e.Requires = append(e.Requires, &Requires{
			Name:  field.ToGoPrivate(),
			Field: field,
		})
	}
}

func TestInjectSourceLate(t *testing.T) {
	_, cfg := load(t, "testdata/allthethings/gqlgen.yml")
	entityGraphqlGenerated := false
	for _, source := range cfg.Sources {
		if source.Name != "federation/entity.graphql" {
			continue
		}
		entityGraphqlGenerated = true
		require.Contains(t, source.Input, "union _Entity")
		require.Contains(t, source.Input, "type _Service {")
		require.Contains(t, source.Input, "extend type Query {")
		require.Contains(t, source.Input, "_entities(representations: [_Any!]!): [_Entity]!")
		require.Contains(t, source.Input, "_service: _Service!")
	}
	require.True(t, entityGraphqlGenerated)

	_, cfg = load(t, "testdata/entities/nokey.yml")
	entityGraphqlGenerated = false
	for _, source := range cfg.Sources {
		if source.Name != "federation/entity.graphql" {
			continue
		}
		entityGraphqlGenerated = true
		require.NotContains(t, source.Input, "union _Entity")
		require.Contains(t, source.Input, "type _Service {")
		require.Contains(t, source.Input, "extend type Query {")
		require.NotContains(t, source.Input, "_entities(representations: [_Any!]!): [_Entity]!")
		require.Contains(t, source.Input, "_service: _Service!")
	}
	require.True(t, entityGraphqlGenerated)

	_, cfg = load(t, "testdata/schema/customquerytype.yml")
	for _, source := range cfg.Sources {
		if source.Name != "federation/entity.graphql" {
			continue
		}
		require.Contains(t, source.Input, "extend type CustomQuery {")
	}
}

func load(t *testing.T, name string) (*Federation, *config.Config) {
	t.Helper()

	cfg, err := config.LoadConfig(name)
	require.NoError(t, err)

	if cfg.Federation.Version == 0 {
		cfg.Federation.Version = 1
	}

	f := &Federation{version: cfg.Federation.Version}
	s, err := f.InjectSourcesEarly()
	require.NoError(t, err)
	cfg.Sources = append(cfg.Sources, s...)
	require.NoError(t, cfg.LoadSchema())

	l, err := f.InjectSourcesLate(cfg.Schema)
	require.NoError(t, err)
	if l != nil {
		cfg.Sources = append(cfg.Sources, l...)
	}
	require.NoError(t, cfg.LoadSchema())

	require.NoError(t, cfg.Init())
	return f, cfg
}

func TestKeyFieldUndeclared(t *testing.T) {
	// A @key that references an undeclared (here, nested) field must produce a
	// clear validation error during InjectSourcesLate, not a nil pointer
	// dereference panic. See the "id order { id }" key where "order" is not
	// declared on TestEnt.
	cfg, err := config.LoadConfig("testdata/keyfieldundeclared/keyfieldundeclared.yml")
	require.NoError(t, err)
	if cfg.Federation.Version == 0 {
		cfg.Federation.Version = 1
	}

	f := &Federation{version: cfg.Federation.Version}
	early, err := f.InjectSourcesEarly()
	require.NoError(t, err)
	cfg.Sources = append(cfg.Sources, early...)
	require.NoError(t, cfg.LoadSchema())

	_, err = f.InjectSourcesLate(cfg.Schema)
	require.Error(t, err)

	// A structured, positioned error — not a panic — naming the entity, the
	// undeclared field, and the original @key(fields:) string.
	var gerr *gqlerror.Error
	require.ErrorAs(t, err, &gerr)
	require.Contains(t, gerr.Message, "TestEnt")
	require.Contains(t, gerr.Message, `Cannot query field "order"`)
	require.Contains(t, gerr.Message, "id order { id }")
	require.NotEmpty(t, gerr.Locations)
	require.Positive(t, gerr.Locations[0].Line)
}
