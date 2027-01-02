package tablemode_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/99designs/gqlgen/codegen/testserver/tablemode/functions"
	"github.com/99designs/gqlgen/codegen/testserver/tablemode/models"
	"github.com/99designs/gqlgen/codegen/testserver/tablemode/resolvers"
	"github.com/99designs/gqlgen/codegen/testserver/tablemode/table"
	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/executor"
)

// Lightweight directive implementations without test-recording (describeValue/fmt.Sprintf)
// so benchmarks measure executor and directive plumbing rather than test-log formatting.
func benchUpper(ctx context.Context, _ any, next graphql.Resolver) (any, error) {
	v, err := next(ctx)
	if err != nil {
		return nil, err
	}
	if s, ok := v.(string); ok {
		return strings.ToUpper(s), nil
	}
	return v, nil
}

func benchAuth(ctx context.Context, obj any, next graphql.Resolver, role models.Role) (any, error) {
	if role == models.RoleAdmin {
		return nil, fmt.Errorf("role %s required for %T", role, obj)
	}
	return next(ctx)
}

func benchLength(
	ctx context.Context,
	_ any,
	next graphql.Resolver,
	minLen int,
	maxLen *int,
) (any, error) {
	v, err := next(ctx)
	if err != nil {
		return nil, err
	}
	if s, ok := v.(*string); ok && s != nil {
		if len(*s) < minLen || (maxLen != nil && len(*s) > *maxLen) {
			return nil, errors.New("length out of bounds")
		}
	}
	return v, nil
}

func benchTrimArg(ctx context.Context, obj any, next graphql.Resolver) (any, error) {
	if m, ok := obj.(map[string]any); ok {
		for k, v := range m {
			if s, ok := v.(string); ok {
				m[k] = strings.TrimSpace(s)
			}
		}
	}
	return next(ctx)
}

func benchPassThrough(ctx context.Context, _ any, next graphql.Resolver) (any, error) {
	return next(ctx)
}

func benchOrder(ctx context.Context, _ any, next graphql.Resolver, _ string) (any, error) {
	return next(ctx)
}

// benchPair returns the functions and table schemas built with identical config, using
// base resolvers with optional overrides for Reviews (bulk sync struct list) and Ticks
// (longer subscription stream).
type benchQuery struct {
	resolvers.Query
	bulkReviews []*models.Review
}

func (q benchQuery) Reviews(
	ctx context.Context,
	episode models.Episode,
	since *time.Time,
) ([]*models.Review, error) {
	if q.bulkReviews != nil {
		return q.bulkReviews, nil
	}
	return q.Query.Reviews(ctx, episode, since)
}

type benchSubscription struct {
	resolvers.Subscription
	tickCount int
}

func (s benchSubscription) Ticks(
	ctx context.Context,
	count int,
	failAt *int,
	nullAt *int,
) (<-chan *models.Tick, error) {
	n := count
	if s.tickCount > 0 {
		n = s.tickCount
	}
	ch := make(chan *models.Tick, n)
	for i := range n {
		ch <- &models.Tick{N: i, Label: "tick"}
	}
	close(ch)
	return ch, nil
}

type benchFunctionsResolver struct {
	functions.Resolver
	q benchQuery
	s benchSubscription
}

func (r benchFunctionsResolver) Query() functions.QueryResolver               { return r.q }
func (r benchFunctionsResolver) Subscription() functions.SubscriptionResolver { return r.s }

type benchTableResolver struct {
	table.Resolver
	q benchQuery
	s benchSubscription
}

func (r benchTableResolver) Query() table.QueryResolver               { return r.q }
func (r benchTableResolver) Subscription() table.SubscriptionResolver { return r.s }

