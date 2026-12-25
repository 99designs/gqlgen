package store

import "example.com/app/graph/model"

func Users() []*model.User {
	return []*model.User{{Name: "ann"}, {Name: "bob"}}
}
