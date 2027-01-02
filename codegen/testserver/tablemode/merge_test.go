//go:build !race && gqlgen_table

package tablemode_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/plugin"
)

const mergeDirectives = `directive @goField(
  forceResolver: Boolean, name: String, omittable: Boolean, batch: Boolean, type: String
) on INPUT_FIELD_DEFINITION | FIELD_DEFINITION
`

// mergeEdit replaces old with new in the schema.
type mergeEdit struct{ old, new string }

func (e mergeEdit) apply(t *testing.T, schema string) string {
	t.Helper()
	require.Equal(t, 1, strings.Count(schema, e.old), "%q in the schema", e.old)
	return strings.Replace(schema, e.old, e.new, 1)
}

// TestMergedGeneration changes a schema on two branches and merges the code generated for
// each as git does. A merge without conflicts must give the code generated for the merged
// schema: other code may compile and resolve a field in another way, or not at all.
func TestMergedGeneration(t *testing.T) {
	const resolver = ` @goField(forceResolver: true)`
	for _, tc := range []struct {
		name, schema string
		a, b         mergeEdit
		// clean requires the code of the schema file and the root file to merge without
		// conflicts.
		clean bool
	}{
		{
			// A resolver becomes a plain field where every field is a resolver.
			name: "resolver to field and new resolver",
			schema: `type T {
  r1: String @goField(forceResolver: true)
  r2: String @goField(forceResolver: true)
  r3: String @goField(forceResolver: true)
  r4: String @goField(forceResolver: true)
  r5: String @goField(forceResolver: true)
}
`,
			a: mergeEdit{"r1: String" + resolver, "r1: String"},
			b: mergeEdit{
				"r5: String" + resolver,
				"r5: String" + resolver + "\n  c(x: Int!): String" + resolver,
			},
		},
		{
			// The last plain field becomes a resolver.
			name: "field to resolver and new field",
			schema: `type T {
  p: String
  r1: String @goField(forceResolver: true)
  r2: String @goField(forceResolver: true)
  r3: String @goField(forceResolver: true)
  r4: String @goField(forceResolver: true)
}
`,
			a: mergeEdit{"p: String", "p: String" + resolver},
			b: mergeEdit{"r4: String" + resolver, "r4: String" + resolver + "\n  q: String"},
		},
		{
			// Neither the new field nor the renamed one changes the code of the others.
			name:  "new field and changed resolver",
			clean: true,
			schema: `type T {
  r1: String @goField(forceResolver: true)
  p1: String
  p2: String
  r2: String @goField(forceResolver: true)
  r3: String @goField(forceResolver: true)
  p3: String
}
`,
			a: mergeEdit{"  r1: String", "  p0: String\n  r1: String"},
			b: mergeEdit{"r3: String", "r4: String"},
		},
		{
			// Two neighboring resolvers change.
			name:  "changed resolvers",
			clean: true,
			schema: `type T {
  r1: String @goField(forceResolver: true)
  r2: String @goField(forceResolver: true)
  r3: String @goField(forceResolver: true)
  p1: String
}
`,
			a: mergeEdit{"r1: String" + resolver, "r1(x: Int): String" + resolver},
			b: mergeEdit{"r3: String" + resolver, "r3(x: Int): String" + resolver},
		},
		{
			// The first resolver of a type is not special.
			name:  "new first and last resolvers",
			clean: true,
			schema: `type T {
  r1: String @goField(forceResolver: true)
  p1: String
}
`,
			a: mergeEdit{"  r1: String", "  r0: String" + resolver + "\n  r1: String"},
			b: mergeEdit{"  p1: String\n", "  p1: String\n  r2: String" + resolver + "\n"},
		},
		{
			// Only plain fields are between the new resolvers.
			name:  "new resolvers around a plain field",
			clean: true,
			schema: `type T {
  r1: String @goField(forceResolver: true)
  p1: String
  r2: String @goField(forceResolver: true)
}
`,
			a: mergeEdit{"  p1: String\n", "  a: String" + resolver + "\n  p1: String\n"},
			b: mergeEdit{"  p1: String\n", "  p1: String\n  b: String" + resolver + "\n"},
		},
		{
			// Only a resolver is between the new plain fields.
			name:  "new fields around a resolver",
			clean: true,
			schema: `type T {
  p1: String
  r1: String @goField(forceResolver: true)
  p2: String
}
`,
			a: mergeEdit{"  r1: String", "  a: String\n  r1: String"},
			b: mergeEdit{"  p2: String\n", "  b: String\n  p2: String\n"},
		},
		{
			// A resolver in one type changes the code of no other type.
			name:  "new resolver between types",
			clean: true,
			schema: `type T { u: U }
type U {
  p1: String
  p2: String
}
type V {
  p1: String
}
type W {
  p1: String
  r: String @goField(forceResolver: true)
}
type X {
  p1: String
}
type Y {
  p1: String
  p2: String
}
`,
			a: mergeEdit{"type V {\n", "type V {\n  r: String" + resolver + "\n"},
			b: mergeEdit{"type X {\n", "type X {\n  r: String" + resolver + "\n"},
		},
		{
			// Only types without a resolver are between the first resolvers of two types.
			name:  "first resolvers of two types",
			clean: true,
			schema: `type T { u: U }
type U {
  p1: String
  p2: String
}
type V {
  p1: String
}
type W {
  p1: String
  p2: String
}
`,
			a: mergeEdit{"type U {\n", "type U {\n  r: String" + resolver + "\n"},
			b: mergeEdit{"type W {\n", "type W {\n  r: String" + resolver + "\n"},
		},
		{
			// The first type of a file does not name what the root file calls.
			name:  "new first type",
			clean: true,
			schema: `type T { u: U }
type U {
  p1: String
}
input M {
  i1: String
  i2: String
  i3: String
}
`,
			a: mergeEdit{"type T {", "type A { p1: String }\ntype T { a: A "},
			b: mergeEdit{"  i3: String\n", "  i3: String\n  i4: Int\n"},
		},
		{
			// A resolver in a type of plain fields changes the code of no other field.
			name:  "new field and first resolver",
			clean: true,
			schema: `type T {
  p1: String
  p2: String
  p3: String
  p4: String
}
`,
			a: mergeEdit{"  p1: String\n", "  p1: String\n  p0: Int\n"},
			b: mergeEdit{"p4: String", "p4: String" + resolver},
		},
		{
			// The names of the types are next to each other, but not the types.
			name:  "new types with adjacent names",
			clean: true,
			schema: `type T { u: U }
type U {
  p1: String
}
input M {
  i1: String
}
`,
			a: mergeEdit{"type U {", "type NewA { p1: String }\ninput NewInA { i1: Int }\ntype U {"},
			b: mergeEdit{
				"  i1: String\n}\n",
				"  i1: String\n}\ntype NewB { p1: String }\ninput NewInB { i1: Int }\n",
			},
		},
		{
			// Only an enum is between the new types.
			name:  "new types around an enum",
			clean: true,
			schema: `type T { p1: String }
enum E { A }
type U { e: E }
`,
			a: mergeEdit{"enum E", "type NewA { r: String" + resolver + " }\nenum E"},
			b: mergeEdit{"type U", "type NewB { r: String" + resolver + " }\ntype U"},
		},
		{
			// Only the start of an extension is between the new types.
			name:  "new types around an extension",
			clean: true,
			schema: `type T { p1: String }
extend type Query {
  u: U
}
type U { p1: String }
`,
			a: mergeEdit{"extend", "type NewA { r: String" + resolver + " }\nextend"},
			b: mergeEdit{"type U", "type NewB { r: String" + resolver + " }\ntype U"},
		},
		{
			// The new fields are the last of the type and the first of its extension.
			name:  "new fields around the start of an extension",
			clean: true,
			schema: `type T {
  p1: String
}
type U { p1: String }
extend type T {
  p2: String
}
`,
			a: mergeEdit{"  p1: String\n}\n", "  p1: String\n  a: String" + resolver + "\n}\n"},
			b: mergeEdit{"  p2: String\n", "  b: String\n  p2: String\n"},
		},
		{
			// One branch removes the only use of the enum and the other adds one, so that
			// the merged schema uses it.
			name:  "moved use of an enum",
			clean: true,
			schema: `type T {
  p1: String
  e: E
}
enum E { A }
type U {
  p1: String
}
`,
			a: mergeEdit{"  e: E\n", ""},
			b: mergeEdit{"type U {\n", "type U {\n  e: E\n"},
		},
		{
			// The resolver of an input field is the only code that needs an import.
			name:  "moved resolver of an input field",
			clean: true,
			schema: `type T { p1: String }
input M {
  i1: String @goField(forceResolver: true)
  i2: String
  i3: String
}
input N {
  i1: String
  i2: String
  i3: Int
}
`,
			a: mergeEdit{"input M {\n  i1: String" + resolver, "input M {\n  i1: String"},
			b: mergeEdit{"  i3: Int\n", "  i3: Int" + resolver + "\n"},
		},
		{
			// The type loses the last field that the runtime reads from its struct.
			name:  "last field to resolver and new type",
			clean: true,
			schema: `type T {
  r1: String @goField(forceResolver: true)
  p1: String
  r2: String @goField(forceResolver: true)
}
type U { p1: String }
`,
			a: mergeEdit{"  p1: String\n  r2", "  p1: String" + resolver + "\n  r2"},
			b: mergeEdit{"type U", "type New { p1: String }\ntype U"},
		},
		{
			// Resolvers set every field of the input.
			name:  "new fields of an input of resolvers",
			clean: true,
			schema: `type T { p1: String }
input M {
  i1: String @goField(forceResolver: true)
  i2: String @goField(forceResolver: true)
}
`,
			a: mergeEdit{"  i1", "  a: String\n  i1"},
			b: mergeEdit{"  i2", "  b: String\n  i2"},
		},
		{
			// The comments of the plain fields follow the last case after the merge.
			name:  "changed resolver and removed last resolver",
			clean: true,
			schema: `type T {
  p0: String
  r1: String @goField(forceResolver: true)
  p1: String
  p2: String
  r2: String @goField(forceResolver: true)
}
`,
			a: mergeEdit{"  r2: String" + resolver + "\n", ""},
			b: mergeEdit{"  r1: String" + resolver + "\n", "  r1: Int" + resolver + "\n"},
		},
		{
			// The names of the functions of the fields in the ComplexityRoot are not those
			// that the runtime finds.
			name:  "new fields with other names in Go",
			clean: true,
			schema: `type T {
  m_1: String
  p1: String
  m_2: String
}
`,
			a: mergeEdit{"  p1", "  m_a: String\n  p1"},
			b: mergeEdit{"  m_2", "  m_b: String\n  m_2"},
		},
		{
			// Only a field without arguments is between those that have them.
			name:  "new fields with arguments",
			clean: true,
			schema: `type T {
  a1(x: Int): String @goField(forceResolver: true)
  p1: String
  a2(x: Int): String @goField(forceResolver: true)
}
`,
			a: mergeEdit{"  p1", "  a(x: Int): String" + resolver + "\n  p1"},
			b: mergeEdit{"  a2", "  b(x: Int): String" + resolver + "\n  a2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := mergeDirectives + "type Query { t: T }\n" + tc.schema
			a, b := tc.a.apply(t, base), tc.b.apply(t, base)
			merged := tc.b.apply(t, a)
			files := mergeGenerated(t, base, a, b)
			if tc.clean {
				require.Contains(t, files, "schema.generated.go")
				require.Contains(t, files, "root_.generated.go")
			}
			for name, want := range generateSchema(t, merged) {
				if got, ok := files[name]; ok {
					// A list that one branch adds lacks the comment of a field that the
					// other adds, which only the next generation writes.
					require.Equal(t, withoutFieldComments(want), withoutFieldComments(got), name)
				}
			}
		})
	}
}

