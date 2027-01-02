// Package models holds the types of the omitpanic schema, which both of its generated
// packages bind, so that the values the resolvers return are the same in the two modes.
package models

import (
	"fmt"
	"io"
	"strconv"
)

// Boom is a string that panics when it is marshaled as "boom" or unmarshaled from "bang".
type Boom string

func (b Boom) MarshalGQL(w io.Writer) {
	if b == "boom" {
		panic("marshal boom")
	}
	_, _ = io.WriteString(w, strconv.Quote(string(b)))
}

func (b *Boom) UnmarshalGQL(v any) error {
	s, ok := v.(string)
	if !ok {
		return fmt.Errorf("Boom must be a string, not %T", v)
	}
	if s == "bang" {
		panic("unmarshal bang")
	}
	*b = Boom(s)
	return nil
}

type Holder struct {
	Value Boom
}
