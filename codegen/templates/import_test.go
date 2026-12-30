package templates

import (
	"fmt"
	"go/types"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/internal/code"
)

func TestImports(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)

	aBar := "github.com/99designs/gqlgen/codegen/templates/testdata/a/bar"
	bBar := "github.com/99designs/gqlgen/codegen/templates/testdata/b/bar"
	mismatch := "github.com/99designs/gqlgen/codegen/templates/testdata/pkg_mismatch"

	t.Run("multiple lookups is ok", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}

		require.Equal(t, "bar", a.Lookup(aBar))
		require.Equal(t, "bar", a.Lookup(aBar))
	})

	t.Run("lookup by type", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}

		pkg := types.NewPackage(
			"github.com/99designs/gqlgen/codegen/templates/testdata/b/bar",
			"bar",
		)
		typ := types.NewNamed(
			types.NewTypeName(0, pkg, "Boolean", types.Typ[types.Bool]),
			types.Typ[types.Bool],
			nil,
		)

		require.Equal(t, "bar.Boolean", a.LookupType(typ))
	})

	t.Run("duplicates are decollisioned", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}

		require.Equal(t, "bar", a.Lookup(aBar))
		require.Equal(t, "bar1", a.Lookup(bBar))

		t.Run("additional calls get decollisioned name", func(t *testing.T) {
			require.Equal(t, "bar1", a.Lookup(bBar))
		})
	})

	t.Run("duplicates above 10 are decollisioned", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}
		for i := range 100 {
			cBar := fmt.Sprintf("github.com/99designs/gqlgen/codegen/templates/testdata/%d/bar", i)
			if i > 0 {
				require.Equal(t, fmt.Sprintf("bar%d", i), a.Lookup(cBar))
			} else {
				require.Equal(t, "bar", a.Lookup(cBar))
			}
		}
	})

	t.Run("package name defined in code will be used", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}

		require.Equal(t, "turtles", a.Lookup(mismatch))
	})

	t.Run("string printing for import block", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}
		a.Lookup(aBar)
		a.Lookup(bBar)
		a.Lookup(mismatch)

		require.Equal(
			t,
			`"github.com/99designs/gqlgen/codegen/templates/testdata/a/bar"
bar1 "github.com/99designs/gqlgen/codegen/templates/testdata/b/bar"
turtles "github.com/99designs/gqlgen/codegen/templates/testdata/pkg_mismatch"`,
			a.String(),
		)
	})

	t.Run("aliased imports will not collide", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}

		_, _ = a.Reserve(aBar, "abar")
		_, _ = a.Reserve(bBar, "bbar")

		require.Equal(t, `abar "github.com/99designs/gqlgen/codegen/templates/testdata/a/bar"
bbar "github.com/99designs/gqlgen/codegen/templates/testdata/b/bar"`, a.String())
	})

	t.Run("a blank or dot import doesn't name the package", func(t *testing.T) {
		for name, alias := range map[string]string{"blank": "_", "dot": "."} {
			t.Run(name, func(t *testing.T) {
				a := Imports{destDir: wd, packages: code.NewPackages()}

				_, err := a.Reserve(aBar, alias)
				require.NoError(t, err)
				_, err = a.Reserve(bBar, alias)
				require.NoError(t, err)

				require.Equal(t, "bar", a.Lookup(aBar))
			})
		}
	})

	t.Run("the first of two names is used", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}

		_, err := a.Reserve(aBar, "zbar")
		require.NoError(t, err)
		_, err = a.Reserve(aBar)
		require.NoError(t, err)

		require.Equal(t, "zbar", a.Lookup(aBar))
		require.Equal(t, `zbar "github.com/99designs/gqlgen/codegen/templates/testdata/a/bar"
"github.com/99designs/gqlgen/codegen/templates/testdata/a/bar"`, a.String())
	})

	t.Run("two packages can't have the same name", func(t *testing.T) {
		a := Imports{destDir: wd, packages: code.NewPackages()}

		_, err := a.Reserve(aBar)
		require.NoError(t, err)
		_, err = a.Reserve(aBar)
		require.NoError(t, err)
		_, err = a.Reserve(bBar)
		require.Error(t, err)
	})

	t.Run("alias is omitted only when the path implies the package name", func(t *testing.T) {
		cases := map[string]struct {
			imp  Import
			want string
		}{
			"major version suffix": {
				Import{
					Name:  "gqlparser",
					Alias: "gqlparser",
					Path:  "github.com/vektah/gqlparser/v2",
				},
				`"github.com/vektah/gqlparser/v2"`,
			},
			"major version suffix with collision alias": {
				Import{Name: "foo", Alias: "foo1", Path: "example.com/foo/v5"},
				`foo1 "example.com/foo/v5"`,
			},
			"gopkg.in version": {
				Import{Name: "yaml", Alias: "yaml", Path: "gopkg.in/yaml.v3"},
				`"gopkg.in/yaml.v3"`,
			},
			"go- prefix": {
				Import{Name: "foo", Alias: "foo", Path: "example.com/go-foo"},
				`"example.com/go-foo"`,
			},
			"-go suffix": {
				Import{Name: "foo", Alias: "foo", Path: "example.com/foo-go/v10"},
				`"example.com/foo-go/v10"`,
			},
			"subpackage under major version": {
				Import{Name: "bar", Alias: "bar", Path: "example.com/foo/v2/bar"},
				`"example.com/foo/v2/bar"`,
			},
			"package named after its version directory": {
				Import{Name: "v2", Alias: "v2", Path: "k8s.io/api/autoscaling/v2"},
				`v2 "k8s.io/api/autoscaling/v2"`,
			},
			"package named v1": {
				Import{Name: "v1", Alias: "v1", Path: "k8s.io/api/core/v1"},
				`v1 "k8s.io/api/core/v1"`,
			},
			"name is only a suffix of the last element": {
				Import{Name: "bar", Alias: "bar", Path: "example.com/foobar"},
				`bar "example.com/foobar"`,
			},
			"name differs from the last element": {
				Import{Name: "foobar", Alias: "foobar", Path: "example.com/bar"},
				`foobar "example.com/bar"`,
			},
			"standard library": {
				Import{Name: "fmt", Alias: "fmt", Path: "fmt"},
				`"fmt"`,
			},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				require.Equal(t, tc.want, tc.imp.String())
			})
		}
	})
}
