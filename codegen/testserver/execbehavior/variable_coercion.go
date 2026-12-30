package execbehavior

import (
	"io"
	"strconv"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// PathScalar rejects "bad" with a gqlerror that already carries a path.
type PathScalar string

func (s *PathScalar) UnmarshalGQL(v any) error {
	str, ok := v.(string)
	if !ok || str == "bad" {
		return &gqlerror.Error{
			Message: "path scalar rejects this value",
			Path:    ast.Path{ast.PathName("custom"), ast.PathName("path")},
		}
	}
	*s = PathScalar(str)
	return nil
}

func (s PathScalar) MarshalGQL(w io.Writer) {
	_, _ = io.WriteString(w, strconv.Quote(string(s)))
}

// WidthIface is implemented by types whose Int argument is bound to different Go widths.
type WidthIface interface {
	IsWidthIface()
}

type WidthWide struct{}

func (WidthWide) IsWidthIface() {}

func (WidthWide) Width(n int64) int64 { return n }

type WidthNarrow struct{}

func (WidthNarrow) IsWidthIface() {}

func (WidthNarrow) Width(n int32) int32 { return n }
