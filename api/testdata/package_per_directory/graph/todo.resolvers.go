package graph

import (
	str "bytes"
	"context"

	"example.com/app/graph/generated"
	"example.com/app/graph/model"
)

func (r *todoResolver) Owner(ctx context.Context, obj *model.Todo) (*model.User, error) {
	name, _, _ := str.Cut([]byte(obj.Text), []byte("-"))
	return &model.User{Name: string(name)}, nil
}

func (r *Resolver) Todo() generated.TodoResolver { return &todoResolver{r} }

type todoResolver struct{ *Resolver }
