package resolvergen

import (
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
	"golang.org/x/tools/go/packages"

	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/codegen/templates"
	"github.com/99designs/gqlgen/internal/rewrite"
)

func TestResolverBuild_ResolverTypeDeclarations(t *testing.T) {
	object := func(name string) *codegen.Object {
		return &codegen.Object{Definition: &ast.Definition{Name: name}}
	}

	tests := map[string]struct {
		objects               []*codegen.Object
		resolverType          string
		omitResolverEmbedding bool
		want                  string
	}{
		"no objects yields no declaration": {
			objects:      nil,
			resolverType: "Resolver",
			want:         "",
		},
		"single object is a lone declaration": {
			objects:      []*codegen.Object{object("Query")},
			resolverType: "Resolver",
			want:         "type queryResolver struct{ *Resolver }",
		},
		"multiple objects are grouped and column-aligned": {
			objects:      []*codegen.Object{object("Query"), object("Subscription")},
			resolverType: "Resolver",
			want: "type (\n" +
				"\tqueryResolver        struct{ *Resolver }\n" +
				"\tsubscriptionResolver struct{ *Resolver }\n" +
				")",
		},
		"alignment follows the custom resolver type name": {
			objects:      []*codegen.Object{object("Query"), object("Mutation")},
			resolverType: "rootResolver",
			want: "type (\n" +
				"\tqueryRootResolver    struct{ *rootResolver }\n" +
				"\tmutationRootResolver struct{ *rootResolver }\n" +
				")",
		},
		"omitting the embedding names the field on a lone declaration": {
			objects:               []*codegen.Object{object("Query")},
			resolverType:          "Resolver",
			omitResolverEmbedding: true,
			want:                  "type queryResolver struct{ r *Resolver }",
		},
		"omitting the embedding names the field on every grouped declaration": {
			objects:               []*codegen.Object{object("Query"), object("Subscription")},
			resolverType:          "Resolver",
			omitResolverEmbedding: true,
			want: "type (\n" +
				"\tqueryResolver        struct{ r *Resolver }\n" +
				"\tsubscriptionResolver struct{ r *Resolver }\n" +
				")",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := &ResolverBuild{
				File:                  &File{Objects: tt.objects},
				ResolverType:          tt.resolverType,
				OmitResolverEmbedding: tt.omitResolverEmbedding,
			}
			require.Equal(t, tt.want, b.ResolverTypeDeclarations())
		})
	}
}

