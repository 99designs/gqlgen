---
title: "Preventing overly complex queries"
description: Avoid denial of service attacks by calculating query costs and limiting complexity.
linkTitle: Query Complexity
menu: { main: { parent: "reference", weight: 10 } }
---

GraphQL provides a powerful way to query your data, but putting great power in the hands of your API clients also exposes you to a risk of denial of service attacks. You can mitigate that risk with gqlgen by limiting the complexity of the queries you allow.

## Expensive Queries

Consider a schema that allows listing blog posts. Each blog post is also related to other posts.

```graphql
type Query {
  posts(count: Int = 10): [Post!]!
}

type Post {
  title: String!
  text: String!
  related(count: Int = 10): [Post!]!
}
```

It's not too hard to craft a query that will cause a very large response:

```graphql
{
  posts(count: 100) {
    related(count: 100) {
      related(count: 100) {
        related(count: 100) {
          title
        }
      }
    }
  }
}
```

The size of the response grows exponentially with each additional level of the `related` field. Fortunately, gqlgen's `http.Handler` includes a way to guard against this type of query.

## Limiting Query Complexity

Limiting query complexity is as simple as specifying it with the provided extension package.

```go
func main() {
	c := Config{ Resolvers: &resolvers{} }

	srv := handler.New(blog.NewExecutableSchema(c))
	// Server setup...

	srv.Use(extension.FixedComplexityLimit(5)) // This line is key

	r.Handle("/query", srv)
}
```

Now any query with complexity greater than 5 is rejected by the API. By default, each field and level of depth adds one to the overall query complexity. You can also use `extension.ComplexityLimit` to dynamically configure the complexity limit per request.

To set a custom complexity value for scalars and enums, use `extension.FixedComplexityLimit` with the `WithFixedScalarValue` functional option:

```go
srv.Use(extension.FixedComplexityLimit(5, complexity.WithFixedScalarValue(0)))
```
You can also specify which fields to ignore with the `WithIgnoreFields` functional option. The expected argument is a set of the field names:

```go
ignore := map[string]struct{}{
	"Query.foo": {}, // ignore top-level 'foo' field
	"Item.name": {}, // ignore the 'name' field of the 'Item' object.
}
srv.Use(extension.FixedComplexityLimit(5, complexity.WithIgnoreFields(ignore)))
```

This helps, but we still have a problem: the `posts` and `related` fields, which return arrays, are much more expensive to resolve than the scalar `title` and `text` fields. However, the default complexity calculation weights them equally. It would make more sense to apply a higher cost to the array fields.

## Custom Complexity Calculation

To apply higher costs to certain fields, we can use custom complexity functions.

```go
func main() {
	c := Config{ Resolvers: &resolvers{} }

	countComplexity := func(childComplexity, count int) int {
		return count * childComplexity
	}
	c.Complexity.Query.Posts = countComplexity
	c.Complexity.Post.Related = countComplexity

	srv := handler.New(blog.NewExecutableSchema(c))
	srv.AddTransport(transport.POST{})
	srv.Use(extension.FixedComplexityLimit(5))
	http.Handle("/query", gqlHandler)
}
```

When we assign a function to the appropriate `Complexity` field, that function is used in the complexity calculation. Here, the `posts` and `related` fields are weighted according to the value of their `count` parameter. This means that the more posts a client requests, the higher the query complexity. And just like the size of the response would increase exponentially in our original query, the complexity would also increase exponentially, so any client trying to abuse the API would run into the limit very quickly.

By applying a query complexity limit and specifying custom complexity functions in the right places, you can easily prevent clients from using a disproportionate amount of resources and disrupting your service.

## Limiting Request Size

gqlgen parses and validates the GraphQL document before it checks the operation's complexity score. Use parser and HTTP request body limits to bound the input to those earlier stages.

By default, gqlgen reads up to 15,000 tokens when parsing a GraphQL document. If parsing exceeds that limit, gqlgen returns a `GRAPHQL_PARSE_FAILED` error before validation and complexity scoring. If your API accepts larger documents, configure a higher limit with `srv.SetParserTokenLimit` at startup. Call `srv.SetParserTokenLimit(0)` to restore unlimited parsing.

For requests with an HTTP body, wrap the server with [`http.MaxBytesHandler`](https://pkg.go.dev/net/http#MaxBytesHandler) or enforce a body-size limit at your reverse proxy. The body limit covers the entire payload, including JSON variables. The parser limit applies to the GraphQL document across transports.

```go
r.Handle("/query", http.MaxBytesHandler(srv, 1<<20)) // 1 MiB
```

Choose a body limit that fits the payloads your clients legitimately send. Keep a complexity limit to cap the estimated cost of executing an operation.
