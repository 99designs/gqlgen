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
)

// mergePairsSchema has the lists that the generated code of a type is made of: of resolvers,
// of plain fields, of both, and of the fields of inputs. The types without fields to resolve
// and the extension are between types that have them.
const mergePairsSchema = `type Query {
  t: T
  u: U
}
type T {
  r1: String @goField(forceResolver: true)
  p1: String
  p2: Int
  r2(x: Int): String @goField(forceResolver: true)
  r3: String @goField(forceResolver: true)
}
input M {
  i1: String
  i2: Int
}
type U {
  p1: String
  p2: String
}
type V {
  p1: String
}
enum E {
  A
}
union S = U
interface P {
  p1: String
}
extend type V {
  e: E
}
input N {
  i1: String
}
`

// mergePairsHelp tells the author of a change to the generator what the failure means.
const mergePairsHelp = `Two changes to a schema that Git merges must give generated code that Git merges.
Usual causes in a template:
  - a number, an index or a count that a new field or type changes in the code of others
  - code that only the first or the last element of a list has
  - a list that leaves out some fields without a comment in their place (see tableAbsent)
  - an order by name rather than the order of the schema
  - names or comments that gofmt aligns with those of the neighbors
See "Generated code must merge" in RULES.md.`

// schemaChange is a change that a branch makes to mergePairsSchema.
type schemaChange struct {
	name, schema string
	// first is the list that the change adds with its first element, if any.
	first string
}

// schemaChanges returns the changes of every line of mergePairsSchema: a field or a type
// added before it or at the end, the field removed, and a plain field turned into a resolver
// or back.
func schemaChanges() []schemaChange {
	const resolver = " @goField(forceResolver: true)"
	lines := strings.Split(strings.TrimSuffix(mergePairsSchema, "\n"), "\n")
	var res []schemaChange
	var kind, typ string
	// The new resolvers and types use list types that the schema does not have otherwise.
	lists := []string{"[Int!]", "[ID!]", "[String!]", "[Boolean!]", "[Float!]"}
	for i, line := range append(slices.Clone(lines), "") {
		// change replaces the first remove lines from line with add.
		change := func(what, first string, remove int, add ...string) {
			changed := slices.Concat(lines[:i], add, lines[i+remove:])
			res = append(res, schemaChange{
				name:   fmt.Sprintf("line %d: %s", i+1, what),
				schema: strings.Join(changed, "\n") + "\n",
				first:  first,
			})
		}
		words := strings.Fields(line)
		if line == "" || strings.HasSuffix(line, "{") || strings.HasPrefix(line, "union ") {
			extension := line != "" && words[0] == "extend"
			if extension {
				words = words[1:]
			}
			if line != "" {
				kind, typ = words[0], words[1]
			}
			change("new type", "", 0, fmt.Sprintf("type Extra%d {", i), "  id: String", "}")
			change("new input", "", 0, fmt.Sprintf("input Extra%d {", i), "  id: String", "}")
			if extension || line != "" && kind != "type" && kind != "input" {
				// The lines before the other types have every new type.
				continue
			}
			change("new enum", "", 0,
				fmt.Sprintf("enum Enum%d {", i), "  A", "}",
				fmt.Sprintf("type HasEnum%d {", i), fmt.Sprintf("  enum: Enum%d", i), "}")
			change("new interface", "", 0,
				fmt.Sprintf("interface Node%d {", i), "  id: ID!", "}",
				fmt.Sprintf("type IsNode%d implements Node%d {", i, i), "  id: ID!",
				fmt.Sprintf("  node: Node%d", i), "}")
			change("new union", "", 0,
				fmt.Sprintf("union Union%d = U", i),
				fmt.Sprintf("type HasUnion%d {", i), fmt.Sprintf("  union: Union%d", i), "}")
			continue
		}
		if kind != "type" && kind != "input" {
			continue
		}
		var firstResolver string
		if typ == "U" || typ == "V" {
			firstResolver = "resolvers of " + typ
		}
		change("new field", "", 0, fmt.Sprintf("  new%d: String", i))
		if kind == "type" {
			change("new resolver", firstResolver, 0,
				fmt.Sprintf("  res%d(x: %s): String", i, lists[i%len(lists)])+resolver)
		}
		if line == "}" || typ == "Query" || typ == "V" || typ == "N" {
			continue
		}
		change("removed field", "", 1)
		if plain, ok := strings.CutSuffix(line, resolver); ok {
			change("resolver to field", "", 1, plain)
		} else if kind == "type" {
			change("field to resolver", firstResolver, 1, line+resolver)
		}
	}
	return res
}

