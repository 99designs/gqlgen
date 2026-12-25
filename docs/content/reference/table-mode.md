---
title: "Generating the executor as tables (experimental)"
description: Shrinking the generated executor with table mode, which gqlgen built with the gqlgen_table tag generates.
linkTitle: Table Mode
menu: { main: { parent: 'reference', weight: 10 } }
---

By default gqlgen generates a function for every field, argument, input object and type
reference, so the generated executor grows by a few dozen lines for every field in the
schema. Large schemas produce hundreds of thousands of lines, which slows compilation and
makes the generated files hard to review.

Table mode generates tables that describe the schema instead. Each field, argument and input
field becomes one entry of a table, and the code that is the same for every field lives in
the `github.com/99designs/gqlgen/graphql/tableimpl` runtime: building the field context,
unmarshaling arguments, running directives and middleware, propagating nulls and running
fields concurrently. An entry holds only what ties the field to Go, such as its getter or
resolver, its marshaler and the unmarshalers of its arguments; what the schema says, such as
the type of the field, the directives applied to it and the defaults of its arguments, the
runtime reads from the schema when the first executable schema is created. The executable
schemas of the package share the tables.

## Enabling table mode

Set `mode: table` in the existing `exec` section of `gqlgen.yml`. Keep the other
settings for your project.

```yaml
exec:
  mode: table
  filename: generated/generated.go
  package: generated
```

Build gqlgen with the `gqlgen_table` tag to include the experimental generator.

```shell
go run -tags gqlgen_table github.com/99designs/gqlgen
```

```go
//go:generate go run -tags gqlgen_table github.com/99designs/gqlgen
```

Only the generator needs the tag. Without it, `exec.mode: table` fails before
gqlgen removes existing output. To return to functions mode, remove `mode` or set
it to `functions`. That is the default even when gqlgen includes the table generator.

Use `go run` for table mode. A `go tool gqlgen` invocation that builds the generator
without tags will fail with instructions to run the tagged command above.

When the `go:generate` lines run `go run github.com/99designs/gqlgen` without the tag, the tag
can also come from `GOFLAGS`, which `go run` reads:

```shell
GOFLAGS=-tags=gqlgen_table go generate ./...
```

As the runtime reads the schema that the generated package embeds, regenerate the code when
you change the schema or upgrade gqlgen or gqlparser. Tables that no longer match the schema,
such as after a field or an argument was added or removed, make `NewExecutableSchema` panic.

When several branches change the schema in parallel, use `layout: follow-schema` and declare
the root fields of each domain with `extend type Query` in its own schema file. The generated
code of a field then stays in the file of the schema file that declares it. Branches that add
fields or types at the same place still conflict. After merging, regenerate the code, even
when Git reported no conflict.

A generated list that leaves out some fields or types, such as the cases of the resolvers of a
type, has a comment with the name of each of them, such as `// id`. The lists of types also
have one for the start of an extension, such as `// extend Query`, and for the start and the end
of a schema file. These lines keep changes before and after it apart, so that Git can merge them.

The lists for several schema files, such as `ResolverRoot`, are not in the order of the names of
the files. Each has 32 lines such as `// slot 07`, and a hash of the path of a file decides
between which of them it goes. Two branches that each add a schema file then rarely add to the
same place: at most about one pair of new files in 32 does.

With `package_per_directory`, the lists of the schema directories have the same lines: the
`Resolvers` struct, the checks of `NewExecutableSchema` and the imports of the packages of the
directories. So do the resolver interfaces of a directory, for the types and files of that
directory only: a change of one directory leaves the package of another as it is. Each directory
has an interface for `Query`, `Mutation` and `Subscription` if the schema has the type, which is
empty while the directory adds no fields to it. Two branches that each add the first directory
conflict.

## How the tables are linked

For an object that is bound to a pointer to a struct, `Link` finds the exported struct field
of each plain field by its name at startup, and requests read it at that position with
reflection. Generated assignments check the names and types of these fields at compile time.

The generated dispatch function, such as `_Human_resolve`, only has the other fields:
resolvers, methods, conversions, and struct fields that are embedded or that several names
match. A type without such fields has no dispatch function. How a field is resolved does not
depend on the other fields of its type.

## Performance

The first `NewExecutableSchema` builds and links the tables. Later calls reuse
them. Package initialization does the same work as before. The first complexity
calculation on each executable schema reads its configured functions. Servers
that never request complexity skip that work.

The generated code ties a field to its case in the dispatch function with a constant named
after the field, such as `_Queryᚐhero`, which keeps compilation costs down. `Link` uses the
schema to fill in what the tables leave out, and checks the fields that they name against it.
The order of the fields does not matter to the generated code. When a schema loaded via
`go:embed` changed since the code was generated, the first call to `NewExecutableSchema`
panics if a field has no resolver, its Go field has another type, or the schema declares other
types or arguments for a resolver than the `Decl` of its entry.

