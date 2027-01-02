package main

import (
	"encoding/json"
	"fmt"

	"example.com/app/graph"
	"example.com/app/graph/generated"
	"example.com/app/graph/todo"
	"example.com/app/graph/user"
	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func main() {
	resolvers := generated.Resolvers{
		ResolverRoot: &graph.Resolver{},
		Todo:         &todo.Resolver{},
		User:         &user.Resolver{},
	}
	srv := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: resolvers}))
	srv.AddTransport(transport.POST{})
	var resp map[string]any
	client.New(srv).MustPost(`{ version users { name todos { text owner { name } } } }`, &resp)
	out, err := json.Marshal(resp)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(out))
}
