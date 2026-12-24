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
	for _, line := range []string{
		`	random "math/rand/v2"`,
		`	str "strings"`,
		`	panic(fmt.Errorf("not implemented: Added - added"))`,
	} {
		require.Contains(t, string(b), line+"\n")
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