On a synthetic schema with 1,600 objects, 1,100 inputs and 8,675 fields,
table mode reduced peak memory for `go build` from 5.01–5.17 GB to 0.40–0.41 GB
across three runs. The smaller executor comes with a one-time startup cost.

| Operation | Functions mode | Table mode |
| --- | --- | --- |
| First `NewExecutableSchema` | 10.9 µs, 72 KiB | 10.3 ms, 6.97 MiB |
| Subsequent calls | 10.9 µs, 72 KiB | 11.0 µs, 72.2 KiB |
| Nested object query | 27.1 µs, 500 allocations | 28.3 µs, 482 allocations |
| Full introspection | 62.5 ms, 2.03 million allocations | 64.0 ms, 1.72 million allocations |

These measurements predate the struct readers. They are medians of six runs on an Apple M2 with
Go 1.27.0. The nested query
passed a nested input and read scalar fields, an object reference and two list
items. Both queries made fewer allocations in table mode but took slightly
longer. The results depend on the schema and query.

## What changes for code that uses the generated package

- The resolver interfaces, `ResolverRoot`, `DirectiveRoot`, `ComplexityRoot`, `Config` and
  `NewExecutableSchema` stay the same, so resolvers and directive implementations do not change.
  The fields and methods are in another order.
- The generated package no longer has the per-field functions such as `ec._Query_hero` and
  `ec.field_Query_hero_args`, the child field contexts such as `ec.childFields_Human`, nor the
  per-object marshalers such as `ec._Human`. The subscription type keeps its function, such as `_Subscription`, and
  the fields of batch resolvers keep theirs, such as `ec.resolveBatch_User_posts`.
- Debugging a field takes an extra step. There is no longer a separate function
  to search for or break on. For a resolver or a method, open the dispatch function of the
  type, such as `_Query_resolve`, and break in the case of the field, such as `_Queryᚐhero`. For a
  field that is read from the struct, break in `structReader.value` in
  `graphql/tableimpl/reader.go`.
  With the follow-schema layout, a type extended in several schema files has one
  function per file, such as `_Query_resolve_billing` for `billing.graphql`.
- The remaining marshalers and unmarshalers take the execution context as a parameter, as with
  `use_function_syntax_for_execution_context`. That option has no effect in table mode, but on
  the marshalers and unmarshalers that plugins call, described next.
- Plugins whose templates call the marshalers and unmarshalers of the generated package by
  their names, such as `ec.unmarshalNString2string`, as the federation plugin does, work with
  table mode as they are: table mode finds the calls in the Go files of the package of the
  executor that are not its own, and generates functions with those names, as methods of the
  execution context or as functions that take it, as the calls are written. It looks only at
  the files that are not tests, and only for the marshalers and unmarshalers of type
  references; with `subscription_context_field`, not for that of the subscription type, whose
  signature table mode does not generate.
- Code that calls the other unexported functions of the generated package does not compile in
  table mode, which does not generate them: the per-field functions, such as `ec._Query_hero`,
  the unmarshalers of input objects, such as `ec.unmarshalInputReviewInput`, and any function
  that a test of the package calls. The plugins of gqlgen do not call them. Tests can unmarshal
  an input object with the exported function that gqlgen generates for it in both modes, such
  as `UnmarshalReviewInput(ctx, raw)`, called from a resolver during a request.
- The generated package declares names that the default mode does not, such as the type
  `tables`, which handwritten code in the package must not declare too. A package imported
  under a name that the generated code uses, such as `v`, `ctx` or `ec`, is hidden in other
  places than in the default mode.
- With either `exec.layout`, the generated code is split into files differently from the
  default mode.
- Plugins that change `codegen.Data` after gqlgen builds it, in what the runtime reads from
  the schema, such as the directives of a field, fail the generation with an error that names
  the change. Such plugins can change the schema with a `plugin.SchemaMutator` instead.
- The error of an INPUT_OBJECT directive that returns another type than the input names the
  Go type of the input with the alias that the generated file gives its package. When the
  inputs of a file are bound to the types of two packages with the same name, the two modes
  may give them each other's alias, such as `model1.Input` for `model.Input`.

## Files left from earlier generations

gqlgen does not delete generated files it no longer writes. With the follow-schema layout, a
file left from a schema file that was since removed or renamed still calls the methods that
the default mode generates, so it no longer compiles once you switch to table mode. Delete
such files when you switch. In table mode, such a file also refers to tables that the package
no longer declares, so delete the generated file of a schema file that you remove or rename.

Table mode writes a generated file for every schema file, also for one that needs no code, so
it replaces what the default mode left for the schema files that you keep.