func TestLayoutSingleFile(t *testing.T) {
	_ = syscall.Unlink("testdata/singlefile/out/resolver.go")

	cfg, err := config.LoadConfig("testdata/singlefile/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(t, "github.com/99designs/gqlgen/plugin/resolvergen/testdata/singlefile/out")
}

func TestLayoutSingleFileWithEnableRewrite(t *testing.T) {
	// Ensure the resolver file exists before running the test
	resolverFilePath := "testdata/singlefile_preserve/out/resolver.go"
	_, err := os.Stat(resolverFilePath)
	if os.IsNotExist(err) {
		t.Fatalf("Expected resolver file does not exist: %s", resolverFilePath)
	}
	require.NoError(t, err)

	cfg, err := config.LoadConfig("testdata/singlefile_preserve/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(
		t,
		"github.com/99designs/gqlgen/plugin/resolvergen/testdata/singlefile_preserve/out",
	)
}

func TestLayoutFollowSchema(t *testing.T) {
	resolverFilePath := "testdata/followschema/out/schema.resolvers.go"
	overWriteFile(t, resolverFilePath+".txt", resolverFilePath)

	testFollowSchemaPersistence(t, "testdata/followschema")

	b, err := os.ReadFile(resolverFilePath)
	require.NoError(t, err)
	source := string(b)

	require.Contains(t, source, "(_ *customresolver.Resolver, err error)")
	require.Contains(t, source, "// Named return values are supported.")
	require.Contains(t, source, "// CustomerResolverType.Name implementation")
	require.Contains(t, source, "// AUserHelperFunction implementation")
	for _, imp := range []string{
		`stderrors "errors"`,
		`f "fmt"`,
		`"go/ast"`,
		`_ "image/jpeg"`,
		`_ "image/png"`,
	} {
		require.Contains(t, source, "\t"+imp+"\n")
	}
}

func TestLayoutFollowSchemaImportNames(t *testing.T) {
	resolverFilePath := "testdata/import_names/out/schema.resolvers.go"
	otherFilePath := "testdata/import_names/out/other.resolvers.go"
	overWriteFile(t, resolverFilePath+".txt", resolverFilePath)
	overWriteFile(t, otherFilePath+".txt", otherFilePath)

	testFollowSchemaPersistence(t, "testdata/import_names")

	b, err := os.ReadFile(resolverFilePath)
	require.NoError(t, err)
	for _, pkg := range []string{"context", "fmt"} {
		require.Contains(
			t,
			string(b),
			"\t\"github.com/99designs/gqlgen/plugin/resolvergen/testdata/import_names/"+pkg+"\"\n",
		)
	}

	b, err = os.ReadFile(otherFilePath)
	require.NoError(t, err)
	// Moved keeps using math/rand, under a name that other.resolvers.go doesn't use.
	for _, line := range []string{
		`	random "math/rand/v2"`,
		`	random1 "math/rand"`,
		`	return str.Repeat("a", len(random1.Perm(3))), nil`,
		`	str "strings"`,
		`	panic(fmt.Errorf("not implemented: Added - added"))`,
	} {
		require.Contains(t, string(b), line+"\n")
	}
}

func TestClaimImports(t *testing.T) {
	errs := rewrite.Import{Alias: "errors", ImportPath: "errors"}
	pkgErrs := rewrite.Import{Alias: "errors", ImportPath: "github.com/pkg/errors"}
	str := rewrite.Import{Alias: "str", ImportPath: "strings"}
	names := func(names ...string) map[string]bool {
		m := map[string]bool{}
		for _, n := range names {
			m[n] = true
		}
		return m
	}

	cases := map[string]struct {
		own         []rewrite.Import
		moved       []movedResolver
		taken       map[string]bool
		wantClaimed []rewrite.Import
		wantRenames []map[string]string
	}{
		"no imports": {wantRenames: []map[string]string{}},
		"a name used twice for one package is claimed once": {
			own:         []rewrite.Import{errs, str, errs},
			moved:       []movedResolver{{imports: []rewrite.Import{str}}},
			wantClaimed: []rewrite.Import{errs, str},
			wantRenames: []map[string]string{nil},
		},
		"a moved resolver's import gets a new name": {
			own:   []rewrite.Import{errs},
			moved: []movedResolver{{imports: []rewrite.Import{pkgErrs, str}}},
			wantClaimed: []rewrite.Import{
				errs,
				{Alias: "errors1", ImportPath: "github.com/pkg/errors"},
				str,
			},
			wantRenames: []map[string]string{{"errors": "errors1"}},
		},
		"the new name is not taken in the package or used by the resolver": {
			own: []rewrite.Import{errs},
			moved: []movedResolver{
				{imports: []rewrite.Import{pkgErrs}, names: names("errors", "errors2")},
			},
			taken: names("errors1"),
			wantClaimed: []rewrite.Import{
				errs,
				{Alias: "errors3", ImportPath: "github.com/pkg/errors"},
			},
			wantRenames: []map[string]string{{"errors": "errors3"}},
		},
		"the first moved resolver keeps a name before later ones": {
			moved: []movedResolver{
				{imports: []rewrite.Import{pkgErrs}},
				{imports: []rewrite.Import{errs}},
			},
			wantClaimed: []rewrite.Import{pkgErrs, {Alias: "errors1", ImportPath: "errors"}},
			wantRenames: []map[string]string{nil, {"errors": "errors1"}},
		},
		"a moved resolver uses the name the file has for the package": {
			own: []rewrite.Import{
				errs,
				{Alias: "pkgerrors", ImportPath: "github.com/pkg/errors"},
			},
			moved: []movedResolver{{imports: []rewrite.Import{pkgErrs}}},
			wantClaimed: []rewrite.Import{
				errs,
				{Alias: "pkgerrors", ImportPath: "github.com/pkg/errors"},
			},
			wantRenames: []map[string]string{{"errors": "pkgerrors"}},
		},
		"moved resolvers share a new name for one package": {
			own: []rewrite.Import{errs},
			moved: []movedResolver{
				{imports: []rewrite.Import{pkgErrs}},
				{imports: []rewrite.Import{pkgErrs}},
			},
			wantClaimed: []rewrite.Import{
				errs,
				{Alias: "errors1", ImportPath: "github.com/pkg/errors"},
			},
			wantRenames: []map[string]string{{"errors": "errors1"}, {"errors": "errors1"}},
		},
		"a moved resolver doesn't reuse a name that it uses for something else": {
			own: []rewrite.Import{
				errs,
				{Alias: "pkgerrors", ImportPath: "github.com/pkg/errors"},
			},
			moved: []movedResolver{
				{imports: []rewrite.Import{pkgErrs}, names: names("errors", "pkgerrors")},
			},
			wantClaimed: []rewrite.Import{
				errs,
				{Alias: "pkgerrors", ImportPath: "github.com/pkg/errors"},
				{Alias: "errors1", ImportPath: "github.com/pkg/errors"},
			},
			wantRenames: []map[string]string{{"errors": "errors1"}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			claimed, renames := claimImports(tc.own, tc.moved, tc.taken)
			require.Equal(t, tc.wantClaimed, claimed)
			require.Equal(t, tc.wantRenames, renames)
		})
	}
}

// TestKeepResolverSignature checks that regenerating keeps a resolver's
// signature text, including line breaks, comments and the doc comment, while
// the signature still matches the schema, and replaces it once it does not.
// The rewriter needs an import path inside this module, so each case edits
// its checked-in fixture in place and restores it afterwards.
func TestKeepResolverSignature(t *testing.T) {
	tests := map[string]struct {
		dir  string // holds gqlgen.yml; generated code goes to dir/out
		file string // resolver file to edit before generating
		from string
		to   string
		want string
	}{
		"follow-schema multiline parameters": {
			dir:  "testdata/followschema",
			file: "out/schema.resolvers.go",
			from: "Resolver(ctx context.Context) (_ *customresolver.Resolver, err error)",
			to:   "Resolver(\n\tctx context.Context,\n) (_ *customresolver.Resolver, err error)",
			want: "Resolver(\n\tctx context.Context,\n) (_ *customresolver.Resolver, err error)",
		},
		"follow-schema multiline results": {
			dir:  "testdata/followschema",
			file: "out/schema.resolvers.go",
			from: "obj *customresolver.Resolver) (string, error)",
			to:   "obj *customresolver.Resolver) (\n\tstring,\n\terror,\n)",
			want: "obj *customresolver.Resolver) (\n\tstring,\n\terror,\n)",
		},
		"follow-schema stale parameter": {
			dir:  "testdata/followschema",
			file: "out/schema.resolvers.go",
			from: "Name(ctx context.Context, obj *customresolver.Resolver)",
			to:   "Name(\n\tctx context.Context,\n\told int,\n)",
			want: "Name(ctx context.Context, obj *customresolver.Resolver)",
		},
		"single file multiline parameters": {
			dir:  "testdata/singlefile",
			file: "out/resolver.go",
			from: "Name(ctx context.Context, obj *Resolver)",
			to:   "Name(\n\tctx context.Context,\n\tobj *Resolver, // the parent\n)",
			want: "Name(\n\tctx context.Context,\n\tobj *Resolver, // the parent\n)",
		},
		"batch multiline parameters and doc comment": {
			dir:  "testdata/batch",
			file: "out/schema.resolvers.go",
			from: "// Name is the batch resolver for the name field.\n" +
				"func (r *resolverCustomResolverType) Name(ctx context.Context, objs []*Resolver)",
			to: "// Name loads every name in one call.\n" +
				"func (r *resolverCustomResolverType) Name(\n\tctx context.Context,\n\tobjs []*Resolver,\n)",
			want: "// Name loads every name in one call.\n" +
				"func (r *resolverCustomResolverType) Name(\n\tctx context.Context,\n\tobjs []*Resolver,\n)",
		},
		"batch stale parameter": {
			dir:  "testdata/batch",
			file: "out/schema.resolvers.go",
			from: "Name(ctx context.Context, objs []*Resolver)",
			to:   "Name(\n\tctx context.Context,\n\tobjs []Resolver,\n)",
			want: "Name(ctx context.Context, objs []*Resolver)",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			file := tc.dir + "/" + tc.file
			original, err := os.ReadFile(file)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, os.WriteFile(file, original, 0o644)) })

			// Git may check the fixture out with CRLF line endings on Windows.
			source := strings.ReplaceAll(string(original), "\r\n", "\n")
			require.Contains(t, source, tc.from)
			edited := strings.Replace(source, tc.from, tc.to, 1)
			require.NoError(t, os.WriteFile(file, []byte(edited), 0o644))

			var outputs []string
			for range 2 {
				cfg, err := config.LoadConfig(tc.dir + "/gqlgen.yml")
				require.NoError(t, err)
				require.NoError(t, cfg.Init())
				data, err := codegen.BuildData(cfg)
				require.NoError(t, err)
				require.NoError(t, (&Plugin{}).GenerateCode(data))

				generated, err := os.ReadFile(file)
				require.NoError(t, err)
				outputs = append(outputs, string(generated))
			}

			require.Contains(t, outputs[0], tc.want)
			require.Equal(t, outputs[0], outputs[1], "regenerating must not change the output")
			assertNoErrors(t, "github.com/99designs/gqlgen/plugin/resolvergen/"+tc.dir+"/out")
		})
	}
}

