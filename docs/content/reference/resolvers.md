---
linkTitle: Resolvers
title: Resolving graphQL requests
description: Different ways of binding graphQL requests to resolvers
menu: { main: { parent: 'reference', weight: 10 } }
---

There are multiple ways that a graphQL type can be bound to a Go struct that allows for many usecases.


## Bind directly to struct field names
This is the most common use case where the names of the fields on the Go struct match the names of the
fields in the graphQL type.  If a Go struct field is unexported, it will not be bound to the graphQL type.

```go
type Car struct {
    Make string
    Model string
    Color string
    OdometerReading int
}
```

And then in your graphQL schema:
```graphql
type Car {
    make: String!
    model: String!
    color: String!
    odometerReading: Int!
}
```

And in the gqlgen config file:
```yaml
models:
    Car:
        model: github.com/my/app/models.Car
```

In this case, each field in the graphQL type will be bound to the respective field on the go struct
ignoring the case of the fields


## Bind to a method name

This is also very common use case that comes up where we want to bind a graphQL field to a Go struct method

```go
type Person struct {
    Name string
}

type Car struct {
    Make string
    Model string
    Color string
    OwnerID *string
    OdometerReading int
}

func (c *Car) Owner() (*Person) {
    // get the car owner
    //....
    return owner
}
```

And then in your graphQL schema:
```graphql
type Car {
    make: String!
    model: String!
    color: String!
    odometerReading: Int!
    owner: Person
}
```

And in the gqlgen config file:
```yaml
models:
    Car:
        model: github.com/my/app/models.Car
    Person:
        model: github.com/my/app/models.Person
```

Here, we see that there is a method on car with the name ```Owner```, thus the ```Owner``` function will be called if
a graphQL request includes that field to be resolved.

Model methods can optionally take a context as their first argument. If a
context is required, the model method will also be run in parallel.

## Bind when the field names do not match

There are two ways you can bind to fields when the Go struct and the graphQL type do not match.


The first way is you can bind resolvers to a struct based off of struct tags like the following:

```go
type Car struct {
    Make string
    ShortState string
    LongState string `gqlgen:"state"`
    Model string
    Color string
    OdometerReading int
}
```

And then in your graphQL schema:
```graphql
type Car {
    make: String!
    model: String!
    state: String!
    color: String!
    odometerReading: Int!
}
```

And in the gqlgen config file add the line:
```yaml
struct_tag: gqlgen

models:
    Car:
        model: github.com/my/app/models.Car
```

Here even though the graphQL type and Go struct have different field names, there is a Go struct tag field on ```longState```
that matches and thus ```state``` will be bound to ```LongState```.


The second way you can bind fields is by adding a line into the config file such as:
```go
type Car struct {
    Make string
    ShortState string
    LongState string
    Model string
    Color string
    OdometerReading int
}
```

And then in your graphQL schema:
```graphql
type Car {
    make: String!
    model: String!
    state: String!
    color: String!
    odometerReading: Int!
}
```

And in the gqlgen config file add the line:
```yaml
models:
    Car:
        model: github.com/my/app/models.Car
        fields:
            state:
                fieldName: LongState
```

## Binding to Anonymous or Embedded Structs
All of the rules from above apply to a struct that has an embedded struct.
Here is an example
```go
type Truck struct {
    Car

    Is4x4 bool
}

type Car struct {
    Make string
    ShortState string
    LongState string
    Model string
    Color string
    OdometerReading int
}
```

And then in your graphQL schema:
```graphql
type Truck {
    make: String!
    model: String!
    state: String!
    color: String!
    odometerReading: Int!
    is4x4: Bool!
}
```

Here all the fields from the Go struct Car will still be bound to the respective fields in the graphQL schema that match

Embedded structs are a good way to create thin wrappers around data access types an example would be:

```go
type Cat struct {
    db.Cat
    //...
}

func (c *Cat) ID() string {
    // return a custom id based on the db shard and the cat's id
     return fmt.Sprintf("%d:%d", c.Shard, c.Id)
}
```

Which would correlate with a gqlgen config file of:
```yaml
models:
    Cat:
        model: github.com/my/app/models.Cat
```

## Binding Priority
If a ```struct_tags``` config exists, then struct tag binding has the highest priority over all other types of binding.
In all other cases, the first Go struct field found that matches the graphQL type field will be the field that is bound.

## One package per schema directory

With `layout: follow-schema`, all resolvers are in one Go package. In a large project, a change in one
resolver then compiles all of them again. Turn on `package_per_directory` to generate the resolvers of
each directory below the schema root into a Go package of their own:

```yaml
schema:
  - graph/schema/**/*.graphqls

exec:
  package: generated
  filename: graph/generated/generated.go

model:
  package: model
  filename: graph/model/models_gen.go

resolver:
  package: graph
  layout: follow-schema
  dir: graph
  package_per_directory: true
```

```
graph/
  schema/
    schema.graphqls
    todo/todo.graphqls
    user/user.graphqls
  generated/
    generated.go
    todo/resolvers.generated.go   # generated, the resolver interfaces of todo
    user/resolvers.generated.go
  resolver.go                     # yours, the dependencies of the root resolvers
  schema.resolvers.go
  todo/
    resolver.go                   # yours, the dependencies of the todo resolvers
    todo.resolvers.go
  user/
    resolver.go
    user.resolvers.go
```

