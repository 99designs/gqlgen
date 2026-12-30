package executor

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
	"github.com/vektah/gqlparser/v2/validator/rules"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/errcode"
)

const parserTokenNoLimit = 0

// Executor executes graphql queries against a schema.
type Executor struct {
	es         graphql.ExecutableSchema
	extensions []graphql.HandlerExtension
	ext        extensions

	errorPresenter graphql.ErrorPresenterFunc
	recoverFunc    graphql.RecoverFunc
	queryCache     graphql.Cache[*ast.QueryDocument]

	parserTokenLimit  int
	disableSuggestion bool
	defaultRulesFn    func() *rules.Rules
}

var _ graphql.GraphExecutor = &Executor{}

// New creates a new Executor with the given schema, and a default error and
// recovery callbacks, and no query cache or extensions.
func New(es graphql.ExecutableSchema) *Executor {
	e := &Executor{
		es:               es,
		errorPresenter:   graphql.DefaultErrorPresenter,
		recoverFunc:      graphql.DefaultRecover,
		queryCache:       graphql.NoCache[*ast.QueryDocument]{},
		ext:              processExtensions(nil),
		parserTokenLimit: parserTokenNoLimit,
	}
	return e
}

// SetDefaultRulesFn is to customize the Default GraphQL Validation Rules
func (e *Executor) SetDefaultRulesFn(f func() *rules.Rules) {
	e.defaultRulesFn = f
}

func (e *Executor) CreateOperationContext(
	ctx context.Context,
	params *graphql.RawParams,
) (*graphql.OperationContext, gqlerror.List) {
	opCtx := &graphql.OperationContext{
		DisableIntrospection:   true,
		RecoverFunc:            e.recoverFunc,
		ResolverMiddleware:     e.ext.fieldMiddleware,
		RootResolverMiddleware: e.ext.rootFieldMiddleware,
		Stats: graphql.Stats{
			Read:           params.ReadTime,
			OperationStart: graphql.GetStartTime(ctx),
		},
	}
	ctx = graphql.WithOperationContext(ctx, opCtx)

	for _, p := range e.ext.operationParameterMutators {
		if err := p.MutateOperationParameters(ctx, params); err != nil {
			return opCtx, gqlerror.List{err}
		}
	}

	opCtx.RawQuery = params.Query
	opCtx.OperationName = params.OperationName
	opCtx.Extensions = params.Extensions
	opCtx.Headers = params.Headers

	var listErr gqlerror.List
	opCtx.Doc, listErr = e.parseQuery(ctx, &opCtx.Stats, params.Query)
	if len(listErr) != 0 {
		return opCtx, listErr
	}

	opCtx.Operation = opCtx.Doc.Operations.ForName(params.OperationName)
	if opCtx.Operation == nil {
		err := gqlerror.Errorf("operation %s not found", params.OperationName)
		errcode.Set(err, errcode.ValidationFailed)
		return opCtx, gqlerror.List{err}
	}

	var err error
	opCtx.Variables, err = validator.VariableValues(
		e.es.Schema(),
		opCtx.Operation,
		params.Variables,
	)
	if err != nil {
		gqlErr, ok := err.(*gqlerror.Error)
		if ok {
			errcode.Set(gqlErr, errcode.ValidationFailed)
			return opCtx, gqlerror.List{gqlErr}
		}
	}
	if len(opCtx.Operation.VariableDefinitions) > 0 {
		if coercer, ok := e.es.(graphql.ExecutableSchemaWithVariableCoercion); ok {
			if coerceErr := coercer.CoerceVariables(ctx); coerceErr != nil {
				return opCtx, normalizeVariableCoercionErrors(coerceErr)
			}
		}
	}
	opCtx.Stats.Validation.End = graphql.Now()

	for _, p := range e.ext.operationContextMutators {
		if err := p.MutateOperationContext(ctx, opCtx); err != nil {
			return opCtx, gqlerror.List{err}
		}
	}

	return opCtx, nil
}

func normalizeVariableCoercionErrors(err error) gqlerror.List {
	if list, ok := errors.AsType[gqlerror.List](err); ok {
		out := make(gqlerror.List, 0, len(list))
		for _, item := range list {
			out = append(out, normalizeVariableCoercionError(item))
		}
		return out
	}
	return gqlerror.List{normalizeVariableCoercionError(err)}
}

func normalizeVariableCoercionError(err error) *gqlerror.Error {
	if gqlErr, ok := errors.AsType[*gqlerror.Error](err); ok {
		cloned := cloneVariableCoercionError(gqlErr)
		errcode.Set(cloned, errcode.ValidationFailed)
		return cloned
	}
	gqlErr := gqlerror.Wrap(err)
	errcode.Set(gqlErr, errcode.ValidationFailed)
	return gqlErr
}

func cloneVariableCoercionError(err *gqlerror.Error) *gqlerror.Error {
	cloned := *err
	if err.Locations != nil {
		cloned.Locations = slices.Clone(err.Locations)
	}
	if err.Path != nil {
		cloned.Path = append(ast.Path(nil), err.Path...)
	}
	if err.Extensions != nil {
		cloned.Extensions = maps.Clone(err.Extensions)
	}
	return &cloned
}

