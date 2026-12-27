package rewrite

import (
	"bytes"
	"go/ast"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

func TestRewriter(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		r, err := New("testdata")
		require.NoError(t, err)
		require.NotEmpty(t, r.pkg.Syntax)
		// Loading types compiles the resolver package's dependencies.
		require.Nil(t, r.pkg.Types, "rewriter must not load type information")

		body := r.GetMethodBody("Foo", "Method")
		require.Equal(t, `
	// leading comment

	// field comment
	m.Field++

	// trailing comment
`, strings.ReplaceAll(body, "\r\n", "\n"))

		sig := r.GetMethodSignature("Foo", "Multiline")
		require.Equal(t, "(\n\targ int, // the argument\n) (\n\tn int,\n\terr error,\n)",
			strings.ReplaceAll(sig, "\r\n", "\n"))
		require.Empty(t, r.GetMethodSignature("Foo", "Missing"))

		imps := r.ExistingImports("testdata/example.go")
		require.Len(t, imps, 2)
		assert.Equal(t, []Import{
			{
				Alias:      "lol",
				ImportPath: "bytes",
			},
			{
				Alias:      "",
				ImportPath: "fmt",
			},
		}, imps)
	})

	t.Run("build tags", func(t *testing.T) {
		var logs bytes.Buffer
		log.SetOutput(&logs)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })

		r, err := New("testdata/tagged")
		require.NoError(t, err)
		assert.Empty(t, r.GetMethodBody("Resolver", "Method"))
		assert.Contains(t, logs.String(), "build constraints exclude tagged.go")

		logs.Reset()
		r, err = New("testdata/tagged", "rewrite_test_tag")
		require.NoError(t, err)
		assert.Contains(t, r.GetMethodBody("Resolver", "Method"), `return "user code"`)
		assert.Empty(t, logs.String())
	})

	t.Run("build tags of several packages", func(t *testing.T) {
		var logs bytes.Buffer
		log.SetOutput(&logs)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })

		_, err := NewAll([]string{"testdata", "testdata/tagged"})
		require.NoError(t, err)
		assert.Contains(t, logs.String(), "build constraints exclude tagged.go")

		logs.Reset()
		rewriters, err := NewAll([]string{"testdata", "testdata/tagged"}, "rewrite_test_tag")
		require.NoError(t, err)
		assert.Contains(t, rewriters[0].GetMethodBody("Foo", "Method"), "m.Field++")
		assert.Contains(t, rewriters[1].GetMethodBody("Resolver", "Method"), `return "user code"`)
		assert.Empty(t, logs.String())
	})

	t.Run("types next to a copied type are kept", func(t *testing.T) {
		r, err := New("testdata")
		require.NoError(t, err)
		r.MarkStructCopied("barResolver")

		remaining := r.RemainingSource("testdata/types.go")
		require.NotContains(t, remaining, "barResolver")
		require.Contains(t, remaining, "struct{ hits int }")
	})

	t.Run("out of scope dir", func(t *testing.T) {
		_, err := New("../../../out-of-gomod/package")
		require.Error(t, err)
	})
}

func TestRewriter_GetMethodComment(t *testing.T) {
	type fields struct {
		pkg    *packages.Package
		files  map[string]string
		copied map[ast.Node]bool
	}
	type args struct {
		structname string
		methodname string
	}
	tests := []struct {
		name   string
		fields fields
		args   args
		want   string
	}{
		{
			name: "comments",
			fields: fields{
				pkg: &packages.Package{
					Syntax: []*ast.File{
						{
							Decls: []ast.Decl{
								&ast.FuncDecl{
									Name: &ast.Ident{Name: "Method"},
									Doc: &ast.CommentGroup{
										List: []*ast.Comment{
											{
												Text: "// comment",
											},
											{
												Text: "// comment",
											},
										},
									},
									Recv: &ast.FieldList{
										List: []*ast.Field{
											{
												Type: &ast.Ident{Name: "Foo"},
											},
										},
									},
								},
							},
						},
					},
				},
				copied: map[ast.Node]bool{},
			},
			args: args{
				structname: "Foo",
				methodname: "Method",
			},
			want: " comment\n comment", //nolint: dupword // this is for the test
		},
		{
			name: "directive in comment",
			fields: fields{
				pkg: &packages.Package{
					Syntax: []*ast.File{
						{
							Decls: []ast.Decl{
								&ast.FuncDecl{
									Name: &ast.Ident{Name: "Method"},
									Doc: &ast.CommentGroup{
										List: []*ast.Comment{
											{
												Text: "// comment",
											},
											{
												Text: "//nolint:test // test",
											},
										},
									},
									Recv: &ast.FieldList{
										List: []*ast.Field{
											{
												Type: &ast.Ident{Name: "Foo"},
											},
										},
									},
								},
							},
						},
					},
				},
				copied: map[ast.Node]bool{},
			},
			args: args{
				structname: "Foo",
				methodname: "Method",
			},
			want: " comment\nnolint:test // test",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &Rewriter{
				pkg:    tt.fields.pkg,
				files:  tt.fields.files,
				copied: tt.fields.copied,
			}
			assert.Equalf(
				t,
				tt.want,
				r.GetMethodComment(tt.args.structname, tt.args.methodname),
				"GetMethodComment(%v, %v)",
				tt.args.structname,
				tt.args.methodname,
			)
		})
	}
}

func TestRewriter_RenamedBody(t *testing.T) {
	r, err := New("testdata")
	require.NoError(t, err)
	fn := r.GetPrevDecl("Foo", "Renamed")
	require.NotNil(t, fn)

	require.Equal(t, r.GetMethodBody("Foo", "Renamed"), r.RenamedBody(fn, nil))

	// The local lol is not the package, and fmt is not renamed.
	want := `
	write := func(b *bytes1.Buffer) { b.WriteString(fmt.Sprint(m.Field)) }
	var buf bytes1.Buffer
	write(&buf)
	lol := struct{ Buffer int }{1}
	return buf.String() + fmt.Sprint(lol.Buffer)
`
	body := r.RenamedBody(fn, map[string]string{"lol": "bytes1"})
	require.Equal(t, want, strings.ReplaceAll(body, "\r\n", "\n"))
}

func TestRewriter_PackageIdents(t *testing.T) {
	r, err := New("testdata")
	require.NoError(t, err)
	names := r.PackageIdents()
	for _, name := range []string{"lol", "Foo", "buf", "write", "Field"} {
		assert.True(t, names[name], name)
	}
	assert.False(t, names["bytes"], "an import path is not an identifier")
}