func TestLayoutFollowSchemaWithCustomFilename(t *testing.T) {
	testFollowSchemaPersistence(t, "testdata/filetemplate")

	resolverFilePath := "testdata/filetemplate/out/schema.custom.go"
	overWriteFile(t, resolverFilePath+".txt", resolverFilePath)
	b, err := os.ReadFile(resolverFilePath)
	require.NoError(t, err)
	source := string(b)

	require.Contains(t, source, "// CustomerResolverType.Resolver implementation")
	require.Contains(t, source, "// CustomerResolverType.Name implementation")
	require.Contains(t, source, "// AUserHelperFunction implementation")
}

func TestLayoutInvalidModelPath(t *testing.T) {
	cfg, err := config.LoadConfig("testdata/invalid_model_path/gqlgen.yml")
	require.NoError(t, err)

	require.NoError(t, cfg.Init())

	_, err = codegen.BuildData(cfg)
	require.Error(t, err)
}

func TestOmitTemplateComment(t *testing.T) {
	_ = syscall.Unlink("testdata/omit_template_comment/resolver.go")

	cfg, err := config.LoadConfig("testdata/omit_template_comment/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(
		t,
		"github.com/99designs/gqlgen/plugin/resolvergen/testdata/omit_template_comment/out",
	)
}