func newCustomPair(reviews []*models.Review, tickCount int) []struct {
	name   string
	schema graphql.ExecutableSchema
} {
	q := benchQuery{bulkReviews: reviews}
	s := benchSubscription{tickCount: tickCount}
	fnCfg := functions.Config{
		Resolvers: benchFunctionsResolver{q: q, s: s},
		Directives: functions.DirectiveRoot{
			Upper:           benchUpper,
			Auth:            benchAuth,
			Length:          benchLength,
			Nullify:         benchPassThrough,
			ValidReview:     benchPassThrough,
			Trace:           resolvers.Trace,
			LogQuery:        benchPassThrough,
			LogMutation:     benchPassThrough,
			LogSubscription: benchPassThrough,
			Explode:         resolvers.Explode,
			TrimArg:         benchTrimArg,
			Tagged:          resolvers.Tagged,
			ArgNote:         resolvers.ArgNote,
			Note:            resolvers.Note,
			Order:           benchOrder,
			Nulled:          resolvers.Nulled,
			Probe:           resolvers.Probe,
			Retype:          resolvers.Retype,
		},
	}
	tbCfg := table.Config{
		Resolvers: benchTableResolver{q: q, s: s},
		Directives: table.DirectiveRoot{
			Upper:           benchUpper,
			Auth:            benchAuth,
			Length:          benchLength,
			Nullify:         benchPassThrough,
			ValidReview:     benchPassThrough,
			Trace:           resolvers.Trace,
			LogQuery:        benchPassThrough,
			LogMutation:     benchPassThrough,
			LogSubscription: benchPassThrough,
			Explode:         resolvers.Explode,
			TrimArg:         benchTrimArg,
			Tagged:          resolvers.Tagged,
			ArgNote:         resolvers.ArgNote,
			Note:            resolvers.Note,
			Order:           benchOrder,
			Nulled:          resolvers.Nulled,
			Probe:           resolvers.Probe,
			Retype:          resolvers.Retype,
		},
	}
	return []struct {
		name   string
		schema graphql.ExecutableSchema
	}{
		{"functions", functions.NewExecutableSchema(fnCfg)},
		{"table", table.NewExecutableSchema(tbCfg)},
	}
}

func runCachedOp(b *testing.B, exec *executor.Executor, opCtx *graphql.OperationContext) {
	b.Helper()
	b.ReportAllocs()
	for b.Loop() {
		ctx := graphql.StartOperationTrace(context.Background())
		handler, ctx := exec.DispatchOperation(ctx, opCtx)
		for resp := handler(ctx); resp != nil; resp = handler(ctx) {
			if len(resp.Errors) > 0 {
				b.Fatal(resp.Errors)
			}
			if resp.HasNext == nil || !*resp.HasNext {
				break
			}
		}
	}
}

// BenchmarkCachedQueryExec (#1) measures pure executor dispatch with a pre-parsed
// OperationContext (simulating a QueryCache hit), removing parser and validator cost.
func BenchmarkCachedQueryExec(b *testing.B) {
	query := `{
		hero { __typename id name appearsIn friends { __typename name ... on Human { height(unit: FOOT) } ... on Droid { primaryFunction } } }
		human(id: "1000") { id name height mass starships { id name } nickname tags wallet friends { name } }
		reviews(episode: JEDI) { stars commentary time tags episode }
		echoReview(input: { stars: 4, commentary: "fine", nested: { numbers: [1, 2] } }) { stars tags }
	}`
	for _, mode := range []struct {
		name   string
		schema graphql.ExecutableSchema
	}{
		{"functions", functions.NewSchema()},
		{"table", table.NewSchema()},
	} {
		b.Run(mode.name, func(b *testing.B) {
			exec := executor.New(mode.schema)
			opCtx, errs := exec.CreateOperationContext(
				graphql.StartOperationTrace(context.Background()),
				&graphql.RawParams{Query: query},
			)
			if errs != nil {
				b.Fatal(errs)
			}
			runCachedOp(b, exec, opCtx)
		})
	}
}

// BenchmarkSyncStructList (#2) measures marshaling 1,000 plain struct objects whose
// fields are read synchronously (no per-field resolver goroutines).
func BenchmarkSyncStructList(b *testing.B) {
	const count = 1000
	t := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ep := models.EpisodeJedi
	comment := "great"
	code := models.Code("ABC")
	reviews := make([]*models.Review, count)
	for i := range count {
		reviews[i] = &models.Review{
			Stars:      (i % 5) + 1,
			Commentary: &comment,
			Time:       &t,
			Tags:       []string{"a", "b"},
			Episode:    &ep,
			Code:       &code,
		}
	}
	query := `{ reviews(episode: JEDI) { stars commentary time tags episode code } }`
	for _, mode := range newCustomPair(reviews, 0) {
		b.Run(mode.name, func(b *testing.B) {
			exec := executor.New(mode.schema)
			opCtx, errs := exec.CreateOperationContext(
				graphql.StartOperationTrace(context.Background()),
				&graphql.RawParams{Query: query},
			)
			if errs != nil {
				b.Fatal(errs)
			}
			runCachedOp(b, exec, opCtx)
		})
	}
}

