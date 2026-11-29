package execbehavior

// IntWidths binds the Int fields of IntWidths to Go integers of other widths than int.
type IntWidths struct {
	Narrow   int32
	Wide     int64
	Optional *int32
	List     []int64
}

// IntWidthsInput binds the Int fields of IntWidthsInput to Go integers of other widths
// than int.
type IntWidthsInput struct {
	Narrow int32
	Wide   *int64
	List   []int32
}
