---
title: "HTTP cache control"
linkTitle: "Cache Control"
menu: { main: { parent: 'reference', weight: 10 } }
---

The optional `graphql/handler/cache` extension computes an HTTP `Cache-Control` header from [Apollo Server-style cache hints](https://www.apollographql.com/docs/apollo-server/performance/caching/). It does not store responses.

## Setup

Add the directive to your schema, using the Apollo Server 6 definition:

```graphql
enum CacheControlScope {
  PUBLIC
  PRIVATE
}

directive @cacheControl(
  maxAge: Int
  scope: CacheControlScope!
  inheritMaxAge: Boolean
) on FIELD_DEFINITION | OBJECT | INTERFACE | UNION
```

Set `skip_runtime` in `gqlgen.yml` and regenerate. The extension reads the schema annotations directly, so no generated directive resolver is needed.

```yaml
directives:
  cacheControl:
    skip_runtime: true
```

Register the extension before other handler extensions and wrap the HTTP handler:

```go
import (
    "net/http"

    "github.com/99designs/gqlgen/graphql/handler"
    "github.com/99designs/gqlgen/graphql/handler/cache"
    "github.com/99designs/gqlgen/graphql/handler/transport"
)

// es is your generated executable schema.
srv := handler.New(es)
srv.Use(&cache.Extension{})
srv.AddTransport(transport.GET{})
srv.AddTransport(transport.POST{})
http.Handle("/graphql", cache.Middleware(srv))
```

## Choosing a policy

- The most restrictive executed field wins: the smallest `maxAge` and `PRIVATE` if any field requests it.
- Root fields and fields returning objects, interfaces, unions, or lists of these default to a TTL of zero. Nested scalar and enum fields inherit the parent TTL unless explicitly annotated.
- A hint on a return type applies to fields returning that type. A field hint overrides the arguments it specifies. A non-root composite field can use `inheritMaxAge: true` to inherit rather than default to zero, but this does not discard a TTL declared on its return type.
- For abstract return types, annotate the declared interface or union, or restrict the hint in the resolver based on the concrete value.

A resolver can set a missing hint or further restrict its field's schema hint. Unlike Apollo's `setCacheHint`, `cache.Restrict` cannot relax an existing hint. Resolver hints also work without declaring `@cacheControl`.

```go
cache.Restrict(ctx, cache.ScopePrivate, 30*time.Second)
```

The middleware emits `max-age=N, public` or `max-age=N, private` for successful, non-incremental GET or JSON POST queries with a positive TTL. It sends `no-store` for mutations, streaming, error responses, responses setting a cookie, and other unsupported cases. Queries selecting a field that returns a root operation type also get `no-store` because those fields bypass gqlgen's field middleware. Existing `max-age` and `private` directives can only tighten a computed policy; if an existing header contains other directives, it is preserved and `no-store` is added rather than guessing how to combine it.

Use `PUBLIC` only for data that can safely be shared across callers, including when a request is authenticated. `PRIVATE` prevents shared caching; it is not a per-user cache key. Configure any CDN's cache key and HTTP method rules separately, and do not configure downstream middleware to overwrite a stricter header.

This extension follows [Leonardo Andrade's original contribution](https://github.com/99designs/gqlgen/pull/1048).