func TestOmitResolverEmbedding(t *testing.T) {
	_ = syscall.Unlink("testdata/omit_resolver_embedding/resolver.go")

	cfg, err := config.LoadConfig("testdata/omit_resolver_embedding/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(
		t,
		"github.com/99designs/gqlgen/plugin/resolvergen/testdata/omit_resolver_embedding/out",
	)

	b, err := os.ReadFile("testdata/omit_resolver_embedding/out/schema.resolvers.go")
	require.NoError(t, err)
	require.Contains(t, string(b), "struct{ r *CustomResolverType }")
}

func TestResolver_ImplementationWithoutImports(t *testing.T) {
	require.Nil(t, templates.CurrentImports)
	r := &Resolver{Field: &codegen.Field{
		FieldDefinition: &ast.FieldDefinition{Name: "hello"},
		GoFieldName:     "Hello",
	}}
	require.Equal(t, `panic(fmt.Errorf("not implemented: Hello - hello"))`, r.Implementation())
}

func TestResolver_Implementation(t *testing.T) {
	_ = syscall.Unlink("testdata/resolver_implementor/out/schema.resolvers.go")

	cfg, err := config.LoadConfig("testdata/resolver_implementor/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg, &implementorTest{})
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(
		t,
		"github.com/99designs/gqlgen/plugin/resolvergen/testdata/resolver_implementor/out",
	)
}

func TestCustomResolverTemplate(t *testing.T) {
	_ = syscall.Unlink("testdata/resolvertemplate/out/resolver.go")
	resolverFilePath := "testdata/resolvertemplate/out/schema.resolvers.go"
	overWriteFile(t, resolverFilePath+".txt", resolverFilePath)
	cfg, err := config.LoadConfig("testdata/resolvertemplate/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(
		t,
		"github.com/99designs/gqlgen/plugin/resolvergen/testdata/resolvertemplate/out",
	)
}

func TestCommentDirective(t *testing.T) {
	_ = syscall.Unlink("testdata/comment_directive/resolver.go")

	cfg, err := config.LoadConfig("testdata/comment_directive/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(
		t,
		"github.com/99designs/gqlgen/plugin/resolvergen/testdata/comment_directive/out",
	)

	b, err := os.ReadFile("testdata/comment_directive/out/schema.resolvers.go")
	require.NoError(t, err)
	source := string(b)

	require.Contains(t, source, "//nolint:test // test")
}

func testFollowSchemaPersistence(t *testing.T, dir string) {
	_ = syscall.Unlink(dir + "/out/resolver.go")

	cfg, err := config.LoadConfig(dir + "/gqlgen.yml")
	require.NoError(t, err)
	p := Plugin{}

	require.NoError(t, cfg.Init())

	data, err := codegen.BuildData(cfg)
	require.NoError(t, err)

	require.NoError(t, p.GenerateCode(data))
	assertNoErrors(t, "github.com/99designs/gqlgen/plugin/resolvergen/"+dir+"/out")
}

func overWriteFile(t *testing.T, sourceFile, destinationFile string) {
	input, err := os.ReadFile(sourceFile)
	require.NoError(t, err)

	err = os.WriteFile(destinationFile, input, 0o644)
	require.NoError(t, err)
}

func assertNoErrors(t *testing.T, pkg string) {
	t.Helper()
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName |
			packages.NeedFiles |
			packages.NeedCompiledGoFiles |
			packages.NeedImports |
			packages.NeedTypes |
			packages.NeedTypesSizes,
	}, pkg)
	require.NoError(t, err)

	var errFilePos []string
	var errors []packages.Error
	for _, pkg := range pkgs {
		errors = append(errors, pkg.Errors...)
		for _, err := range pkg.Errors {
			errFilePos = append(errFilePos, err.Pos+":"+err.Msg)
		}
	}
	require.Emptyf(t, errors, "There are compilation errors:\n"+
		strings.Join(errFilePos, "\n"))
}

type implementorTest struct{}

func (i *implementorTest) Implement(_ string, _ *codegen.Field) string {
	return `panic(errors.New("implementor implemented me"))`
}
