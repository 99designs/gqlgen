package model

// Node is bound to an empty interface, so every Go type satisfies it,
// including a pointer to an interface.
type Node interface{}

// MarkedNode is the non-empty binding for Node.
type MarkedNode interface {
	IsNode()
}

// Captioned is a GraphQL interface that implements Node, bound to a Go
// interface without MarkedNode's method.
type Captioned interface {
	GetID() string
	GetCaption() string
}

type Post struct {
	ID      string
	Caption string
}

func (Post) IsNode()              {}
func (p Post) GetID() string      { return p.ID }
func (p Post) GetCaption() string { return p.Caption }

// Photo is a GraphQL object bound to a Go interface.
type Photo interface {
	IsNode()
	ID() string
}
