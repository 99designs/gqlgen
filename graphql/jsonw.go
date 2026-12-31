package graphql

import (
	"bytes"
	"context"
	"io"
)

var (
	nullLit      = []byte(`null`)
	trueLit      = []byte(`true`)
	falseLit     = []byte(`false`)
	openBrace    = []byte(`{`)
	closeBrace   = []byte(`}`)
	openBracket  = []byte(`[`)
	closeBracket = []byte(`]`)
	colon        = []byte(`:`)
	comma        = []byte(`,`)
)

var (
	// Null serializes to "null". A marshaler reports that a value is null by
	// returning Null itself, not another Marshaler that writes null: the
	// executor compares results to Null by identity to propagate the null of a
	// non-null field, or of a field marked with MarkNonNull.
	Null  = &lit{nullLit}
	True  = &lit{trueLit}
	False = &lit{falseLit}

	// RequiredNull is a sentinel Marshaler that serializes to "null" just
	// like Null, but is a distinct pointer value. It is returned by
	// resolveField when a field was marked as non-null at runtime (via
	// MarkNonNull) and resolved or marshaled to null. The generated
	// object-dispatching code checks for this value to trigger null
	// propagation for nullable fields that are semantically required.
	RequiredNull = &lit{nullLit}
)

type Marshaler interface {
	MarshalGQL(w io.Writer)
}

type Unmarshaler interface {
	UnmarshalGQL(v any) error
}

// ContextMarshaler writes a value like Marshaler, but with ctx, and can fail.
// Generated code runs it through WrapContextMarshaler when the field is resolved,
// possibly on the field's own goroutine, not when the response is written.
type ContextMarshaler interface {
	MarshalGQLContext(ctx context.Context, w io.Writer) error
}

type ContextUnmarshaler interface {
	UnmarshalGQLContext(ctx context.Context, v any) error
}

// WrapContextMarshaler marshals m with ctx now, while the field is resolved, and
// returns the bytes it wrote. It does not wait for the response to be written
// because the executor propagates a null before it writes anything: an error m
// reports then could no longer null a non-null field's parent or a list of
// non-null elements. So if m returns an error, the bytes it wrote are discarded,
// the error is recorded on ctx's path and Null is returned, which ResolveField
// turns into RequiredNull for a field marked with MarkNonNull.
//
// Null and RequiredNull are returned as is, because the executor compares results
// to them by identity.
func WrapContextMarshaler(ctx context.Context, m ContextMarshaler) Marshaler {
	if m == Null || m == RequiredNull {
		return m.(Marshaler)
	}
	var buf bytes.Buffer
	if err := m.MarshalGQLContext(ctx, &buf); err != nil {
		AddError(ctx, err)
		return Null
	}
	// A pointer, as Null is: lit holds a slice, so a lit value would make
	// comparing two Marshalers panic.
	return &lit{b: buf.Bytes()}
}

type WriterFunc func(writer io.Writer)

func (f WriterFunc) MarshalGQL(w io.Writer) {
	f(w)
}

type ContextWriterFunc func(ctx context.Context, writer io.Writer) error

func (f ContextWriterFunc) MarshalGQLContext(ctx context.Context, w io.Writer) error {
	return f(ctx, w)
}

type Array []Marshaler

func (a Array) MarshalGQL(writer io.Writer) {
	writer.Write(openBracket)
	for i, val := range a {
		if i != 0 {
			writer.Write(comma)
		}
		val.MarshalGQL(writer)
	}
	writer.Write(closeBracket)
}

type lit struct{ b []byte }

func (l lit) MarshalGQL(w io.Writer) {
	w.Write(l.b)
}

func (l lit) MarshalGQLContext(ctx context.Context, w io.Writer) error {
	w.Write(l.b)
	return nil
}
