package complexity

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/validator/rules"

	"github.com/99designs/gqlgen/graphql"
)

var schema = gqlparser.MustLoadSchema(
	&ast.Source{
		Name: "test.graphql",
		Input: `
		interface NameInterface {
			name: String
		}

		type Item implements NameInterface {
			scalar: String
			name: String
			list(size: Int = 10): [Item]
		}

		type ExpensiveItem implements NameInterface {
			name: String
		}

		type Named {
			name: String
		}

		union NameUnion = Item | Named

		type Query {
			scalar: String
			object: Item
			interface: NameInterface
			union: NameUnion
			customObject: Item
			list(size: Int = 10): [Item]
		}
		`,
	},
)

func requireComplexity(t *testing.T, source string, complexity int, opts ...Option) {
	t.Helper()
	query := gqlparser.MustLoadQueryWithRules(schema, source, rules.NewDefaultRules())

	es := &graphql.ExecutableSchemaMock{
		ComplexityFunc: func(ctx context.Context, typeName, field string, childComplexity int, args map[string]any) (int, bool) {
			switch typeName + "." + field {
			case "ExpensiveItem.name":
				return 5, true
			case "Query.list", "Item.list":
				return int(args["size"].(int64)) * childComplexity, true
			case "Query.customObject":
				return 1, true
			}
			return 0, false
		},
		SchemaFunc: func() *ast.Schema {
			return schema
		},
	}

	actualComplexity := Calculate(context.TODO(), es, query.Operations[0], nil, opts...)
	require.Equal(t, complexity, actualComplexity)
}

func TestCalculate(t *testing.T) {
	t.Run("uses default cost", func(t *testing.T) {
		const query = `
		{
			scalar
		}
		`
		requireComplexity(t, query, 1)
	})

	t.Run("adds together fields", func(t *testing.T) {
		const query = `
		{
			scalar1: scalar
			scalar2: scalar
		}
		`
		requireComplexity(t, query, 2)
	})

	t.Run("a level of nesting adds complexity", func(t *testing.T) {
		const query = `
		{
			object {
				scalar
			}
		}
		`
		requireComplexity(t, query, 2)
	})

	t.Run("adds together children", func(t *testing.T) {
		const query = `
		{
			scalar
			object {
				scalar
			}
		}
		`
		requireComplexity(t, query, 3)
	})

	t.Run("adds inline fragments", func(t *testing.T) {
		const query = `
		{
			... {
				scalar
			}
		}
		`
		requireComplexity(t, query, 1)
	})

	t.Run("adds fragments", func(t *testing.T) {
		const query = `
		{
			... Fragment
		}

		fragment Fragment on Query {
			scalar
		}
		`
		requireComplexity(t, query, 1)
	})

	t.Run("adds fragments spread more than once", func(t *testing.T) {
		const query = `
		{
			object {
				...ItemFields
			}
			list(size: 3) {
				...ItemFields
			}
		}

		fragment ItemFields on Item {
			scalar
			...Names
		}

		fragment Names on Item {
			name
			list(size: 2) {
				name
			}
		}
		`
		const inlined = `
		{
			object {
				scalar
				name
				list(size: 2) {
					name
				}
			}
			list(size: 3) {
				scalar
				name
				list(size: 2) {
					name
				}
			}
		}
		`
		// Names = name 1 + list 2*1 = 3
		// ItemFields = scalar 1 + Names 3 = 4
		// object = 1 + 4, list = 3*4
		requireComplexity(t, query, 17)
		requireComplexity(t, inlined, 17)
		requireComplexity(t, query, 33, WithFixedScalarValue(2))
		requireComplexity(t, inlined, 33, WithFixedScalarValue(2))
		ignore := map[string]struct{}{"Item.name": {}}
		requireComplexity(t, query, 9, WithIgnoreFields(ignore))
		requireComplexity(t, inlined, 9, WithIgnoreFields(ignore))
	})

	t.Run("uses custom complexity", func(t *testing.T) {
		const query = `
		{
			list {
				scalar
			}
		}
		`
		requireComplexity(t, query, 10)
	})

	t.Run("ignores negative custom complexity values", func(t *testing.T) {
		const query = `
		{
			list(size: -100) {
				scalar
			}
		}
		`
		requireComplexity(t, query, 2)
	})

	t.Run("interfaces take max concrete cost", func(t *testing.T) {
		const query = `
		{
			interface {
				name
			}
		}
		`
		requireComplexity(t, query, 6)
	})

	t.Run("fragment costs the same at every spread site", func(t *testing.T) {
		const query = `
		{
			object {
				...Names
			}
			interface {
				...Names
			}
			union {
				...Names
			}
		}

		fragment Names on NameInterface {
			name
		}
		`
		const inlined = `
		{
			object {
				... on NameInterface {
					name
				}
			}
			interface {
				... on NameInterface {
					name
				}
			}
			union {
				... on NameInterface {
					name
				}
			}
		}
		`
		// NameInterface.name takes the max of Item.name 1 and ExpensiveItem.name 5.
		// object, interface and union each cost 1 + 5.
		requireComplexity(t, query, 18)
		requireComplexity(t, inlined, 18)
	})

	t.Run("guards against integer overflow", func(t *testing.T) {
		if maxInt == math.MaxInt32 {
			// this test is written assuming 64-bit ints
			t.Skip()
		}
		const query = `
		{
			list1: list(size: 2147483647) {
				list(size: 2147483647) {
					list(size: 2) {
						scalar
					}
				}
			}
			# total cost so far: 2*0x7fffffff*0x7fffffff
			# = 0x7ffffffe00000002
			# Adding the same again should cause overflow
			list2: list(size: 2147483647) {
				list(size: 2147483647) {
					list(size: 2) {
						scalar
					}
				}
			}
		}
		`
		requireComplexity(t, query, math.MaxInt64)
	})

	t.Run("fixed scalar value", func(t *testing.T) {
		const query = `
		{
			scalar
			object {
				scalar
				name
				list(size: 10) {
					scalar
				}
			}
		}
		`
		// object = 1
		// list = 1 (each scalar in the list is worth 0, hence 0*10=0,
		// but when custom complexity is less than 1 the calculation uses the default field value, i.e. 1)
		requireComplexity(t, query, 2, WithFixedScalarValue(0))
		// scalar = 2
		// object = 1
		// object.scalar = 2
		// object.name = 2
		// list = 2*10
		requireComplexity(t, query, 27, WithFixedScalarValue(2))
	})

	t.Run("ignore specified", func(t *testing.T) {
		const query = `
		{
			scalar
			object {
				scalar
				name
				list(size: 10) {
					scalar
				}
			}
		}
		`
		ignore := map[string]struct{}{
			"Query.scalar": {},
			"Item.name":    {},
		}
		requireComplexity(t, query, 12, WithIgnoreFields(ignore))
	})
}

