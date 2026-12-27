package graph

import (
	"context"
	"fmt"
	str "strings"

	"example.com/app/graph/generated"
	"example.com/app/graph/model"
)

func (r *todoResolver) Owner(ctx context.Context, obj *model.Todo) (*model.User, error) {
	name, _, _ := str.Cut(obj.Text, "-")
	return &model.User{Name: name}, nil
}

func (r *userResolver) Todos(ctx context.Context, objs []*model.User) ([][]*model.Todo, error) {
	todos := make([][]*model.Todo, len(objs))
	for i, user := range objs {
		todos[i] = []*model.Todo{{Text: fmt.Sprintf("%s-%d", user.Name, 1)}}
	}
	return todos, nil
}

func (r *Resolver) Todo() generated.TodoResolver { return &todoResolver{r} }

type todoResolver struct{ *Resolver }