The schema root is the deepest directory that contains all of your `schema` patterns. Files in deeper
directories belong to the first directory below the root. Resolvers for files in the root itself, and for
schemas that plugins add, stay in the root package.

Each directory package implements the interfaces in its package below the exec package. It does not
import the exec package, so a change in the schema of one directory does not compile the resolvers of the
others again. A type can have fields in more than one directory: each package then implements the fields
of its own directory.

The exec package takes the resolver of each package in a `Resolvers` struct. Set one for each directory
where you create the server:

```go
srv := handler.New(generated.NewExecutableSchema(generated.Config{
	Resolvers: generated.Resolvers{
		ResolverRoot: &graph.Resolver{},
		Todo:         &todo.Resolver{Todos: todoStore},
		User:         &user.Resolver{Users: userStore},
	},
}))
```

`NewExecutableSchema` panics if the resolver of a directory is missing. After you add or rename a schema
directory, add or rename its field here too.

Types that the resolvers of a directory use must not be in the exec package or in the root resolver
package, because the package of interfaces would then import a package that imports it. Keep the models
in a package of their own, as shown above.

The option does not work with `resolver_template`, `preserve_resolver` or an unexported resolver `type`.

### Turning it on in an existing project

1. Commit your work, because `gqlgen generate` is going to move code.
2. Set `package_per_directory: true` and run `gqlgen generate`. It moves each resolver, with its comments
   and imports, to the package of its directory. Other code in your resolver files stays where it is. If a
   resolver cannot move safely, for example out of a file with cgo or a build constraint, you get an error
   and no resolver moves. If a resolver file needs a build tag, set it in `go_build_tags` first. Without
   it, `gqlgen generate` does not see the file.
3. Set the resolver of each directory in `generated.Resolvers`, as shown above.
4. Fix the compile errors that are left after the move. Resolvers that use fields of the root `Resolver`,
   or helper functions of the root package, need those in their new package.
5. Move code that stayed in a `*.resolvers.go` file of the root package to a file with another name. gqlgen
   can generate that file again, and then it does not keep other code.

When you rename a schema directory, `gqlgen generate` moves the resolvers from the package of the old
name, which it finds by its import of the old interfaces.

### Turning it off

`gqlgen generate` does not move resolvers back into the root package. It stops with an error while a
package below the root resolver package imports the resolver interfaces. If you can, revert the commit
that turned the option on. Otherwise:

1. Remove `package_per_directory`, and pass the root resolver itself as `Resolvers` again.
2. Copy your code out of the directory packages, then delete them and their interface packages below the
   exec package.
3. Run `gqlgen generate`. The root package gets a new resolver for each field, with `panic` as its body.
   Paste your code into these resolvers.

## Batch resolvers

A field marked with `@goField(batch: true)` — or every resolver field, when
`resolver.batch` is enabled — receives all of its sibling parent objects in
one call instead of being called once per parent:

```go
// Instead of:
//   Node(ctx context.Context, obj *ProfileEdge) (*Profile, error)
func (r *profileEdgeResolver) Node(
	ctx context.Context, objs []*ProfileEdge,
) ([]*Profile, error)
```

Return one result per parent, in the same order as `objs`. gqlgen matches
results to parents by index.

Batch resolvers are only available on types that gqlgen does not resolve
itself. Root types, input objects, introspection types (`__*`) and the
federation `_Service`/`Entity` types are excluded; asking for a batch resolver
on one is a code generation error that names the reason.

### Nested batch resolvers

When a batch resolver returns a single object, its results become the parents
of the batch resolvers on that object. In `users { profile { cover } }`, with
both `profile` and `cover` batched, `cover` is called once for all profiles
instead of once per profile. Results that are null or have an error are not
passed on.

Below a field that is not a batch resolver, or below a batch resolver that
returns a list, a value type, an interface or a union, a batch resolver
receives only the parents of one list, or a single parent.

### Do not retain or mutate the parents

`objs` always arrives as `[]*T`, but where those pointers come from depends on
how the parents reached the batch resolver:

- For a `[]*T` field, they are the pointers your own resolver returned.
- For a `[]T` field — which is what
  [`omit_slice_element_pointers`](/config) produces, and what an explicit
  `type: "[]pkg.T"` mapping produces — gqlgen takes the address of each slice
  element. Those pointers alias the caller's backing array.
- Below a batch resolver that returns a single object, they are the pointers
  that batch resolver returned. If it returned the same pointer for several of
  its parents, that pointer appears once for each of them.

In the second and third cases the parents are being marshaled concurrently
while your resolver runs, so:

- **Do not mutate `objs[i]`.** Writing through the pointer races with the
  marshaler reading the same element, and the write is visible to whatever
  produced the slice.
- **Do not retain `objs` beyond the call.** The backing array belongs to the
  parent resolver, not to you.
- **Do not use pointer identity to correlate parents.** For a value slice, the
  pointer handed to a batch resolver is not the same pointer the equivalent
  non-batch resolver would receive — the non-batch path takes the address of a
  copy. Correlate by index, or by a key on the parent.
- **Do not assume the parents are distinct.** Return one result for each
  position in `objs`, even when two positions hold the same pointer.

Treat `objs` as read-only input and return a freshly allocated result slice.