func TestCalculateWalksEachFragmentOnce(t *testing.T) {
	// Each fragment F<n> reaches F<n-1> twice, so F0 is reached 2^depth times. The expected
	// complexities fit in a 32-bit int at this depth.
	const depth = 29
	cases := map[string]struct {
		// spreads returns the body of fragment F<n>, given the name of F<n-1>.
		spreads        func(prev string) string
		size           int64
		wantComplexity int
		wantCalls      int
	}{
		"same selection set": {
			spreads: func(prev string) string {
				return "..." + prev + " ..." + prev
			},
			size: 3,
			// object = 1 + 2^depth * (list 3 * scalar 1)
			wantComplexity: 1 + 3<<depth,
			// One call each for object, list and scalar.
			wantCalls: 3,
		},
		"aliased fields": {
			spreads: func(prev string) string {
				return "a: list(size: 1) { ..." + prev + " } b: list(size: 1) { ..." + prev + " }"
			},
			size: 1,
			// object = 1 + 2^depth * (list 1 * scalar 1)
			wantComplexity: 1 + 1<<depth,
			// One call each for object, F0's list and scalar, plus a and b in every other fragment.
			wantCalls: 3 + 2*depth,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			fmt.Fprintf(&b, "query ($size: Int) { object { ...F%d } }\n", depth)
			b.WriteString("fragment F0 on Item { list(size: $size) { scalar } }\n")
			for i := 1; i <= depth; i++ {
				fmt.Fprintf(
					&b,
					"fragment F%d on Item { %s }\n",
					i,
					tc.spreads(fmt.Sprintf("F%d", i-1)),
				)
			}
			query := gqlparser.MustLoadQueryWithRules(schema, b.String(), rules.NewDefaultRules())

			calls := 0
			es := &graphql.ExecutableSchemaMock{
				ComplexityFunc: func(ctx context.Context, typeName, field string, childComplexity int, args map[string]any) (int, bool) {
					calls++
					if calls > 100 {
						// Stop early instead of walking all 2^depth spreads.
						t.Fatalf(
							"Complexity called %d times, fragments are walked more than once",
							calls,
						)
					}
					if typeName+"."+field == "Item.list" {
						return int(args["size"].(int64)) * childComplexity, true
					}
					return 0, false
				},
				SchemaFunc: func() *ast.Schema {
					return schema
				},
			}

			vars := map[string]any{"size": tc.size}
			actualComplexity := Calculate(context.TODO(), es, query.Operations[0], vars)

			require.Equal(t, tc.wantComplexity, actualComplexity)
			require.Equal(t, tc.wantCalls, calls)
		})
	}
}

func TestCalculateWithSelectionLimit(t *testing.T) {
	const source = `{
		object { ...ItemName }
		other: object { ...ItemName }
		scalar
	} fragment ItemName on Item { ... on Item { name } }`
	query := gqlparser.MustLoadQueryWithRules(schema, source, rules.NewDefaultRules())

	for _, tc := range []struct {
		name     string
		limit    int
		complete bool
		score    int
		calls    int
	}{
		// Visits: object, ...ItemName, inline fragment, name, other, ...ItemName, scalar.
		// The second ...ItemName reuses the cached score, so it costs one visit.
		{name: "zero visits", limit: 0},
		{name: "stops inside a fragment", limit: 3},
		{name: "stops before a final sibling", limit: 6, calls: 3},
		{name: "accepts exactly the budget", limit: 7, complete: true, score: 5, calls: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es := &graphql.ExecutableSchemaMock{
				SchemaFunc: func() *ast.Schema { return schema },
				ComplexityFunc: func(
					context.Context, string, string, int, map[string]any,
				) (int, bool) {
					return 0, false
				},
			}
			score, complete := CalculateWithSelectionLimit(
				t.Context(), es, query.Operations[0], nil, tc.limit,
			)
			require.Equal(t, tc.complete, complete)
			require.Equal(t, tc.score, score)
			require.Len(t, es.ComplexityCalls(), tc.calls)
		})
	}
}