func (e *Executor) DispatchOperation(
	ctx context.Context,
	opCtx *graphql.OperationContext,
) (graphql.ResponseHandler, context.Context) {
	innerCtx := graphql.WithOperationContext(ctx, opCtx)

	res := e.ext.operationMiddleware(innerCtx, func(ctx context.Context) graphql.ResponseHandler {
		innerCtx = ctx

		tmpResponseContext := graphql.WithResponseContext(ctx, e.errorPresenter, e.recoverFunc)

		// Generated code collects the root selection set outside any field, so a panic of
		// CollectFields there would fail the request as a server error. Collecting it first
		// reports a selection that cannot be collected, such as a null variable in @skip(if:),
		// as the spec does: an execution error with null data, before any resolver runs.
		if err := e.collectRootFields(opCtx); err != nil {
			graphql.AddError(tmpResponseContext, err)
			return graphql.OneShot(&graphql.Response{Errors: graphql.GetErrors(tmpResponseContext)})
		}

		// If the schema implements the optional ExecutableSchemaWithEventContext
		// interface AND this operation is a subscription (because at least one
		// of its subscription fields is annotated with @subscriptionContext),
		// use the event-aware dispatch path so AroundResponses interceptors see
		// the per-event ctx as their ctx parameter. Queries and mutations
		// continue down the default path even when the optional interface is
		// implemented, so they remain byte-identical to the pre-directive
		// behavior.
		if opCtx.Operation.Operation == ast.Subscription {
			if esEvent, ok := e.es.(graphql.ExecutableSchemaWithEventContext); ok {
				return e.dispatchWithEventContext(tmpResponseContext, esEvent)
			}
		}

		responses := e.es.Exec(tmpResponseContext)
		if errs := graphql.GetErrors(tmpResponseContext); errs != nil {
			return graphql.OneShot(&graphql.Response{Errors: errs})
		}

		return func(ctx context.Context) *graphql.Response {
			// nil is the end-of-stream signal for transports that iterate on
			// this handler; honor context cancellation by emitting it instead
			// of producing further responses no consumer will receive.
			if ctx.Err() != nil {
				return nil
			}
			ctx = graphql.WithResponseContext(ctx, e.errorPresenter, e.recoverFunc)
			resp := e.ext.responseMiddleware(ctx, func(ctx context.Context) *graphql.Response {
				resp := responses(ctx)
				if resp == nil {
					return nil
				}
				resp.Errors = append(resp.Errors, graphql.GetErrors(ctx)...)
				resp.Extensions = graphql.GetExtensions(ctx)
				return resp
			})
			if resp == nil {
				return nil
			}

			return resp
		}
	})

	return res, innerCtx
}

// collectRootFields collects the root selection set of the operation with the names the generated
// code passes for the root type, so that the generated code finds the result in the cache of
// collected fields, and returns the error that collecting gives.
func (e *Executor) collectRootFields(opCtx *graphql.OperationContext) error {
	if !hasNullVariable(opCtx.Variables) {
		// Collecting fails only for a null variable, so the requests without one skip the
		// collection. A schema that does not call CollectFields would never reuse it, and
		// even a generated one would hash the cache key twice.
		return nil
	}

	schema := e.es.Schema()
	var root *ast.Definition
	switch opCtx.Operation.Operation {
	case ast.Query:
		root = schema.Query
	case ast.Mutation:
		root = schema.Mutation
	case ast.Subscription:
		root = schema.Subscription
	}
	if root == nil {
		// The KnownRootType rule rejects an operation whose root type the schema lacks; with the
		// rule disabled, Exec of the schema reports the operation as unsupported.
		return nil
	}

	satisfies := []string{root.Name}
	for _, def := range schema.GetImplements(root) {
		satisfies = append(satisfies, def.Name)
	}
	_, err := graphql.TryCollectFields(opCtx, opCtx.Operation.SelectionSet, satisfies)
	return err
}

func hasNullVariable(variables map[string]any) bool {
	for _, v := range variables {
		if v == nil {
			return true
		}
	}
	return false
}

// dispatchWithEventContext runs the event-aware dispatch loop used when the
// generated schema reports a per-iteration context. The resolver is invoked
// outside the responseMiddleware chain so that the chain can run with the
// per-event ctx as its first argument; this is the trade-off documented on
// [graphql.ExecutableSchemaWithEventContext].
func (e *Executor) dispatchWithEventContext(
	tmpResponseContext context.Context,
	es graphql.ExecutableSchemaWithEventContext,
) graphql.ResponseHandler {
	responses := es.ExecWithEventContext(tmpResponseContext)
	if errs := graphql.GetErrors(tmpResponseContext); errs != nil {
		return graphql.OneShot(&graphql.Response{Errors: errs})
	}

	return func(ctx context.Context) *graphql.Response {
		if ctx.Err() != nil {
			return nil
		}
		ctx = graphql.WithResponseContext(ctx, e.errorPresenter, e.recoverFunc)
		eventCtx, raw := responses(ctx)
		if raw == nil {
			return nil
		}
		return e.ext.responseMiddleware(eventCtx, func(ctx context.Context) *graphql.Response {
			raw.Errors = append(raw.Errors, graphql.GetErrors(ctx)...)
			raw.Extensions = graphql.GetExtensions(ctx)
			return raw
		})
	}
}

