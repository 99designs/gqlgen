//go:build !race && gqlgen_table

package tablemode_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/99designs/gqlgen/codegen/config"
)

// mergeFilesSchema is a schema of several files, whose types are next to each other in the
// lists of the generated code that are for all files.
var mergeFilesSchema = map[string]string{
	"a.graphql": mergeDirectives + `directive @goModel(
  model: String, models: [String!]
) on OBJECT | INPUT_OBJECT | SCALAR | ENUM | INTERFACE | UNION
directive @goEnum(value: String) on ENUM_VALUE
interface Node { id: ID! }
type Query {
  t: T
  node: Node
}
`,
	"c.graphql": "type T {\n  p1: String\n}\ntype T2 {\n  p1: String\n}\n",
	"e.graphql": "type U {\n  p1: String\n}\ntype U2 {\n  p1: String\n}\n",
}

// mergeFilesAdditions returns what the changes of TestMergeEveryPairOfFiles add to a file,
// with names that have the suffix. Each needs other code outside that of its file.
func mergeFilesAdditions(suffix string) map[string]string {
	return map[string]string{
		"type":     "type New" + suffix + " {\n  id: ID!\n}\n",
		"resolver": "type New" + suffix + " {\n  id: ID! @goField(forceResolver: true)\n}\n",
		"input":    "input New" + suffix + " {\n  id: ID!\n}\n",
		// The generated code checks that the model implements the interface.
		"implementation": "type New" + suffix + " implements Node {\n  id: ID!\n}\n",
		"query":          "extend type Query {\n  new" + suffix + ": String\n}\n",
		"directive":      "directive @new" + suffix + "(a: Int) on FIELD_DEFINITION\n",
		"scalar": "scalar New" + suffix + ` @goModel(model: "github.com/99designs/gqlgen/graphql.Time")` +
			"\ntype Has" + suffix + " {\n  value: New" + suffix + "\n}\n",
		"enum": "enum New" + suffix + ` @goModel(model: "github.com/99designs/gqlgen/codegen/testserver/tablemode/models.Role") {
  FULL @goEnum(value: "github.com/99designs/gqlgen/codegen/testserver/tablemode/models.RoleAdmin")
  LIMITED @goEnum(value: "github.com/99designs/gqlgen/codegen/testserver/tablemode/models.RoleUser")
}
type Has` + suffix + " {\n  value: New" + suffix + "\n}\n",
	}
}

// TestMergeEveryPairOfFiles merges the code generated for every two additions to
// mergeFilesSchema: of a new file, and to the start and the end of a file. For some, it
// compares the merged code with that of the merged schema.
//
// It leaves out the known conflicts, which are not to grow:
//   - Two new files in the same slot of a list with nothing between them, which about one pair
//     in 32 is (see tableSlots in internal/tablecodegen). The names here are not.
//   - Two directives, or two extensions of an operation root, in one file with only
//     something else between them.
//   - Two fields that two new files add to one type that is not an operation root.
//   - The first uses of two other packages in one file, which both add an import.
//   - Two implementations of an interface that the runtime does not dispatch, whose generated
//     function has a case for each.
//   - The models of modelgen, which are in the order of their names.
func TestMergeEveryPairOfFiles(t *testing.T) {
	for _, layout := range []config.ExecLayout{
		config.ExecLayoutFollowSchema, config.ExecLayoutSingleFile,
	} {
		t.Run(string(layout), func(t *testing.T) { testMergeEveryPairOfFiles(t, layout) })
	}
}

