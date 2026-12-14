package followschema

// ResolvedItem has no Label field, so ResolvedItem.label gets a resolver and
// lists of ResolvedItem keep concurrent marshalling.
type ResolvedItem struct {
	ID int
}
