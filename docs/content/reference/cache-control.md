---
title: "HTTP cache control"
linkTitle: "Cache Control"
menu: { main: { parent: 'reference', weight: 10 } }
---

The optional `graphql/handler/cache` extension computes a response policy from [Apollo Server-style cache hints](https://www.apollographql.com/docs/apollo-server/performance/caching/). It does not store responses.

## Setup

To use schema hints, add the Apollo Server 6 directive definition:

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

Set `skip_runtime` in `gqlgen.yml` and regenerate. The extension reads the annotations directly, so no generated directive resolver is needed.

```yaml
directives:
  cacheControl:
    skip_runtime: true
```

Register the extension before other handler extensions. Use the HTTP middleware if you want it to write headers:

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
http.Handle("/graphql", cache.Middleware(srv, cache.HeadersAlways))
```

The extension checks the directive definition at registration. `SkipDirectiveValidation: true` allows older definitions such as a nullable scope. A missing scope in a legacy annotation does not replace a return type's scope. For new schemas, spell out the scope on each annotation.

## Schema and resolver hints

- The most restrictive executed field wins: the smallest `maxAge`, and `PRIVATE` if any field requests it.
- Root fields and fields returning objects, interfaces, unions, or lists of these default to a TTL of zero. `Extension.DefaultMaxAge` changes that fallback. A positive default can make unannotated data shareable; leave it at zero unless that is safe for your schema.
- Return-type hints apply to fields returning that declared type, including lists. A field annotation overrides the arguments it specifies. An annotation on an interface field does not replace the executed object's own field annotation.
- Unhinted non-root scalar and enum fields inherit. `inheritMaxAge: true` lets a non-root composite field inherit instead of using the default TTL, but does not discard an explicit TTL on its return type. A root field still needs a TTL or uses the default.

Within a resolver, `cache.FieldHint(ctx)` returns the current field hint before defaults are applied. `cache.Restrict` can fill in missing values or tighten existing ones. `cache.SetHint` explicitly replaces the parts you supply, including values from the schema; use it to relax a hint only if the returned data is safe under the new policy. Neither API can loosen another field's contribution. A nil `MaxAge` leaves the TTL unchanged; a pointer to zero disables caching. Resolver hints work without declaring `@cacheControl`.

```go
ttl := 30 * time.Second
cache.Restrict(ctx, cache.Hint{MaxAge: &ttl, Scope: cache.ScopePrivate})
```

A field returning an interface or union does not automatically pick up the annotation on the concrete response type. If a resolver knows which type it is returning, it can apply that annotation with `cache.HintFromType(ctx, "Post")` and `cache.Restrict` or `cache.SetHint`.

In response middleware, call `next(ctx)` before reading `cache.OverallPolicy(ctx)` to see the hints collected for that response. This snapshot is independent of the final HTTP decision and may contain a positive TTL even if an error prevents caching. Use `cache.RestrictOverallPolicy` to enforce an application-wide upper bound or `PRIVATE` scope. Policy collection works without the HTTP middleware and covers queries and mutations, not subscription events.

## Header modes

| Mode | When it writes `Cache-Control` |
| --- | --- |
| `cache.HeadersAlways` | Writes `max-age=N, public` or `max-age=N, private` for a cacheable result; otherwise writes `no-store`. |
| `cache.HeadersIfCacheable` | Omits the header for uncacheable responses unless a cookie or existing policy requires `no-store`. Without an explicit header, HTTP caches may apply their own defaults. |
| `cache.HeadersDisabled` | Never changes the header. Equivalent to omitting the middleware; your application owns cache safety. |

Only successful single-result GET and JSON POST queries with a positive TTL qualify. Mutations, errors, incremental delivery, upgrades, other transports, and results that bypass field middleware (for example, a field returning a root operation type) do not qualify. `Set-Cookie` disables storage in either header-writing mode. Existing `max-age` and `private` directives can only tighten a computed policy. Unrecognized directives, such as `s-maxage`, are preserved and combined with `no-store` rather than being overwritten. A `max-age`-only header is not made explicitly `public`.

Use `PUBLIC` only for data that can safely be shared across callers, including authenticated callers. `PRIVATE` prevents shared caching; it is not a per-user cache key. Configure any CDN's cache keys and HTTP method rules separately, and do not replace a stricter header in downstream middleware.

## Apollo Server 6 compatibility

The [compatibility matrix](https://github.com/99designs/gqlgen/tree/master/graphql/handler/cache/testdata) compares gqlgen to `@apollo/server` 6.0.1 with `graphql` 17.1.0. Of 64 cases, 51 match and 13 exercise documented differences. It covers field and return-type precedence, inherited and default ages, resolver hint replacement and restriction, type lookup, validation, header modes, and single versus incremental results. The optional Apollo oracle is not required for Go tests.

The extension deliberately differs where Apollo would cache a mutation, cookie-bearing response, or non-200 result; leave a permissive, unrecognized header intact; or replace field collection with a preset operation policy. When validating legacy SDL is disabled, invalid or repeated cache annotations fail closed instead of being ignored. Like Apollo, `maxAge` and `inheritMaxAge` use literals rather than directive argument defaults; unlike Apollo, an omitted `scope` with an SDL default of `PRIVATE` stays private. Negative TTLs are uncacheable. Streaming transports can keep their own `no-cache` directive in addition to `no-store`. HTTP batching, subscription policies, response-cache storage, and Apollo's gateway hooks are not provided.

This extension follows [Leonardo Andrade's original contribution](https://github.com/99designs/gqlgen/pull/1048).