func testMergeEveryPairOfFiles(t *testing.T, layout config.ExecLayout) {
	type addition struct {
		name, kind, file string
		files, generated map[string]string
	}
	generate := func(files map[string]string) map[string]string {
		generated := generateSchemaFiles(t, layout, files)
		delete(generated, "models-gen.go")
		return generated
	}
	var additions []*addition
	add := func(kind, where, file, content string) {
		files := maps.Clone(mergeFilesSchema)
		files[file] = content
		additions = append(additions, &addition{
			name: kind + where + file, kind: kind, file: file,
			files: files, generated: generate(files),
		})
	}
	for _, kind := range slices.Sorted(maps.Keys(mergeFilesAdditions(""))) {
		for _, name := range []string{"Create", "Delete"} {
			file := "order_" + strings.ToLower(name) + ".graphql"
			add(kind, " in new ", file, mergeFilesAdditions(name)[kind])
		}
		for _, name := range []string{"C", "E"} {
			file := strings.ToLower(name) + ".graphql"
			base := mergeFilesSchema[file]
			add(kind, " before ", file, mergeFilesAdditions("First" + name)[kind]+base)
			add(kind, " after ", file, base+mergeFilesAdditions("Last" + name)[kind])
		}
	}

	merge := func(dir, a, base, b string) (string, bool, error) {
		var paths []string
		for i, content := range []string{a, base, b} {
			paths = append(paths, filepath.Join(dir, []string{"a", "base", "b"}[i]))
			if err := os.WriteFile(paths[i], []byte(content), 0o600); err != nil {
				return "", false, err
			}
		}
		return mergeFiles(t.Context(), paths[0], paths[1], paths[2])
	}
	type merged struct {
		files    map[string]string
		conflict string
	}
	// mergeAll merges files by name.
	mergeAll := func(dir string, a, base, b map[string]string) (merged, error) {
		files := maps.Clone(a)
		for _, name := range slices.Sorted(maps.Keys(b)) {
			switch base[name] {
			case b[name]: // only a changes it, or no one
			case a[name]:
				files[name] = b[name]
			default:
				content, clean, err := merge(dir, a[name], base[name], b[name])
				if err != nil {
					return merged{}, err
				}
				if !clean {
					return merged{conflict: name + ":\n" + firstConflict(content)}, nil
				}
				files[name] = content
			}
		}
		return merged{files: files}, nil
	}

	type pair struct {
		a, b              *addition
		schema, generated merged
	}
	var pairs []*pair
	for i, b := range additions {
		for _, a := range additions[:i] {
			bothNew := a.file == b.file && mergeFilesSchema[a.file] == ""
			known := a.file == b.file && a.kind == b.kind &&
				(a.kind == "directive" || a.kind == "query")
			if !bothNew && !known {
				pairs = append(pairs, &pair{a: a, b: b})
			}
		}
	}
	base := generate(mergeFilesSchema)
	g, dir := errgroup.Group{}, t.TempDir()
	g.SetLimit(runtime.GOMAXPROCS(0))
	for i, p := range pairs {
		g.Go(func() (err error) {
			dir := filepath.Join(dir, strconv.Itoa(i))
			if err := os.Mkdir(dir, 0o700); err != nil {
				return err
			}
			if p.schema, err = mergeAll(dir, p.a.files, mergeFilesSchema, p.b.files); err != nil {
				return err
			}
			p.generated, err = mergeAll(dir, p.a.generated, base, p.b.generated)
			return err
		})
	}
	require.NoError(t, g.Wait())

	total := len(pairs)
	pairs = slices.DeleteFunc(pairs, func(p *pair) bool { return p.schema.conflict != "" })
	require.Greater(t, len(pairs), total/2, "most of the additions are independent")
	var conflicts []string
	for i, p := range pairs {
		if p.generated.conflict != "" {
			conflicts = append(conflicts, fmt.Sprintf("%q and %q conflict in %s",
				p.a.name, p.b.name, p.generated.conflict))
		} else if i%40 == 0 {
			require.Equal(t, generate(p.schema.files), p.generated.files,
				"%q and %q", p.a.name, p.b.name)
		}
	}
	if len(conflicts) > 0 {
		t.Errorf("%d of %d pairs of additions conflict.\n%s\n\n%s", len(conflicts), len(pairs),
			mergePairsHelp, strings.Join(conflicts[:min(len(conflicts), 3)], "\n"))
	}
}
