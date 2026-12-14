package sequentiallist

// ResolvedItem has no Label field, so ResolvedItem.label gets a resolver.
type ResolvedItem struct {
	ID int
}

// ArgItem binds value to a method without a context, so the field is not a
// resolver; only its argument directive can block.
type ArgItem struct {
	ID int
}

func (a ArgItem) Value(scale int) int { return a.ID * scale }

// InputItem binds echo to a method without a context, so the field is not a
// resolver; only coercing its input argument can block.
type InputItem struct {
	ID int
}

func (i InputItem) Echo(filter Outer) int { return i.ID + filter.Inner.Min }

type Outer struct {
	Inner Filter
}

// Filter.min is set through an input resolver (see gqlgen.yml).
type Filter struct {
	Min int
}