// TestMergeEveryPairOfChanges merges the code generated for every two of schemaChanges whose
// schemas merge. TestMergedGeneration compares the merged code with that of the merged
// schema for some of them.
//
// It leaves out the known conflicts, which are not to grow:
//   - Two first elements of a list, which both add the list: the resolvers of a type.
//   - The models of modelgen, which are in the order of their names.
//   - A new type whose name starts a function of the tables, which one name in 32 does (see
//     groupTables): it moves the types after it to that function. No name here does.
func TestMergeEveryPairOfChanges(t *testing.T) {
	changes := schemaChanges()
	dir := t.TempDir()
	// Each version is one file, with what merges on its own file by file, so that a pair
	// takes one merge.
	write := func(version, schema string) {
		schema = mergeDirectives + schema
		files := generateSchema(t, schema)
		require.Contains(t, files, "schema.generated.go")
		require.Contains(t, files, "root_.generated.go")
		delete(files, "models-gen.go")
		var code strings.Builder
		for _, name := range slices.Sorted(maps.Keys(files)) {
			fmt.Fprintf(&code, "%s\n// %s\n", files[name], name)
		}
		for ext, content := range map[string]string{".go": code.String(), ".graphql": schema} {
			path := filepath.Join(dir, version+ext)
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		}
	}
	write("base", mergePairsSchema)
	for i, c := range changes {
		write(strconv.Itoa(i), c.schema)
	}

	type pair struct{ a, b int }
	var pairs []pair
	for b := range changes {
		for a := range b {
			if first := changes[a].first; first == "" || first != changes[b].first {
				pairs = append(pairs, pair{a, b})
			}
		}
	}
	merged := make([]bool, len(pairs))
	conflicts := make([]string, len(pairs))
	g, ctx := errgroup.WithContext(t.Context())
	g.SetLimit(runtime.GOMAXPROCS(0))
	for i, p := range pairs {
		g.Go(func() error {
			merge := func(ext string) (string, bool, error) {
				return mergeFiles(ctx,
					filepath.Join(dir, strconv.Itoa(p.a)+ext),
					filepath.Join(dir, "base"+ext),
					filepath.Join(dir, strconv.Itoa(p.b)+ext))
			}
			code, codeClean, err := merge(".go")
			if err != nil {
				return err
			}
			if codeClean {
				merged[i] = true
				return nil
			}
			_, schemaClean, err := merge(".graphql")
			if err != nil {
				return err
			}
			if schemaClean {
				conflicts[i] = fmt.Sprintf("%q and %q conflict:\n%s\n",
					changes[p.a].name, changes[p.b].name, firstConflict(code))
			}
			return nil
		})
	}
	require.NoError(t, g.Wait())

	merged = slices.DeleteFunc(merged, func(ok bool) bool { return !ok })
	require.Greater(t, len(merged), len(pairs)/2, "most of the changes are independent")
	conflicts = slices.DeleteFunc(conflicts, func(c string) bool { return c == "" })
	if len(conflicts) > 0 {
		t.Errorf("%d of %d pairs of changes conflict.\n%s\n\n%s", len(conflicts), len(pairs),
			mergePairsHelp, strings.Join(conflicts[:min(len(conflicts), 3)], "\n"))
	}
}

// firstConflict returns the first conflict of the output of git merge-file, with the lines
// around it.
func firstConflict(merged string) string {
	lines := strings.Split(merged, "\n")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "<<<<<<<") })
	end := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, ">>>>>>>") })
	if start < 0 || end < start {
		return merged
	}
	return strings.Join(lines[max(0, start-4):min(len(lines), end+4)], "\n")
}