func (e *Executor) DispatchError(ctx context.Context, list gqlerror.List) *graphql.Response {
	ctx = graphql.WithResponseContext(ctx, e.errorPresenter, e.recoverFunc)
	for _, gErr := range list {
		graphql.AddError(ctx, gErr)
	}

	resp := e.ext.responseMiddleware(ctx, func(ctx context.Context) *graphql.Response {
		resp := &graphql.Response{
			Errors: graphql.GetErrors(ctx),
		}
		resp.Extensions = graphql.GetExtensions(ctx)
		return resp
	})

	return resp
}

func (e *Executor) PresentRecoveredError(ctx context.Context, err any) error {
	return e.errorPresenter(ctx, e.recoverFunc(ctx, err))
}

func (e *Executor) SetQueryCache(cache graphql.Cache[*ast.QueryDocument]) {
	e.queryCache = cache
}

func (e *Executor) SetErrorPresenter(f graphql.ErrorPresenterFunc) {
	e.errorPresenter = f
}

func (e *Executor) SetRecoverFunc(f graphql.RecoverFunc) {
	e.recoverFunc = f
}

// SetParserTokenLimit sets the maximum number of tokens read when parsing a
// GraphQL document. The default of zero means no limit. Comments are not
// counted, and a string literal counts as one token, so the limit does not
// bound the document's size in bytes. Configure it before serving requests.
func (e *Executor) SetParserTokenLimit(limit int) {
	e.parserTokenLimit = limit
}

func (e *Executor) SetDisableSuggestion(value bool) {
	e.disableSuggestion = value
}

// parseQuery decodes the incoming query and validates it, pulling from cache if present.
//
// NOTE: This should NOT look at variables, they will change per request. It should only parse and
// validate
// the raw query string.
func (e *Executor) parseQuery(
	ctx context.Context,
	stats *graphql.Stats,
	query string,
) (*ast.QueryDocument, gqlerror.List) {
	stats.Parsing.Start = graphql.Now()

	if doc, ok := e.queryCache.Get(ctx, query); ok {
		now := graphql.Now()

		stats.Parsing.End = now
		stats.Validation.Start = now
		return doc, nil
	}

	doc, err := parser.ParseQueryWithTokenLimit(&ast.Source{Input: query}, e.parserTokenLimit)
	if err != nil {
		gqlErr, ok := err.(*gqlerror.Error)
		if ok {
			errcode.Set(gqlErr, errcode.ParseFailed)
			return nil, gqlerror.List{gqlErr}
		}
	}
	stats.Parsing.End = graphql.Now()

	stats.Validation.Start = graphql.Now()

	if doc == nil || len(doc.Operations) == 0 {
		err = gqlerror.Errorf("no operation provided")
		gqlErr, _ := err.(*gqlerror.Error)
		errcode.Set(err, errcode.ValidationFailed)
		return nil, gqlerror.List{gqlErr}
	}

	var currentRules *rules.Rules
	if e.defaultRulesFn == nil {
		currentRules = rules.NewDefaultRules()
	} else {
		currentRules = e.defaultRulesFn()
	}
	// Customise rules as required
	// TODO(steve): consider currentRules.RemoveRule(rules.MaxIntrospectionDepth.Name)

	// swap out the FieldsOnCorrectType rule with one that doesn't provide suggestions
	if e.disableSuggestion {
		currentRules.RemoveRule("FieldsOnCorrectType")
		fieldsOnCorrectTypeRule := rules.FieldsOnCorrectTypeRuleWithoutSuggestions
		currentRules.AddRule(fieldsOnCorrectTypeRule.Name, fieldsOnCorrectTypeRule.RuleFunc)

		currentRules.RemoveRule("ScalarLeafs")
		scalarLeafsRule := rules.ScalarLeafsRuleWithoutSuggestions
		currentRules.AddRule(scalarLeafsRule.Name, scalarLeafsRule.RuleFunc)
	} else { // or vice versa
		currentRules.RemoveRule("FieldsOnCorrectTypeWithoutSuggestions")
		fieldsOnCorrectTypeRule := rules.FieldsOnCorrectTypeRule
		currentRules.AddRule(fieldsOnCorrectTypeRule.Name, fieldsOnCorrectTypeRule.RuleFunc)

		currentRules.RemoveRule("ScalarLeafsWithoutSuggestions")
		scalarLeafsRule := rules.ScalarLeafsRule
		currentRules.AddRule(scalarLeafsRule.Name, scalarLeafsRule.RuleFunc)
	}

	listErr := validator.ValidateWithRules(e.es.Schema(), doc, currentRules)
	if len(listErr) != 0 {
		for _, e := range listErr {
			errcode.Set(e, errcode.ValidationFailed)
		}
		return nil, listErr
	}

	e.queryCache.Add(ctx, query, doc)

	return doc, nil
}
