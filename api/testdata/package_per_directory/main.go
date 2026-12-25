package main

import (
	"encoding/json"
	"fmt"

	"example.com/app/graph"
	"example.com/app/graph/generated"
	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func main() {
	srv := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: &graph.Resolver{}}))
	srv.AddTransport(transport.POST{})
	var resp map[string]any
	client.New(srv).MustPost(`{ version users { name todos { text owner { name } } } }`, &resp)
	out, err := json.Marshal(resp)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(out))
}