// BenchmarkBulkInput (#3) measures unmarshaling a list of 200 nested InputObjects with
// defaults, custom scalars, and input/field directives.
func BenchmarkBulkInput(b *testing.B) {
	const count = 200
	inputs := make([]any, count)
	for i := range count {
		inputs[i] = map[string]any{
			"stars":      (i % 5) + 1,
			"commentary": "nice review",
			"tags":       []any{"fast", "clean"},
			"episode":    "JEDI",
			"nested": map[string]any{
				"value":   "inner",
				"numbers": []any{1, 2, 3},
				"deeper": map[string]any{
					"value":   "leaf",
					"numbers": []any{4, 5},
				},
			},
		}
	}
	params := &graphql.RawParams{
		Query:     `query($inputs: [ReviewInput!]) { echoReviews(inputs: $inputs) { stars } }`,
		Variables: map[string]any{"inputs": inputs},
	}
	for _, mode := range newCustomPair(nil, 0) {
		b.Run(mode.name, func(b *testing.B) {
			exec := executor.New(mode.schema)
			opCtx, errs := exec.CreateOperationContext(
				graphql.StartOperationTrace(context.Background()),
				params,
			)
			if errs != nil {
				b.Fatal(errs)
			}
			runCachedOp(b, exec, opCtx)
		})
	}
}

// BenchmarkSubscription (#4) measures subscription setup and streaming 100 events.
func BenchmarkSubscription(b *testing.B) {
	const events = 100
	query := `subscription { ticks(count: 100) { n label } }`
	for _, mode := range newCustomPair(nil, events) {
		b.Run(mode.name, func(b *testing.B) {
			exec := executor.New(mode.schema)
			opCtx, errs := exec.CreateOperationContext(
				graphql.StartOperationTrace(context.Background()),
				&graphql.RawParams{Query: query},
			)
			if errs != nil {
				b.Fatal(errs)
			}
			b.ReportAllocs()
			for b.Loop() {
				ctx := graphql.StartOperationTrace(context.Background())
				handler, ctx := exec.DispatchOperation(ctx, opCtx)
				received := 0
				for resp := handler(ctx); resp != nil; resp = handler(ctx) {
					if len(resp.Errors) > 0 {
						b.Fatal(resp.Errors)
					}
					received++
				}
				if received != events {
					b.Fatalf("received %d events, want %d", received, events)
				}
			}
		})
	}
}

// BenchmarkArgsAndDirectives (#5) measures repeated argument unmarshaling and field /
// argument / object directives across 20 aliased calls in a single cached operation.
func BenchmarkArgsAndDirectives(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("{\n")
	for i := range 20 {
		fmt.Fprintf(&sb,
			"  d%d: withDefaults(a: %d, b: \"v%d\")\n"+
				"  t%d: trimmed(text: \"  hello %d  \")\n"+
				"  dr%d: droid(id: \"2000\") { id name }\n"+
				"  h%d: human(id: \"1000\") { name height(unit: FOOT) greetOrder(a: \"a\", b: \"b\") }\n",
			i, i, i, i, i, i, i,
		)
	}
	sb.WriteString("}\n")
	query := sb.String()
	for _, mode := range newCustomPair(nil, 0) {
		b.Run(mode.name, func(b *testing.B) {
			exec := executor.New(mode.schema)
			opCtx, errs := exec.CreateOperationContext(
				graphql.StartOperationTrace(context.Background()),
				&graphql.RawParams{Query: query},
			)
			if errs != nil {
				b.Fatal(errs)
			}
			runCachedOp(b, exec, opCtx)
		})
	}
}
