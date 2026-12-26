package interfaceimplements

// Node is bound to an empty interface, so every Go type satisfies it,
// including a pointer to an interface.
type Node any

// Captioned is a GraphQL interface implementing Node.
type Captioned interface {
	GetID() string
	GetCaption() string
}

type Post struct {
	ID      string
	Caption string
}

func (p Post) GetID() string      { return p.ID }
func (p Post) GetCaption() string { return p.Caption }

// Article satisfies Captioned in Go only: in the schema it implements Node.
type Article struct {
	ID      string
	Caption string
}

func (a Article) GetID() string      { return a.ID }
func (a Article) GetCaption() string { return a.Caption }

// Photo is a GraphQL object bound to a Go interface.
type Photo interface {
	ID() string
}

type photo struct {
	id string
}

func (p photo) ID() string { return p.id }
