package graph

import (
	"context"
	print "fmt"
	str "strings"
	stdtime "time"

	"example.com/app/graph/generated"
	"example.com/app/graph/model"
	"example.com/app/graph/store"
)

var started = stdtime.Now()

// Users lists everybody.
func (r *queryResolver) Users(ctx context.Context) ([]*model.User, error) {
	return store.Users(), nil
}

func (r *userResolver) Name(
	ctx context.Context,
	obj *model.User,
	upper bool, // true if the client does not set it
) (string, error) {
	if upper {
		return str.ToUpper(obj.Name), nil
	}
	return obj.Name, nil
}

func (r *userResolver) Todos(
	ctx context.Context,
	objs []*model.User, // all users of one response
) ([][]*model.Todo, error) {
	todos := make([][]*model.Todo, len(objs))
	for i, user := range objs {
		todos[i] = []*model.Todo{{Text: print.Sprintf("%s-%d", str.ToLower(user.Name), 1)}}
	}
	return todos, nil
}

func (r *Resolver) User() generated.UserResolver { return &userResolver{r} }

type (
	userResolver struct{ *Resolver }

	// userCache is not generated.
	userCache struct{ hits int }
)
