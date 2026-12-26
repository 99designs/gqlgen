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

gqlgen reads, parses and validates the GraphQL document before it checks the operation's complexity score. Each transport limits how many bytes it reads, which bounds the work of those earlier stages.

| Transport                                                    | Setting                                                | Default           |
| ------------------------------------------------------------ | ------------------------------------------------------ | ----------------- |
| `POST`, `GRAPHQL`, `UrlEncodedForm`, `MultipartMixed`, `SSE` | `MaxBodySize`                                          | 4 MiB             |
| `MultipartForm`                                              | `MaxUploadSize`                                        | 32 MiB            |
| `Websocket`                                                  | `PayloadReadLimit`                                     | 1 MiB per message |
| `GET`                                                        | `http.Server.MaxHeaderBytes` (the query is in the URL) | 1 MiB             |

A request body over `MaxBodySize` is refused with `413 Content Too Large` before it is decoded or parsed. The limit covers the whole body, including JSON variables. The default leaves room for operations that a federation router expands before sending them to a subgraph. Apollo Router limits client request bodies to 2,000,000 bytes by default.

`NewDefaultServer` adds its transports with their defaults. To use a different limit, build the server with `handler.New` and add the transports yourself:

```go
srv := handler.New(es)
srv.AddTransport(transport.POST{MaxBodySize: 8 << 20}) // 8 MiB
```

Zero or a negative value means the default. To accept bodies of any size, set `MaxBodySize` to `math.MaxInt64`.

You can also cap the number of tokens the parser reads with `srv.SetParserTokenLimit`. It is off by default. A document over the limit fails with a `GRAPHQL_PARSE_FAILED` error before validation and complexity scoring. Comments are not counted, and a string literal counts as one token, so the token limit complements a body limit rather than replacing it.

Keep a complexity limit to cap the estimated cost of executing an operation.
