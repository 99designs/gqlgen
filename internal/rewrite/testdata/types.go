package testdata

type (
	barResolver struct{ *Foo }
	cache       struct{ hits int }
)