// withoutFieldComments removes the lines that a list has for the fields it leaves out.
func withoutFieldComments(code string) string {
	return fieldComment.ReplaceAllString(code, "")
}

var fieldComment = regexp.MustCompile(`(?m)^\t+// (extend )?[\w.-]+\n`)

// generateSchema is generateSchemaFiles for one schema file in the follow-schema layout.
func generateSchema(t *testing.T, schema string) map[string]string {
	t.Helper()
	return generateSchemaFiles(
		t,
		config.ExecLayoutFollowSchema,
		map[string]string{"schema.graphql": schema},
	)
}

// generateSchemaFiles generates the executor of the schema files in the layout, and returns the
// generated files by name. The generated code embeds the schema, as it does when the schema
// files are in the directory of the package, so that Git does not merge the schema itself with
// it.
func generateSchemaFiles(
	t *testing.T,
	layout config.ExecLayout,
	schema map[string]string,
) map[string]string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	// generateWith changes the directory until the test ends, and a test generates several
	// schemas.
	defer t.Chdir(wd)
	//nolint:usetesting // Go loads the generated package from the module.
	dir, err := os.MkdirTemp(wd, "_schema-")
	require.NoError(t, err)
	defer func() { require.NoError(t, os.RemoveAll(dir)) }()
	configPath := filepath.Join(dir, "gqlgen.yml")
	for name, content := range schema {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	require.NoError(t, os.WriteFile(configPath, []byte(`schema: ["*.graphql"]
exec:
  layout: `+string(layout)+`
  dir: graph
  filename: graph/generated.go
  package: graph
`), 0o600))
	generated, err := generateWith(t, configPath, func(cfg *config.Config, _ *[]plugin.Plugin) {
		for _, src := range cfg.Sources {
			name := filepath.Base(src.Name)
			if _, ok := schema[name]; ok {
				// The names of the sources are relative to the directory where gqlgen runs.
				src.Name = filepath.Join(filepath.Base(filepath.Dir(cfg.Model.Filename)), name)
				require.NoError(t, os.WriteFile(src.Name, []byte(src.Input), 0o600))
			}
		}
	})
	require.NoError(t, err)
	files := readGenerated(t, generated)
	root := "root_.generated.go"
	if layout == config.ExecLayoutSingleFile {
		root = "generated.go"
	}
	for name := range schema {
		require.Contains(t, files[root], "//go:embed "+strconv.Quote(name),
			"the generated code embeds the schema")
		delete(files, name)
	}
	return files
}

// mergeGenerated generates the executors of base, a and b, and merges the changes of a and
// b as git does. It returns the files that merge without conflicts.
func mergeGenerated(t *testing.T, base, a, b string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	var versions [3]map[string]string
	for i, schema := range []string{a, base, b} {
		versions[i] = generateSchema(t, schema)
	}
	res := map[string]string{}
	for name := range versions[1] {
		var paths [3]string
		for i, files := range versions {
			paths[i] = filepath.Join(dir, []string{"a", "base", "b"}[i])
			require.NoError(t, os.WriteFile(paths[i], []byte(files[name]), 0o600))
		}
		out, clean, err := mergeFiles(t.Context(), paths[0], paths[1], paths[2])
		require.NoError(t, err)
		if !clean {
			t.Logf("%s has conflicts:\n%s", name, out)
			continue
		}
		res[name] = out
	}
	return res
}

// mergeFiles merges the changes from the file base to the files a and b as git does, and
// reports whether they merge without conflicts.
func mergeFiles(ctx context.Context, a, base, b string) (merged string, clean bool, err error) {
	out, err := exec.CommandContext(ctx, "git", "merge-file", "-p", a, base, b).Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() < 128 {
		return string(out), false, nil
	}
	return string(out), err == nil, err
}
