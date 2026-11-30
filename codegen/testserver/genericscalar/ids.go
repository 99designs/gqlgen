package genericscalar

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/99designs/gqlgen/graphql"
)

// ID is a generic, typed identifier. UserID and PostID are two instantiations
// of it that are both bound to the built-in ID scalar, each with its own
// marshaler.
type ID[T any] struct{ v string }

type (
	UserKind struct{}
	PostKind struct{}
)

type (
	UserID = ID[UserKind]
	PostID = ID[PostKind]
)

func NewID[T any](v string) ID[T] { return ID[T]{v: v} }

func (id ID[T]) String() string { return id.v }

func MarshalUserID(id UserID) graphql.Marshaler { return marshalID("User", id) }

func UnmarshalUserID(v any) (UserID, error) { return unmarshalID[UserKind]("User", v) }

func MarshalPostID(id PostID) graphql.Marshaler { return marshalID("Post", id) }

func UnmarshalPostID(v any) (PostID, error) { return unmarshalID[PostKind]("Post", v) }

func marshalID[T any](prefix string, id ID[T]) graphql.Marshaler {
	return graphql.WriterFunc(func(w io.Writer) {
		_, _ = io.WriteString(w, strconv.Quote(prefix+":"+id.v))
	})
}

func unmarshalID[T any](prefix string, v any) (ID[T], error) {
	s, ok := v.(string)
	if !ok {
		return ID[T]{}, fmt.Errorf("%T is not a string", v)
	}
	raw, ok := strings.CutPrefix(s, prefix+":")
	if !ok {
		return ID[T]{}, fmt.Errorf("%q is not a %s ID", s, prefix)
	}
	return ID[T]{v: raw}, nil
}
