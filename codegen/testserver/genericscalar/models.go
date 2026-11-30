package genericscalar

type User struct {
	ID   UserID
	Name string
}

type Post struct {
	ID             PostID
	AuthorID       UserID
	RelatedPostIDs []PostID
}
