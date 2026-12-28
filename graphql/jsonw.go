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

type ContextMarshaler interface {
	MarshalGQLContext(ctx context.Context, w io.Writer) error
}

type ContextUnmarshaler interface {
	UnmarshalGQLContext(ctx context.Context, v any) error
}

type contextMarshalerAdapter struct {
	Context context.Context
	ContextMarshaler
}

// WrapContextMarshaler runs m with ctx and writes the bytes it produced when m is
// marshaled. If m returns an error, the bytes it wrote are discarded, the error is
// recorded on ctx's path, and Null is returned so non-null fields and non-null
// list elements propagate it (and ResolveField turns it into RequiredNull for a
// field marked with MarkNonNull). m == Null and m == RequiredNull are returned
// unchanged.
func WrapContextMarshaler(ctx context.Context, m ContextMarshaler) Marshaler {
	// Null and RequiredNull are not wrapped because the executor compares results
	// to them by identity to propagate null of non-null and marked fields.
	if m == Null || m == RequiredNull {
		return m.(Marshaler)
	}
	var buf bytes.Buffer
	if err := m.MarshalGQLContext(ctx, &buf); err != nil {
		AddError(ctx, err)
		return Null
	}
	data := buf.Bytes()
	return contextMarshalerAdapter{
		Context: ctx,
		ContextMarshaler: ContextWriterFunc(func(_ context.Context, w io.Writer) error {
			_, err := w.Write(data)
			return err
		}),
	}
}

func (a contextMarshalerAdapter) MarshalGQL(w io.Writer) {
	if err := a.MarshalGQLContext(a.Context, w); err != nil {
		AddError(a.Context, err)
		Null.MarshalGQL(w)
	}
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
