package variablecoercion

import (
	"fmt"
	"io"
)

// Status is a handwritten enum model with a custom UnmarshalGQL.
type Status string

func (s Status) MarshalGQL(w io.Writer) {
	_, _ = fmt.Fprintf(w, "%q", string(s))
}

func (s *Status) UnmarshalGQL(any) error {
	return fmt.Errorf("status rejects every value")
}
